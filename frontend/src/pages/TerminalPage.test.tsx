import type { ReactNode, Ref } from 'react';
import { describe, expect, it, vi, afterEach, beforeEach } from 'vitest';
import { act, createEvent, fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import { WorkspacePanelProvider } from '../components/workspace/WorkspacePanelContext';
import ptBR from '../locales/pt-BR';
import type { WorkspaceTab } from '../store/workspaceStore';
import {
  canFocusWorkspacePanelImmediately,
  getWorkspacePanelImmediateFocusHandler,
  requestWorkspacePanelFocus,
} from '../components/workspace/workspacePanelFocusRegistry';
import { capturePagePresentationTarget } from '../lib/commandPagePresentation';
import {
  TERMINAL_OPERATION_EVENT,
  TERMINAL_SESSION_CREATE_COMMAND,
  TERMINAL_SESSION_CLOSE_COMMAND,
} from '../lib/commandTerminalOperation';

const storeMocks = vi.hoisted(() => ({
  loadSessions: vi.fn(),
  createSession: vi.fn(),
  closeSession: vi.fn(),
  sendInput: vi.fn(),
  setupEventListeners: vi.fn(() => () => {}),
}));

const terminalPageMocks = vi.hoisted(() => ({
  registeredAdapter: null as unknown,
  surfaceGetter: null as (() => unknown) | null,
  modalOpen: false,
}));

const workspaceMocks = vi.hoisted(() => ({
  updateTab: vi.fn(),
  workspace: {
    id: 'workspace-1',
    activeTabId: 'terminal-tab',
    tabs: [{ id: 'terminal-tab', type: 'terminal', state: { sessionId: 'term-1' } }],
  },
}));

const storeState = vi.hoisted(() => ({
  sessions: [{ id: 'term-1', name: 'Terminal 1', cwd: '/tmp', state: 'running', shell: 'sh' }],
  historyBySession: { 'term-1': [] as Array<{ id: string; command: string; output: string; exitCode?: number; source?: string }> },
  isLoadingSessions: false,
  sessionListFailed: false,
  loadingHistoryBySession: {},
  loadSessions: storeMocks.loadSessions,
  createSession: storeMocks.createSession,
  closeSession: storeMocks.closeSession,
  sendInput: storeMocks.sendInput,
  setupEventListeners: storeMocks.setupEventListeners,
  }));

vi.mock('react-i18next', () => ({
  initReactI18next: { type: '3rdParty', init: () => {} },
  useTranslation: () => ({
    t: (key: string) =>
      ({
        'terminal.pageTitle': 'Terminal',
        'terminal.chatModal.truncatedHistory': ptBR.translation.terminal.chatModal.truncatedHistory,
        'terminal.chatModal.blankInput': ptBR.translation.terminal.chatModal.blankInput,
        'terminal.entry.sessionOutput': ptBR.translation.terminal.entry.sessionOutput,
        'terminal.buttons.stop': 'Parar',
        'terminal.buttons.new': 'Novo',
        'terminal.buttons.terminate': 'Encerrar terminal',
        'terminal.placeholders.unbound': ptBR.translation.terminal.placeholders.unbound,
        'terminal.placeholders.unavailable': ptBR.translation.terminal.placeholders.unavailable,
        'terminal.placeholders.loading': ptBR.translation.terminal.placeholders.loading,
        'terminal.placeholders.ended': ptBR.translation.terminal.placeholders.ended,
        'terminal.placeholders.command': 'Digite um comando',
        'terminal.aria.toolbar': 'Barra de ferramentas do terminal',
        'chat.messageLabel': 'chat-input',
      } as Record<string, string>)[key] ?? key,
  }),
}));

vi.mock('../store/terminalStore', () => ({
  useTerminalStore: Object.assign(() => storeState, {
    getState: () => storeState,
    subscribe: () => () => {},
  }),
}));

vi.mock('../components/terminal/TerminalTabs', () => ({
  TerminalTabs: () => <div>Tabs</div>,
}));

vi.mock('../components/terminal/TerminalHistory', async () => {
  const React = await import('react');
  return {
    TerminalHistory: React.forwardRef<HTMLDivElement, { entries?: Array<{ id: string }> }>((props, ref) => (
      <div ref={ref}>
        {(props.entries ?? []).map((entry) => (
          <div key={entry.id} className="terminal-node" tabIndex={0}>History</div>
        ))}
      </div>
    )),
  };
});

vi.mock('../components/pickers/ProfilePicker', () => ({
  ProfilePicker: ({ value }: { value?: string }) => <span data-testid="profile-picker">{value ?? 'default'}</span>,
}));

vi.mock('../components/ui/Modal', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../components/ui/Modal')>();
  return {
    ...actual,
    isModalOpen: () => terminalPageMocks.modalOpen,
  };
});

vi.mock('@wailsjs/runtime/runtime', () => ({
  EventsOn: vi.fn(() => () => {}),
  EventsOff: vi.fn(),
}));

vi.mock('../store/workspaceStore', () => ({
  useWorkspaceStore: Object.assign(
    (selector: (state: Record<string, unknown>) => unknown) => selector({
      workspace: workspaceMocks.workspace,
      getActiveTab: () => undefined,
      updateTab: workspaceMocks.updateTab,
    }),
    { getState: () => ({ workspace: workspaceMocks.workspace, getActiveTab: () => undefined, updateTab: workspaceMocks.updateTab }), subscribe: () => () => {} }
  ),
  useActiveTab: () => undefined,
}));

vi.mock('../components/workspace/useWorkspaceCommandSurface', () => ({
  useWorkspaceCommandSurface: vi.fn((_surfaceType: string, getter: () => unknown) => {
    terminalPageMocks.surfaceGetter = getter;
  }),
}));

vi.mock('../lib/commandShortcutHints', () => ({
  useCommandShortcutHint: vi.fn(() => undefined),
}));

vi.mock('../store/authStore', () => ({
  useAuthStore: Object.assign(
    (selector: (state: Record<string, unknown>) => unknown) => selector({
      isAuthenticated: true,
      user: { userId: 'user-1', sessionId: 'session-1' },
    }),
    {
      getState: () => ({
        isAuthenticated: true,
        user: { userId: 'user-1', sessionId: 'session-1' },
      }),
      subscribe: () => () => {},
    },
  ),
}));

vi.mock('../hooks/useRegisterWorkspaceChatAdapter', () => ({
  useRegisterWorkspaceChatAdapter: vi.fn((_tabId: string | undefined, adapter: unknown) => {
    terminalPageMocks.registeredAdapter = adapter;
  }),
}));

vi.mock('../components/ui/Toolbar', () => ({
  Toolbar: ({ left, right, actions = [] }: { left?: ReactNode; right?: ReactNode; actions?: Array<{ key: string; label: string; disabled?: boolean; buttonRef?: Ref<HTMLButtonElement>; onClick: () => void }> }) => (
    <div>
      {left}
      {actions.map((action) => (
        <button key={action.key} ref={action.buttonRef} disabled={action.disabled} onClick={action.onClick}>{action.label}</button>
      ))}
      {right}
    </div>
  ),
  ToolbarButton: ({ label, onClick }: { label: string; onClick?: () => void }) => (
    <button onClick={onClick}>{label}</button>
  ),
  ToolbarSeparator: () => <span>|</span>,
}));

import TerminalPage from './TerminalPage';

const terminalTab = {
  id: 'terminal-tab',
  type: 'terminal' as const,
  title: 'Terminal',
  position: 0,
  state: { sessionId: 'term-1' },
};

function terminalPageView(tab: WorkspaceTab = terminalTab) {
  return (
    <MemoryRouter initialEntries={['/terminal']}>
      <WorkspacePanelProvider value={{ tab, isActive: true }}>
        <TerminalPage />
      </WorkspacePanelProvider>
    </MemoryRouter>
  );
}

function renderTerminalPage() {
  return render(terminalPageView());
}

describe('TerminalPage', () => {
  afterEach(() => vi.restoreAllMocks());
  beforeEach(() => {
    storeMocks.loadSessions.mockReset();
    storeMocks.createSession.mockReset();
    storeMocks.closeSession.mockReset();
    storeState.sessionListFailed = false;
    storeMocks.sendInput.mockReset().mockResolvedValue(true);
    workspaceMocks.updateTab.mockReset();
    terminalPageMocks.registeredAdapter = null;
    terminalPageMocks.surfaceGetter = null;
    terminalPageMocks.modalOpen = false;
    vi.spyOn(document, 'hasFocus').mockReturnValue(true);
    storeState.historyBySession = { 'term-1': [] };
    storeState.isLoadingSessions = false;
    storeState.sessions = [{ id: 'term-1', name: 'Terminal 1', cwd: '/tmp', state: 'running', shell: 'sh' }];
    workspaceMocks.workspace.activeTabId = 'terminal-tab';
    workspaceMocks.workspace.tabs[0].state = { sessionId: 'term-1' };
  });

  it('aciona acoes da toolbar', async () => {
    const user = userEvent.setup();
    renderTerminalPage();

    const request = vi.fn((event: Event) => event.preventDefault());
    window.addEventListener(TERMINAL_OPERATION_EVENT, request);

    const stopButton = screen.getByRole('button', { name: 'Parar' });

    await user.click(stopButton);

    expect(request).toHaveBeenCalledTimes(1);
    expect((request.mock.calls[0][0] as CustomEvent).detail).toEqual({
      instanceId: 'terminal-operation:terminal-tab',
    });
    window.removeEventListener(TERMINAL_OPERATION_EVENT, request);
  });

  it('exibe o titulo da sessao ativa', () => {
    renderTerminalPage();
    expect(screen.getByRole('heading', { name: 'Terminal 1' })).toBeInTheDocument();
  });

  it.each([
    { editorFocused: true, otherSession: true },
    { editorFocused: true, otherSession: false },
    { editorFocused: false, otherSession: true },
  ])('ao encerrar a sessão preserva o contexto de foco $editorFocused com segunda sessão $otherSession', ({ editorFocused, otherSession }) => {
    const { rerender } = renderTerminalPage();
    const input = screen.getByLabelText('chat-input');
    const otherButton = screen.getByRole('button', { name: 'Novo' });
    if (editorFocused) input.focus();
    else otherButton.focus();

    storeState.sessions = otherSession ? [{ ...storeState.sessions[0], id: 'term-2' }] : [];
    rerender(terminalPageView());

    expect(input).toHaveAttribute('readonly');
    expect(editorFocused && otherSession
      ? screen.getByRole('button', { name: /terminal.picker.label/ })
      : otherButton).toHaveFocus();
  });

  it('getter da surface rejeita retarget da mesma aba sem rerender ou notify', () => {
    renderTerminalPage();
    expect(terminalPageMocks.surfaceGetter).not.toBeNull();
    expect(terminalPageMocks.surfaceGetter?.()).toMatchObject({
      surfaceId: 'terminal-tab',
      surfaceType: 'terminal',
      metadata: { sessionId: 'term-1' },
    });

    workspaceMocks.workspace.tabs[0].state = { sessionId: 'term-2' };
    storeState.sessions = [
      ...storeState.sessions,
      { id: 'term-2', name: 'Terminal 2', cwd: '/tmp', state: 'running', shell: 'sh' },
    ];

    // A closure antiga não pode seguir o retarget da aba para a nova sessão.
    expect(terminalPageMocks.surfaceGetter?.()).toBeNull();
  });

  it.each([true, false])('reconcilia o envio após o encerramento da sessão (aceito: %s)', async accepted => {
    let settle!: (accepted: boolean) => void;
    storeMocks.sendInput.mockReturnValueOnce(new Promise<boolean>(resolve => { settle = resolve; }));
    const { rerender } = renderTerminalPage();
    const input = screen.getByRole('textbox');
    fireEvent.change(input, { target: { value: 'exit' } });
    fireEvent.keyDown(input, { key: 'Enter' });
    storeState.sessions = [];
    rerender(terminalPageView());
    expect(input).toHaveAttribute('readonly');
    expect(input).toHaveValue('exit');
    expect(input).toHaveAccessibleDescription(ptBR.translation.terminal.placeholders.ended);
    expect(screen.getByText(ptBR.translation.terminal.placeholders.ended)).toBeVisible();
    await act(async () => { settle(accepted); });
    expect(input).toHaveValue(accepted ? '' : 'exit');
    storeState.sessions = [{ id: 'term-2', name: 'Outro', cwd: '/', state: 'idle', shell: 'sh' }];
    rerender(terminalPageView({ ...terminalTab, state: { sessionId: 'term-2' } }));
    expect(input).not.toHaveAttribute('readonly');
    expect(input).not.toHaveAttribute('aria-describedby');
    if (accepted) {
      fireEvent.keyDown(input, { key: 'Enter' });
      expect(storeMocks.sendInput).toHaveBeenCalledTimes(1);
    } else expect(input).toHaveValue('exit');
  });

  it('o aceite antigo preserva texto idêntico redigitado em outra sessão', async () => {
    let accept!: (value: boolean) => void;
    storeMocks.sendInput.mockReturnValueOnce(new Promise<boolean>(resolve => { accept = resolve; }));
    const { rerender } = renderTerminalPage();
    const input = screen.getByRole('textbox');
    fireEvent.change(input, { target: { value: 'exit' } });
    fireEvent.keyDown(input, { key: 'Enter' });
    storeState.sessions = [];
    rerender(terminalPageView());
    storeState.sessions = [{ id: 'term-2', name: 'Outro', cwd: '/', state: 'idle', shell: 'sh' }];
    rerender(terminalPageView({ ...terminalTab, state: { sessionId: 'term-2' } }));
    fireEvent.change(input, { target: { value: '' } });
    fireEvent.change(input, { target: { value: 'exit' } });
    await act(async () => { accept(true); });
    expect(input).toHaveValue('exit');
  });

  it('o foco agendado pelo envio não volta ao editor após o encerramento', async () => {
    const { rerender } = renderTerminalPage();
    const input = screen.getByRole('textbox');
    const frames: FrameRequestCallback[] = [];
    vi.spyOn(window, 'requestAnimationFrame').mockImplementation(callback => frames.push(callback));
    input.focus();
    fireEvent.change(input, { target: { value: 'exit' } });
    await act(async () => { fireEvent.keyDown(input, { key: 'Enter' }); });
    expect(storeMocks.sendInput).toHaveBeenCalledWith('term-1', 'exit');
    expect(frames.length).toBeGreaterThan(0);
    storeState.sessions = [];
    rerender(terminalPageView());
    const createButton = screen.getByRole('button', { name: 'Novo' });
    expect(createButton).toHaveFocus();
    act(() => { frames.forEach(callback => callback(0)); });
    expect(createButton).toHaveFocus();
  });

  it('distingue listagem pendente, sessão encerrada e aba sem vínculo', () => {
    storeState.sessions = [];
    storeState.isLoadingSessions = true;
    const { rerender } = renderTerminalPage();
    const editor = screen.getByRole('textbox');
    const labels = ptBR.translation.terminal.placeholders;
    expect(editor).not.toHaveAttribute('placeholder');
    expect(screen.getByText(labels.loading)).toBeVisible();
    expect(editor).toHaveAccessibleDescription(labels.loading);
    storeState.isLoadingSessions = false;
    rerender(terminalPageView());
    expect(editor).toHaveAccessibleDescription(labels.ended);
    storeState.sessionListFailed = true;
    rerender(terminalPageView());
    expect(editor).toHaveAccessibleDescription(labels.unavailable);
    rerender(terminalPageView({ ...terminalTab, state: undefined }));
    expect(editor).toHaveAccessibleDescription(labels.unbound);
  });

  it.each(['removida', 'oculta'])('recupera o foco quando a origem fica %s durante a listagem', async mode => {
    const live = storeState.sessions;
    storeState.sessions = [];
    storeState.isLoadingSessions = true;
    const panel = document.createElement('div');
    const origin = document.createElement('button');
    panel.append(origin);
    document.body.append(panel);
    try {
      origin.focus();
      const { rerender } = renderTerminalPage();
      act(() => { expect(requestWorkspacePanelFocus('terminal-tab')).toBe(true); });
      if (mode === 'removida') panel.remove();
      else { panel.hidden = true; origin.blur(); }
      expect(document.activeElement).toBe(document.body);
      storeState.sessions = live;
      storeState.isLoadingSessions = false;
      rerender(terminalPageView());
      await act(async () => { await new Promise(requestAnimationFrame); });
      expect(screen.getByRole('textbox')).toHaveFocus();
    } finally { panel.remove(); }
  });

  it('mantém o comando que o terminal recusou', async () => {
    storeMocks.sendInput.mockResolvedValue(false);
    renderTerminalPage();
    const input = screen.getByRole('textbox');
    fireEvent.change(input, { target: { value: 'pwd' } });
    await act(async () => { fireEvent.keyDown(input, { key: 'Enter' }); });
    expect(input).toHaveValue('pwd');
  });

  it('registra handler de foco de painel e foca o input ao ser solicitado', async () => {
    renderTerminalPage();
    const input = screen.getByLabelText('chat-input') as HTMLTextAreaElement;
    input.blur();
    expect(input).not.toHaveFocus();

    // O WorkspaceLayout roteia o foco via registry; o handler foca o input.
    act(() => {
      requestWorkspacePanelFocus('terminal-tab');
    });

    await act(async () => { await new Promise(requestAnimationFrame); });
    expect(input).toHaveFocus();
  });

  it.each([
    { registry: false, moved: false },
    { registry: true, moved: false },
    { registry: false, moved: true },
    { registry: true, moved: true },
  ])('espera a listagem e respeita navegação durante a hidratação (registro $registry, foco movido $moved)', async ({ registry, moved }) => {
    const live = storeState.sessions;
    storeState.sessions = [];
    storeState.isLoadingSessions = true;
    const origin = document.activeElement;
    const { rerender } = renderTerminalPage();
    if (registry) act(() => { expect(requestWorkspacePanelFocus('terminal-tab')).toBe(true); });
    await act(async () => { await new Promise(requestAnimationFrame); });
    expect(document.activeElement).toBe(origin);
    const other = screen.getByRole('button', { name: 'Novo' });
    if (moved) act(() => other.focus());
    storeState.sessions = live;
    storeState.isLoadingSessions = false;
    rerender(terminalPageView());
    await act(async () => { await new Promise(requestAnimationFrame); });
    expect(moved ? other : screen.getByRole('textbox')).toHaveFocus();
  });

  it.each([true, false])('uma aba sem vínculo atende o pedido de foco mesmo com listagem pendente (há sessões: %s)', async (hasSessions) => {
    if (!hasSessions) storeState.sessions = [];
    storeState.isLoadingSessions = true;
    render(terminalPageView({ ...terminalTab, state: undefined }));
    act(() => { expect(requestWorkspacePanelFocus('terminal-tab')).toBe(true); });
    await act(async () => { await new Promise(requestAnimationFrame); });
    expect(screen.getByRole('button', {
      name: hasSessions ? /terminal.picker.label/ : 'Novo',
    })).toHaveFocus();
  });

  it('oferece criar um terminal se a listagem termina sem localizar o vínculo', async () => {
    storeState.isLoadingSessions = true;
    storeState.sessions = [];
    const { rerender } = renderTerminalPage();
    const createButton = screen.getByRole('button', { name: 'Novo' });
    await act(async () => { await new Promise(requestAnimationFrame); });
    expect(createButton).not.toHaveFocus();
    storeState.isLoadingSessions = false;
    rerender(terminalPageView());
    await act(async () => { await new Promise(requestAnimationFrame); });
    expect(createButton).toHaveFocus();
  });

  it('abre o picker real pelo comando de apresentação', async () => {
    renderTerminalPage();
    const presentation = capturePagePresentationTarget(
      () => '/terminal',
      'terminal.sessions.open',
    );
    expect(presentation).toBeDefined();

    act(() => {
      expect(presentation?.open('terminal.sessions.open')).toBe(true);
    });

    expect(await screen.findByRole('combobox')).toBeInTheDocument();
  });

  it('invalida o alvo quando a sessão viva é substituída ou a aba muda o binding', () => {
    renderTerminalPage();
    const presentation = capturePagePresentationTarget(
      () => '/terminal',
      'terminal.focus.input',
    );
    expect(presentation?.isCurrent()).toBe(true);

    storeState.sessions = [
      { id: 'term-1', name: 'Terminal 1 atualizado', cwd: '/tmp', state: 'running', shell: 'sh' },
    ];
    expect(presentation?.isCurrent()).toBe(false);
    presentation?.dispose();

    storeState.sessions = [
      { id: 'term-1', name: 'Terminal 1', cwd: '/tmp', state: 'running', shell: 'sh' },
      { id: 'term-2', name: 'Terminal 2', cwd: '/tmp', state: 'running', shell: 'sh' },
    ];
    workspaceMocks.workspace.tabs[0].state = { sessionId: 'term-2' };
    const rebound = capturePagePresentationTarget(
      () => '/terminal',
      'terminal.focus.input',
    );
    expect(rebound).toBeUndefined();
  });

  it('foca o input e o histórico reais pelos comandos de apresentação', () => {
    storeState.historyBySession = {
      'term-1': [{ id: 'entry-1', command: 'echo ok', output: 'ok', exitCode: 0 }],
    };
    renderTerminalPage();
    const inputPresentation = capturePagePresentationTarget(
      () => '/terminal',
      'terminal.focus.input',
    );
    const historyPresentation = capturePagePresentationTarget(
      () => '/terminal',
      'terminal.focus.history',
    );
    const input = screen.getByLabelText('chat-input');

    act(() => {
      expect(inputPresentation?.open('terminal.focus.input')).toBe(true);
    });
    expect(input).toHaveFocus();

    const historyNode = document.querySelector('.terminal-node') as HTMLElement;
    expect(historyNode).toBeTruthy();
    act(() => {
      expect(historyPresentation?.open('terminal.focus.history')).toBe(true);
    });
    expect(historyNode).toHaveFocus();
  });

  it('ArrowUp preserva o input sem histórico e só consome após conseguir focar o histórico', () => {
    const view = renderTerminalPage();
    const input = screen.getByLabelText('chat-input') as HTMLTextAreaElement;
    input.focus();
    const emptyEvent = createEvent.keyDown(input, { key: 'ArrowUp' });
    fireEvent(input, emptyEvent);
    expect(emptyEvent.defaultPrevented).toBe(false);
    expect(input).toHaveFocus();

    storeState.historyBySession = {
      'term-1': [{ id: 'entry-1', command: 'echo ok', output: 'ok', exitCode: 0 }],
    };
    view.rerender(
      <MemoryRouter initialEntries={['/terminal']}>
        <WorkspacePanelProvider value={{ tab: terminalTab, isActive: true }}>
          <TerminalPage />
        </WorkspacePanelProvider>
      </MemoryRouter>,
    );
    const historyNode = document.querySelector<HTMLElement>('.terminal-node')!;
    const focusSpy = vi.spyOn(historyNode, 'focus').mockImplementation(() => {});
    input.focus();
    fireEvent.change(input, { target: { value: 'echo' } });
    input.setSelectionRange(2, 2);
    const editing = createEvent.keyDown(input, { key: 'ArrowUp' });
    fireEvent(input, editing);
    expect(editing.defaultPrevented).toBe(false);
    expect(focusSpy).not.toHaveBeenCalled();
    input.setSelectionRange(0, 0);
    const failedHandoff = createEvent.keyDown(input, { key: 'ArrowUp' });
    fireEvent(input, failedHandoff);
    expect(failedHandoff.defaultPrevented).toBe(false);
    expect(input).toHaveFocus();
    focusSpy.mockRestore();

    input.focus();
    const handledHandoff = createEvent.keyDown(input, { key: 'ArrowUp' });
    fireEvent(input, handledHandoff);
    expect(handledHandoff.defaultPrevented).toBe(true);
    expect(historyNode).toHaveFocus();

    storeState.historyBySession = { 'term-1': [] };
    view.rerender(
      <MemoryRouter initialEntries={['/terminal']}>
        <WorkspacePanelProvider value={{ tab: terminalTab, isActive: true }}>
          <TerminalPage />
        </WorkspacePanelProvider>
      </MemoryRouter>,
    );
    input.focus();
    const afterClear = createEvent.keyDown(input, { key: 'ArrowUp' });
    fireEvent(input, afterClear);
    expect(afterClear.defaultPrevented).toBe(false);
    expect(input).toHaveFocus();
    expect(document.querySelector('.terminal-node')).toBeNull();
  });

  it('expõe foco imediato do terminal e move o foco sincronicamente', () => {
    renderTerminalPage();
    const input = screen.getByLabelText('chat-input') as HTMLTextAreaElement;
    input.blur();
    const immediate = getWorkspacePanelImmediateFocusHandler('terminal-tab');

    expect(immediate).toBeTypeOf('function');
    expect(canFocusWorkspacePanelImmediately('terminal-tab')).toBe(true);
    act(() => {
      expect(immediate?.()).toBe(true);
    });
    expect(input).toHaveFocus();
  });

  it('recusa foco imediato do terminal quando inativo, modal aberto ou sessão não está pronta', () => {
    const inactive = render(
      <MemoryRouter initialEntries={['/terminal']}>
        <WorkspacePanelProvider value={{ tab: terminalTab, isActive: false }}>
          <TerminalPage />
        </WorkspacePanelProvider>
      </MemoryRouter>,
    );
    expect(canFocusWorkspacePanelImmediately('terminal-tab')).toBe(false);
    expect(getWorkspacePanelImmediateFocusHandler('terminal-tab')?.()).toBe(false);
    inactive.unmount();

    terminalPageMocks.modalOpen = true;
    const modal = renderTerminalPage();
    expect(canFocusWorkspacePanelImmediately('terminal-tab')).toBe(false);
    expect(getWorkspacePanelImmediateFocusHandler('terminal-tab')?.()).toBe(false);
    modal.unmount();

    terminalPageMocks.modalOpen = false;
    storeState.sessions = [];
    renderTerminalPage();
    expect(canFocusWorkspacePanelImmediately('terminal-tab')).toBe(false);
    expect(getWorkspacePanelImmediateFocusHandler('terminal-tab')?.()).toBe(false);
  });

  it('cria um terminal explicitamente e conecta a aba', async () => {
    const user = userEvent.setup();
    renderTerminalPage();
    const request = vi.fn((event: Event) => event.preventDefault());
    window.addEventListener(TERMINAL_OPERATION_EVENT, request);

    await user.click(screen.getByRole('button', { name: 'Novo' }));

    expect(request).toHaveBeenCalledTimes(1);
    expect((request.mock.calls[0][0] as CustomEvent).detail).toEqual({
      instanceId: 'terminal-operation:terminal-tab',
      commandId: TERMINAL_SESSION_CREATE_COMMAND,
    });
    expect(storeMocks.createSession).not.toHaveBeenCalled();
    window.removeEventListener(TERMINAL_OPERATION_EVENT, request);
  });

  it('conecta terminal quando a aba ainda não tem estado', async () => {
    const user = userEvent.setup();
    const request = vi.fn((event: Event) => event.preventDefault());
    window.addEventListener(TERMINAL_OPERATION_EVENT, request);
    render(
      <MemoryRouter initialEntries={['/terminal']}>
        <WorkspacePanelProvider value={{ tab: { ...terminalTab, state: undefined }, isActive: true }}>
          <TerminalPage />
        </WorkspacePanelProvider>
      </MemoryRouter>,
    );

    await user.click(screen.getByRole('button', { name: 'Novo' }));

    expect((request.mock.calls[0][0] as CustomEvent).detail.commandId).toBe(TERMINAL_SESSION_CREATE_COMMAND);
    window.removeEventListener(TERMINAL_OPERATION_EVENT, request);
  });

  it('fecha a sessão somente pelo pipeline de decisão do comando', async () => {
    const user = userEvent.setup();
    const request = vi.fn((event: Event) => event.preventDefault());
    window.addEventListener(TERMINAL_OPERATION_EVENT, request);

    renderTerminalPage();
    await user.click(screen.getByRole('button', { name: 'Encerrar terminal' }));

    expect((request.mock.calls[0][0] as CustomEvent).detail).toEqual({
      instanceId: 'terminal-operation:terminal-tab',
      commandId: TERMINAL_SESSION_CLOSE_COMMAND,
    });
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(storeMocks.closeSession).not.toHaveBeenCalled();
    window.removeEventListener(TERMINAL_OPERATION_EVENT, request);
  });

  it('não intercepta Ctrl+C quando há texto selecionado no input', () => {
    renderTerminalPage();

    const request = vi.fn();
    window.addEventListener(TERMINAL_OPERATION_EVENT, request);

    const input = screen.getByLabelText('chat-input') as HTMLInputElement;
    input.value = 'copiar';
    input.focus();
    input.setSelectionRange(0, input.value.length);

    fireEvent.keyDown(input, { key: 'c', ctrlKey: true });

    expect(request).not.toHaveBeenCalled();
    window.removeEventListener(TERMINAL_OPERATION_EVENT, request);
  });

  it('emite Ctrl+C contextual para o registry quando não há seleção', () => {
    renderTerminalPage();
    const request = vi.fn((event: Event) => event.preventDefault());
    window.addEventListener(TERMINAL_OPERATION_EVENT, request);
    const input = screen.getByLabelText('chat-input');

    fireEvent.keyDown(input, { key: 'c', ctrlKey: true });

    expect(request).toHaveBeenCalledTimes(1);
    expect((request.mock.calls[0][0] as CustomEvent).detail).toEqual({
      instanceId: 'terminal-operation:terminal-tab',
    });
    window.removeEventListener(TERMINAL_OPERATION_EVENT, request);
  });

  it('não intercepta Ctrl+C fora da raiz do terminal, como uma paleta ou picker global', () => {
    renderTerminalPage();
    const request = vi.fn();
    window.addEventListener(TERMINAL_OPERATION_EVENT, request);
    const outsidePicker = document.createElement('input');
    document.body.append(outsidePicker);
    outsidePicker.focus();

    fireEvent.keyDown(outsidePicker, { key: 'c', ctrlKey: true });

    expect(request).not.toHaveBeenCalled();
    outsidePicker.remove();
    window.removeEventListener(TERMINAL_OPERATION_EVENT, request);
  });

  it('desabilita o menu slash e envia "/" como texto normal ao shell', async () => {
    renderTerminalPage();

    const input = screen.getByLabelText('chat-input');
    fireEvent.change(input, { target: { value: '/' } });
    expect(input).toHaveRole('textbox');
    await act(async () => { fireEvent.keyDown(input, { key: 'Enter' }); });
    expect(storeMocks.sendInput).toHaveBeenCalledWith('term-1', '/');
  });

  it('aceita colagem de texto e impede que mídia gere um Enter no PTY', async () => {
    const user = userEvent.setup();
    renderTerminalPage();
    const input = screen.getByRole('textbox');
    expect(screen.queryByRole('button', { name: 'chat.attachFile' })).toBeNull();
    expect(screen.queryByLabelText('chat.selectFiles')).toBeNull();
    const file = new File(['img'], 'foto.png', { type: 'image/png' });
    const getAsFile = vi.fn(() => file);
    const dragData = { files: [file], types: ['Files'] };
    fireEvent.dragEnter(input, { dataTransfer: dragData });
    expect(screen.getByTestId('chat-input')).not.toHaveClass('dragging');
    const drop = createEvent.drop(input, { dataTransfer: dragData });
    fireEvent(input, drop);
    expect(drop.defaultPrevented).toBe(true);
    const paste = createEvent.paste(input, { clipboardData: { items: [{ type: file.type, getAsFile }] } });
    fireEvent(input, paste);
    expect(getAsFile).not.toHaveBeenCalled();
    expect(paste.defaultPrevented).toBe(false);
    await user.click(input);
    await user.keyboard('{Enter}');
    expect(storeMocks.sendInput).not.toHaveBeenCalled();
    await user.paste('pwd');
    expect(input).toHaveValue('pwd');
    await user.keyboard('{Enter}');
    expect(storeMocks.sendInput).toHaveBeenCalledExactlyOnceWith('term-1', 'pwd');
  });

  it('retorna aceitação explícita para o ChatInput limpar o comando enviado', async () => {
    renderTerminalPage();

    const input = screen.getByRole('textbox');
    fireEvent.change(input, { target: { value: 'pwd' } });
    await act(async () => { fireEvent.keyDown(input, { key: 'Enter' }); });
    expect(input).toHaveValue('');
    expect(storeMocks.sendInput).toHaveBeenCalledWith('term-1', 'pwd');
  });

  it.each(['comandos', 'sessão', 'diagnóstico', 'blocos intercalados', 'entrada em branco'])('usa o mesmo histórico na prévia e no envio do chat (%s)', async scenario => {
    storeState.historyBySession = {
      'term-1': Array.from({ length: 45 }, (_, index) => {
        const entryNumber = index + 1;
        return {
          id: `entry-${entryNumber}`,
          command: `cmd-${entryNumber}`,
          output: `out-${entryNumber}`,
          exitCode: 0,
        };
      }),
    };

    if (scenario === 'entrada em branco') {
      storeState.historyBySession['term-1'] = [
        { id: 'vazia', command: ' ', source: 'user-raw', output: '' },
        { id: 'enter', command: '\n', source: 'user-raw', output: 'Opção padrão aceita\n' },
        { id: 'bloco', command: '', source: 'session-output', output: 'prompt> ' },
      ];
    }
    if (scenario === 'blocos intercalados') {
      storeState.historyBySession['term-1'] = [
        { id: 'antes', command: '', source: 'session-output', output: '&'.repeat(395) },
        { id: 'teste', command: 'conferir', output: 'ERRO: modulo ausente', exitCode: 1 },
        { id: 'depois', command: '', source: 'session-output', output: '&'.repeat(395) + '\n---\n$ literal' },
      ];
    }
    if (scenario === 'diagnóstico') {
      storeState.historyBySession['term-1'] = [{
        id: 'erro', command: 'npm test', output: '✅ aprovado\n'.repeat(300) + 'ERRO: módulo ausente', exitCode: 1,
      }];
    }
    if (scenario === 'sessão') {
      storeState.historyBySession['term-1'] = storeState.historyBySession['term-1'].flatMap((entry, i) => [
        entry, { id: `bloco-${i + 1}`, command: '', source: 'session-output', output: `prompt-${i + 1}> ` },
      ]);
    }
    renderTerminalPage();

    const adapter = terminalPageMocks.registeredAdapter as {
      prepare: () => Promise<{ ok: true; contextDisplay: string }>;
      send: (
        instruction: string,
        media: undefined,
        meta: unknown,
        session: { tabId: string; conversationId: string },
      ) => Promise<{ paramsOverride?: { surfaceContextJson?: string } } | null>;
    };
    const prepared = await adapter.prepare();
    const plan = await adapter.send('Resuma o terminal', undefined, null, {
      tabId: 'terminal-tab',
      conversationId: 'conv-1',
    });
    const surfaceContext = JSON.parse(String(plan?.paramsOverride?.surfaceContextJson || '{}'));

    expect(surfaceContext.surfaceType).toBe('terminal');
    expect(surfaceContext.surfaceId).toBe('terminal-tab');
    expect(surfaceContext.snapshotVersion).toMatch(/^terminal:terminal-tab:/);
    expect(surfaceContext.content.recentOutput).toBe(prepared.contextDisplay);
    if (scenario === 'entrada em branco') {
      expect(surfaceContext.content.truncated).toBe(false);
      expect(prepared.contextDisplay).toBe('[Entrada em branco]\nOpção padrão aceita\n---\n[Saída da sessão]\nprompt> ');
      expect(surfaceContext.content.recentOutputItems).toEqual([
        { kind: 'command', header: '[Entrada em branco]', output: 'Opção padrão aceita' },
        { kind: 'session', header: '[Saída da sessão]', output: 'prompt> ' },
      ]);
      return;
    }
    if (scenario === 'blocos intercalados') {
      expect(surfaceContext.content.truncated).toBe(false);
      expect(surfaceContext.content.recentOutputItems).toEqual([
        { kind: 'session', header: '[Saída da sessão]', output: '&'.repeat(395) },
        { kind: 'command', header: '$ conferir', output: 'ERRO: modulo ausente' },
        { kind: 'session', header: '[Saída da sessão]', output: '&'.repeat(395) + '\n---\n$ literal' },
      ]);
      return;
    }
    expect(surfaceContext.content.truncated).toBe(true);
    if (scenario === 'diagnóstico') {
      expect(prepared.contextDisplay).toMatch(/^… histórico truncado\n\$ npm test\n…/);
      expect(prepared.contextDisplay).toMatch(/\nERRO: módulo ausente$/);
      return;
    }
    expect(surfaceContext.content.recentOutput).toContain('cmd-6');
    expect(surfaceContext.content.recentOutput).toContain('cmd-45');
    expect(surfaceContext.content.recentOutput).not.toContain('cmd-5');
    if (scenario === 'sessão') {
      expect(prepared.contextDisplay).toContain('out-45\n---\n[Saída da sessão]\nprompt-45> ');
      expect(prepared.contextDisplay).not.toContain('prompt-6> ');
      expect(prepared.contextDisplay).toMatch(/^… histórico truncado/);
      expect(Array.from(prepared.contextDisplay).length).toBeLessThanOrEqual(900);
      expect(prepared.contextDisplay).not.toContain('prompt-5> ');
      expect(surfaceContext.metadata.lastExitCode).toBe(0);
    }
  });
});
