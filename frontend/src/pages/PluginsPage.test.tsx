import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { axe } from 'vitest-axe';
import PluginsPage from './PluginsPage';
import {ConfirmHost} from '../components/ui/ConfirmHost';
import {requestConfirm, useConfirmStore} from '../store/confirmStore';
import { useWorkspaceStore } from '../store/workspaceStore';
import { useAuthStore } from '../store/authStore';
import { capturePagePresentationTarget } from '../lib/commandPagePresentation';
import * as navigation from '../lib/commandLandmarkNavigation';

const mocks = vi.hoisted(() => ({ projects: vi.fn(), previewBuilder: vi.fn(), saveBuilder: vi.fn(), saveProject: vi.fn(), hook: vi.fn(), providerRemovalPreview: vi.fn(), uninstallReviewed: vi.fn(), reuseSkill: vi.fn(), reuseProfile: vi.fn(), reuseMcp: vi.fn(), cancelMcpOAuth: vi.fn(), replaceMcpOAuth: vi.fn(), replaceMcpTransport: vi.fn(), reuseProvider: vi.fn(), previewSource: vi.fn(), replacement: vi.fn(), replace: vi.fn(), transferSource: vi.fn(), syncSaved: vi.fn(), registerProvider: vi.fn(), prepareJob: vi.fn(), continuation: vi.fn(), recoverMCPData: vi.fn(), syncJobs: vi.fn().mockResolvedValue(undefined), profile: vi.fn(), createList: vi.fn(), createSharedList: vi.fn(), repos: vi.fn(), catalogPreview: vi.fn(), lifecycle: vi.fn(), sync: vi.fn(), register: vi.fn(), remove: vi.fn(), confirm: vi.fn(), list: vi.fn(), components: vi.fn(), toggle: vi.fn(), agent: vi.fn(), preview: vi.fn(), archive: vi.fn(), addReviewed: vi.fn(), installForUse: vi.fn(), installJobs: vi.fn(), installChosen: vi.fn(), install: vi.fn(), discard: vi.fn(), announce: vi.fn(), announceRequest: vi.fn() }));
vi.mock('@wailsjs/go/wailsapi/Tasklist', () => ({GetAllTaskLists: async () => []}));
vi.mock('@wailsjs/go/wailsapi/Plugins', () => ({ BuilderProjects: mocks.projects, PreviewBuilder: mocks.previewBuilder, SaveBuilder: mocks.saveBuilder, SaveBuilderProject: mocks.saveProject, DecideToolHook: mocks.hook, BuilderMCPServers: async () => [{slug:'registro',name:'Registro'}], BuilderProviders: async () => [{slug:'equipe',name:'equipe'}], BuilderJobs: async () => [], BuilderProfileNames: async () => ({names:[],partial:false}), BuilderSourceComponents: async () => ({options:[],partial:false}), BuilderRules: async () => [], BuilderSkillNames: async () => ({names:[],partial:false}), CreateListFromTemplate: mocks.createList, CreateListFromReviewedTemplate: mocks.createSharedList, ListRepositories: mocks.repos, PreviewRepositoryEntry: mocks.catalogPreview, ChangeInstallation: mocks.lifecycle, SetJobContinuation: mocks.continuation, PrepareJob: mocks.prepareJob, RecoverMCPData: mocks.recoverMCPData, SyncPendingJobs: mocks.syncJobs, SyncMCP: mocks.sync, ProviderRemovalPreview: mocks.providerRemovalPreview, UninstallReviewed: mocks.uninstallReviewed, ReuseProvider: mocks.reuseProvider, PreviewProviderReplacement: mocks.replacement, ReplaceProvider: mocks.replace, PreviewProviderSource: mocks.previewSource, TransferProviderSource: mocks.transferSource, ReuseMCP: mocks.reuseMcp, PrepareMCPOAuth: async () => crypto.randomUUID(), CancelMCPOAuth: mocks.cancelMcpOAuth, ReplaceMCPOAuth: mocks.replaceMcpOAuth, ReplaceMCPTransport: mocks.replaceMcpTransport, ReuseSkill: mocks.reuseSkill, ReuseProfile: mocks.reuseProfile, SyncSavedProvider: mocks.syncSaved, RegisterProvider: mocks.registerProvider, RegisterMCP: mocks.register, RemoveMCP: mocks.remove, InstalledComponents: mocks.components, SetProfileActive: mocks.profile, SetSkillActive: mocks.toggle, SetAgentActive: mocks.agent, DiscardPreview: mocks.discard, ListInstalled: mocks.list, PreviewLocal: mocks.preview, PreviewLocalZIP: mocks.archive, AddReviewedRepository: mocks.addReviewed, InstallReviewedForUse: mocks.installForUse, InstallReviewedWithJobs: mocks.installJobs, InstallReviewedWithProviders: mocks.installChosen, InstallReviewed: mocks.install }));
vi.mock('../lib/commandPagePresentation', async importOriginal => {
  const actual = await importOriginal<typeof import('../lib/commandPagePresentation')>();
  return {...actual, usePagePresentationCommands: (options: Parameters<typeof actual.usePagePresentationCommands>[0]) => ({
    ...actual.usePagePresentationCommands(options),
    request: (id: Parameters<typeof options.open>[0]) => options.canOpen(id) && options.open(id),
  })};
});
vi.mock('../hooks/useConfirm', () => ({ useConfirm: () => mocks.confirm }));
vi.mock('../store/authStore', async importOriginal => {
  const actual = await importOriginal<typeof import('../store/authStore')>();
  return { ...actual, useAuthStore: Object.assign(() => 'session', actual.useAuthStore) };
});
vi.mock('../hooks/useAnnouncer', () => ({ announce: mocks.announce, useAnnouncer: () => ({ announce: mocks.announce, announceRequest: mocks.announceRequest }) }));
vi.mock('react-i18next', async () => {
  const {createInstance} = await import('i18next');
  const {default: ptBR} = await import('../locales/pt-BR');
  const i18n = createInstance();
  await i18n.init({lng:'pt-BR', resources:{'pt-BR':ptBR}, interpolation:{escapeValue:false}});
  const translated = new Set(['plugins.jobsInstallQuestion','plugins.replaceMcpOAuthQuestion','plugins.providerACPConversations', 'plugins.transferProviderQuestion', 'plugins.providerUsedBy', 'plugins.replaceProviderQuestion']);
  function t(key: string, options?: Record<string, string | number>) {
    if (translated.has(key)) return i18n.t(key, options);
    if (key === 'plugins.providerChangedFields') return key + ' ' + options?.fields;
    if (key === 'plugins.transferProvider') return key + ' ' + options?.slug;
    if (key.startsWith('plugins.jobNeeds.')) return key + ' ' + options?.name;
    if (key === 'plugins.jobRate') return key + ' ' + options?.limit;
    if (['plugins.registerProvider','plugins.registerServer','plugins.keepServer','plugins.removeServer'].includes(key)) return key + ' ' + options?.name;
    return key;
  }
  return {useTranslation: () => ({t})};
});

describe('PluginsPage', () => {
  beforeEach(() => {
    vi.resetAllMocks();
    mocks.replaceMcpTransport.mockResolvedValue(undefined);
    mocks.recoverMCPData.mockResolvedValue(undefined);
    mocks.projects.mockResolvedValue([]);
    mocks.providerRemovalPreview.mockResolvedValue([]);
    mocks.lifecycle.mockResolvedValue(undefined);
    mocks.list.mockResolvedValue([]);
    mocks.preview.mockResolvedValue({ token: 'reviewed', name: 'demo', origin: 'local', digest: '123', files: ['plugin.json'], diagnostics: [] });
    mocks.install.mockResolvedValue({});
    mocks.installChosen.mockResolvedValue({});
    mocks.discard.mockResolvedValue(undefined);
  });

  it('limita a troca de abas ao editor que tem o foco e volta à página ao fechar', async () => {
    const auth = useAuthStore.getState();
    const workspace = useWorkspaceStore.getState().workspace;
    const focus = vi.spyOn(document, 'hasFocus').mockReturnValue(true);
    onTestFinished(() => {focus.mockRestore(); useAuthStore.setState(auth,true); useWorkspaceStore.setState({workspace});});
    useAuthStore.setState({isAuthenticated:true,user:{userId:'owner',sessionId:'session',role:'admin'}});
    useWorkspaceStore.setState({workspace:{id:'ws',name:'Workspace',activeTabId:'t',tabs:[]}});
    const move = (id: string) => act(() => {
      const target = capturePagePresentationTarget(() => '/plugins',id);
      expect(target?.open(id)).toBe(true);
    });
    const user = userEvent.setup();
    render(<PluginsPage />);
    await user.click(screen.getByRole('tab',{name:'plugins.installed'}));
    move('plugins.tab.previous');
    await waitFor(() => expect(screen.getByRole('button',{name:'plugins.newProject'})).toHaveFocus());
    await user.click(await screen.findByRole('button',{name:'plugins.newProject'}));
    const form = await screen.findByRole('dialog');
    await user.click(within(form).getByRole('textbox',{name:'plugins.packageName'}));
    move('plugins.tab.next');
    const mcpPanel = within(form).getByRole('tabpanel',{name:'plugins.builderMCP'});
    const selectionCell = within(mcpPanel).getAllByRole('gridcell')[0];
    expect(selectionCell).toHaveFocus();
    await user.keyboard('{ArrowRight}');
    expect(selectionCell).not.toHaveFocus();
    move('plugins.tab.next');
    move('plugins.tab.previous');
    expect(selectionCell).toHaveFocus();
    expect(selectionCell).toHaveAttribute('tabindex', '0');
    await user.keyboard('{ArrowRight}');
    expect(within(mcpPanel).getAllByRole('gridcell')[1]).toHaveFocus();
    await user.click(within(form).getByRole('tab',{name:'plugins.builderMCP'}));
    await user.keyboard('{ArrowRight}');
    const providersTab = within(form).getByRole('tab',{name:'plugins.builderProviders'});
    expect(providersTab).toHaveFocus();
    await user.keyboard('{Enter}');
    expect(within(within(form).getByRole('tabpanel',{name:'plugins.builderProviders'})).getAllByRole('gridcell')[0]).toHaveFocus();
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    move('plugins.tab.next');
    expect(screen.getByRole('button',{name:'plugins.choose'})).toHaveFocus();
  });

  it.each([
    { count: 1, moved: false }, { count: 1, moved: true },
    { count: 60, moved: false }, { count: 60, moved: true },
  ])('entra no catálogo com $count plugins e preserva a busca quando escolhida ($moved)', async ({count, moved}) => {
    const repo = { id: 'loja', origin: 'local', revision: 'r', indices: [
      { format: 'cursor', name: 'loja', entries: Array.from({length: count}, (_, index) => ({ name: index ? 'plugin-' + index : 'agenda' })) },
    ] };
    let finish!: (value: typeof repo[]) => void;
    mocks.repos.mockReturnValue(new Promise<typeof repo[]>(resolve => { finish = resolve; }));
    const user = userEvent.setup();
    render(<PluginsPage />);
    const tab = await screen.findByRole('tab', { name: 'plugins.catalog' });
    await user.click(tab);
    await user.keyboard('{Enter}');
    expect(screen.getByRole('tabpanel', { name: 'plugins.catalog' })).toHaveFocus();
    const search = screen.getByRole('textbox', { name: 'plugins.searchCatalog' });
    if (moved) await user.click(search);
    await act(async () => finish([repo]));
    if (moved) {
      expect(screen.getByRole('grid', {name:'plugins.catalog'})).toBeInTheDocument();
      expect(search).toHaveFocus();
    } else {
      const cell = await screen.findByRole('gridcell', { name: 'agenda' });
      await waitFor(() => expect(cell).toHaveFocus());
    }
  });

  it('encaminha o comando Novo à seção ativa e o recusa no catálogo ou atrás de modal', async () => {
    const auth = useAuthStore.getState();
    const workspace = useWorkspaceStore.getState().workspace;
    const focus = vi.spyOn(document, 'hasFocus').mockReturnValue(true);
    onTestFinished(() => {focus.mockRestore(); useAuthStore.setState(auth,true); useWorkspaceStore.setState({workspace});});
    useAuthStore.setState({isAuthenticated:true,user:{userId:'owner',sessionId:'session',role:'admin'}});
    useWorkspaceStore.setState({workspace:{id:'ws',name:'Workspace',activeTabId:'t',tabs:[]}});
    const id = 'plugins.create.open';
    const capture = () => capturePagePresentationTarget(() => '/plugins', id);
    const user = userEvent.setup();
    render(<PluginsPage />);
    for (const [section,role] of [['installed','alertdialog'],['repositories','dialog'],['builder','dialog']] as const) {
      await user.click(screen.getByRole('tab',{name:'plugins.' + section}));
      await waitFor(() => {
        const lease = capture();
        try {expect(lease?.canOpen(id)).toBe(true);} finally {lease?.dispose();}
      });
      const lease = capture();
      act(() => {expect(lease?.open(id)).toBe(true);});
      lease?.dispose();
      await screen.findByRole(role);
      expect(capture()).toBeUndefined();
      await user.keyboard('{Escape}');
    }
    await user.click(screen.getByRole('tab',{name:'plugins.catalog'}));
    expect(capture()).toBeUndefined();
  });

  it('foca a grade ao entrar e devolve o foco à linha após abrir detalhes pelo menu', async () => {
    mocks.list.mockResolvedValue([{id:'demo', name:'Demo', origin:'/demo', digest:'sha', version:'1'}]);
    mocks.components.mockResolvedValue([]);
    const user = userEvent.setup();
    render(<PluginsPage />);
    const cell = await screen.findByRole('gridcell', {name: 'Demo'});
    await waitFor(() => expect(cell).toHaveFocus());
    await user.keyboard('{Shift>}{F10}{/Shift}');
    await user.click(await screen.findByRole('menuitem', {name: 'plugins.pluginDetails'}));
    await screen.findByRole('dialog', {name: 'Demo'});
    await user.keyboard('{Escape}');
    await waitFor(() => expect(cell).toHaveFocus());
  });

  it('usa a linha clicada com o botão direito também na ação seguinte da toolbar', async () => {
    mocks.list.mockResolvedValue(['A','B'].map(id => ({id,name:id,origin:'/' + id,digest:'sha',version:'1'})));
    mocks.components.mockResolvedValue([]);
    const user = userEvent.setup();
    render(<PluginsPage />);
    const first = await screen.findByRole('gridcell',{name:'A'});
    await waitFor(() => expect(first).toHaveFocus());
    const second = screen.getByRole('gridcell',{name:'B'});
    fireEvent.contextMenu(second);
    await user.click(await screen.findByRole('menuitem',{name:'plugins.pluginDetails'}));
    await screen.findByRole('dialog',{name:'B'});
    await user.keyboard('{Escape}');
    await waitFor(() => expect(second).toHaveFocus());
    await user.click(within(screen.getByRole('toolbar')).getByRole('button',{name:'plugins.pluginDetails'}));
    expect(await screen.findByRole('dialog',{name:'B'})).toBeVisible();
  });

  it('foca a instalação quando a grade inicial está vazia', async () => {
    render(<PluginsPage />);
    await waitFor(() => expect(screen.getByRole('button', {name: 'plugins.choose'})).toHaveFocus());
  });

  it('moves focus to the authors toolbar and skips its empty grid', async () => {
    const auth = useAuthStore.getState();
    const ws = useWorkspaceStore.getState().workspace;
    useAuthStore.setState({isAuthenticated:true, user:{userId:'owner',sessionId:'session',role:'admin'}});
    useWorkspaceStore.setState({workspace:{id:"workspace",name:"Workspace",activeTabId:"tab",tabs:[{id:"tab",type:"editor",title:"Editor",position:0}]}});
    const focused = vi.spyOn(document,'hasFocus').mockReturnValue(true);
    try {
      const user = userEvent.setup();
      render(<><div className="topbar"><button>Topbar</button></div><PluginsPage /></>);
      const next = () => {
        const lease = navigation.captureLandmarkNavigationTarget(() => window.location.pathname);
        try { expect(lease?.open('navigation.landmark.next')).toBe(true); }
        finally { lease?.dispose(); }
      };
      expect(screen.getAllByRole('toolbar')).toHaveLength(1);
      expect(screen.queryByRole('button', {name:'plugins.retrySync'})).toBeNull();
      for (const [tab, control] of [['plugins.repositories','plugins.addRepo'], ['plugins.catalog','plugins.searchCatalog']]) {
        await user.click(screen.getByRole('tab', {name:tab}));
        expect(screen.getAllByRole('toolbar')).toHaveLength(1);
        const target = await screen.findByRole(tab === 'plugins.repositories' ? 'button' : 'textbox', {name:control});
        await waitFor(() => expect(target).toBeEnabled());
        screen.getByRole('button',{name:'Topbar'}).focus();
        next();
        expect(target).toHaveFocus();
      }
      await user.click(await screen.findByRole('tab', {name:'plugins.builder'}));
      const name = await screen.findByRole('button', {name:'plugins.newProject'});
      await waitFor(() => expect(name).toBeEnabled());
      expect(screen.getAllByRole('toolbar')).toHaveLength(1);
      screen.getByRole('button',{name:'Topbar'}).focus();
      next();
      expect(name).toHaveFocus();
      next();
      expect(screen.getByRole('button',{name:'Topbar'})).toHaveFocus();
      await user.click(screen.getByRole('tab', {name:'plugins.installed'}));
      expect(name.isConnected).toBe(false);
    } finally { focused.mockRestore(); useAuthStore.setState(auth, true); useWorkspaceStore.setState({workspace:ws}); }
  });

  it('salva um plugin, reabre pela grade e permite retirar um recurso', async () => {
    // jsdom não calcula o layout que o Modal consulta antes de mover o foco.
    const layout = vi.spyOn(HTMLElement.prototype, 'offsetParent', 'get').mockImplementation(function (this: HTMLElement) {
      return this.closest('[hidden]') ? null : this.parentElement;
    });
    onTestFinished(() => layout.mockRestore());
    const user = userEvent.setup();
    mocks.saveProject.mockImplementation(async (_session, project) => ({ ...project, id:'created', revision:project.revision + 1 }));
    render(<PluginsPage />);
    await user.click(await screen.findByRole('tab', {name:'plugins.builder'}));
    await user.click(await screen.findByRole('button', {name:'plugins.newProject'}));
    const name = await screen.findByRole('textbox', {name:'plugins.packageName'});
    await waitFor(() => expect(name).toBeEnabled());
    await waitFor(() => expect(name).toHaveFocus());
    await user.type(name,'Minha equipe');
    await user.click(screen.getByRole('tab',{name:'plugins.builderProviders'}));
    await user.click(await screen.findByRole('gridcell',{name:'equipe'}));
    await user.click(screen.getByRole('button',{name:'plugins.saveProject'}));
    const cell = await screen.findByRole('gridcell',{name:'Minha equipe'});
    cell.focus();
    await user.keyboard('{Enter}');
    await user.click(await screen.findByRole('tab',{name:'plugins.builderProviders'}));
    const provider = await screen.findByRole('gridcell',{name:'equipe'});
    expect(provider.closest('[role="row"]')).toHaveAttribute('aria-selected', 'true');
    await user.click(provider);
    await user.click(screen.getByRole('button',{name:'plugins.saveProject'}));
    expect(mocks.saveProject).toHaveBeenLastCalledWith('session', expect.objectContaining({id:'created',revision:1,selection:expect.objectContaining({name:'Minha equipe',providers:[]})}));
  });

  it.each(['toolbar', 'grid', 'menu'])('exporta o projeto escolhido pelo %s', async entrance => {
    mocks.projects.mockResolvedValue(['Primeiro', 'Segundo'].map(name => ({
      id: name, revision: 1, selection: {name, providers: ['equipe']},
    })));
    mocks.previewBuilder.mockResolvedValue({name:'segundo', digest:'sha', files:[], contents:{}});
    const user = userEvent.setup();
    render(<PluginsPage />);
    await user.click(await screen.findByRole('tab', {name:'plugins.builder'}));
    const cell = await screen.findByRole('gridcell', {name:'Segundo'});
    if (entrance === 'menu') {
      fireEvent.contextMenu(cell);
      await user.click(await screen.findByRole('menuitem', {name:'plugins.exportZIP'}));
    } else if (entrance === 'grid') {
      await user.click(within(cell.closest('[role="row"]')!).getByRole('button', {name:'plugins.exportZIP'}));
    } else {
      await user.click(cell);
      await user.click(within(screen.getByRole('toolbar', {name:'plugins.builder'})).getByRole('button', {name:'plugins.exportZIP'}));
    }
    await user.click(await screen.findByRole('button', {name:'plugins.builderSave'}));
    expect(mocks.saveBuilder).toHaveBeenCalledWith(expect.objectContaining({id:'Segundo', revision:1, selection:expect.objectContaining({name:'Segundo'})}), 'sha');
  });

  it('recarrega a revisão da grade se o projeto mudar durante a exportação', async () => {
    const user = userEvent.setup();
    const row = {id:'kit', revision:1, selection:{name:'Kit', providers:['equipe']}};
    mocks.projects.mockResolvedValueOnce([row]).mockResolvedValue([{...row, revision:2}]);
    mocks.previewBuilder.mockResolvedValue({name:'kit', digest:'sha', files:[], contents:{}});
    mocks.saveBuilder.mockRejectedValueOnce('PLUGIN_PROJECT_CHANGED').mockResolvedValueOnce(true);
    render(<PluginsPage />);
    await user.click(await screen.findByRole('tab', {name:'plugins.builder'}));
    for (const revision of [1, 2]) {
      const cell = await screen.findByRole('gridcell', {name:'Kit'});
      fireEvent.contextMenu(cell);
      await user.click(await screen.findByRole('menuitem', {name:'plugins.exportZIP'}));
      await user.click(await screen.findByRole('button', {name:'plugins.builderSave'}));
      expect(mocks.saveBuilder).toHaveBeenLastCalledWith(expect.objectContaining({id:'kit', revision}), 'sha');
      if (revision === 1) {
        await screen.findByText('plugins.projectChanged');
        await user.click(screen.getByRole('button',{name:'common.cancel'}));
        await waitFor(() => expect(document.activeElement?.closest('[role="grid"]')).toBeTruthy());
      }
    }
  });

  it('mantém o rascunho quando a pessoa recusa descartar e fecha quando confirma', async () => {
    const user = userEvent.setup();
    mocks.confirm.mockResolvedValueOnce(false).mockResolvedValueOnce(true);
    render(<PluginsPage />);
    await user.click(await screen.findByRole('tab', {name:'plugins.builder'}));
    await user.click(await screen.findByRole('button', {name:'plugins.newProject'}));
    const name = await screen.findByRole('textbox',{name:'plugins.packageName'});
    await waitFor(() => expect(name).toBeEnabled());
    await user.type(name, 'Em edição');
    await user.keyboard('{Escape}');
    expect(mocks.confirm).toHaveBeenCalledTimes(1);
    expect(name).toHaveValue('Em edição');
    await user.click(screen.getByRole('button',{name:'common.cancel'}));
    expect(mocks.confirm).toHaveBeenCalledTimes(2);
    expect(name).not.toBeInTheDocument();
    expect(mocks.saveProject).not.toHaveBeenCalled();
  });

  it('aguarda o salvamento antes de permitir fechar o editor', async () => {
    let finishSave!: (project: unknown) => void;
    mocks.saveProject.mockImplementationOnce(() => new Promise(resolve => {finishSave = resolve;}));
    const user = userEvent.setup();
    render(<PluginsPage />);
    await user.click(await screen.findByRole('tab', {name:'plugins.builder'}));
    await user.click(await screen.findByRole('button', {name:'plugins.newProject'}));
    const name = await screen.findByRole('textbox',{name:'plugins.packageName'});
    await waitFor(() => expect(name).toBeEnabled());
    await user.type(name, 'Salvando');
    await user.click(screen.getByRole('button',{name:'plugins.saveProject'}));
    await user.keyboard('{Escape}');
    expect(name).toBeInTheDocument();
    expect(screen.getByRole('button',{name:'common.cancel'})).toBeDisabled();
    expect(mocks.confirm).not.toHaveBeenCalled();
    await act(async () => finishSave({id:'p',revision:1,selection:{name:'Salvando'}}));
    expect(await screen.findByRole('gridcell',{name:'Salvando'})).toBeVisible();
  });

  it('aguarda a revisão atualizada antes de reabrir um projeto em conflito', async () => {
    const user = userEvent.setup();
    const row = {id:'kit', revision:1, selection:{name:'Inicial'}};
    let finishReload!: (rows: typeof row[]) => void;
    mocks.projects.mockResolvedValueOnce([row]).mockImplementationOnce(() => new Promise(resolve => {finishReload = resolve;}));
    mocks.saveProject.mockRejectedValueOnce('PLUGIN_PROJECT_CHANGED');
    render(<PluginsPage />);
    await user.click(await screen.findByRole('tab', {name:'plugins.builder'}));
    const cell = await screen.findByRole('gridcell', {name:'Inicial'});
    cell.focus();
    await user.keyboard('{Enter}');
    const save = await screen.findByRole('button',{name:'plugins.saveProject'});
    await waitFor(() => expect(save).toBeEnabled());
    await user.click(save);
    await screen.findByText('plugins.projectChanged');
    await user.click(screen.getByRole('button',{name:'common.cancel'}));
    expect(screen.queryByRole('grid')).toBeNull();
    expect(screen.getByRole('button',{name:'plugins.newProject'})).toBeDisabled();
    await act(async () => finishReload([{...row, revision:2, selection:{name:'Atualizado'}}]));
    expect(await screen.findByRole('gridcell',{name:'Atualizado'})).toBeVisible();
  });

  it.each([true, false])('applies one decision to the jobs in the preview (%s)', async enable => {
    const auth = useAuthStore.getState();
    useAuthStore.setState({isAuthenticated:true,user:{userId:'owner',sessionId:'session',role:'admin'}});
    onTestFinished(() => useAuthStore.setState(auth,true));
    const user = userEvent.setup();
    mocks.archive.mockResolvedValueOnce({token:'jobs-token', name:'demo', digest:'first', files:[], diagnostics:[],
      jobChoices:['jobs/a','jobs/b'], components:['a','b','unchanged'].map(key => ({key:'jobs/'+key, kind:'job', name:key}))});
    mocks.installJobs.mockResolvedValueOnce(enable ? {pending:{'jobs/a':'tool'},syncError:'PLUGIN_JOB_SYNC_PENDING'} : {pending:{}});
    render(<PluginsPage />);
    await user.click(await screen.findByRole('button',{name:'plugins.choose'}));
    await user.click(await screen.findByRole('button',{name:'plugins.zipSource'}));
    const action = await screen.findByRole('button',{name:enable ? 'plugins.applyEnableJobs' : 'plugins.applyPausedJobs'});
    expect(screen.getByRole('alertdialog')).toHaveAccessibleDescription(/programações novas ou alteradas \(a, b\)/);
    expect(mocks.installJobs).not.toHaveBeenCalled();
    await user.click(action);
    await waitFor(() => expect(mocks.installJobs).toHaveBeenCalledWith('jobs-token',[],enable));
    if (enable) {
      expect(await screen.findByText('plugins.jobNeeds.tool a')).toBeVisible();
      expect(screen.getAllByText('plugins.syncPending').length).toBeGreaterThan(0);
    }
  });

  it('retains a pending job across navigation and clears its notice after preparation', async () => {
    const auth = useAuthStore.getState();
    useAuthStore.setState({isAuthenticated:true,user:{userId:'owner',sessionId:'session',role:'admin'}});
    onTestFinished(() => useAuthStore.setState(auth,true));
    const user = userEvent.setup();
    const plugin = { id:'installed', origin:'source', name:'Jobs', digest:'digest' };
    const component = { key:'jobs/watch', kind:'job', name:'Watch', tool:'notify' };
    mocks.archive.mockResolvedValueOnce({...plugin, token:'review', files:[], diagnostics:[], components:[component], jobChoices:[component.key]});
    let complete!: (result:unknown) => void;
    mocks.installJobs.mockImplementationOnce(() => new Promise(resolve => { complete = resolve; }));
    const page = render(<PluginsPage />);
    await user.click(await screen.findByRole('button',{name:'plugins.choose'}));
    await user.click(await screen.findByRole('button',{name:'plugins.zipSource'}));
    await user.click(await screen.findByRole('button',{name:'plugins.applyEnableJobs'}));
    page.unmount();
    mocks.list.mockResolvedValue([plugin]);
    mocks.components.mockResolvedValue([component]);
    render(<PluginsPage />);
    await act(async () => complete({pending:{'jobs/watch':'tool'}}));
    expect(await screen.findByText('plugins.jobNeeds.tool Watch')).toBeVisible();
    const cell = await screen.findByRole('gridcell',{name:/Jobs/});
    cell.focus();
    await user.keyboard('{Enter}');
    await user.click(await screen.findByRole('button',{name:'plugins.prepareJob'}));
    await waitFor(() => expect(mocks.prepareJob).toHaveBeenCalledWith('installed','digest','jobs/watch'));
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(screen.queryByText('plugins.jobNeeds.tool Watch')).not.toBeInTheDocument();
  });

  it('opens a preview from the keyboard and installs only after confirmation', async () => {
    const user = userEvent.setup();
    const { container } = render(<PluginsPage />);
    const choose = await screen.findByRole('button', { name: 'plugins.choose' });
    await waitFor(() => expect(choose).toBeEnabled());
    expect(await axe(container)).toHaveNoViolations();
    choose.focus();
    await user.keyboard('{Enter}');
    const archive = await screen.findByRole('button', {name:'plugins.zipSource'});
    mocks.archive.mockResolvedValueOnce({token:'reviewed',name:'demo',digest:'zip-digest',files:[],diagnostics:[]});
    archive.focus();
    await user.keyboard('{Enter}');
    const install = await screen.findByRole('button', { name: 'plugins.install' });
    const cancel = screen.getByRole('button', { name: 'common.cancel' });
    expect(mocks.archive).toHaveBeenCalledOnce();
    expect(mocks.preview).not.toHaveBeenCalled();
    expect(install.compareDocumentPosition(cancel) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(mocks.install).not.toHaveBeenCalled();
    install.focus();
    await user.keyboard('{Enter}');
    await waitFor(() => expect(mocks.install).toHaveBeenCalledWith('reviewed'));
    expect(mocks.announce).toHaveBeenCalled();
  });

  it('waits for the forwarded ZIP registration before listing stores on remount', async () => {
    let finish!: () => void;
    mocks.addReviewed.mockImplementationOnce(() => new Promise<void>(resolve => { finish = resolve; }));
    mocks.archive.mockResolvedValueOnce({token:'market',name:'market',origin:'local.zip',repository:true});
    mocks.repos.mockResolvedValue([]);
    const user = userEvent.setup();
    const page = render(<PluginsPage />);
    const choose = await screen.findByRole('button',{name:'plugins.choose'});
    await waitFor(() => expect(choose).toBeEnabled());
    await user.click(choose);
    await user.click(screen.getByRole('button',{name:'plugins.zipSource'}));
    await user.click(await screen.findByRole('button',{name:'plugins.addRepo'}));
    expect(mocks.addReviewed).toHaveBeenCalledWith('market');
    page.unmount();
    render(<PluginsPage />);
    await user.click(await screen.findByRole('tab',{name:'plugins.repositories'}));
    expect(mocks.repos).not.toHaveBeenCalled();
    await act(async () => finish());
    await waitFor(() => expect(mocks.repos).toHaveBeenCalledOnce());
  });

  it.each(['substituir','manter','cancelar','sincronização parcial','recuperar provedor'])('só aplica a escolha de substituir na confirmação final (%s)', async choice => {
    const partial = choice === 'sincronização parcial' || choice === 'recuperar provedor';
    const selected = choice === 'substituir' || partial;
    const auth = useAuthStore.getState();
    useAuthStore.setState({isAuthenticated:true,user:{userId:'owner',sessionId:'session',role:'admin'}});
    onTestFinished(() => useAuthStore.setState(auth,true));
    const user = userEvent.setup();
    mocks.preview.mockResolvedValueOnce({token:'revisada',name:'demo',previousInstallationId:'one',digest:'nova',previousDigest:'antes',files:[],diagnostics:[],
      components:[{key:'providers/equipe',kind:'provider',name:'Equipe',slug:'equipe'}],
      providerReplacements:{'providers/equipe':{providerId:'native-id',current:'Local',candidate:'Novo',consumers:[],token:'conferido'}}});
    mocks.confirm.mockImplementationOnce(requestConfirm);
    onTestFinished(() => { while (useConfirmStore.getState().active) useConfirmStore.getState().cancel(); });
    mocks.list.mockResolvedValue([{id:'one',name:'demo',digest:'nova'}]);
    const page = render(<><PluginsPage /><ConfirmHost /></>);
    await user.click(await screen.findByRole('button',{name:'plugins.choose'}));
    await user.click(screen.getByRole('button',{name:'plugins.folderSource'}));
    const opener = await screen.findByRole('button',{name:'plugins.reviewProviderChoice'});
    await user.click(opener);
    const comparison = within(await screen.findByRole('alertdialog',{name:'plugins.replaceProvider'}));
    await user.click(comparison.getByRole('button',{name:choice === 'cancelar' ? 'common.cancel' : 'plugins.replaceProvider'}));
    await waitFor(() => expect(opener).toHaveFocus());
    expect(mocks.installChosen).not.toHaveBeenCalled();
    if (choice === 'manter') await user.click(screen.getByRole('button',{name:'plugins.undoProviderChoice'}));
    if (partial) mocks.installChosen.mockRejectedValueOnce(new Error('PLUGIN_PROVIDER_SYNC_PENDING\nPLUGIN_PROVIDER_RELOAD[equipe]\nPLUGIN_MCP_SYNC_PENDING'));
    await user.click(screen.getByRole('button',{name:'plugins.update'}));
    if (selected) expect(mocks.installChosen).toHaveBeenCalledWith('revisada',['providers/equipe']);
    else expect(mocks.install).toHaveBeenCalledWith('revisada');
    if (partial) {
      const recovery = within(await screen.findByRole('alertdialog',{name:'plugins.syncQuestion'}));
      expect(recovery.getByText(/plugins.providerUpdateSync/)).toBeInTheDocument();
      mocks.sync.mockRejectedValueOnce(new Error('offline'));
      await user.click(recovery.getByRole('button',{name:'plugins.syncNow'}));
      expect(await screen.findByText('plugins.syncFailed')).toBeInTheDocument();
      await user.click(screen.getByRole('button',{name:'plugins.retrySync'}));
      await waitFor(() => expect(screen.queryByRole('button',{name:'plugins.retrySync'})).toBeNull());
      expect(screen.getByText('plugins.providerUpdateSync')).toBeInTheDocument();
      page.unmount();
      const reopened = render(<PluginsPage />);
      expect(await screen.findByText('plugins.providerUpdateSync')).toBeInTheDocument();
      (await screen.findByRole('gridcell',{name:/demo/})).focus();
      await user.keyboard('{Enter}');
      // A revisão atual já não lista a definição, mas a recuperação usa o ID nativo.
      mocks.syncSaved.mockRejectedValueOnce(new Error('offline'));
      await user.click(await screen.findByRole('button',{name:'plugins.syncProvider'}));
      expect(mocks.syncSaved).toHaveBeenCalledWith('native-id');
      expect(await screen.findByText('plugins.syncFailed')).toBeInTheDocument();
      const retry = screen.getByRole('button',{name:'plugins.syncProvider'});
      await waitFor(() => expect(retry).toHaveFocus());
      if (choice === 'recuperar provedor') {
        await user.keyboard('{Enter}');
        await waitFor(() => expect(screen.queryByText('plugins.providerUpdateSync')).toBeNull());
        expect(screen.queryByRole('button',{name:'plugins.syncProvider'})).toBeNull();
        return;
      }
      mocks.confirm.mockResolvedValueOnce(true);
      let finish!: () => void;
      mocks.lifecycle.mockImplementationOnce(() => new Promise<void>(resolve => {finish = resolve;}));
      await user.click(await screen.findByRole('button',{name:'plugins.uninstall'}));
      await waitFor(() => expect(mocks.lifecycle).toHaveBeenCalled());
      reopened.unmount();
      await act(async () => finish());
      render(<PluginsPage />);
      await screen.findByRole('gridcell',{name:/demo/});
      expect(screen.queryByText('plugins.providerUpdateSync')).toBeNull();
      expect(mocks.installChosen).toHaveBeenCalledTimes(1);
    }
  });

  it('keeps the preview open during refresh and restores focus after publication', async () => {
    const user = userEvent.setup();
    let finish!: () => void;
    mocks.list.mockResolvedValueOnce([]).mockImplementationOnce(() => new Promise(resolve => { finish = () => resolve([]); }));
    mocks.preview.mockResolvedValueOnce({ token: 'revision', name: 'demo', digest: 'new', previousDigest: 'old', files: [], diagnostics: [], components: [{ kind:'provider', key:'providers/equipe', name:'Equipe', acpConversations:['Revisão do contrato'], providerChangedFields:['default_model','timeout'] }] });
    render(<PluginsPage />);
    const choose = await screen.findByRole('button', { name: 'plugins.choose' });
    await waitFor(() => expect(choose).toBeEnabled());
    await user.click(choose);
    await user.click(screen.getByRole('button', { name: 'plugins.folderSource' }));
    expect(await screen.findByText('old')).toBeInTheDocument();
    expect(within(screen.getByRole('alertdialog')).getByText('plugins.providerChangedFields providerForm.defaultModel, timeout')).toBeVisible();
    expect(within(screen.getByRole('alertdialog')).getByText('Revisão do contrato')).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'plugins.update' }));
    expect(choose).toBeDisabled();
    expect(screen.getByRole('button', { name: 'plugins.update' })).toBeDisabled();
    finish();
    await waitFor(() => expect(choose).toHaveFocus());
  });

  it('disables publication of the installed revision', async () => {
    const user = userEvent.setup();
    mocks.preview.mockResolvedValueOnce({ token: 'revision', name: 'demo', digest: 'same', previousDigest: 'same', files: [], diagnostics: [] });
    render(<PluginsPage />);
    const choose = await screen.findByRole('button', { name: 'plugins.choose' });
    await waitFor(() => expect(choose).toBeEnabled());
    await user.click(choose);
    await user.click(screen.getByRole('button', { name: 'plugins.folderSource' }));
    expect(await screen.findByText('plugins.current')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'plugins.update' })).toBeDisabled();
  });

  it('shows discard errors inside the modal and allows retry', async () => {
    const user = userEvent.setup();
    mocks.discard.mockRejectedValueOnce(new Error('offline'));
    render(<PluginsPage />);
    const choose = await screen.findByRole('button', { name: 'plugins.choose' });
    await waitFor(() => expect(choose).toBeEnabled());
    await user.click(choose);
    await user.click(screen.getByRole('button', { name: 'plugins.folderSource' }));
    const cancel = await screen.findByRole('button', { name: 'common.cancel' });
    await user.click(cancel);
    expect(screen.getByRole('alertdialog')).toContainElement(await screen.findByText('plugins.discardError'));
    expect(mocks.announce).toHaveBeenCalledWith('plugins.discardError', 'assertive');
    await waitFor(async () => {
      await user.click(cancel);
      expect(choose).toHaveFocus();
    }, { timeout: 2500 });
    expect(mocks.install).not.toHaveBeenCalled();
  });

  it('informa que a alteração foi salva quando a atualização dos detalhes falha', async () => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{ id: 'one', name: 'Demo', origin: 'folder', version: 'v1', digest: 'sha' }]);
    const note = { name: 'note', key: 'skills/note', kind: 'skill', active: false };
    mocks.components.mockResolvedValueOnce([note]).mockRejectedValueOnce(new Error('offline'));
    render(<PluginsPage />);
    const cell = await screen.findByRole('gridcell', { name: /Demo/ });
    cell.focus();
    await user.keyboard('{Enter}');
    await user.click(await screen.findByRole('button', { name: 'plugins.activate' }));
    expect(await screen.findByText('plugins.componentReloadError')).toBeVisible();
    expect(screen.queryByRole('button', { name: 'plugins.activate' })).toBeNull();
    expect(mocks.toggle).toHaveBeenCalledTimes(1);
    await waitFor(() => expect(cell).toHaveFocus());
  });

  it('opens installed components with Enter and applies the selected revision', async () => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{ id: 'one', name: 'Demo', origin: 'folder', version: 'v1', digest: 'sha' }]);
    const note = { name: 'note', key: 'skills/note', kind: 'skill', active: false };
    mocks.components.mockResolvedValueOnce([note]).mockResolvedValueOnce([{ ...note, active: true, slug: 'note-local' }]);
    render(<PluginsPage />);
    const cell = await screen.findByRole('gridcell', { name: /Demo/ });
    cell.focus();
    await user.keyboard('{Enter}');
    await user.click(await screen.findByRole('button', { name: 'plugins.activate' }));
    expect(mocks.toggle).toHaveBeenCalledWith('one', 'sha', 'skills/note', true);
    expect(await screen.findByText('/note-local')).toBeInTheDocument();
    await user.keyboard('{Escape}');
    await waitFor(() => expect(cell).toHaveFocus());
  });

  it.each(['cancel', 'readError'])('restores keyboard focus after picker result %s', async result => {
    const user = userEvent.setup();
    if (result === 'cancel') mocks.preview.mockResolvedValueOnce(null);
    else mocks.preview.mockRejectedValueOnce(new Error('read'));
    render(<PluginsPage />);
    const choose = await screen.findByRole('button', { name: 'plugins.choose' });
    await waitFor(() => expect(choose).toBeEnabled());
    choose.focus();
    await user.keyboard('{Enter}');
    await user.click(await screen.findByRole('button', {name:'plugins.folderSource'}));
    await waitFor(() => expect(mocks.preview).toHaveBeenCalledOnce());
    await waitFor(() => expect(choose).toHaveFocus());
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });

  it('mostra o endereço disponível na prévia e nos detalhes de um MCP que exige configuração', async () => {
    const user = userEvent.setup();
    const endpoint = 'https://example.org/search';
    const server = { kind: 'mcp', key: 'mcp/search', name: 'search', entry: 'config/mcp.json', reason: 'configuration', transport: 'sse', endpoint };
    const unresolved = {kind: 'mcp', key: 'manifest/mcpServers', name: 'mcpServers', entry: 'mcpServers', reason: 'manifestConfiguration'};
    const local = {kind: 'mcp', key: 'mcp/local', name: 'Local', reason: 'transport', transport: 'stdio'};
    mocks.preview.mockResolvedValueOnce({ token: 'reviewed', name: 'demo', files: [], components: [server, local, unresolved] });
    mocks.list.mockResolvedValue([{ id: 'one', name: 'Demo', digest: 'sha' }]);
    mocks.components.mockResolvedValue([server, local, unresolved]);
    render(<PluginsPage />);
    const cell = await screen.findByRole('gridcell', { name: /Demo/ });
    await user.click(screen.getByRole('button', { name: 'plugins.choose' }));
    await user.click(screen.getByRole('button', { name: 'plugins.folderSource' }));
    expect(await screen.findByText('sse · ' + endpoint)).toBeVisible();
    expect(screen.queryByText(/plugins.packageFile · mcpServers/)).not.toBeInTheDocument();
    expect(screen.getByText(/plugins.packageFile · config\/mcp.json/)).toBeVisible();
    expect(screen.getByText('plugins.mcpConfigRequired')).toBeVisible();
    expect(screen.getByText('plugins.packagedStdioRequired')).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'common.cancel' }));
    cell.focus();
    await user.keyboard('{Enter}');
    expect(await screen.findByText('sse · ' + endpoint)).toBeVisible();
    expect(screen.queryByText(/plugins.packageFile · mcpServers/)).not.toBeInTheDocument();
    expect(screen.getByText(/plugins.packageFile · config\/mcp.json/)).toBeVisible();
    expect(screen.getByText('plugins.mcpConfigRequired')).toBeVisible();
    expect(screen.getByText('plugins.packagedStdioRequired')).toBeVisible();
    expect(screen.queryByRole('button', { name: /plugins.registerServer/ })).toBeNull();
    expect(mocks.register).not.toHaveBeenCalled();
  });

  it.each([undefined, 'frontmatter'])('informa a política na prévia e nos detalhes com requisito %s', async reason => {
    const user = userEvent.setup();
    const skill = { kind: 'skill', key: 'skills/build', name: 'build', requestsShell: true, reason };
    mocks.preview.mockResolvedValueOnce({ token: 'reviewed', name: 'demo', files: [], components: [skill] });
    mocks.list.mockResolvedValue([{ id: 'one', name: 'Demo', digest: 'sha' }]);
    mocks.components.mockResolvedValue([skill]);
    render(<PluginsPage />);
    const cell = await screen.findByRole('gridcell', { name: /Demo/ });
    await user.click(screen.getByRole('button', { name: 'plugins.choose' }));
    await user.click(screen.getByRole('button', { name: 'plugins.folderSource' }));
    expect(await screen.findByText(/plugins\.commandPolicy/)).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'common.cancel' }));
    cell.focus();
    await user.keyboard('{Enter}');
    expect(await screen.findByText('plugins.commandPolicy')).toBeVisible();
    if (reason) {
      expect(screen.getByText('plugins.fieldsPending')).toBeVisible();
      expect(screen.queryByRole('button', { name: /plugins.activate/ })).toBeNull();
    }
  });

  it('identifica os servidores afetados e explica a desconexão antes de confirmar a atualização', async () => {
    const user = userEvent.setup();
    mocks.preview.mockResolvedValueOnce({ token: 'reviewed', name: 'demo', digest: 'new', previousDigest: 'old', files: [], affectedMcpServers: ['build', 'docs'] });
    render(<PluginsPage />);
    const choose = screen.getByRole('button', { name: 'plugins.choose' });
    await waitFor(() => expect(choose).toBeEnabled());
    await user.click(choose);
    await user.click(screen.getByRole('button', { name: 'plugins.folderSource' }));
    expect(await screen.findByText('plugins.affectedServersNotice')).toBeVisible();
    expect(mocks.announceRequest).toHaveBeenCalledWith(expect.objectContaining({
      message: expect.stringContaining('plugins.disconnectUpdate plugins.preserveJobNotice'), announcePriority: 'assertive',
    }));
    expect(screen.getByText('build')).toBeVisible();
    expect(screen.getByText('docs')).toBeVisible();
    expect(mocks.install).not.toHaveBeenCalled();
  });

  it('impede atualizar enquanto a prévia indica um servidor editado e permite reabrir a pasta', async () => {
    const user = userEvent.setup();
    const preview = { token: 'reviewed', name: 'demo', digest: 'new', previousDigest: 'old', files: [] };
    mocks.preview.mockResolvedValueOnce({ ...preview, editedMcpServers: ['custom'] }).mockResolvedValueOnce(preview);
    render(<PluginsPage />);
    const choose = screen.getByRole('button', { name: 'plugins.choose' });
    await waitFor(() => expect(choose).toBeEnabled());
    await user.click(choose);
    await user.click(screen.getByRole('button', { name: 'plugins.folderSource' }));
    expect(await screen.findByText('plugins.editedServersNotice')).toBeVisible();
    expect(mocks.announceRequest).toHaveBeenCalledWith(expect.objectContaining({
      message: expect.stringContaining('plugins.editedUpdate plugins.preserveJobNotice'), announcePriority: 'assertive',
    }));
    expect(screen.getByText('custom')).toBeVisible();
    const update = screen.getByRole('button', { name: 'plugins.update' });
    expect(update).toBeDisabled();
    await user.click(update);
    expect(mocks.install).not.toHaveBeenCalled();
    await user.click(screen.getByRole('button', { name: 'common.cancel' }));
    await waitFor(() => expect(choose).toHaveFocus());
    await user.click(choose);
    await user.click(screen.getByRole('button', { name: 'plugins.folderSource' }));
    expect(await screen.findByRole('button', { name: 'plugins.update' })).toBeEnabled();
  });

  it('defers a late sync question until the store form closes', async () => {
    let reject!: (reason: Error) => void;
    mocks.syncJobs.mockImplementationOnce(() => new Promise((_, fail) => { reject = fail; }));
    mocks.repos.mockResolvedValue([]);
    const user = userEvent.setup();
    render(<PluginsPage />);
    await user.click(await screen.findByRole('tab',{name:'plugins.repositories'}));
    const add = await screen.findByRole('button',{name:'plugins.addRepo'});
    await waitFor(() => expect(add).toBeEnabled());
    await user.click(add);
    await act(async () => reject(new Error('offline')));
    expect(screen.queryByRole('alertdialog',{name:'plugins.syncQuestion'})).toBeNull();
    await user.keyboard('{Escape}');
    const question = await screen.findByRole('alertdialog',{name:'plugins.syncQuestion'});
    await user.click(within(question).getByRole('button',{name:'plugins.syncNow'}));
  });

  it('anuncia uma vez a sincronização confirmada com falha na recarga da lista', async () => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValueOnce([]).mockRejectedValueOnce(new Error('read')).mockResolvedValueOnce([]);
    mocks.syncJobs.mockRejectedValueOnce(new Error('offline'));
    render(<PluginsPage />);
    const decision = await screen.findByRole('alertdialog', {name:'plugins.syncQuestion'});
    await user.click(within(decision).getByRole('button',{name:'plugins.syncNow'}));
    expect(await screen.findByText('plugins.syncReloadError')).toBeVisible();
    expect(screen.queryByText('plugins.empty')).toBeNull();
    expect(mocks.announce.mock.calls.filter(([msg]) => msg === 'plugins.syncReloadError')).toEqual([['plugins.syncReloadError', 'assertive']]);
    expect(screen.queryByRole('button',{name:'plugins.retrySync'})).toBeNull();
    await user.click(screen.getByRole('button',{name:'plugins.reloadList'}));
    expect(await screen.findByText('plugins.empty')).toBeVisible();
    expect(screen.getByRole('button',{name:'plugins.choose'})).toHaveFocus();
    expect(mocks.syncJobs).toHaveBeenCalledTimes(2);
    expect(mocks.sync).not.toHaveBeenCalled();
    expect(mocks.list).toHaveBeenCalledTimes(3);
  });

  it('preserva o diagnóstico de lista desatualizada quando a tentativa de aplicar a pendência falha', async () => {
    const user = userEvent.setup();
    mocks.list.mockRejectedValueOnce(new Error('read')).mockResolvedValueOnce([]);
    mocks.syncJobs.mockRejectedValueOnce(new Error('offline')).mockRejectedValueOnce(new Error('offline'));
    render(<PluginsPage />);
    await user.click(await screen.findByRole('button', {name:'plugins.syncNow'}));
    expect(await screen.findByText('plugins.syncFailedStale')).toBeVisible();
    expect(mocks.list).toHaveBeenCalledTimes(1);
    await user.click(screen.getByRole('button', {name:'plugins.retrySync'}));
    expect(await screen.findByText('plugins.empty')).toBeVisible();
    expect(screen.queryByText('plugins.syncFailedStale')).toBeNull();
    expect(mocks.list).toHaveBeenCalledTimes(2);
  });

  it('permite sincronizar após sair da página com um registro já salvo', async () => {
    const user = userEvent.setup();
    const row = { id: 'one', name: 'Demo', digest: 'sha' };
    const component = { kind: 'mcp', key: 'mcp/search', name: 'search', endpoint: 'https://example.org' };
    mocks.list.mockResolvedValue([row]);
    mocks.components.mockResolvedValueOnce([component]).mockResolvedValue([{ ...component, active: true }]);
    mocks.register.mockRejectedValueOnce(new Error('PLUGIN_MCP_SYNC_PENDING'));
    const page = render(<PluginsPage />);
    (await screen.findByRole('gridcell', { name: /Demo/ })).focus();
    await user.keyboard('{Enter}');
    await user.click(await screen.findByRole('button', { name: 'plugins.registerServer search' }));
    expect(await screen.findByText('plugins.syncPending')).toBeVisible();
    const later = await screen.findByRole('button',{name:'plugins.syncLater'});
    later.focus();
    await user.keyboard('{Enter}');
    await waitFor(() => expect(screen.getByRole('button',{name:'plugins.retrySync'})).toHaveFocus());
    page.unmount();
    render(<PluginsPage />);
    await waitFor(() => expect(screen.getByRole('button', {name:'plugins.choose'})).toBeEnabled());
    expect(screen.queryByRole('alertdialog')).toBeNull();
    const sync = screen.getByRole('button', { name: 'plugins.retrySync' });
    await waitFor(() => expect(sync).toBeEnabled());
    await user.click(sync);
    await waitFor(() => expect(mocks.announce).toHaveBeenCalledWith('plugins.synchronized'));
    expect(mocks.register).toHaveBeenCalledOnce();
    expect(mocks.sync).toHaveBeenCalledOnce();
  });

  it('identifica o provedor equivalente sem oferecer um cadastro duplicado', async () => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{id:'one',name:'Demo',digest:'sha'}]);
    mocks.components.mockResolvedValue([{kind:'provider',name:'Equipe',key:'providers/equipe',slug:'equipe',reason:'providerAlreadyAvailable',providerRevision:'reviewed'}]);
    render(<PluginsPage />);
    (await screen.findByRole('gridcell',{name:/Demo/})).focus();
    await user.keyboard('{Enter}');
    expect(await screen.findByText('plugins.providerAlreadyAvailable')).toBeVisible();
    expect(screen.queryByRole('button',{name:'plugins.registerProvider Equipe'})).toBeNull();
    mocks.confirm.mockResolvedValueOnce(false).mockResolvedValueOnce(true);
    const reuse = screen.getByRole('button',{name:'plugins.reuseProvider'});
    await user.click(reuse);
    expect(mocks.reuseProvider).not.toHaveBeenCalled();
    await user.click(reuse);
    expect(mocks.reuseProvider).toHaveBeenCalledWith('one','sha','providers/equipe','reviewed');
    expect(mocks.registerProvider).not.toHaveBeenCalled();
  });

  it('transfere a fonte somente após a confirmação da prévia', async () => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{id:'one',name:'Demo',digest:'sha'}]);
    mocks.components.mockResolvedValue([{kind:'provider', name:'Equipe',key:'providers/equipe',slug:'equipe',reason:'providerInUse',canTransferProvider:true}]);
    mocks.previewSource.mockResolvedValue({from:'Primeiro',to:'Demo',consumers:['equipe'],acpConversations:['equipe'],token:'revisado'});
    let cancel!: (value: boolean) => void;
    mocks.confirm.mockImplementationOnce(() => new Promise<boolean>(resolve => { cancel = resolve; })).mockResolvedValueOnce(true);
    render(<PluginsPage />);
    (await screen.findByRole('gridcell',{name:/Demo/})).focus();
    await user.keyboard('{Enter}');
    const transfer = await screen.findByRole('button',{name:'plugins.transferProvider equipe'});
    await user.click(transfer);
    await waitFor(() => expect(transfer).toBeDisabled());
    transfer.blur();
    await act(async () => { cancel(false); });
    await waitFor(() => expect(transfer).toHaveFocus());
    expect(mocks.transferSource).not.toHaveBeenCalled();
    await user.keyboard('{Enter}');
    expect(mocks.confirm.mock.calls[1][0].title).toBe('plugins.transferProvider equipe');
    expect(mocks.confirm.mock.calls[1][0].message).toContain('Quem usa este provedor:\nequipe\nConversas com sessão salva neste agente (1):\n1. equipe');
    expect(mocks.transferSource).toHaveBeenCalledWith('one','sha','providers/equipe','revisado');
    await waitFor(() => expect(screen.getByRole('heading',{name:'plugins.components'})).toHaveFocus());
  });

  it('orienta uma nova conferência quando os consumidores mudam durante a decisão', async () => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{id:'one',name:'Demo',digest:'sha'}]);
    mocks.components.mockResolvedValue([{kind:'provider',name:'Equipe',slug:'equipe-2',key:'providers/equipe-2',reason:'providerInUse',canTransferProvider:true}]);
    mocks.previewSource.mockResolvedValue({from:'Primeiro',to:'Demo',consumers:['perfil'],token:'anterior'});
    mocks.confirm.mockResolvedValue(true);
    mocks.transferSource.mockImplementationOnce(async () => {
      mocks.list.mockResolvedValue([{id:'one',name:'Demo',digest:'sha2'}]);
      throw new Error('PLUGIN_PROVIDER_REVIEW_CHANGED');
    });
    render(<PluginsPage />);
    (await screen.findByRole('gridcell',{name:/Demo/})).focus();
    await user.keyboard('{Enter}');
    const transfer = await screen.findByRole('button',{name:'plugins.transferProvider equipe-2'});
    await user.click(transfer);
    expect(await screen.findByText('plugins.providerReviewChanged')).toBeVisible();
    const cell = await screen.findByRole('gridcell', {name:/Demo/});
    cell.focus();
    await user.keyboard('{Enter}');
    await waitFor(() => expect(mocks.components).toHaveBeenCalledWith('one','sha2'));
  });

  it('confirma o endereço antes de cadastrar o provedor da revisão selecionada', async () => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{ id: 'one', name: 'Demo', digest: 'sha' }]);
    const provider = { kind: 'provider', key: 'providers/equipe', name: 'Equipe', slug: 'equipe', endpoint: 'https://equipe.example/v1' };
    mocks.components.mockResolvedValue([provider]);
    mocks.confirm.mockResolvedValueOnce(false).mockResolvedValueOnce(true);
    render(<PluginsPage />);
    (await screen.findByRole('gridcell', { name: /Demo/ })).focus();
    await user.keyboard('{Enter}');
    const register = await screen.findByRole('button', { name: 'plugins.registerProvider Equipe' });
    await user.click(register);
    expect(mocks.confirm.mock.calls[0][0].message).toContain(provider.endpoint);
    expect(mocks.registerProvider).not.toHaveBeenCalled();
    await user.click(register);
    expect(mocks.registerProvider).toHaveBeenCalledWith('one', 'sha', provider.key);
  });

  it('mantém o destino do modelo herdado e permite sincronizar o cadastro local', async () => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{id:'one',name:'Demo',digest:'sha'}]);
    mocks.components.mockResolvedValue([{kind:'provider',active:true,reason:'providerInheritedModelEndpoint',key:'providers/equipe',name:'Equipe'}]);
    render(<PluginsPage />);
    (await screen.findByRole('gridcell',{name:/Demo/})).focus();
    await user.keyboard('{Enter}');
    expect(await screen.findByText('plugins.providerInheritedModelEndpoint')).toBeVisible();
    expect(screen.queryByRole('button',{name:'plugins.replaceProvider'})).toBeNull();
    expect(screen.getByRole('button',{name:'plugins.syncProvider'})).toBeEnabled();
  });

  it.each([true,false])('confere a definição e os consumidores antes de substituir (%s)', async accepted => {
    const rects = vi.spyOn(HTMLElement.prototype, 'getClientRects').mockReturnValue(
      Object.assign([{} as DOMRect], {item: () => ({} as DOMRect)}) as DOMRectList,
    );
    onTestFinished(() => {
      rects.mockRestore();
      while (useConfirmStore.getState().active) useConfirmStore.getState().cancel();
    });
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{id:'one',name:'Demo',digest:'sha'}]);
    mocks.components.mockResolvedValue([{kind:'provider',active:true,reason:'providerPackageChanged',key:'providers/equipe',name:'Equipe',slug:'equipe'}]);
    mocks.replacement.mockResolvedValue({current:'Anterior', candidate:'Nova', consumers:['Consumidor'],inheritedConversations:['Conversa do agente'],token:'revisão'});
    mocks.confirm.mockImplementationOnce(options => {
      void requestConfirm({title:'Decisão anterior', message:'Primeira pergunta', confirmText:'Continuar'});
      return requestConfirm(options);
    });
    render(<><PluginsPage /><ConfirmHost /></>);
    (await screen.findByRole('gridcell',{name:/Demo/})).focus();
    await user.keyboard('{Enter}');
    await user.click(await screen.findByRole('button',{name:'plugins.replaceProvider'}));
    const previous = await screen.findByRole('alertdialog',{name:'Decisão anterior'});
    await user.click(within(previous).getByRole('button',{name:'Continuar'}));
    const dialog = within(await screen.findByRole('alertdialog',{name:'plugins.replaceProvider'}));
    const current = await dialog.findByRole('document',{name:'plugins.currentProviderDefinition'});
    expect(dialog.getByRole('group',{name:'plugins.providerConsumers'})).toHaveTextContent('Conversa do agente');
    expect(current).toHaveTextContent('Anterior');
    await waitFor(() => expect(current).toHaveFocus());
    expect(dialog.getByRole('group',{name:'plugins.packageProviderDefinition'})).toHaveTextContent('Nova');
    expect(dialog.getByRole('group',{name:'plugins.providerConsumers'})).toHaveTextContent('Consumidor');
    await user.click(dialog.getByRole('button',{name:accepted ? 'plugins.replaceProvider' : 'common.cancel'}));
    if (accepted) await waitFor(() => expect(mocks.replace).toHaveBeenCalledWith('one','sha','providers/equipe','revisão'));
    else expect(mocks.replace).not.toHaveBeenCalled();
  });

  it.each(['', 'providerDefinitionChanged', 'providerPackageChanged', 'providerLocalChanged', 'providerBothChanged'])('permite sincronizar o cadastro local ao reabrir os detalhes (%s)', async (reason) => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{ id: 'one', name: 'Demo', digest: 'sha' }]);
    mocks.components.mockResolvedValue([{ kind:'provider', active:true, reason, providerChangedFields:reason ? ['base_url'] : [], key:'providers/equipe', name:'Equipe', endpoint:'https://equipe.example/v1' }]);
    mocks.confirm.mockResolvedValue(true);
    render(<PluginsPage />);
    (await screen.findByRole('gridcell', { name: /Demo/ })).focus();
    await user.keyboard('{Enter}');
    if (reason) {
      expect(await screen.findByText(`plugins.${reason}`)).toBeVisible();
      expect(screen.getByText('plugins.providerChangedFields providerForm.baseUrl')).toBeVisible();
    }
    await user.click(await screen.findByRole('button', {name:'plugins.syncProvider'}));
    expect(mocks.confirm.mock.calls[0][0].message).toBe('plugins.syncLocalProvider');
    expect(mocks.registerProvider).toHaveBeenCalledWith('one','sha','providers/equipe');
  });

  it.each([
    { field: 'pendingProvider', label: 'plugins.pendingProfileProvider', active: false },
    { field: 'pendingProvider', label: 'plugins.pendingProfileProvider', active: true },
    { field: 'pendingSkill', label: 'plugins.pendingProfileSkill', active: false },
    { field: 'pendingSkill', label: 'plugins.pendingProfileSkill', active: true },
  ])('permite desativar um perfil com $field pendente quando active=$active', async ({field, label, active}) => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{id:'one',name:'Demo',digest:'sha'}]);
    mocks.components.mockResolvedValue([{name:'Perfil',key:'profiles/voz',kind:'profile',[field]:'equipe',active}]);
    render(<PluginsPage />);
    (await screen.findByRole('gridcell',{name:/Demo/})).focus();
    await user.keyboard('{Enter}');
    expect(await screen.findByText(label)).toBeVisible();
    const action = screen.getByRole('button',{name: active ? 'plugins.deactivate' : 'plugins.activate'});
    if (active) expect(action).toBeEnabled();
    else expect(action).toBeDisabled();
  });

  it('identifica o perfil que mantém a seleção original de skills', async () => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{id:'one',name:'Demo',digest:'sha'}]);
    mocks.components.mockResolvedValue([{name:'Perfil',key:'profiles/voz',kind:'profile',retainsSkillSelection:true,active:true}]);
    render(<PluginsPage />);
    (await screen.findByRole('gridcell',{name:/Demo/})).focus();
    await user.keyboard('{Enter}');
    expect(await screen.findByText('plugins.retainsSkillSelection')).toBeVisible();
    expect(screen.queryByText('plugins.pendingProfileSkill')).not.toBeInTheDocument();
    expect(screen.getByRole('button',{name:'plugins.deactivate'})).toBeEnabled();
  });

  it('mostra a configuração pedida e mantém a ativação bloqueada enquanto o provedor faltar', async () => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{id:'one',name:'Demo',digest:'sha'}]);
    mocks.components.mockResolvedValue([{name:'Perfil',key:'profiles/voz',kind:'profile',missingProvider:'equipe',canCreateChatGPT:true,profileDefinition:'{"chat":{"llm_provider":"equipe"}}'}]);
    render(<PluginsPage />);
    (await screen.findByRole('gridcell',{name:/Demo/})).focus();
    await user.keyboard('{Enter}');
    expect(await screen.findByRole('button',{name:'plugins.activate'})).toBeDisabled();
    expect(screen.getByText('plugins.missingProfileProvider')).toBeInTheDocument();
    await user.click(screen.getByText('plugins.profileSettings'));
    expect(screen.getByText('{"chat":{"llm_provider":"equipe"}}')).toBeVisible();
    await user.click(screen.getByRole('button', {name:'plugins.createProfileChatGPT'}));
    expect(screen.getByLabelText('chatgpt.label')).toHaveValue('equipe');
    let failReload!: () => void;
    mocks.components.mockReturnValueOnce(new Promise((_resolve, reject) => {failReload = () => reject(new Error('offline'));}));
    await user.keyboard('{Escape}');
    await user.keyboard('{Escape}');
    expect(screen.getByRole('button',{name:'plugins.activate'})).toBeDisabled();
    await act(async () => failReload());
    expect(await screen.findByText('plugins.listError')).toBeVisible();
    await waitFor(() => expect(screen.queryByLabelText('chatgpt.label')).not.toBeInTheDocument());
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.getByRole('gridcell', {name:/Demo/})).toHaveFocus());
  });

  it('mantém os detalhes e devolve o foco ao cancelar a decisão sobre os dados MCP', async () => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{id: 'one', name: 'Demo', digest: 'sha'}]);
    mocks.components.mockResolvedValue([]);
    mocks.confirm.mockResolvedValue(true);
    mocks.lifecycle.mockRejectedValueOnce(new Error('PLUGIN_MCP_DATA_CANCELED'));
    render(<PluginsPage />);
    (await screen.findByRole('gridcell', {name: /Demo/})).focus();
    await user.keyboard('{Enter}');
    const uninstall = await screen.findByRole('button', {name: 'plugins.uninstall'});
    await user.click(uninstall);
    await waitFor(() => expect(uninstall).toHaveFocus());
    expect(mocks.lifecycle).toHaveBeenCalledTimes(1);
    expect(screen.queryByText('plugins.componentError')).toBeNull();
    expect(mocks.announce).not.toHaveBeenCalledWith('plugins.uninstallDone');
  });

  it.each(['cancel','detach','remove'] as const)('respeita a escolha %s ao desinstalar com provedor', async choice => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{id:'one',name:'Demo',digest:'sha'}]);
    mocks.components.mockResolvedValue([]);
    mocks.providerRemovalPreview.mockResolvedValue([{slug:'equipe',item:{version:'rev-local',preserve:false,consumers:[]}}]);
    render(<PluginsPage />);
    (await screen.findByRole('gridcell',{name:/Demo/})).focus();
    await user.keyboard('{Enter}');
    await user.click(await screen.findByRole('button',{name:'plugins.uninstall'}));
    const dialog = await screen.findByRole('alertdialog');
    expect(dialog).toBeVisible();
    expect(mocks.uninstallReviewed).not.toHaveBeenCalled();
    const label = {cancel:'common.cancel',detach:'plugins.detachProviders',remove:'plugins.removeProviders'}[choice];
    await user.click(within(dialog).getByRole('button',{name:label}));
    expect(mocks.lifecycle).not.toHaveBeenCalled();
    if(choice==='cancel') expect(mocks.uninstallReviewed).not.toHaveBeenCalled();
    else expect(mocks.uninstallReviewed).toHaveBeenCalledWith('one','sha',choice,[{slug:'equipe',item:{version:'rev-local',preserve:false,consumers:[]}}]);
  });

  it.each([
    {profiles:['equipe'], conversations:['equipe'], expected:'equipe, Conversas com sessão salva neste agente (1): 1. equipe'},
    {profiles:[], conversations:['Planejamento, orçamento'], expected:'Conversas com sessão salva neste agente (1): 1. Planejamento, orçamento'},
    {profiles:[], conversations:['Planejamento','orçamento'], expected:'Conversas com sessão salva neste agente (2): 1. Planejamento 2. orçamento'},
  ])('preserva o provedor e devolve a prévia conferida com consumidores $expected', async ({profiles, conversations, expected}) => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{id:'one',name:'Demo',digest:'sha'}]);
    mocks.components.mockResolvedValue([]);
    const reviewed = [{slug:'agente',item:{version:'rev-local',preserve:true,consumers:profiles,acpConversations:conversations}}];
    mocks.providerRemovalPreview.mockResolvedValue(reviewed);
    render(<PluginsPage />);
    (await screen.findByRole('gridcell',{name:/Demo/})).focus();
    await user.keyboard('{Enter}');
    await user.click(await screen.findByRole('button',{name:'plugins.uninstall'}));
    const dialog = await screen.findByRole('alertdialog');
    expect(dialog).toHaveTextContent('agente permanece na conta. Usado por ' + expected + '.');
    expect(within(dialog).getByRole('button',{name:'plugins.removeProviders'})).toBeDisabled();
    await user.click(within(dialog).getByRole('button',{name:'plugins.detachProviders'}));
    expect(mocks.uninstallReviewed).toHaveBeenCalledWith('one','sha','detach',reviewed);
  });

  it('recarrega as origens após uma confirmação de perfil vencida', async () => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{id:'one',name:'Demo',digest:'sha'}]);
    const profile = {kind:'profile',name:'Writer',key:'profiles/writer'};
    mocks.components.mockResolvedValueOnce([{...profile,reason:'profileAlreadyAvailable',profileReuseToken:'anterior'}])
      .mockResolvedValue([profile]);
    mocks.confirm.mockResolvedValueOnce(true);
    mocks.reuseProfile.mockRejectedValueOnce(new Error('PLUGIN_PROFILE_REVIEW_CHANGED'));
    render(<PluginsPage />);
    (await screen.findByRole('gridcell',{name:/Demo/})).focus();
    await user.keyboard('{Enter}');
    await user.click(await screen.findByRole('button',{name:'plugins.reuseProfile'}));
    expect(await screen.findByText('plugins.profileReviewChanged')).toBeVisible();
    expect(screen.queryByRole('button',{name:'plugins.reuseProfile'})).toBeNull();
    expect(mocks.profile).not.toHaveBeenCalled();
  });

  it('exige confirmação para compartilhar uma skill e mantém o conflito sem ação', async () => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{id:'one',name:'Demo',digest:'sha'}]);
    mocks.components.mockResolvedValue([{kind:'skill',name:'nota',key:'skills/nota',reason:'skillAlreadyAvailable',skillReuseToken:'geracao',skillConsumers:['Equipe']},{kind:'skill',name:'outra',key:'skills/outra',reason:'skillConflict',skillConsumers:['Operações (loja interna)']}]);
    mocks.confirm.mockResolvedValueOnce(false).mockResolvedValueOnce(true);
    render(<PluginsPage />);
    (await screen.findByRole('gridcell',{name:/Demo/})).focus();
    await user.keyboard('{Enter}');
    expect(await screen.findByText('plugins.skillConflict')).toBeVisible();
    expect(screen.getByText('Operações (loja interna)')).toBeVisible();
    expect(screen.queryByRole('button',{name:'plugins.activate'})).not.toBeInTheDocument();
    const use=screen.getByRole('button',{name:'plugins.reuseSkill'});
    await user.click(use);
    expect(mocks.reuseSkill).not.toHaveBeenCalled();
    await user.click(use);
    expect(mocks.reuseSkill).toHaveBeenCalledWith('one','sha','skills/nota','geracao');
  });

  it('permite desativar o vínculo quando a skill local deixa de estar disponível', async () => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{id:'one',name:'Demo',digest:'sha'}]);
    mocks.components.mockResolvedValue([{kind:'skill',name:'nota',key:'skills/nota',active:true,slug:'nota',reason:'localSkillUnavailable'}]);
    render(<PluginsPage />);
    (await screen.findByRole('gridcell',{name:/Demo/})).focus();
    await user.keyboard('{Enter}');
    await user.click(await screen.findByRole('button',{name:'plugins.deactivate'}));
    expect(mocks.toggle).toHaveBeenCalledWith('one','sha','skills/nota',false);
  });

  it('identifica as referências explícitas de um MCP divergente nos detalhes', async () => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{id:'one', name:'Demo', digest:'sha'}]);
    mocks.components.mockResolvedValue([{kind:'mcp', name:'Busca', key:'mcp/busca', reason:'mcpConflict',
      mcpChangedFields:['url'], mcpJobConsumers:['relatorio'], mcpPluginConsumers:['leitura'], mcpProfileConsumers:['revisor']}]);
    render(<PluginsPage />);
    (await screen.findByRole('gridcell', {name:/Demo/})).focus();
    await user.keyboard('{Enter}');
    expect(await screen.findByText('plugins.mcpConflict')).toBeVisible();
    for (const name of ['relatorio','leitura','revisor']) expect(screen.getByText(name)).toBeVisible();
    expect(screen.queryByRole('button', {name:'plugins.reuseMcp'})).toBeNull();
  });

  it.each(['transport','oauth'])('confirma a troca MCP %s pelo servidor e pela revisão exibidos', async kind => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{id:'one',name:'Demo',digest:'sha'}]);
    mocks.components.mockResolvedValue([{kind:'mcp',name:'Busca',key:'mcp/busca',reason:'mcpConflict',...(kind === 'oauth' ? {mcpOAuthReview:'rev',mcpRequestedOAuth:{oauth2ClientId:'public-client',oauth2TokenUrl:'https://identity.example/token'}} : {mcpTransportReview:'rev'}),mcpExistingSlug:'nativo',mcpExistingTransport:'sse',transport:'streamable-http',endpoint:'https://example.org/mcp'}]);
    mocks.confirm.mockResolvedValueOnce(false).mockResolvedValueOnce(true);
    render(<PluginsPage />);
    (await screen.findByRole('gridcell',{name:/Demo/})).focus();
    await user.keyboard('{Enter}');
    const change=await screen.findByRole('button',{name:kind === 'oauth' ? 'plugins.replaceMcpOAuth' : 'plugins.replaceMcpTransport'});
    await user.click(change);
    expect(kind === "oauth" ? mocks.replaceMcpOAuth : mocks.replaceMcpTransport).not.toHaveBeenCalled();
    await user.click(change);
    if (kind === 'oauth') expect(mocks.replaceMcpOAuth).toHaveBeenCalledWith('one','sha','mcp/busca','rev',expect.any(String));
    else expect(mocks.replaceMcpTransport).toHaveBeenCalledWith('one','sha','mcp/busca','rev');
    expect(mocks.register).not.toHaveBeenCalled();
  });

  it('permite cancelar no diálogo enquanto o navegador aguarda o login', async () => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{id:'one',name:'Demo',digest:'sha'}]);
    mocks.components.mockResolvedValue([{kind:'mcp',name:'Busca',key:'mcp/busca',reason:'mcpConflict',mcpOAuthReview:'rev',mcpExistingSlug:'nativo',endpoint:'https://example.org/mcp',mcpPreviousEndpoint:'https://example.org/mcp',mcpRequestedOAuth:{oauth2ClientId:'public-client',oauth2TokenUrl:'https://identity.example/token',oauth2Scopes:['calendar.read']}}]);
    mocks.confirm.mockResolvedValue(true);
    let interrupt!: (cause:Error) => void;
    mocks.replaceMcpOAuth.mockImplementationOnce(() => new Promise((_,reject) => { interrupt = reject; }));
    mocks.cancelMcpOAuth.mockImplementationOnce(async () => { interrupt(new Error('PLUGIN_MCP_LOGIN_CANCELED')); });
    render(<PluginsPage />);
    (await screen.findByRole('gridcell',{name:/Demo/})).focus();
    await user.keyboard('{Enter}');
    await user.click(await screen.findByRole('button',{name:'plugins.replaceMcpOAuth'}));
    const confirmation = mocks.confirm.mock.lastCall?.[0].message;
    expect(confirmation).toContain('https://identity.example/token');
    expect(confirmation).toContain('calendar.read');
    const cancel = await screen.findByRole('button',{name:'plugins.cancelMcpSignIn'});
    expect(cancel).toHaveFocus();
    await user.keyboard('{Enter}');
    expect(mocks.cancelMcpOAuth).toHaveBeenCalledWith(mocks.replaceMcpOAuth.mock.lastCall?.[4]);
    await waitFor(() => expect(mocks.announce).toHaveBeenCalledWith('plugins.mcpLoginCanceled'));
  });

  it('confirma o uso de um servidor equivalente sem registrar outro servidor', async () => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{id:'one',name:'Demo',digest:'sha'}]);
    mocks.components.mockResolvedValue([{kind:'mcp',name:'Busca',key:'mcp/busca',reason:'mcpAlreadyAvailable',mcpRevision:'local',endpoint:'https://example.org/mcp'}]);
    mocks.confirm.mockResolvedValueOnce(false).mockResolvedValueOnce(true);
    render(<PluginsPage />);
    (await screen.findByRole('gridcell',{name:/Demo/})).focus();
    await user.keyboard('{Enter}');
    const use = await screen.findByRole('button',{name:'plugins.reuseMcp'});
    await user.click(use);
    expect(mocks.reuseMcp).not.toHaveBeenCalled();
    await user.click(use);
    expect(mocks.reuseMcp).toHaveBeenCalledWith('one','sha','mcp/busca','local');
    expect(mocks.register).not.toHaveBeenCalled();
  });

  it('registers an MCP and preserves the native configuration only after confirmation', async () => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{ id: 'one', name: 'Demo', digest: 'sha' }]);
    const server = { kind: 'mcp', key: 'mcp/search', name: 'search', endpoint: 'https://example.org/mcp' };
    const other = { ...server, key: 'mcp/other', name: 'other' };
    mocks.components.mockResolvedValueOnce([server, other]).mockResolvedValue([{ ...server, active: true, slug: 'plugin-search' }, other]);
    mocks.confirm.mockResolvedValueOnce(false).mockResolvedValueOnce(true);
    render(<PluginsPage />);
    (await screen.findByRole('gridcell', { name: /Demo/ })).focus();
    await user.keyboard('{Enter}');
    await user.click(await screen.findByRole('button', { name: 'plugins.registerServer search' }));
    expect(mocks.register).toHaveBeenCalledWith('one', 'sha', 'mcp/search');
    const keep = await screen.findByRole('button', { name: 'plugins.keepServer search' });
    await user.click(keep);
    expect(mocks.remove).not.toHaveBeenCalled();
    await user.click(keep);
    expect(mocks.remove).toHaveBeenCalledWith('one', 'sha', 'mcp/search', true);
  });

  it.each([true,false])('preserva a pendência de outro MCP após sucesso parcial, troca primeiro=%s', async replacementFirst => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{id:'one',name:'Demo',digest:'sha'}]);
    mocks.components.mockResolvedValue([
      {kind:'mcp',key:'mcp/manual',name:'manual',reason:'mcpConflict',mcpTransportReview:'rev',mcpExistingSlug:'anterior'},
      {kind:'mcp',key:'mcp/search',name:'search'},
    ]);
    mocks.confirm.mockResolvedValue(true);
    (replacementFirst ? mocks.replaceMcpTransport : mocks.register).mockRejectedValueOnce(new Error('PLUGIN_MCP_SYNC_PENDING'));
    render(<PluginsPage />);
    (await screen.findByRole('gridcell', {name:/Demo/})).focus();
    await user.keyboard('{Enter}');
    const replace='plugins.replaceMcpTransport', register='plugins.registerServer search';
    await user.click(await screen.findByRole('button', {name:replacementFirst ? replace : register}));
    await screen.findByText('plugins.syncPending');
    await user.keyboard('{Escape}');
    await user.click(await screen.findByRole('button', {name:replacementFirst ? register : replace}));
    expect(await screen.findByText('plugins.syncPending')).toBeVisible();
    await user.click(screen.getByRole('button',{name:'plugins.retrySync'}));
    await waitFor(()=>expect(screen.queryByText('plugins.syncPending')).toBeNull());
  });

  it('keeps a pending job refresh after a successful MCP registration', async () => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{id:'one',name:'Demo',digest:'sha'}]);
    mocks.components.mockResolvedValue([
      {kind:'job',key:'jobs/watch',name:'Watch',tool:'notify'},
      {kind:'mcp',key:'mcp/search',name:'search'},
    ]);
    mocks.prepareJob.mockRejectedValueOnce(new Error('PLUGIN_JOB_SYNC_PENDING'));
    render(<PluginsPage />);
    (await screen.findByRole('gridcell', {name:/Demo/})).focus();
    await user.keyboard('{Enter}');
    await user.click(await screen.findByRole('button', {name:'plugins.prepareJob'}));
    expect(await screen.findByText('plugins.syncPending')).toBeVisible();
    await user.keyboard('{Escape}');
    await user.click(screen.getByRole('button', {name:'plugins.registerServer search'}));
    await waitFor(() => expect(mocks.register).toHaveBeenCalledOnce());
    expect(screen.getByText('plugins.syncPending')).toBeVisible();
    mocks.syncJobs.mockRejectedValueOnce(new Error('offline'));
    const retry = screen.getByRole('button', {name:'plugins.retrySync'});
    await user.click(retry);
    expect(await screen.findByText('plugins.syncFailed')).toBeVisible();
    await user.click(retry);
    await waitFor(() => expect(mocks.announce).toHaveBeenCalledWith('plugins.synchronized'));
    expect(mocks.sync).not.toHaveBeenCalled();
  });

  it('recovers the persisted registration when both synchronization and the first refresh fail', async () => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{ id: 'one', name: 'Demo', digest: 'sha' }]);
    const server = { kind: 'mcp', key: 'mcp/search', name: 'search', endpoint: 'https://example.org/mcp' };
    mocks.components.mockResolvedValueOnce([server,{kind:'provider',key:'providers/equipe',name:'Equipe',endpoint:'https://equipe.example'}]).mockRejectedValueOnce(new Error('read')).mockResolvedValueOnce([{ ...server, active: true }]);
    mocks.register.mockRejectedValueOnce(new Error('PLUGIN_MCP_SYNC_PENDING'));
    render(<PluginsPage />);
    (await screen.findByRole('gridcell', { name: /Demo/ })).focus();
    await user.keyboard('{Enter}');
    await user.click(await screen.findByRole('button', { name: 'plugins.registerServer search' }));
    expect(await screen.findByText('plugins.syncPendingStale')).toBeInTheDocument();
    await user.click(await screen.findByRole('button',{name:'plugins.syncLater'}));
    expect(screen.getByRole('button', {name:'plugins.registerProvider Equipe'})).toBeDisabled();
    const retry = screen.getByRole('button', { name: 'plugins.retrySync' });
    mocks.sync.mockRejectedValueOnce(new Error('offline'));
    await user.click(retry);
    await waitFor(() => expect(retry).toBeEnabled());
    expect(screen.getByRole('button', { name: 'plugins.registerServer search' })).toBeDisabled();
    await user.click(retry);
    expect(await screen.findByRole('button', { name: 'plugins.keepServer search' })).toBeInTheDocument();
    expect(mocks.sync).toHaveBeenCalledTimes(2);
    expect(mocks.register).toHaveBeenCalledOnce();
  });

  it('removes the selected revision only after confirmation and refreshes the installed list', async () => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValueOnce([{ id: 'one', name: 'Demo', digest: 'sha', origin: '/selected' }]).mockResolvedValue([]);
    mocks.components.mockResolvedValue([]);
    mocks.confirm.mockResolvedValueOnce(false).mockResolvedValueOnce(true);
    render(<PluginsPage />);
    (await screen.findByRole('gridcell', { name: /Demo/ })).focus();
    await user.keyboard('{Enter}');
    const remove = await screen.findByRole('button', { name: 'plugins.uninstall' });
    await user.click(remove);
    expect(mocks.lifecycle).not.toHaveBeenCalled();
    expect(remove).toHaveFocus();
    expect(mocks.confirm.mock.calls[0][0].message).toContain('/selected');
    await user.click(remove);
    expect(mocks.lifecycle).toHaveBeenCalledWith('one','sha','uninstall');
    expect(await screen.findByText('plugins.empty')).toBeInTheDocument();
  });

  it('shows a failed catalog installation in the active catalog panel', async () => {
    const user = userEvent.setup();
    mocks.repos.mockResolvedValue([{ id: 's', origin: 'folder', revision: 'r', indices: [{ format: 'cursor', name: 'market', entries: [{ name: 'sample' }] }] }]);
    mocks.catalogPreview.mockResolvedValue({ token: 'catalog', name: 'sample', files: [], digest: 's' });
    mocks.install.mockRejectedValueOnce(new Error('failure'));
    render(<PluginsPage />);
    await user.click(await screen.findByRole('tab', { name: 'plugins.catalog' }));
    const cell = await screen.findByRole('gridcell', { name: /sample/ });
    cell.focus();
    await user.keyboard('{Enter}');
    await user.click(await screen.findByRole('button', { name: 'plugins.install' }));
    expect(await screen.findByText('plugins.installError')).toBeVisible();
    expect(screen.getByRole('tab', { name: 'plugins.catalog' })).toHaveAttribute('aria-selected', 'true');
    await waitFor(() => expect(cell).toHaveFocus());
  });

  it('keeps the committed state and the selected cell when the list reload fails', async () => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValueOnce([{ id: 'one', name: 'Demo', digest: 'sha', origin: '/demo' }])
      .mockRejectedValueOnce(new Error('offline'));
    mocks.components.mockResolvedValue([]);
    mocks.confirm.mockResolvedValue(true);
    render(<PluginsPage />);
    const cell = await screen.findByRole('gridcell', { name: /Demo/ });
    cell.focus();
    await user.keyboard('{Enter}');
    await user.click(await screen.findByRole('button', { name: 'plugins.disable' }));
    await screen.findByText('plugins.listError');
    await waitFor(() => expect(cell).toHaveFocus());
    await user.keyboard('{Enter}');
    expect(await screen.findByRole('button', { name: 'plugins.enable' })).toBeEnabled();
  });

  it('mantém os plugins instalados acessíveis quando uma exclusão de dados continua pendente', async () => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{id: 'other', name: 'Outro plugin', digest: 'sha'}]);
    mocks.recoverMCPData.mockRejectedValueOnce(new Error('PLUGIN_MCP_SYNC_PENDING'));
    mocks.sync.mockResolvedValue(undefined);
    render(<PluginsPage />);
    await user.click(await screen.findByRole('button', {name: 'plugins.syncLater'}));
    expect(screen.getByRole('gridcell', {name: /Outro plugin/})).toBeVisible();
    expect(screen.queryByText('plugins.listError')).toBeNull();
    await user.click(screen.getByRole('button', {name: 'plugins.retrySync'}));
    await waitFor(() => expect(screen.queryByText('plugins.syncPending')).toBeNull());
  });

  it('conclui a limpeza adiada ao reabrir a lista de plugins', async () => {
    const user = userEvent.setup();
    mocks.recoverMCPData.mockRejectedValueOnce(new Error('PLUGIN_MCP_SYNC_PENDING'));
    const first = render(<PluginsPage />);
    await user.click(await screen.findByRole('button', {name: 'plugins.syncLater'}));
    first.unmount();
    render(<PluginsPage />);
    await waitFor(() => expect(mocks.recoverMCPData).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(screen.queryByText('plugins.syncPending')).toBeNull());
    expect(screen.queryByRole('button', {name: 'plugins.retrySync'})).toBeNull();
  });

  it('waits for a removal across navigation and retains its sync warning until reconciliation', async () => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValueOnce([{ id: 'one', name: 'Demo', digest: 'sha' }]).mockResolvedValue([]);
    mocks.components.mockResolvedValue([]);
    mocks.confirm.mockResolvedValue(true);
    let fail!: () => void;
    mocks.lifecycle.mockImplementationOnce(() => new Promise((_, reject) => {
      fail = () => reject(new Error('PLUGIN_MCP_SYNC_PENDING'));
    }));
    const first = render(<PluginsPage />);
    (await screen.findByRole('gridcell', { name: /Demo/ })).focus();
    await user.keyboard('{Enter}');
    await user.click(await screen.findByRole('button', { name: 'plugins.uninstall' }));
    first.unmount();
    const second = render(<PluginsPage />);
    expect(mocks.list).toHaveBeenCalledTimes(1);
    await act(async () => fail());
    expect(await screen.findByText('plugins.syncPending')).toBeVisible();
    second.unmount();
    const third = render(<PluginsPage />);
    expect(await screen.findByText('plugins.syncPending')).toBeVisible();
    await user.click(await screen.findByRole('button',{name:'plugins.syncLater'}));
    const retry = screen.getByRole('button', { name: 'plugins.retrySync' });
    await waitFor(() => expect(retry).toBeEnabled());
    let synchronized!: () => void;
    mocks.sync.mockImplementationOnce(() => new Promise<void>(resolve => { synchronized = resolve; }));
    await user.click(retry);
    third.unmount();
    render(<PluginsPage />);
    expect(await screen.findByText('plugins.syncPending')).toBeVisible();
    await act(async () => synchronized());
    await waitFor(() => expect(screen.queryByText('plugins.syncPending')).toBeNull());
  });

  it('completes a pending removal after a later inventory write succeeds', async () => {
    const user = userEvent.setup();
    const plugin = { id: 'one', name: 'Demo', digest: 'sha', origin: '/demo' };
    mocks.list.mockResolvedValueOnce([plugin]).mockResolvedValue([{ ...plugin, disabled: true }]);
    mocks.components.mockResolvedValue([]);
    mocks.confirm.mockResolvedValue(true);
    mocks.lifecycle.mockRejectedValueOnce(new Error('PLUGIN_MCP_SYNC_PENDING'));
    render(<PluginsPage />);
    (await screen.findByRole('gridcell', { name: /Demo/ })).focus();
    await user.keyboard('{Enter}');
    await user.click(await screen.findByRole('button', { name: 'plugins.disable' }));
    await screen.findByText('plugins.syncPending');
    await user.click(await screen.findByRole('button',{name:'plugins.syncLater'}));
    await waitFor(() => expect(screen.getByRole('button', { name: 'plugins.choose' })).toBeEnabled());
    screen.getByRole('gridcell', { name: /Demo/ }).focus();
    await user.keyboard('{Enter}');
    await user.click(await screen.findByRole('button', { name: 'plugins.enable' }));
    await waitFor(() => expect(mocks.sync).toHaveBeenCalledWith('session'));
    await waitFor(() => expect(screen.queryByText('plugins.syncPending')).toBeNull());
  });

  it('closes the preview without installing', async () => {
    const user = userEvent.setup();
    render(<PluginsPage />);
    const choose = await screen.findByRole('button', { name: 'plugins.choose' });
    await waitFor(() => expect(choose).toBeEnabled());
    await user.click(choose);
    await user.click(screen.getByRole('button', { name: 'plugins.folderSource' }));
    await user.click(await screen.findByRole('button', { name: 'common.cancel' }));
    expect(mocks.install).not.toHaveBeenCalled();
    expect(mocks.discard).toHaveBeenCalledWith('reviewed');
    expect(choose).toHaveFocus();
    expect(screen.queryByRole('button', { name: 'plugins.install' })).toBeNull();
  });
  it('requires confirmation for a shared template and submits the reviewed binding', async () => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{id: 'one', name: 'Demo', digest: 'sha'}]);
    mocks.components.mockResolvedValue([{name: 'Release', key: 'tasklists/release', kind: 'tasklistTemplate', reason: 'templateAlreadyAvailable', templateReview: 'review', templateConsumers: ['Other']}]);
    mocks.confirm.mockResolvedValueOnce(false).mockResolvedValueOnce(true);
    render(<PluginsPage />);
    (await screen.findByRole('gridcell', {name:/Demo/})).focus();
    await user.keyboard('{Enter}');
    const button = await screen.findByRole('button', {name:'plugins.createList'});
    await user.click(button);
    expect(mocks.createSharedList).not.toHaveBeenCalled();
    mocks.components.mockRejectedValueOnce(new Error('offline'));
    await user.click(button);
    await waitFor(() => expect(mocks.createSharedList).toHaveBeenCalledWith('one','sha','tasklists/release',expect.any(String),'review'));
    expect(mocks.createList).not.toHaveBeenCalled();
    expect(await screen.findByText('plugins.componentReloadError')).toBeVisible();
    expect(screen.queryByRole('button', {name:'plugins.createList'})).toBeNull();
  });
  it.each([false,true])('restaura o foco após confirmar um modelo compartilhado respeitando navegação durante a espera (%s)', async (moved) => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{id:'one',name:'Demo',digest:'sha'}]);
    mocks.components.mockResolvedValue([{name:'Release',key:'tasklists/release',kind:'tasklistTemplate',reason:'templateAlreadyAvailable',templateReview:'review',templateConsumers:['Other']},{kind:'profile',name:'Writer',key:'profiles/writer',profileDefinition:'{}'}]);
    mocks.confirm.mockImplementationOnce(requestConfirm);
    let finish!: () => void;
    mocks.createSharedList.mockImplementationOnce(() => new Promise<void>(resolve => {finish = resolve;}));
    render(<><PluginsPage /><ConfirmHost /></>);
    (await screen.findByRole('gridcell',{name:/Demo/})).focus();
    await user.keyboard('{Enter}');
    const create = await screen.findByRole('button',{name:'plugins.createList'});
    await user.click(create);
    const dialog = await screen.findByRole('alertdialog');
    await user.click(within(dialog).getByRole('button',{name:/plugins.useSharedTemplate/}));
    await waitFor(() => expect(create).toBeDisabled());
    const next = screen.getByText('plugins.profileSettings');
    if (moved) {
      next.focus();
    } else {
      // O Modal pode receber o foco enquanto o acionador está desabilitado.
      const container = create.closest<HTMLElement>('.modal-content')!;
      container.focus();
      expect(container).toHaveFocus();
    }
    finish();
    await waitFor(() => expect(create).toBeEnabled());
    await waitFor(() => expect(moved ? next : create).toHaveFocus());
  });
  it.each([true,false])('informa a recusa do modelo quando a revisão mudou, recarga=%s', async (reloads) => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{id:'one',name:'Demo',digest:'sha'}]);
    const model = {name:'Release',key:'tasklists/release',kind:'tasklistTemplate'};
    mocks.components.mockResolvedValueOnce([model]);
    if (reloads) mocks.components.mockResolvedValueOnce([{...model,reason:'templateConflict',templateConsumers:['Equipe B']}]);
    else mocks.components.mockRejectedValueOnce(new Error('offline'));
    mocks.createList.mockRejectedValueOnce(new Error('PLUGIN_TEMPLATE_REVIEW_CHANGED'));
    render(<PluginsPage />);
    (await screen.findByRole('gridcell',{name:/Demo/})).focus();
    await user.keyboard('{Enter}');
    await user.click(await screen.findByRole('button',{name:'plugins.createList'}));
    expect(await screen.findByText(reloads ? 'plugins.templateChanged' : 'plugins.templateReviewReloadError')).toBeVisible();
    if (reloads) expect(screen.getByRole('list',{name:'plugins.templateConsumers'})).toHaveTextContent('Equipe B');
    expect(screen.queryByRole('button',{name:'plugins.createList'})).toBeNull();
  });
  it('reuses the request when retrying creation from a task list template', async () => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{id: 'one', name: 'Demo', digest: 'sha'}]);
    mocks.components.mockResolvedValue([{name:'Release',key:'tasklists/release',kind:'tasklistTemplate'}]);
    mocks.createList.mockRejectedValueOnce(new Error('connection')).mockResolvedValueOnce('list-id').mockRejectedValueOnce(new Error('PLUGIN_LIST_CAPACITY'));
    const view = render(<PluginsPage />);
    const cell = await screen.findByRole('gridcell', {name:/Demo/});
    cell.focus();
    await user.keyboard('{Enter}');
    const button = await screen.findByRole('button', {name:'plugins.createList'});
    await user.click(button);
    await screen.findByText('plugins.componentError');
    view.unmount();
    render(<PluginsPage />);
    (await screen.findByRole('gridcell', {name:/Demo/})).focus();
    await user.keyboard('{Enter}');
    const retry = await screen.findByRole('button', {name:'plugins.createList'});
    await user.click(retry);
    await screen.findByText('plugins.createdList');
    expect(mocks.createList.mock.calls[1]).toEqual(mocks.createList.mock.calls[0]);
    expect(mocks.createList.mock.calls[1]).toEqual(['one','sha','tasklists/release',expect.any(String)]);
    await user.click(retry);
    await screen.findByText('plugins.listCapacity');
    expect(screen.queryByText('plugins.createdList')).toBeNull();
    expect(mocks.createList.mock.calls[2][3]).not.toBe(mocks.createList.mock.calls[1][3]);
  });
  it('starts a new list after the previous creation succeeds while the page is unmounted', async () => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{id: 'one', name: 'Demo', digest: 'sha'}]);
    mocks.components.mockResolvedValue([{name: 'Release', key: 'tasklists/release', kind: 'tasklistTemplate'}]);
    let confirmCreation!: (id: string) => void;
    const pending = new Promise<string>(resolve => { confirmCreation = resolve; });
    mocks.createList.mockReturnValueOnce(pending).mockResolvedValueOnce('second-list');
    async function createList() {
      (await screen.findByRole('gridcell', {name: /Demo/})).focus();
      await user.keyboard('{Enter}');
      await user.click(await screen.findByRole('button', {name: 'plugins.createList'}));
    }
    const view = render(<PluginsPage />);
    await createList();
    view.unmount();
    confirmCreation('first-list');
    await pending;
    render(<PluginsPage />);
    await createList();
    await screen.findByText('plugins.createdList');
    const [first, second] = mocks.createList.mock.calls;
    expect(first).toEqual(['one', 'sha', 'tasklists/release', expect.any(String)]);
    expect(second).toEqual(['one', 'sha', 'tasklists/release', expect.any(String)]);
    expect(second[3]).not.toBe(first[3]);
  });
  it('activates only a valid packaged profile', async () => {
    mocks.list.mockResolvedValue([{id: 'one', name: 'Demo', digest: 'sha'}]);
    mocks.components.mockResolvedValue([
      {name: 'Writer', key: 'profiles/writer', kind: 'profile'},
      {name: 'broken', key: 'profiles/broken', kind: 'profile', reason: 'invalidProfile'},
    ]);
    const user = userEvent.setup();
    render(<PluginsPage />);
    const cell = await screen.findByRole('gridcell', {name: /Demo/});
    cell.focus();
    await user.keyboard('{Enter}');
    const activate = await screen.findByRole('button', {name: 'plugins.activate'});
    expect(screen.getByText('plugins.invalidProfile')).toBeVisible();
    await user.click(activate);
    expect(mocks.profile).toHaveBeenCalledWith('one', 'sha', 'profiles/writer', true);
  });

  it('shows the requested job tool and triggers without running or enabling it', async () => {
    mocks.preview.mockResolvedValue({token:'reviewed', name:'kit', digest:'sha', files:[], diagnostics:[], components:[
      {kind:'job', key:'jobs/reminder', name:'Reminder', tool:'notify', jobTriggers:[{type:'interval', every:'45m'}, {type:'cron', expression:'TZ=UTC 0 9 * * *'}, {type:'event', listen:'job.finished', every:'ignored', when:'ready'}], jobMaxRunsPerHour:4},
    ]});
    const user=userEvent.setup();
    render(<PluginsPage />);
    const choose=await screen.findByRole('button', {name:'plugins.choose'});
    await waitFor(()=>expect(choose).toBeEnabled());
    await user.click(choose);
    await user.click(screen.getByRole('button', { name: 'plugins.folderSource' }));
    await screen.findByText(/Reminder/);
    expect(screen.getByText(/plugins.jobTrigger.event job.finished ready/)).toBeVisible();
    expect(screen.queryByText(/ignored/)).toBeNull();
    expect(screen.getByText(/plugins.jobTool/)).toBeVisible();
    expect(screen.getByText(/plugins.jobTrigger.interval 45m/)).toBeVisible();
    expect(screen.getByText(/plugins.jobTrigger.cron TZ=UTC 0 9/)).toBeVisible();
    expect(screen.getByText(/plugins.jobRate 4/)).toBeVisible();
    expect(screen.queryByRole('button', {name:'plugins.activate'})).toBeNull();
  });

  it.each(['PIPELINE_UNAVAILABLE','TOOL_AMBIGUOUS','TOOL_UNAVAILABLE'])('identifica a dependência de preparação %s', async reason => {
    mocks.list.mockResolvedValue([{id:'one', name:'Demo', digest:'sha'}]);
    mocks.components.mockResolvedValue([{kind:'job', key:'jobs/watch', name:'Watch', tool:'notify'}]);
    mocks.prepareJob.mockRejectedValueOnce(new Error('PLUGIN_JOB_' + reason + ': nightly'));
    const user=userEvent.setup();
    render(<PluginsPage />);
    (await screen.findByRole('gridcell', {name:/Demo/})).focus();
    await user.keyboard('{Enter}');
    await user.click(await screen.findByRole('button', {name:'plugins.prepareJob'}));
    expect(await screen.findByText(new RegExp('plugins.jobDependency.' + reason))).toBeVisible();
  });

  it.each([false, true])('exige confirmação própria para manter o agendamento (%s)', async accept => {
    mocks.list.mockResolvedValue([{id:'one', name:'Demo', digest:'sha'}]);
    mocks.components.mockResolvedValue([{kind:'job', key:'jobs/watch', name:'Watch', active:true, slug:'watch', sharedJobId:'same-job'}]);
    mocks.confirm.mockResolvedValueOnce(accept);
    const user = userEvent.setup();
    render(<MemoryRouter><PluginsPage /></MemoryRouter>);
    (await screen.findByRole('gridcell', {name:/Demo/})).focus();
    await user.keyboard('{Enter}');
    await user.click(await screen.findByRole('button', {name:'plugins.allowJobContinuation'}));
    expect(mocks.confirm).toHaveBeenCalledOnce();
    if (accept) expect(mocks.continuation).toHaveBeenCalledWith('one', 'sha', 'jobs/watch', 'same-job', true);
    else expect(mocks.continuation).not.toHaveBeenCalled();
  });

  it('devolve o foco ao acionador após gravar a continuidade', async () => {
    mocks.list.mockResolvedValue([{id:'one', name:'Demo', digest:'sha'}]);
    mocks.components.mockResolvedValue([{kind:'job', key:'jobs/watch', name:'Watch', active:true, slug:'watch', sharedJobId:'same-job'}]);
    mocks.confirm.mockImplementationOnce(requestConfirm);
    let finish!: () => void;
    mocks.continuation.mockImplementationOnce(() => new Promise<void>(resolve => {finish = resolve;}));
    const user = userEvent.setup();
    render(<MemoryRouter><PluginsPage /><ConfirmHost /></MemoryRouter>);
    (await screen.findByRole('gridcell', {name:/Demo/})).focus();
    await user.keyboard('{Enter}');
    const opener = await screen.findByRole('button', {name:'plugins.allowJobContinuation'});
    await user.click(opener);
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', {name:/plugins.allowJobContinuation/}));
    await waitFor(() => expect(opener).toBeDisabled());
    opener.closest<HTMLElement>('.modal-content')!.focus();
    finish();
    await waitFor(() => expect(opener).toHaveFocus());
  });

  it('prepares a disabled job only after a user action in installed details', async () => {
    mocks.list.mockResolvedValue([{id:'one',name:'Demo',digest:'sha'}]);
    mocks.components.mockResolvedValue([{kind:'job', key:'jobs/watch', name:'Watch', tool:'notify'}]);
    const user=userEvent.setup();
    render(<PluginsPage />);
    const cell=await screen.findByRole('gridcell', {name:/Demo/});
    cell.focus();
    await user.keyboard('{Enter}');
    expect(mocks.prepareJob).not.toHaveBeenCalled();
    await user.click(await screen.findByRole('button', {name:'plugins.prepareJob'}));
    expect(mocks.prepareJob).toHaveBeenCalledWith('one','sha','jobs/watch');
  });

  it('reports a supported template in preview before installation', async () => {
    mocks.preview.mockResolvedValue({token:'reviewed',name:'planner',digest:'sha',files:[],diagnostics:[],components:[{kind:'tasklistTemplate',key:'tasklists/release',name:'Release'}]});
    const user = userEvent.setup();
    render(<PluginsPage />);
    const choose = await screen.findByRole('button', {name:'plugins.choose'});
    await waitFor(() => expect(choose).toBeEnabled());
    await user.click(choose);
    await user.click(screen.getByRole('button', { name: 'plugins.folderSource' }));
    await screen.findByText(/plugins.tasklistTemplate/);
    expect(screen.queryByText('plugins.unavailable')).toBeNull();
  });

  it.each(['open', 'pending', 'installing'])('discards only an abandoned preview on unmount (%s)', async phase => {
    const user = userEvent.setup();
    const result = { token: 'old-page', name: 'demo', digest: 'new', files: [], diagnostics: [] };
    let finishPreview!: (value: typeof result) => void;
    mocks.preview.mockImplementationOnce(() => new Promise(resolve => { finishPreview = resolve; }));
    let finishInstall!: () => void;
    if (phase === 'installing') mocks.install.mockImplementationOnce(() => new Promise<void>(resolve => { finishInstall = resolve; }));
    const { unmount } = render(<PluginsPage />);
    const choose = await screen.findByRole('button', { name: 'plugins.choose' });
    await waitFor(() => expect(choose).toBeEnabled());
    await user.click(choose);
    await user.click(screen.getByRole('button', { name: 'plugins.folderSource' }));
    if (phase !== 'pending') await act(async () => finishPreview(result));
    if (phase === 'installing') await user.click(await screen.findByRole('button', { name: 'plugins.install' }));
    const listsBeforeUnmount = mocks.list.mock.calls.length;
    if (phase === 'installing') expect(mocks.install).toHaveBeenCalledWith('old-page');
    unmount();
    if (phase === 'pending') await act(async () => finishPreview(result));
    if (phase === 'installing') {
      mocks.list.mockResolvedValueOnce([{ id: 'installed', name: 'done', version: '1', origin: 'local' }]);
      render(<PluginsPage />);
      expect(mocks.list).toHaveBeenCalledTimes(listsBeforeUnmount);
      await act(async () => finishInstall());
      expect(await screen.findByText('done')).toBeInTheDocument();
      expect(mocks.discard).not.toHaveBeenCalled();
    } else {
      expect(mocks.discard.mock.calls).toEqual([['old-page']]);
      expect(mocks.install).not.toHaveBeenCalled();
    }
  });

  it.each([['preToolUse', 'plugins.hookConsent'], ['postToolUse', 'plugins.postHookConsent']])('guarda a decisão de %s para a revisão e o workspace mostrados após confirmação', async (event, consent) => {
    const old = useWorkspaceStore.getState().workspace;
    useWorkspaceStore.setState({workspace:{id:'w',name:'Projeto',activeTabId:'',tabs:[]}});
    try {
      mocks.list.mockResolvedValue([{id:'one',name:'Demo',digest:'sha'}]);
      mocks.components.mockResolvedValue([{kind:'hook',name:event,key:`hooks/hooks.json#${event}`,hookScript:'hooks/check.ps1',hookGeneration:'3'}]);
      const user = userEvent.setup();
      render(<PluginsPage />);
      (await screen.findByRole('gridcell', {name:/Demo/})).focus();
      await user.keyboard('{Enter}');
      await user.click(await screen.findByRole('button',{name:'plugins.hookPermission'}));
      const dialog = await screen.findByRole('alertdialog');
      expect(within(dialog).getByText(consent)).toBeVisible();
      expect(mocks.hook).not.toHaveBeenCalled();
      mocks.hook.mockRejectedValueOnce(new Error('indisponível')).mockResolvedValueOnce(undefined);
      await user.click(within(dialog).getByRole('button',{name:'plugins.hookHere'}));
      expect(mocks.hook).toHaveBeenCalledWith('one','sha',`hooks/hooks.json#${event}`,'3','session','w','workspace');
      expect(await screen.findByText('plugins.hookSaveFailed')).toBeVisible();
      await user.click(screen.getByRole('button',{name:'plugins.hookPermission'}));
      await user.click(within(await screen.findByRole('alertdialog')).getByRole('button',{name:'plugins.hookHere'}));
      await waitFor(() => expect(mocks.announce).toHaveBeenCalledWith('plugins.hookSaved'));
      expect(screen.queryByText('plugins.hookSaveFailed')).not.toBeInTheDocument();
    } finally { useWorkspaceStore.setState({workspace:old}); }
  });

  it.each([true, false])('explica o hook Codex e respeita a decisão de uso na prévia (%s)', async use => {
    const previous = useWorkspaceStore.getState().workspace;
    onTestFinished(() => useWorkspaceStore.setState({workspace: previous}));
    useWorkspaceStore.setState({workspace: {id: 'w', name: 'Projeto', activeTabId: '', tabs: []}});
    mocks.preview.mockResolvedValueOnce({
      token: 'revisado', name: 'demo', digest: 'sha', hookWorkspace: 'w', files: [],
      components: [{kind: 'hook', name: 'PreToolUse', key: 'pre', hookScript: 'hooks/check.ps1'}],
    });
    const user = userEvent.setup();
    render(<PluginsPage />);
    await user.click(await screen.findByRole('button', {name: 'plugins.choose'}));
    await user.click(screen.getByRole('button', {name: 'plugins.folderSource'}));
    const item = (await screen.findByText('hooks/check.ps1')).closest('li')!;
    expect(within(item).getByText(/plugins.hookConsent.*plugins.hookRewriteConsent/)).toBeVisible();
    expect(mocks.hook).not.toHaveBeenCalled();
    act(() => useWorkspaceStore.setState({workspace: {id: 'outro', name: 'Outro', activeTabId: '', tabs: []}}));
    expect(screen.getByRole('button', {name: 'plugins.installForUse'})).toBeDisabled();
    act(() => useWorkspaceStore.setState({workspace: {id: 'w', name: 'Projeto', activeTabId: '', tabs: []}}));
    expect(mocks.installForUse).not.toHaveBeenCalled();
    mocks.installForUse.mockResolvedValue({pending: {}});
    await user.click(screen.getByRole('button', {name: use ? 'plugins.installForUse' : 'plugins.onlyInstall'}));
    if (use) {
      await waitFor(() => expect(mocks.installForUse).toHaveBeenCalledWith('revisado', [], 'w'));
      expect(mocks.install).not.toHaveBeenCalled();
    } else {
      await waitFor(() => expect(mocks.install).toHaveBeenCalledWith('revisado'));
      expect(mocks.installForUse).not.toHaveBeenCalled();
    }
  });

  it('orienta a reabrir a prévia quando o workspace muda durante a confirmação', async () => {
    const previous = useWorkspaceStore.getState().workspace;
    onTestFinished(() => useWorkspaceStore.setState({workspace: previous}));
    useWorkspaceStore.setState({workspace: {id: 'w', name: 'Projeto', activeTabId: '', tabs: []}});
    mocks.preview.mockResolvedValueOnce({token: 'token', name: 'demo', digest: 'sha', hookWorkspace: 'w', files: [],
      components: [{kind: 'hook', name: 'PreToolUse', key: 'pre', hookScript: 'pre.ps1'}]});
    mocks.installForUse.mockRejectedValueOnce(new Error('PLUGIN_HOOK_WORKSPACE_CHANGED'));
    const user = userEvent.setup();
    render(<PluginsPage />);
    await user.click(await screen.findByRole('button', {name: 'plugins.choose'}));
    await user.click(screen.getByRole('button', {name: 'plugins.folderSource'}));
    await user.click(await screen.findByRole('button', {name: 'plugins.installForUse'}));
    expect(await screen.findByText('plugins.hookWorkspaceChanged')).toBeVisible();
  });

  it('permite habilitar apenas os jobs de um pacote com hook sem workspace', async () => {
    const user = userEvent.setup();
    mocks.preview.mockResolvedValueOnce({token: 'mixed', name: 'demo', digest: 'sha', files: [], jobChoices: ['jobs/a'], components: [
      {kind: 'job', name: 'agenda', key: 'jobs/a'},
      {kind: 'hook', name: 'PreToolUse', key: 'pre', hookScript: 'pre.ps1'},
    ]});
    mocks.installJobs.mockResolvedValueOnce({pending: {}});
    render(<PluginsPage />);
    await user.click(await screen.findByRole('button', {name: 'plugins.choose'}));
    await user.click(screen.getByRole('button', {name: 'plugins.folderSource'}));
    expect(await screen.findByRole('button', {name: 'plugins.installForUse'})).toBeDisabled();
    await user.click(screen.getByRole('button', {name: 'plugins.onlyEnableJobs'}));
    await waitFor(() => expect(mocks.installJobs).toHaveBeenCalledWith('mixed', [], true));
    expect(mocks.installForUse).not.toHaveBeenCalled();
  });

  it.each(['hookExecutionPending', 'requiredHookUnavailable'])('describes %s in the passive hook preview', async (reason) => {
    const user = userEvent.setup();
    mocks.preview.mockResolvedValueOnce({token: 'hooks', name: 'demo', digest: 'new', files: [], components: [
      {key: 'hooks/hooks.json#PreToolUse', entry: 'hooks/hooks.json', name: 'PreToolUse', kind: 'hook', reason},
    ]});
    render(<PluginsPage />);
    await user.click(await screen.findByRole('button', {name: 'plugins.choose'}));
    await user.click(screen.getByRole('button', {name: 'plugins.folderSource'}));
    const item = (await screen.findByText(/PreToolUse.*plugins.hook/)).closest('li')!;
    expect(within(item).getByText(`plugins.${reason}`)).toBeVisible();
    expect(within(item).queryByRole('button')).toBeNull();
  });

  it('identifies a Claude agent file and explains its availability in the preview', async () => {
    const user = userEvent.setup();
    mocks.preview.mockResolvedValueOnce({token: 'agent', name: 'demo', digest: 'new', files: [], components: [
      {key: 'agents/backend/reviewer.md', entry: 'agents/backend/reviewer.md', name: 'backend/reviewer.md', kind: 'agent', reason: 'agentConfiguration'},
    ]});
    render(<PluginsPage />);
    await user.click(await screen.findByRole('button', {name: 'plugins.choose'}));
    await user.click(screen.getByRole('button', {name: 'plugins.folderSource'}));
    expect(await screen.findByText(/backend\/reviewer\.md.*plugins\.agent/)).toBeVisible();
    expect(screen.getByText('plugins.agentConfiguration')).toBeVisible();
  });
  it('offers activation only for the available skill in the installed components', async () => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{id: 'one', name: 'Demo', digest: 'sha'}]);
    mocks.components.mockResolvedValue([
      {key: 'agents/reviewer.md', entry: 'agents/reviewer.md', name: 'reviewer.md', kind: 'agent', reason: 'agentConfiguration'},
      {key: 'skills/notes', name: 'Notes', kind: 'skill'},
    ]);
    render(<PluginsPage />);
    (await screen.findByRole('gridcell', {name: /Demo/})).focus();
    await user.keyboard('{Enter}');
    const agent = (await screen.findByText('reviewer.md')).closest('li')!;
    expect(within(agent).getByText('plugins.agentConfiguration')).toBeVisible();
    expect(within(agent).queryByRole('button')).toBeNull();
    const skill = screen.getByText('Notes').closest('li')!;
    expect(within(skill).getByRole('button', {name: 'plugins.activate'})).toBeEnabled();
  });
  it('permite revogar um agente ativo que passou a exigir um recurso indisponível', async () => {
    const user = userEvent.setup();
    mocks.list.mockResolvedValue([{id: 'one', name: 'Demo', digest: 'sha'}]);
    const agent = {key: 'agents/reviewer.md', name: 'Revisor', kind: 'agent', reason: 'agentConfiguration'};
    mocks.components.mockResolvedValueOnce([{...agent, active: true}]).mockResolvedValue([{...agent, active: false}]);
    render(<PluginsPage />);
    (await screen.findByRole('gridcell', {name: /Demo/})).focus();
    await user.keyboard('{Enter}');
    const item = (await screen.findByText('Revisor')).closest('li')!;
    expect(within(item).getByText('plugins.agentConfiguration')).toBeVisible();
    await user.click(within(item).getByRole('button', {name: 'plugins.deactivate'}));
    expect(mocks.agent).toHaveBeenCalledWith('one', 'sha', 'agents/reviewer.md', false);
    await waitFor(() => expect(screen.getByRole('heading', {name: 'plugins.components'})).toHaveFocus());
    expect(within(item).queryByRole('button')).toBeNull();
  });
  it('shows the declared tools and activates a supported agent from the inspected revision', async () => {
    const user = userEvent.setup();
    const agent = {key: 'agents/check.md', name: 'Revisor', kind: 'agent', agentInstructions: 'Leia o arquivo.', agentTools: []};
    mocks.list.mockResolvedValue([{id: 'one', name: 'Demo', digest: 'sha'}]);
    mocks.components.mockResolvedValue([agent]);
    render(<PluginsPage />);
    (await screen.findByRole('gridcell', {name: /Demo/})).focus();
    await user.keyboard('{Enter}');
    const item = (await screen.findByText('Revisor')).closest('li')!;
    expect(within(item).getByText('plugins.agentNoTools')).toBeVisible();
    await user.click(within(item).getByText('plugins.agentInstructions'));
    expect(within(item).getByText('Leia o arquivo.')).toBeVisible();
    await user.click(within(item).getByRole('button', {name: 'plugins.activate'}));
    expect(mocks.agent).toHaveBeenCalledWith('one', 'sha', agent.key, true);
  });

  it('clears a discard error after installation and explains distinct manifest warnings', async () => {
    const user = userEvent.setup();
    mocks.preview.mockResolvedValueOnce({ token: 'warning', name: 'demo', digest: 'new', files: [], diagnostics: ['unknown manifest field: other', 'invalid extensions object', 'invalid agents declaration'] });
    mocks.discard.mockRejectedValueOnce(new Error('offline'));
    render(<PluginsPage />);
    const choose = await screen.findByRole('button', { name: 'plugins.choose' });
    await waitFor(() => expect(choose).toBeEnabled());
    await user.click(choose);
    await user.click(screen.getByRole('button', { name: 'plugins.folderSource' }));
    await user.click(await screen.findByText('plugins.warnings'));
    expect(screen.getByText('plugins.unknownField')).toBeVisible();
    expect(screen.getByText('plugins.invalidExtensions')).toBeVisible();
    expect(screen.getByText('plugins.invalidAgentPaths')).toBeVisible();
    await user.click(screen.getByRole('button', {name:'common.cancel'}));
    expect(await screen.findByText('plugins.discardError')).toBeVisible();
    await waitFor(async () => {
      await user.click(screen.getByRole('button', {name:'plugins.install'}));
      expect(mocks.install).toHaveBeenCalledTimes(1);
    }, {timeout: 2500});
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    expect(screen.queryByText('plugins.discardError')).toBeNull();
  });

  it('keeps list failures distinct from an empty inventory after cancelling the picker', async () => {
    mocks.list.mockRejectedValue(new Error('offline'));
    mocks.preview.mockResolvedValueOnce(null);
    const user = userEvent.setup();
    render(<PluginsPage />);
    await screen.findByText('plugins.listError');
    await user.click(screen.getByRole('button', { name: 'plugins.choose' }));
    await user.click(screen.getByRole('button', { name: 'plugins.folderSource' }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'plugins.choose' })).toBeEnabled());
    expect(screen.getByText('plugins.listError')).toBeVisible();
    expect(screen.queryByText('plugins.empty')).toBeNull();
  });

  it.each([
    ['offline', 'plugins.installError'],
    ['PLUGIN_REPOSITORY_ARCHIVE_CHANGED', 'plugins.archiveChanged'],
    ['PLUGIN_MCP_SYNC_PENDING', 'plugins.syncPending'],
  ])('reports %s to a new page that waited for the installation', async (cause, message) => {
    const user = userEvent.setup();
    let fail!: () => void;
    mocks.install.mockImplementationOnce(() => new Promise((_, reject) => { fail = () => reject(new Error(cause)); }));
    const { unmount } = render(<PluginsPage />);
    const choose = screen.getByRole('button', { name: 'plugins.choose' });
    await waitFor(() => expect(choose).toBeEnabled());
    await user.click(choose);
    await user.click(screen.getByRole('button', { name: 'plugins.folderSource' }));
    await user.click(await screen.findByRole('button', { name: 'plugins.install' }));
    unmount();
    render(<PluginsPage />);
    await act(async () => fail());
    expect(await screen.findByText(message)).toBeVisible();
    if (cause === 'PLUGIN_MCP_SYNC_PENDING') {
      await user.click(await screen.findByRole('button',{name:'plugins.syncLater'}));
      expect(screen.getByRole('button', { name: 'plugins.retrySync' })).toBeEnabled();
    }
    expect(screen.getByRole('button', { name: 'plugins.choose' })).toBeEnabled();
  });
});
