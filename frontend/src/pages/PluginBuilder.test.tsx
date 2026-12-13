import { describe, expect, it, onTestFinished, vi } from 'vitest';
import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { plugins } from '@wailsjs/go/models';
import PluginBuilder from './PluginBuilder';

const mock = vi.hoisted(() => ({list:vi.fn(),profiles:vi.fn(async()=>({names:['writer'],partial:false})),jobs:vi.fn(async()=>[{slug:'reminder',name:'reminder',description:'Agenda mensal'}]),skills:vi.fn(async()=>({names:['notes'],partial:false})),preview:vi.fn(),save:vi.fn(),announce:vi.fn()}));

vi.mock('@wailsjs/go/wailsapi/Skills', () => ({GetSelectableSkills: async () => [{slug:'notes',name:'notes',description:'Anotações da reunião'}]}));
vi.mock('@wailsjs/go/wailsapi/Profiles', () => ({GetProfiles: async () => []}));
vi.mock('@wailsjs/go/wailsapi/Tasklist', () => ({GetAllTaskLists:mock.list}));
const sourceCatalog = vi.hoisted(() => vi.fn());
vi.mock('@wailsjs/go/wailsapi/Plugins', () => ({BuilderSourceComponents: () => sourceCatalog() ?? ({options:[{slug:"source/revision/agent", name:"Leitor",type:"agent",description:"Minha equipe"},{slug:'source/revision/hook',name:'Verificador',type:'hook'},{slug:'source/revision/invalid',name:'Incompatível',type:'hook',entry:'hooks/validar.json',unavailableReason:'hookConfiguration'}],partial:false}), BuilderRules: async () => [{slug:'rule-id',name:'Documentação',description:'**/*.md',type:'personal'}],ChooseBuilderMCPDistribution: async () => "picker-token",BuilderMCPServers: async () => [{slug:"assets",name:"Distribuição",type:"stdio"},{slug:"local",name:"Local MCP",unavailableReason:"transport"}, {slug:"remoto",name:"Remoto MCP"}], BuilderProviders: async () => [{slug:'equipe',name:'equipe'}], BuilderJobs:mock.jobs,BuilderProfileNames:mock.profiles,BuilderSkillNames:mock.skills,PreviewBuilder:mock.preview,SaveBuilder:mock.save}));
vi.mock('../hooks/useAnnouncer', () => ({announce:mock.announce,useAnnouncer:()=>({announce:mock.announce})}));
vi.mock('react-i18next', () => ({useTranslation:()=>({t:(key:string, args?: {name?: string, position?: number, category?: string, path?: string, clients?:string, client?:string})=>key === 'plugins.builderManifests' ? args?.clients : key === 'plugins.builderClientCategory' ? args?.category + ' ' + args?.client : key === 'plugins.hookConfiguration' ? 'Verifique ' + args?.path : key === 'plugins.nativePackageCategory' ? args?.category + ' (Assistente)' : key === 'plugins.includedRow' || key === 'plugins.excludedRow' ? key + ' ' + args?.name : key === 'plugins.builderListPosition' ? args?.name + ' #' + args?.position : (key === 'plugins.builderNamedSkillError' || key === 'plugins.builderNamedProfileError' || key === 'plugins.builderProviderError') ? key + ': ' + args?.name : key})}));

describe('PluginBuilder', () => {
  it('salva a revisão selecionada de um agente instalado', async () => {
    mock.list.mockResolvedValue([]);
    const user = userEvent.setup();
    const save = vi.fn();
    render(<PluginBuilder initial={new plugins.BuilderRequest({name:'Equipe'})} saveProject={save}
      onCancel={vi.fn()} onDirty={vi.fn()} onBusy={vi.fn()} />);
    await user.click(screen.getByRole('tab',{name:'plugins.builderSourceComponents'}));
    expect((await screen.findAllByRole('gridcell',{name:/Verifique hooks\/validar.json/})).length).toBeGreaterThan(0);
    await user.click(screen.getByRole('button',{name:'plugins.includeFiltered'}));
    await user.click(screen.getByRole('button',{name:'plugins.saveProject'}));
    expect(save).toHaveBeenCalledWith(expect.objectContaining({sourceComponents:['source/revision/agent','source/revision/hook']}));
  });

  it('distingue agentes homônimos pela origem antes de anunciar a revisão', async () => {
    mock.list.mockResolvedValue([]);
    sourceCatalog.mockReturnValueOnce({options:['Loja A','Loja B'].map((origin,index) => ({
      slug:'id-interno/'+index,name:'Leitor',type:'agent',description:origin+' · revisão',
    })),partial:false});
    const user = userEvent.setup();
    render(<PluginBuilder saveProject={vi.fn()} onCancel={vi.fn()} onDirty={vi.fn()} onBusy={vi.fn()} />);
    await user.click(screen.getByRole('tab',{name:'plugins.builderSourceComponents'}));
    for (const origin of ['Loja A','Loja B']) {
      const cell = await screen.findByRole('gridcell',{name:'plugins.excludedRow Leitor · plugins.builderSourceAgent · '+origin+' · revisão'});
      expect(cell).toBeVisible();
    }
  });

  it.each([true, false])('orienta a instalação na pasta Codex somente quando ela consta no ZIP (%s)', async (included) => {
    mock.list.mockResolvedValue([]);
    const hook = 'source/revision/hook';
    mock.preview.mockResolvedValueOnce({name:'Equipe',digest:'digest',files:included ? ['codex/.codex-plugin/plugin.json'] : ['plugin.json'],contents:{},components:[
      {kind:'hook',slug:hook,entry:'hooks/hooks.json',builderClient:included ? 'Codex' : undefined},
    ]});
    render(<PluginBuilder forExport initial={new plugins.BuilderRequest({name:'Equipe',sourceComponents:[hook]})}
      saveProject={vi.fn()} onCancel={vi.fn()} onDirty={vi.fn()} onBusy={vi.fn()} />);
    const grid = await screen.findByRole('grid',{name:'plugins.components'});
    await waitFor(() => expect(within(grid).getByText('Verificador').closest('[role="row"]')).toHaveTextContent(included ? 'Codex' : '(Assistente)'));
    expect(Boolean(screen.queryByText('plugins.builderCodexFolder'))).toBe(included);
  });

  it('identifica os destinos do agente e do hook no mesmo ZIP', async () => {
    mock.list.mockResolvedValue([]);
    const sourceComponents = ['source/revision/agent', 'source/revision/hook'];
    mock.preview.mockResolvedValueOnce({name:'Equipe',digest:'digest',files:['.claude-plugin/plugin.json'],contents:{},components:[
      {kind:'agent',slug:sourceComponents[0],entry:'agents/revisor.md',builderClient:'Claude Code'},
      {kind:'hook',slug:sourceComponents[1],entry:'hooks/hooks.json'},
    ]});
    render(<PluginBuilder forExport initial={new plugins.BuilderRequest({name:'Equipe',sourceComponents})}
      saveProject={vi.fn()} onCancel={vi.fn()} onDirty={vi.fn()} onBusy={vi.fn()} />);
    const grid = await screen.findByRole('grid',{name:'plugins.components'});
    await waitFor(() => expect(within(grid).getByText('Leitor').closest('[role="row"]')).toHaveTextContent('plugins.builderSourceComponents'));
    expect(within(grid).getByText('Leitor').closest('[role="row"]')).not.toHaveTextContent('(Assistente)');
    expect(within(grid).getByText('Verificador').closest('[role="row"]')).toHaveTextContent('plugins.builderSourceComponents (Assistente)');
  });

  it.each([false,true])('recarrega a revisão alterada preservando avisos de outras fontes (%s)', async (otherIncomplete) => {
    if (otherIncomplete) mock.list.mockRejectedValueOnce(new Error('lista indisponível')); else mock.list.mockResolvedValue([]);
    const option = (revision:string) => ({options:[{slug:'origem/'+revision+'/agents/leitor.md', name:'Leitor '+revision,type:'agent'}],partial:false});
    sourceCatalog.mockReturnValueOnce({...option('antiga'), partial:true}).mockReturnValueOnce(option('atual'));
    mock.preview.mockRejectedValueOnce(new Error('PLUGIN_BUILDER_SOURCE_UNAVAILABLE:origem/antiga/agents/leitor.md')).mockResolvedValueOnce({name:'Equipe',digest:'atual',files:['plugin.json'],contents:{},components:[]});
    const user = userEvent.setup();
    render(<PluginBuilder forExport initial={new plugins.BuilderRequest({name:'Equipe',sourceComponents:['origem/antiga/agents/leitor.md']})}
      saveProject={vi.fn()} onCancel={vi.fn()} onDirty={vi.fn()} onBusy={vi.fn()} />);
    expect(await screen.findByText('plugins.builderSourceChanged')).toBeVisible();
    expect(Boolean(screen.queryByText('plugins.builderSourcesError'))).toBe(otherIncomplete);
    await user.click(screen.getByRole('button',{name:'plugins.builderSourceComponents'}));
    expect(screen.getByRole('tab',{name:'plugins.builderSourceComponents'})).toHaveAttribute('aria-selected','true');
    await user.click(screen.getByRole('gridcell',{name:'origem/antiga/agents/leitor.md'}));
    await user.click(screen.getByRole('gridcell',{name:'Leitor atual'}));
    await user.click(screen.getByRole('tab',{name:'plugins.builderContents'}));
    await waitFor(() => expect(mock.preview).toHaveBeenLastCalledWith(expect.objectContaining({sourceComponents:['origem/atual/agents/leitor.md']})));

  });

  it('seleciona as regras locais na grade do projeto', async () => {
    mock.list.mockResolvedValue([]);
    const user = userEvent.setup();
    const save = vi.fn();
    render(<PluginBuilder initial={new plugins.BuilderRequest({name:'Equipe'})} saveProject={save}
      onCancel={vi.fn()} onDirty={vi.fn()} onBusy={vi.fn()} />);
    await user.click(screen.getByRole('tab',{name:'plugins.builderRules'}));
    await user.click(screen.getByRole('button',{name:'plugins.includeFiltered'}));
    await user.click(screen.getByRole('button',{name:'plugins.saveProject'}));
    expect(save).toHaveBeenCalledWith(expect.objectContaining({contextRules:{'rule-id':'Documentação'}}));
  });

  it('abre o MDC pela regra na prévia e invalida a exportação ao removê-la', async () => {
    mock.list.mockResolvedValue([]);
    const file = 'rules/documentacao.mdc';
    mock.preview.mockResolvedValueOnce({name:'Equipe',digest:'com-regra',files:[file,'.cursor-plugin/plugin.json'],
      contents:{[file]:'Texto da regra'},components:[{kind:'contextRule',key:file,entry:file,slug:'rule-id'}]});
    const user = userEvent.setup();
    render(<PluginBuilder forExport initial={new plugins.BuilderRequest({name:'Equipe',contextRules:{'rule-id':'Documentação'}})}
      saveProject={vi.fn()} onCancel={vi.fn()} onDirty={vi.fn()} onBusy={vi.fn()} />);
    expect(await screen.findByText('Agent Plugins, Cursor')).toBeVisible();
    const cell = await screen.findByRole('gridcell',{name:'Documentação'});
    const row = within(cell.closest<HTMLElement>('[role="row"]')!);
    await user.click(await row.findByRole('button',{name:file}));
    expect(within(await screen.findByRole('dialog')).getByText('Texto da regra')).toBeVisible();
    await user.keyboard('{Escape}');
    cell.focus();
    await user.keyboard('{Shift>}{F10}{/Shift}');
    await user.click(await screen.findByRole('menuitem',{name:/plugins.removeFromPackage/}));
    expect(await screen.findByText('plugins.builderSelectionError')).toBeVisible();
    expect(screen.getByRole('button',{name:'plugins.builderSave'})).toBeDisabled();
  });

  it('identifica o provedor exigido pelo job quando há conflito', async () => {
    mock.list.mockResolvedValue([]);
    mock.preview.mockRejectedValueOnce(new Error('PLUGIN_BUILDER_PROVIDER_UNAVAILABLE:colega'));
    render(<PluginBuilder forExport initial={new plugins.BuilderRequest({name:'Kit', jobs:['reminder']})}
      saveProject={vi.fn()} onCancel={vi.fn()} onDirty={vi.fn()} onBusy={vi.fn()} />);
    expect(await screen.findByText('plugins.builderProviderError: colega')).toBeVisible();
  });

  it('mostra o MCP indisponível na grade e inclui somente os exportáveis', async () => {
    mock.list.mockResolvedValue([]);
    const user = userEvent.setup();
    const save = vi.fn();
    const dirty = vi.fn();
    render(<PluginBuilder initial={new plugins.BuilderRequest({name:'Pacote'})} saveProject={save}
      onCancel={vi.fn()} onDirty={dirty} onBusy={vi.fn()} />);
    await user.click(screen.getByRole('tab',{name:'plugins.builderMCP'}));
    const blocked = await screen.findByRole('gridcell',{name:/Local MCP.*builderBlocked.transport/});
    expect(blocked.querySelector('input')).toBeDisabled();
    await user.click(blocked);
    blocked.focus();
    await user.keyboard(' ');
    expect(dirty).not.toHaveBeenCalled();
    expect(blocked).toHaveAttribute('aria-label',expect.stringContaining('excludedRow'));
    await user.click(screen.getByRole('button',{name:'plugins.includeFiltered'}));
    await user.click(screen.getByRole('button',{name:'plugins.saveProject'}));
    expect(save).toHaveBeenCalledWith(expect.objectContaining({mcpServers:['assets','remoto']}));
  });

  it('orienta a seleção ao exportar um rascunho vazio', async () => {
    mock.list.mockResolvedValue([]);
    render(<PluginBuilder forExport initial={new plugins.BuilderRequest({name:'Rascunho'})}
      saveProject={vi.fn()} onCancel={vi.fn()} onDirty={vi.fn()} onBusy={vi.fn()} />);
    expect(await screen.findByText('plugins.builderSelectionError')).toBeVisible();
    expect(mock.preview).not.toHaveBeenCalled();
  });

  it('solicita a pasta do servidor local antes da prévia de um projeto salvo', async () => {
    mock.list.mockResolvedValue([]);
    const user = userEvent.setup();
    render(<PluginBuilder forExport initial={new plugins.BuilderRequest({name:'Com arquivos',mcpServers:['assets'],tasklists:[]})}
      saveProject={vi.fn()} onCancel={vi.fn()} onDirty={vi.fn()} onBusy={vi.fn()} />);
    expect(await screen.findByText('plugins.distributionRequired')).toBeVisible();
    await user.click(screen.getByRole('button',{name:'plugins.chooseDistribution'}));
    expect(await screen.findByText('plugins.distributionSelected')).toBeVisible();
    expect(screen.getByRole('button',{name:'plugins.replaceDistribution'})).toBeEnabled();
  });

  it('remove o recurso na verificação e invalida a prévia antes de exportar', async () => {
    mock.list.mockResolvedValue([]);
    mock.jobs.mockResolvedValueOnce(['diario','semanal'].map(slug => ({slug,name:'Relatório',description:''})));
    mock.preview.mockResolvedValueOnce({name:'kit', digest:'anterior', files:[], contents:{}, components:[]});
    const user = userEvent.setup();
    const save = vi.fn();
    render(<PluginBuilder forExport initial={new plugins.BuilderRequest({name:'kit', jobs:['diario','semanal'], skills:['notes']})}
      saveProject={save} onCancel={vi.fn()} onDirty={vi.fn()} onBusy={vi.fn()} />);
    await waitFor(() => expect(screen.getByRole('button',{name:'plugins.builderSave'})).toBeEnabled());
    let finish!: (value: unknown) => void;
    mock.preview.mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
    const cell = screen.getByRole('gridcell',{name:'Relatório (diario)'});
    cell.focus();
    await user.keyboard('{Shift>}{F10}{/Shift}');
    await user.click(await screen.findByRole('menuitem',{name:/plugins.removeFromPackage/}));
    expect(screen.getByRole('button',{name:'plugins.builderSave'})).toBeDisabled();
    await act(async () => finish({name:'kit', digest:'nova', files:[], contents:{}, components:[]}));
    await user.click(screen.getByRole('button',{name:'plugins.builderSave'}));
    expect(mock.save).toHaveBeenCalledWith(expect.objectContaining({selection:expect.objectContaining({jobs:['semanal']})}), 'nova');
    await user.click(screen.getByRole('button',{name:'plugins.saveProject'}));
    expect(save).toHaveBeenCalledWith(expect.objectContaining({jobs:['semanal'], skills:['notes']}));
  });

  it('devolve o foco à aba de verificação ao remover o último recurso', async () => {
    mock.list.mockResolvedValue([]);
    mock.preview.mockResolvedValueOnce({name:'kit', digest:'anterior', files:[], contents:{}, components:[]});
    const user = userEvent.setup();
    render(<PluginBuilder forExport initial={new plugins.BuilderRequest({name:'kit',skills:['notes']})}
      saveProject={vi.fn()} onCancel={vi.fn()} onDirty={vi.fn()} onBusy={vi.fn()} />);
    await waitFor(() => expect(screen.getByRole('button',{name:'plugins.builderSave'})).toBeEnabled());
    screen.getByRole('gridcell',{name:'notes'}).focus();
    await user.keyboard('{Shift>}{F10}{/Shift}');
    await user.click(await screen.findByRole('menuitem',{name:/plugins.removeFromPackage/}));
    expect(await screen.findByText('plugins.builderSelectionError')).toBeVisible();
    expect(screen.getByRole('tab',{name:'plugins.builderContents'})).toHaveFocus();
  });

  it('abre a prévia do projeto salvo e exporta somente o digest revisado', async () => {
    const layout = vi.spyOn(HTMLElement.prototype, 'offsetParent', 'get').mockImplementation(function (this: HTMLElement) {
      return this.closest('[hidden], [aria-hidden="true"]') ? null : this.parentElement;
    });
    onTestFinished(() => layout.mockRestore());
    mock.list.mockResolvedValue([]);
    mock.preview.mockResolvedValueOnce({name:'meu-kit',digest:'sha',files:['skills/notes/SKILL.md','skills/notes/README.md', 'skills/notes/model.bin'],contents:{'skills/notes/README.md':'Guia'}, components:[{kind:'skill',key:'skills/notes',entry:'skills/notes/SKILL.md',name:'notes',reason:'supportingFiles'}]});
    const user = userEvent.setup();
    render(<PluginBuilder forExport initial={new plugins.BuilderRequest({name:'Meu Kit',version:'',jobs:['reminder'],skills:['notes'],tasklists:[]})}
      saveProject={vi.fn()} onCancel={vi.fn()} onDirty={vi.fn()} onBusy={vi.fn()} />);
    expect(await screen.findByText('plugins.builderDocumentedSkill')).toBeVisible();
    const resource = screen.getByRole('gridcell', { name:'notes' }).closest('[role="row"]')!;
    expect(within(resource as HTMLElement).getByRole('button', {name:'skills/notes/SKILL.md'})).toBeVisible();
    expect(screen.getByText('skills/notes/README.md')).toBeVisible();
    await user.click(screen.getByText('skills/notes/model.bin'));
    const dialog = within(screen.getByRole('dialog'));
    await waitFor(() => expect(dialog.getByRole('document', {name:'skills/notes/model.bin'})).toHaveFocus());
    expect(dialog.getByText('plugins.binaryIncluded')).toBeVisible();
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.getByRole('gridcell', {name:'skills/notes/model.bin'})).toHaveFocus());
    await user.click(await screen.findByRole('button',{name:'plugins.builderSave'}));
    expect(mock.save).toHaveBeenCalledWith(expect.objectContaining({selection:expect.objectContaining({name:'Meu Kit',jobs:['reminder']})}),'sha');
  });

  it('distingue os jobs de nome igual na leitura e salva somente o slug escolhido', async () => {
    mock.list.mockResolvedValue([]);
    mock.jobs.mockResolvedValueOnce(['diario','semanal'].map(slug => ({slug,name:'Relatório',description:''})));
    const user = userEvent.setup();
    const save = vi.fn();
    render(<PluginBuilder saveProject={save} onCancel={vi.fn()} onDirty={vi.fn()} onBusy={vi.fn()} />);
    await user.type(screen.getByRole('textbox',{name:'plugins.packageName'}),'kit');
    await user.click(screen.getByRole('tab',{name:'plugins.builderJobs'}));
    await user.click(await screen.findByRole('gridcell',{name:'plugins.excludedRow Relatório (semanal)'}));
    expect(screen.getByRole('gridcell',{name:'plugins.excludedRow Relatório (diario)'})).toBeVisible();
    await user.click(screen.getByRole('button',{name:'plugins.saveProject'}));
    expect(save).toHaveBeenCalledWith(expect.objectContaining({jobs:['semanal']}));
  });

  it('expõe a seleção ao focar a célula e permite buscar a skill pela descrição', async () => {
    mock.list.mockResolvedValue([]);
    const user = userEvent.setup();
    render(<PluginBuilder saveProject={vi.fn()} onCancel={vi.fn()} onDirty={vi.fn()} onBusy={vi.fn()} />);
    await user.click(screen.getByRole('tab',{name:'plugins.builderSkills'}));
    await user.type(screen.getByRole('textbox',{name:'plugins.filterResources'}),'reunião');
    expect(screen.getByRole('gridcell',{name:'Anotações da reunião'})).toBeVisible();
    const cell = screen.getByRole('gridcell',{name:'plugins.excludedRow notes'});
    cell.focus();
    await user.keyboard(' ');
    expect(cell).toHaveFocus();
    expect(cell).toHaveAccessibleName('plugins.includedRow notes');
    expect(screen.getByRole('checkbox',{name:'plugins.includedRow notes'})).toBeChecked();
  });

  it('bloqueia a interação com a grade enquanto a prévia está pendente', async () => {
    let finish!: (value: unknown) => void;
    mock.list.mockResolvedValue([]);
    mock.preview.mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
    const user = userEvent.setup();
    render(<PluginBuilder saveProject={vi.fn()} onCancel={vi.fn()} onDirty={vi.fn()} onBusy={vi.fn()} />);
    await user.type(screen.getByRole('textbox',{name:'plugins.packageName'}),'kit');
    await user.click(screen.getByRole('tab',{name:'plugins.builderProviders'}));
    await user.click(await screen.findByRole('gridcell',{name:'equipe'}));
    await user.click(screen.getByRole('tab',{name:'plugins.builderContents'}));
    await user.click(screen.getByRole('tab',{name:'plugins.builderProviders'}));
    const cell = screen.getByRole('gridcell',{name:'equipe'});
    expect(cell.closest('fieldset')).toHaveAttribute('inert');
    finish({name:'kit',digest:'r',files:[],contents:{}});
    await waitFor(() => expect(cell.closest('fieldset')).not.toHaveAttribute('inert'));
    expect(cell.closest('[role="row"]')).toHaveAttribute('aria-selected','true');
  });

  it('preserva a seleção fora do filtro ao usar Ctrl+A na grade', async () => {
    mock.list.mockResolvedValue([]);
    mock.skills.mockResolvedValueOnce({names:['alfa','beta'],partial:false});
    const user = userEvent.setup();
    const save = vi.fn().mockResolvedValue(undefined);
    render(<PluginBuilder saveProject={save} onCancel={vi.fn()} onDirty={vi.fn()} onBusy={vi.fn()} />);
    await user.type(screen.getByRole('textbox',{name:'plugins.packageName'}),'kit');
    await user.click(screen.getByRole('tab',{name:'plugins.builderSkills'}));
    await user.click(await screen.findByRole('gridcell',{name:'alfa'}));
    await user.type(screen.getByRole('textbox',{name:'plugins.filterResources'}),'beta');
    const cell = screen.getByRole('gridcell',{name:'beta'});
    await user.click(cell);
    await user.keyboard('{Control>}a{/Control}');
    await user.click(screen.getByRole('button',{name:'plugins.saveProject'}));
    expect(save).toHaveBeenCalledWith(expect.objectContaining({skills:['alfa','beta']}));
  });

  it('allows preview with only a provider selected', async () => {
    mock.list.mockResolvedValue([]);
    mock.preview.mockResolvedValueOnce({name: 'equipe-kit', digest: 'revision', files: [], contents: {}});
    const user = userEvent.setup();
    render(<PluginBuilder saveProject={vi.fn()} onCancel={vi.fn()} onDirty={vi.fn()} onBusy={vi.fn()} />);
    const name = screen.getByRole('textbox', {name: 'plugins.packageName'});
    await waitFor(() => expect(name).toBeEnabled());
    await user.type(name, 'equipe-kit');
    await user.click(screen.getByRole('tab', {name:'plugins.builderProviders'}));
    await user.click(await screen.findByRole('gridcell', {name: 'equipe'}));
    await user.click(screen.getByRole('tab', {name:'plugins.builderContents'}));
    expect(mock.preview).toHaveBeenCalledWith(expect.objectContaining({providers: ['equipe']}));
    mock.preview.mockClear();
  });
  it('keeps skills selectable alongside a partial-discovery warning', async () => {
    mock.list.mockResolvedValue([]);
    mock.skills.mockResolvedValueOnce({names:['notes'],partial:true});
    const user = userEvent.setup();
    render(<PluginBuilder saveProject={vi.fn()} onCancel={vi.fn()} onDirty={vi.fn()} onBusy={vi.fn()} />);
    await screen.findByText('plugins.builderSourcesError');
    await user.click(screen.getByRole('tab', {name:'plugins.builderSkills'}));
    const skill = screen.getByRole('gridcell',{name:'notes'});
    await user.click(skill);
    expect(skill.closest('[role="row"]')).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByText('plugins.builderSourcesError')).toBeVisible();
  });
  it('keeps profiles selectable alongside a partial-discovery warning', async () => {
    mock.list.mockResolvedValue([]);
    mock.profiles.mockResolvedValueOnce({names:['writer'],partial:true});
    const user = userEvent.setup();
    render(<PluginBuilder saveProject={vi.fn()} onCancel={vi.fn()} onDirty={vi.fn()} onBusy={vi.fn()} />);
    await screen.findByText('plugins.builderSourcesError');
    await user.click(screen.getByRole('tab', {name:'plugins.builderProfiles'}));
    const skill = screen.getByRole('gridcell',{name:'writer'});
    await user.click(skill);
    expect(skill.closest('[role="row"]')).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByText('plugins.builderSourcesError')).toBeVisible();
  });
  it('distinguishes lists with identical titles before selection', async () => {
    const user = userEvent.setup();
    mock.list.mockResolvedValue([{id:'first',title:'Release',description:'Mobile'}, {id:'second',title:'Release',description:'Desktop'}]);
    render(<PluginBuilder saveProject={vi.fn()} onCancel={vi.fn()} onDirty={vi.fn()} onBusy={vi.fn()} />);
    await user.click(screen.getByRole('tab', {name:'plugins.builderLists'}));
    expect(await screen.findByRole('gridcell',{name:'Release #1 · Mobile'})).toBeEnabled();
    expect(screen.getByRole('gridcell',{name:'Release #2 · Desktop'})).toBeEnabled();
  });
  it('identifies the selected skill that prevented preview', async () => {
    mock.list.mockResolvedValue([]);
    mock.preview.mockRejectedValueOnce('PLUGIN_BUILDER_SKILL_UNAVAILABLE:notes');
    const user = userEvent.setup();
    render(<PluginBuilder saveProject={vi.fn()} onCancel={vi.fn()} onDirty={vi.fn()} onBusy={vi.fn()} />);
    const name = screen.getByRole('textbox', {name:'plugins.packageName'});
    await waitFor(() => expect(name).toBeEnabled());
    await user.type(name, 'notes');
    await user.click(screen.getByRole('tab', {name:'plugins.builderSkills'}));
    await user.click(await screen.findByRole('gridcell', {name:'notes'}));
    await user.click(screen.getByRole('tab', {name:'plugins.builderContents'}));
    expect(await screen.findByText('plugins.builderNamedSkillError: notes')).toBeVisible();
    await user.click(screen.getByRole('button',{name:'plugins.reviewSkillSelection'}));
    expect(screen.getByRole('gridcell',{name:'plugins.includedRow notes'})).toHaveFocus();
    mock.preview.mockClear();
  });
  it('identifies the selected profile that prevented preview', async () => {
    mock.list.mockResolvedValue([]);
    mock.preview.mockRejectedValueOnce('PLUGIN_BUILDER_PROFILE_UNAVAILABLE:writer');
    const user = userEvent.setup();
    render(<PluginBuilder saveProject={vi.fn()} onCancel={vi.fn()} onDirty={vi.fn()} onBusy={vi.fn()} />);
    const name = screen.getByRole('textbox', {name:'plugins.packageName'});
    await waitFor(() => expect(name).toBeEnabled());
    await user.type(name, 'writer');
    await user.click(screen.getByRole('tab', {name:'plugins.builderProfiles'}));
    await user.click(await screen.findByRole('gridcell', {name:'writer'}));
    await user.click(screen.getByRole('tab', {name:'plugins.builderContents'}));
    expect(await screen.findByText('plugins.builderNamedProfileError: writer')).toBeVisible();
    mock.preview.mockClear();
  });
  it('requires a fresh preview when the selection changes and saves the reviewed package',async () => {
    mock.list.mockResolvedValue([{id:'source',title:'Release',slug:'release'}]);
    mock.preview.mockResolvedValue({name:'release-kit',digest:'digest',files:['plugin.json', '.claude-plugin/plugin.json'],contents:{'plugin.json':'Release template content'},components:[]});
    mock.save.mockRejectedValueOnce('PLUGIN_BUILDER_DESTINATION').mockResolvedValue(true);
    const user=userEvent.setup();
    render(<PluginBuilder saveProject={vi.fn()} onCancel={vi.fn()} onDirty={vi.fn()} onBusy={vi.fn()} />);
    const name=screen.getByRole('textbox',{name:'plugins.packageName'});
    await waitFor(()=>expect(name).toBeEnabled());
    await user.type(name,'release-kit');
    await user.click(screen.getByRole('tab', {name:'plugins.builderJobs'}));
    await user.click(screen.getByRole('gridcell',{name:'reminder'}));
    await user.click(screen.getByRole('tab', {name:'plugins.builderProfiles'}));
    await user.click(screen.getByRole('gridcell',{name:'writer'}));
    await user.click(screen.getByRole('tab', {name:'plugins.builderSkills'}));
    await user.click(screen.getByRole('gridcell',{name:'notes'}));
    await user.click(screen.getByRole('tab', {name:'plugins.builderLists'}));
    await user.click(screen.getByRole('gridcell',{name:'Release'}));
    await user.click(screen.getByRole('tab', {name:'plugins.builderContents'}));
    await user.click(await screen.findByRole('button', {name:'plugin.json'}));
    expect(within(screen.getByRole('dialog')).getByText('Release template content')).toBeVisible();
    await user.keyboard('{Escape}');
    expect(screen.getByText('Agent Plugins, Claude Code')).toBeVisible();
    const grid = screen.getByRole('grid', {name: 'plugins.components'});
    for (const [name, category] of [['writer','plugins.builderProfiles (Assistente)'], ['Release','plugins.builderLists (Assistente)'], ['notes','plugins.builderSkills']]) {
      const row = within(grid).getByText(name).closest('[role="row"]') as HTMLElement;
      expect(within(row).getByRole('gridcell', {name:category})).toBeVisible();
    }
    expect(mock.preview.mock.calls[0][0].profiles).toEqual(['writer']);
    expect(mock.preview.mock.calls[0][0].skills).toEqual(['notes']);
    expect(mock.preview.mock.calls[0][0].tasklists[0].includeTasks).toBe(false);
    await user.click(screen.getByRole('tab', {name:'plugins.builderLists'}));
    await user.click(screen.getByRole('checkbox',{name:'plugins.builderTasks'}));
    expect(screen.queryByRole('button',{name:'plugins.builderSave'})).toBeNull();
    await user.click(screen.getByRole('tab', {name:'plugins.builderContents'}));
    await user.click(await screen.findByRole('button',{name:'plugins.builderSave'}));
    await screen.findByText('plugins.builderDestination');
    await user.click(screen.getByRole('button',{name:'plugins.builderSave'}));
    await screen.findByText('plugins.builderSaved');
    mock.save.mockRejectedValueOnce('PLUGIN_BUILDER_CHANGED');
    await user.click(screen.getByRole('button',{name:'plugins.builderSave'}));
    await screen.findByText('plugins.builderChanged');
    expect(screen.getByRole('button',{name:'plugins.builderSave'})).toBeDisabled();
    await user.click(screen.getByRole('button',{name:'plugins.retryPreview'}));
    await waitFor(() => expect(screen.getByRole('button',{name:'plugins.builderSave'})).toBeEnabled());
    expect(mock.save).toHaveBeenCalledWith(expect.objectContaining({selection:expect.objectContaining({name:'release-kit',jobs:['reminder'],tasklists:[expect.objectContaining({id:'source',includeTasks:true})]})}),'digest');
  });
});
