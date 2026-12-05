import { act, render, screen, within, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { createInstance } from 'i18next';
import { I18nextProvider } from 'react-i18next';
import ptBR from '../locales/pt-BR';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi, onTestFinished } from 'vitest';
import { database } from '@wailsjs/go/models';
import { useAuthStore } from '../store/authStore';
import { useWorkspaceStore } from '../store/workspaceStore';
import { capturePagePresentationTarget } from '../lib/commandPagePresentation';
import { createLocalCommandKeyboard, type LocalCommandKeyboardMap } from '../lib/commandLocalKeyboard';
import wire from '../lib/__fixtures__/commandKeyboardMap.json';
import { useConfirmStore } from '../store/confirmStore';
import { SetContextRuleActive } from '@wailsjs/go/wailsapi/Settings';
import i18n from '../lib/i18n';
import ContextRulesPage from './ContextRulesPage';

const list = vi.hoisted(() => vi.fn());
vi.mock('@wailsjs/go/wailsapi/Settings', () => ({
  ListContextRules: list,
  SaveContextRule: vi.fn(),
  DeleteContextRule: vi.fn(),
  SetContextRuleActive: vi.fn(),
}));

describe('Regras de contexto', () => {
  beforeEach(() => {
    const auth = useAuthStore.getState();
    onTestFinished(() => useAuthStore.setState(auth, true));
    useAuthStore.setState({
      isAuthenticated: true,
      user: { userId: 'u', sessionId: 's' } as NonNullable<ReturnType<typeof useAuthStore.getState>['user']>,
    });
    list.mockResolvedValue({
      project: 'projeto',
      partial: false,
      rules: [
        database.ContextRule.createFrom({
          id: 'plugin:a:rules/ui.mdc',
          origin: 'plugin',
          source: 'a',
          sourceLabel: 'Equipe A',
          name: 'rules/ui.mdc',
          patterns: ['src/**'],
          instructions: 'Use **componentes nativos**.',
          disabled: true,
        }),
        database.ContextRule.createFrom({
          id: 'plugin:b:rules/ui.mdc',
          origin: 'plugin',
          source: 'b',
          sourceLabel: 'Equipe B',
          name: 'rules/ui.mdc',
          patterns: ['src/**'],
          instructions: 'Outras instruções',
          disabled: false,
        }),
      ],
    });
  });
  it('identifica na grade uma regra permanente do projeto', async () => {
    list.mockResolvedValueOnce({ project: 'projeto', partial: false, rules: [
      database.ContextRule.createFrom({id:'file:permanente', origin:'repository', name:'permanente.mdc',
        patterns:null,instructions:'Convenção do projeto.',disabled:false}),
    ] });
    render(<MemoryRouter initialEntries={['/settings/context-rules']}><ContextRulesPage /></MemoryRouter>);
    expect(await screen.findByRole('gridcell', {name: i18n.t('contextRules.allProjectTurns')})).toBeVisible();
  });

  it('distingue regras homônimas do mesmo pacote pela entrada', async () => {
    const entries = ['rules/a.mdc','rules/b.mdc'];
    list.mockResolvedValue({project:'',partial:false,rules:entries.map(entry=>database.ContextRule.createFrom({
      id:'plugin:a:'+entry,source:'a',origin:'plugin',name:entry,displayName:'Revisão',patterns:['**/*.md'],
      instructions:'Revisar '+entry,disabled:true,
    }))});
    const workspace = useWorkspaceStore.getState().workspace;
    const focus = vi.spyOn(document, 'hasFocus').mockReturnValue(true);
    useWorkspaceStore.setState({workspace:{id:'ws',name:'Workspace',activeTabId:'t',tabs:[]}});
    onTestFinished(() => {
      useConfirmStore.getState().cancel();
      vi.mocked(SetContextRuleActive).mockClear();
      focus.mockRestore();
      useWorkspaceStore.setState({workspace});
    });
    const locale = createInstance();
    await locale.init({
      lng: 'pt-BR',
      resources: { 'pt-BR': ptBR },
      interpolation: { escapeValue: false },
    });
    const route='/settings/context-rules';
    render(<I18nextProvider i18n={locale}><MemoryRouter initialEntries={[route]}><ContextRulesPage/></MemoryRouter></I18nextProvider>);
    for (const entry of entries) {
      const name = 'Revisão ('+entry+')';
      const cell = await screen.findByRole('gridcell',{name});
      await userEvent.setup().click(cell);
      const command = 'context_rules.state.open';
      act(() => {expect(capturePagePresentationTarget(() => route,command)?.open(command)).toBe(true);});
      expect(useConfirmStore.getState().active?.message).toContain(name);
      await act(async () => useConfirmStore.getState().confirm());
      expect(SetContextRuleActive).toHaveBeenLastCalledWith('', 'plugin:a:'+entry, '',true);
    }
  });

  it('abre a criação pelo mapa de comandos e recusa uma segunda abertura sobre o formulário', async () => {
    const workspace = useWorkspaceStore.getState().workspace;
    const focus = vi.spyOn(document, 'hasFocus').mockReturnValue(true);
    useWorkspaceStore.setState({ workspace: { id: 'ws', name: 'Workspace', activeTabId: 't', tabs: [] } });
    const pathname = '/settings/context-rules';
    const keyboard = createLocalCommandKeyboard({
      target: window,
      loadMap: async () => structuredClone(wire) as unknown as LocalCommandKeyboardMap,
      blocked: () => false,
      readContext: () => ({
        surfaceType: 'context-rules',
        surfaceId: 'rules',
        appPage: 'settings',
        isCurrent: () => true,
      }),
      onDown: async ({ commandId }) => {
        capturePagePresentationTarget(() => pathname, commandId)?.open(commandId);
      },
      onUp: async () => {},
      reset: async () => {},
    });
    onTestFinished(() => {
      keyboard.dispose();
      focus.mockRestore();
      useWorkspaceStore.setState({ workspace });
    });
    await keyboard.refresh();
    const user = userEvent.setup();
    render(
      <MemoryRouter initialEntries={[pathname]}>
        <ContextRulesPage />
      </MemoryRouter>
    );
    const cells = await screen.findAllByRole('gridcell', { name: /rules\/ui\.mdc/ });
    cells[0].focus();
    await user.keyboard('{Control>}n{/Control}');
    expect(await screen.findByRole('dialog')).toBeVisible();
    expect(capturePagePresentationTarget(() => pathname, 'context_rules.create.open')).toBeUndefined();
  });
  it.each(['desmontagem', 'outra sessão'])('descarta confirmação pendente após %s', async (reason) => {
    const workspace = useWorkspaceStore.getState().workspace;
    const focus = vi.spyOn(document, 'hasFocus').mockReturnValue(true);
    useWorkspaceStore.setState({ workspace: { id: 'ws', name: 'Workspace', activeTabId: 't', tabs: [] } });
    onTestFinished(() => {
      useConfirmStore.getState().cancel();
      focus.mockRestore();
      useWorkspaceStore.setState({ workspace });
    });
    const pathname = '/settings/context-rules';
    const { unmount } = render(
      <MemoryRouter initialEntries={[pathname + '?plugin=a']}>
        <ContextRulesPage />
      </MemoryRouter>
    );
    const cell = await screen.findByRole('gridcell', { name: /rules\/ui.mdc/ });
    await userEvent.setup().click(cell);
    const command = 'context_rules.state.open';
    act(() => {
      expect(capturePagePresentationTarget(() => pathname, command)?.open(command)).toBe(true);
    });
    expect(useConfirmStore.getState().active).toBeTruthy();
    if (reason === 'desmontagem') unmount();
    else act(() => useAuthStore.setState({ user: { userId: 'other', sessionId: 'next', role: 'user' } }));
    expect(useConfirmStore.getState().active).toBeNull();
    await act(async () => useConfirmStore.getState().confirm());
    expect(SetContextRuleActive).not.toHaveBeenCalled();
  });
  it('filtra a origem, expõe seu nome na grade e lê a definição externa sem editá-la', async () => {
    const user = userEvent.setup();
    render(
      <MemoryRouter initialEntries={['/settings/context-rules?plugin=a']}>
        <ContextRulesPage />
      </MemoryRouter>
    );
    const grid = await screen.findByRole('grid');
    const cell = await within(grid).findByRole('gridcell', { name: /rules\/ui.mdc/ });
    expect(within(grid).getByText(/Equipe A/)).toBeInTheDocument();
    expect(within(grid).queryByText(/Equipe B/)).not.toBeInTheDocument();
    cell.focus();
    await user.keyboard('{Enter}');
    const documentRegion = await screen.findByRole('document');
    expect(within(documentRegion).getByText('componentes nativos')).toBeInTheDocument();
    expect(within(documentRegion).queryByRole('textbox')).not.toBeInTheDocument();
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('document')).not.toBeInTheDocument());
  });
});
