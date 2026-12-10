import { fixtureProjection, withFixtureProjection } from '../../test/chatWindowFixture';
import type { MessageNode as ChatMessageNode } from '../../lib/chatMessageTree';
import { messageFixture, nodeFixture } from '../../test/chatPresentationFixture';
import { publishFixtureMessage } from './canonicalPresentationFixture';
import { fixtureMessages } from './canonicalPresentationFixture';
import { setFixtureSourceUnavailable } from './canonicalPresentationFixture';
vi.mock('./useChatTimelinePresentation', async () => import('./canonicalPresentationFixture'));
import { act, cleanup, createEvent, fireEvent, render, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { MemoryRouter, useLocation } from 'react-router-dom';
import { MessageNode, type MessageNodeProps } from './MessageNode';
import { ChatSessionProvider } from './ChatSessionContext';
import { WorkspacePanelProvider } from '../workspace/WorkspacePanelContext';
import { useAuthStore } from '../../store/authStore';
import { useChatStore } from '../../store/chatStore';
import { useWorkspaceStore } from '../../store/workspaceStore';
import { useWorkspaceChatModalStore } from '../../store/workspaceChatModalStore';
import { createChatSurfaceIdentity, createChatSurfaceOrigin, createEmptyChatSurfaceSession, patchChatConversation } from '../../services/chatSessionRegistry';
import { CHAT_NAVIGATION_COMMAND_EVENT, captureChatNavigationTarget, requestChatNavigationCommand, type ChatNavigationRequest, type ChatNavigationCommandID } from '../../lib/commandChatNavigation';
import { getChatEventControllerExecutionId, stopAllChatEventControllers } from '../../services/chatEventController';

const { mockSendMessage } = vi.hoisted(() => ({ mockSendMessage: vi.fn().mockResolvedValue(undefined) }));
vi.mock('@wailsjs/go/wailsapi/Chat', () => ({ SendMessage: mockSendMessage, RetryMessage: vi.fn().mockResolvedValue(undefined) }));

const runtimeListeners = new Map<string, Array<(event: unknown) => void>>();
vi.mock('@wailsjs/runtime/runtime', () => ({
  EventsOn: (name: string, callback: (event: unknown) => void) => {
    const listeners = runtimeListeners.get(name) ?? [];
    runtimeListeners.set(name, [...listeners, callback]);
    return () => runtimeListeners.set(name, (runtimeListeners.get(name) ?? []).filter(item => item !== callback));
  },
}));

vi.mock('../../services/audioFeedback', () => ({ playBumpSound: vi.fn(), playMessageSound: vi.fn(), playSendSound: vi.fn() }));
vi.mock('../../services/messageAudio', () => ({ messageAudioService: { isCurrentlyPlaying: () => false, stopCurrentAudio: vi.fn() } }));
vi.mock('../../services/tts', () => ({ ttsService: { isSpeaking: () => false, stop: vi.fn() } }));
const cid = '01926b90-7a5a-7c4e-8d3f-000000000001';
const mid = '01926b90-7a5a-7c4e-8d3f-000000000002';
const childId = '01926b90-7a5a-7c4e-8d3f-000000000003';
const tab = { id: 'tab', type: 'chat' as const, conversationId: cid, title: 'Chat', position: 0 };
const surface = createChatSurfaceIdentity({ conversationId: cid, tabId: tab.id, surfaceType: 'page' });
const executed = vi.fn();
function dispatch(event: Event) {
  const { commandID, instanceId } = (event as CustomEvent<ChatNavigationRequest>).detail;
  const lease = captureChatNavigationTarget(() => '/chat', commandID, instanceId);
  try { if (lease?.canOpen(commandID)) { event.preventDefault(); executed(commandID, lease.open(commandID)); } }
  finally { lease?.dispose(); }
}
function node(id = mid, internal = false): ChatMessageNode {
  return nodeFixture({ message: messageFixture({ id, conversationId: cid, role: 'assistant', content: '**Mensagem** [link](https://example.org)', turnSegments: [{type: 'reasoning', content: 'Raciocínio'}, {type: 'text', content: '**Mensagem** [link](https://example.org)'}], internal, isStreaming: false }), children: [], childCount: 0 });
}
function seed(nodes: ChatMessageNode[]) {
  const conversation = withFixtureProjection({ id: cid, title: 'Chat' }, { nodes: nodes });
  useChatStore.setState({
    conversationInfoById: { [cid]: conversation },
    surfaceSessionsByKey: { ['conversation:' + cid]: { ...createEmptyChatSurfaceSession(cid) } },
  });
}
function replaceTree(nodes: ChatMessageNode[]) {
  useChatStore.setState({ conversationInfoById: { [cid]: withFixtureProjection({ id: cid, title: 'Chat' }, { nodes: nodes }) } });
}
function attachChildrenToConversationInStore(messageId: string, children: ChatMessageNode[]) {
  useChatStore.setState(state => patchChatConversation(state, cid, conversation => (withFixtureProjection({ ...conversation }, { nodes: fixtureProjection(conversation).nodes!.map(node => node.message.id === messageId ? { ...node, children } : node) }))));
}
function Tree(props: Omit<MessageNodeProps, 'node'>) {
  const nodes = useChatStore(state => fixtureProjection(state.surfaceSessionsByKey[surface.sessionKey]).nodes
    ?? fixtureProjection(state.conversationInfoById[cid]).nodes!);
  return <>{nodes.map(item => <MessageNode key={item.message.id} node={item} commandPathname="/chat" {...props} />)}</>;
}
function mount(props: Omit<MessageNodeProps, 'node'> = {}) {
  return render(<MemoryRouter initialEntries={['/chat']}><WorkspacePanelProvider value={{ tab, isActive: true }}><ChatSessionProvider surface={surface}><Tree {...props} /></ChatSessionProvider></WorkspacePanelProvider></MemoryRouter>);
}
function root(id = mid) { return document.querySelector<HTMLElement>(`.message-node[data-message-id="${id}"]`)!; }
function request(id: ChatNavigationCommandID, messageId = mid) {
  return requestChatNavigationCommand(id, root(messageId).dataset.chatNavigationInstance!);
}
function deferred() { let resolve!: () => void; const promise = new Promise<void>(done => { resolve = done; }); return { promise, resolve }; }
function publishSurfaceProjection(content: string, isStreaming: boolean) {
  const projected = node();
  projected.message.content = content;
  projected.message.isStreaming = isStreaming;
  projected.message.turnSegments = [];
  act(() => useChatStore.setState(state => ({ surfaceSessionsByKey: { ...state.surfaceSessionsByKey,
    [surface.sessionKey]: withFixtureProjection(
      { ...state.surfaceSessionsByKey[surface.sessionKey] },
      { nodes: [projected] },
    ),
  } })));
}
async function startSurfaceStream() {
  seed([]);
  useChatStore.getState().ensureConversationSurfaceSession(cid, surface.sessionKey, surface);
  expect(await useChatStore.getState().sendMessageToConversation(cid, 'pergunta', undefined, undefined, {
    origin: createChatSurfaceOrigin(surface),
  })).toBe(true);
  const executionId = getChatEventControllerExecutionId(cid);
  expect(executionId).toBeTruthy();
  const surfaceOrigin = { ...createChatSurfaceOrigin(surface), executionId };
  const emit = (name: string, payload: Record<string, unknown>) => act(() => {
    for (const listener of runtimeListeners.get(name) ?? []) listener(payload);
  });
  emit('chat:messages_ready', {
    conversationId: cid, turnId: 'turn-live', userMessageId: 'turn-live', userContent: 'pergunta', surfaceOrigin,
  });
  emit('chat:stream', {
    conversationId: cid, turnId: 'turn-live', messageId: mid, delta: 'primeiro chunk', reset: true, sequence: 0, surfaceOrigin,
  });
  publishSurfaceProjection('primeiro chunk', true);
  await waitFor(() => expect(useChatStore.getState().surfaceSessionsByKey[surface.sessionKey]?.isLoading).toBe(true));
  return { emit, surfaceOrigin };
}
beforeEach(() => {
  setFixtureSourceUnavailable(cid, false);
  vi.spyOn(document, 'hasFocus').mockReturnValue(true);
  useAuthStore.setState({ isAuthenticated: true, user: { userId: 'owner', sessionId: 'session', role: 'admin' } });
  useWorkspaceStore.setState({ workspace: { id: 'ws', name: 'Workspace', activeTabId: 'tab', tabs: [tab] } });
  useWorkspaceChatModalStore.setState({ isOpen: false, boundTabId: null, boundConversationId: null });
  seed([node()]); executed.mockClear();
  window.addEventListener(CHAT_NAVIGATION_COMMAND_EVENT, dispatch);
});
afterEach(() => { cleanup(); stopAllChatEventControllers(); window.removeEventListener(CHAT_NAVIGATION_COMMAND_EVENT, dispatch); vi.restoreAllMocks(); });

describe('MessageNode navigation — registry, Provider, store e leitura reais', () => {
  it('paleta abre leitura exata e Escape retorna ao root original, não picker', () => {
    mount(); root().focus();
    const lease = captureChatNavigationTarget(() => '/chat', 'chat.message.read.open')!;
    const picker = document.createElement('input'); document.body.append(picker); picker.focus();
    act(() => { expect(lease.open('chat.message.read.open')).toBe(true); });
    expect(root()).toHaveAttribute('aria-modal', 'true');
    expect(document.activeElement).toHaveAttribute('role', 'document');
    fireEvent.keyDown(document.activeElement!, { key: 'Escape' });
    expect(root()).not.toHaveAttribute('aria-modal'); expect(document.activeElement).toBe(root());
    picker.remove();
  });
  it('Enter passa pelo evento e sem dispatcher não abre leitura', () => {
    mount(); root().focus(); window.removeEventListener(CHAT_NAVIGATION_COMMAND_EVENT, dispatch);
    fireEvent.keyDown(root(), { key: 'Enter' }); expect(root()).not.toHaveAttribute('aria-modal');
    window.addEventListener(CHAT_NAVIGATION_COMMAND_EVENT, dispatch);
    fireEvent.keyDown(root(), { key: 'Enter' }); expect(root()).toHaveAttribute('aria-modal', 'true');
    expect(executed).toHaveBeenCalledExactlyOnceWith('chat.message.read.open', true);
  });
  it('nomeia a linha focada com a prévia verbalizável do raciocínio', () => {
    const message = node();
    message.message.turnSegments = [{ type: 'reasoning', content: '~~antigo~~ e **novo**' }];
    seed([message]); mount(); root().focus();
    fireEvent.keyDown(root(), { key: 'r' });
    expect(root()).toHaveAccessibleName(/antigo e novo/);
    expect(root()).not.toHaveAccessibleName(/~~|\*\*/);
  });

  it('R e botão reasoning usam toggle registrado sem abrir leitura', () => {
    mount(); root().focus();
    fireEvent.keyDown(root(), { key: 'r' });
    expect(useChatStore.getState().isConversationReasoningExpanded(cid, mid, surface.sessionKey)).toBe(true);
    const button = root().querySelector<HTMLButtonElement>('.reasoning-section__header')!;
    fireEvent.keyDown(button, { key: 'Enter' });
    expect(useChatStore.getState().isConversationReasoningExpanded(cid, mid, surface.sessionKey)).toBe(false);
    expect(root()).not.toHaveAttribute('aria-modal');
    expect(executed).toHaveBeenCalledTimes(2);
  });
  it('R revela a cadeia em uma única ativação após recolher raciocínio expandido', () => {
    mount(); root().focus();
    fireEvent.keyDown(root(), { key: 'r' });
    expect(root().querySelector('.reasoning-section__content')).toBeInTheDocument();
    fireEvent.click(root().querySelector('.chat-message__chain-toggle')!);
    expect(root().querySelector('.reasoning-section')).toBeNull();
    root().focus();
    fireEvent.keyDown(root(), { key: 'r' });
    expect(root().querySelector('.reasoning-section__content')).toBeVisible();
    expect(root()).toHaveFocus();
    expect(useChatStore.getState().isConversationReasoningExpanded(cid, mid, surface.sessionKey)).toBe(true);
  });
  it('Enter de botão thread e link não é gesto da mensagem', () => {
    const parent = node(); parent.children = [node(childId, true)]; parent.childCount = 1; seed([parent]); mount();
    const button = root().querySelector<HTMLButtonElement>('.thread-indicator')!;
    expect(fireEvent.keyDown(button, { key: 'Enter' })).toBe(true);
    expect(executed).not.toHaveBeenCalled();
    fireEvent.click(button); expect(root()).toHaveAttribute('aria-expanded', 'true');
    const link = root().querySelector('a')!; expect(fireEvent.keyDown(link, { key: 'Enter' })).toBe(true);
    expect(root()).not.toHaveAttribute('aria-modal');
  });
  it.each(['Enter', 'r'])('%s descarta repeat, IME, 229, modifiers e defaultPrevented', key => {
    mount(); root().focus();
    for (const flags of [{ repeat: true }, { isComposing: true }, { keyCode: 229 }, { ctrlKey: true }, { altKey: true }, { metaKey: true }]) fireEvent.keyDown(root(), { key, ...flags });
    const consumed = createEvent.keyDown(root(), { key }); consumed.preventDefault(); fireEvent(root(), consumed);
    expect(executed).not.toHaveBeenCalled(); expect(root()).not.toHaveAttribute('aria-modal');
  });
  it('menu por teclado e contextmenu compartilham callback registrado', () => {
    const menu = vi.fn(); mount({ onContextMenu: menu }); root().focus();
    fireEvent.keyUp(root(), { key: 'F10', shiftKey: true });
    expect(menu).toHaveBeenCalledTimes(1); expect(menu.mock.calls[0][0].currentTarget).toBe(root());
    fireEvent.contextMenu(root().querySelector('.chat-message')!);
    expect(menu).toHaveBeenCalledTimes(2);
    expect(executed.mock.calls.map(call => call[0])).toEqual(['chat.message.menu.open', 'chat.message.menu.open']);
  });
  it('setas expandem, focam filho e recolhem; repeat de navegação permanece', async () => {
    const parent = node(); parent.children = [node(childId, true)]; parent.childCount = 1; seed([parent]); mount(); root().focus();
    await act(async () => { fireEvent.keyDown(root(), { key: 'ArrowRight' }); });
    expect(root()).toHaveAttribute('aria-expanded', 'true'); expect(document.activeElement).toBe(root(childId));
    fireEvent.keyDown(root(childId), { key: 'ArrowLeft', repeat: true }); expect(document.activeElement).toBe(root());
    fireEvent.keyDown(root(), { key: 'ArrowLeft' }); expect(root()).toHaveAttribute('aria-expanded', 'false');
    expect(executed.mock.calls.map(call => call[0])).toEqual(['chat.message.thread.expand', 'chat.message.thread.collapse']);
  });
  it('carrega filhos uma vez e foca só após render real', async () => {
    const parent = node(); parent.childCount = 1; seed([parent]);
    const wait = deferred();
    const children = [node(childId, true)];
    const load = vi.fn(async () => { await wait.promise; attachChildrenToConversationInStore(mid, children); return children; });
    mount({ onLoadChildren: load }); root().focus();
    fireEvent.keyDown(root(), { key: 'ArrowRight' }); fireEvent.keyDown(root(), { key: 'ArrowRight', repeat: true });
    expect(load).toHaveBeenCalledExactlyOnceWith(mid); expect(root(childId)).toBeNull();
    await act(async () => { wait.resolve(); await wait.promise; });
    await waitFor(() => expect(document.activeElement).toBe(root(childId)));
    expect(root().querySelector('.thread-indicator')).not.toBeDisabled();
  });
  it.each(['workspace', 'message', 'unmount'] as const)('load tardio após %s não foca outro contexto', async kind => {
    const parent = node(); parent.childCount = 1; seed([parent]); const wait = deferred();
    const load = vi.fn(async () => { await wait.promise; return [node(childId, true)]; });
    const view = mount({ onLoadChildren: load }); root().focus(); fireEvent.keyDown(root(), { key: 'ArrowRight' });
    const external = document.createElement('button'); document.body.append(external);
    if (kind === 'workspace') {
      const workspace = useWorkspaceStore.getState().workspace!;
      act(() => { useWorkspaceStore.setState({ workspace: { ...workspace, id: 'other' } }); useWorkspaceStore.setState({ workspace }); });
    } else if (kind === 'message') { act(() => { replaceTree([node()]); replaceTree([parent]); }); }
    else view.unmount();
    external.focus(); await act(async () => { wait.resolve(); await wait.promise; });
    expect(document.activeElement).toBe(external); external.remove();
  });
  it('troca mensagem same-ID invalida lease antigo e registra lease novo para a referência renderizada', () => {
    const replacement = node();
    mount(); root().focus(); const oldLease = captureChatNavigationTarget(() => '/chat', 'chat.message.reasoning.toggle')!;
    act(() => replaceTree([replacement]));
    expect(oldLease.isCurrent()).toBe(false);
    expect(oldLease.open('chat.message.reasoning.toggle')).toBe(false);
    const refreshedLease = captureChatNavigationTarget(() => '/chat', 'chat.message.reasoning.toggle');
    expect(refreshedLease).toBeDefined();
    expect(refreshedLease?.isCurrent()).toBe(true);
    expect(oldLease.isCurrent()).toBe(false);
    refreshedLease?.dispose();
    expect(useChatStore.getState().isConversationReasoningExpanded(cid, mid, surface.sessionKey)).toBe(false);
  });
  it('revoga lease em troca canônica same-ID sem trocar projeção visível; referência visível nova recebe lease novo', () => {
    const original = node();
    const replacement = node();
    seed([original]);
    useChatStore.setState(state => ({
      surfaceSessionsByKey: {
        ...state.surfaceSessionsByKey,
        [surface.sessionKey]: withFixtureProjection(
          { ...createEmptyChatSurfaceSession(cid, surface.sessionKey) },
          { nodes: [original] },
        ),
      },
    }));
    mount(); root().focus();
    const oldLease = captureChatNavigationTarget(() => '/chat', 'chat.message.reasoning.toggle')!;
    expect(oldLease.isCurrent()).toBe(true);

    act(() => replaceTree([replacement]));
    expect(fixtureProjection(useChatStore.getState().surfaceSessionsByKey[surface.sessionKey]).nodes?.[0].message).toBe(original.message);
    expect(oldLease.isCurrent()).toBe(false);
    expect(oldLease.open('chat.message.reasoning.toggle')).toBe(false);
    expect(captureChatNavigationTarget(() => '/chat', 'chat.message.reasoning.toggle')).toBeUndefined();

    act(() => useChatStore.setState(state => ({
      surfaceSessionsByKey: {
        ...state.surfaceSessionsByKey,
        [surface.sessionKey]: withFixtureProjection(
          { ...state.surfaceSessionsByKey[surface.sessionKey] },
          { nodes: [replacement] },
        ),
      },
    })));
    const freshLease = captureChatNavigationTarget(() => '/chat', 'chat.message.reasoning.toggle');
    expect(freshLease).toBeDefined();
    expect(freshLease?.isCurrent()).toBe(true);
    expect(oldLease.isCurrent()).toBe(false);
    freshLease?.dispose();
  });
  it('leitura virtual não permite comando de reasoning quebrar isolamento', () => {
    mount(); root().focus(); fireEvent.keyDown(root(), { key: 'Enter' });
    expect(request('chat.message.reasoning.toggle')).toBe(false);
    expect(root()).toHaveAttribute('aria-modal', 'true');
  });
  it.each(['chat.message.menu.open', 'chat.message.read.open', 'chat.message.reasoning.toggle'] as const)('streaming preserva ingresso fresco %s', commandID => {
    const message = node(); message.message.isStreaming = true; seed([message]);
    const menu = vi.fn(); mount({ onContextMenu: menu }); root().focus();
    act(() => { expect(request(commandID)).toBe(true); });
    expect(executed).toHaveBeenCalledExactlyOnceWith(commandID, true);
    if (commandID === 'chat.message.read.open') expect(root()).toHaveAttribute('aria-modal', 'true');
    if (commandID === 'chat.message.menu.open') expect(menu).toHaveBeenCalledTimes(1);
    if (commandID === 'chat.message.reasoning.toggle') expect(useChatStore.getState().isConversationReasoningExpanded(cid, mid, surface.sessionKey)).toBe(true);
  });
  it('Enter abre leitura na projeção única durante streaming e após finalizar', () => {
    const streamingNode = node();
    streamingNode.message.isStreaming = true;
    const conversation = withFixtureProjection({ id: cid, title: 'Chat' }, { nodes: [streamingNode] });
    const surfaceSession = withFixtureProjection(
      { ...createEmptyChatSurfaceSession(cid, surface.sessionKey) },
      { nodes: [streamingNode] },
    );
    useChatStore.setState({
      conversationInfoById: { [cid]: conversation },
      surfaceSessionsByKey: {
        ['conversation:' + cid]: { ...createEmptyChatSurfaceSession(cid) },
        [surface.sessionKey]: surfaceSession,
      },
    });

    // A fixture injeta a projeção para testar comandos e ownership;
    // a atualização por lote canônico é coberta na apresentação real.
    act(() => useChatStore.setState(state => patchChatConversation(state, cid, current => (withFixtureProjection({ ...current }, { nodes: fixtureProjection(current).nodes!.map(node => ({ ...node, message: { ...node.message, content: 'trecho recebido' } })) })))));
    const projected = fixtureProjection(useChatStore.getState().surfaceSessionsByKey[surface.sessionKey]).nodes![0];
    const canonical = fixtureMessages(cid)[0];
    projected.message = canonical;
    expect(projected.message).toBe(canonical);
    mount(); root().focus();
    fireEvent.keyDown(root(), { key: 'Enter' });
    expect(root()).toHaveAttribute('aria-modal', 'true');
    expect(document.activeElement).toHaveAttribute('role', 'document');

    act(() => publishFixtureMessage(cid, mid, 'chunk atualizado durante a leitura'));
    expect(root()).toHaveAttribute('aria-modal', 'true');
    expect(document.activeElement).toHaveAttribute('role', 'document');
    expect(root().textContent).toContain('chunk atualizado durante a leitura');

    fireEvent.keyDown(document.activeElement!, { key: 'Escape' });
    act(() => useChatStore.setState(state => patchChatConversation(
      state,
      cid,
      current => (withFixtureProjection({ ...current }, { nodes: fixtureProjection(current).nodes!.map(node => ({ ...node, message: { ...node.message, isStreaming: false } })) })),
    )));
    const finalProjection = fixtureProjection(useChatStore.getState().surfaceSessionsByKey[surface.sessionKey]).nodes![0];
    finalProjection.message = fixtureMessages(cid)[0];
    expect(finalProjection.message).toBe(fixtureMessages(cid)[0]);
    root().focus(); fireEvent.keyDown(root(), { key: 'Enter' });
    expect(root()).toHaveAttribute('aria-modal', 'true');
  });
  it('Enter abre leitura no pipeline real do store, mantém chunks e Escape restaura foco', async () => {
    seed([]);
    useChatStore.getState().ensureConversationSurfaceSession(cid, surface.sessionKey, surface);
    const accepted = await useChatStore.getState().sendMessageToConversation(cid, 'pergunta', undefined, undefined, {
      origin: createChatSurfaceOrigin(surface),
    });
    expect(accepted).toBe(true);
    const executionId = getChatEventControllerExecutionId(cid);
    expect(executionId).toBeTruthy();
    const surfaceOrigin = { ...createChatSurfaceOrigin(surface), executionId };
    const emit = (name: string, payload: Record<string, unknown>) => {
      act(() => {
        for (const listener of runtimeListeners.get(name) ?? []) listener(payload);
      });
    };
    emit('chat:messages_ready', {
      conversationId: cid, turnId: 'turn-live', userMessageId: 'turn-live', userContent: 'pergunta', surfaceOrigin,
    });
    emit('chat:stream', {
      conversationId: cid, turnId: 'turn-live', messageId: mid, delta: 'primeiro chunk', reset: true, sequence: 0, surfaceOrigin,
    });
    publishSurfaceProjection('primeiro chunk', true);
    await waitFor(() => expect(useChatStore.getState().surfaceSessionsByKey[surface.sessionKey]?.isLoading).toBe(true));
    expect(fixtureProjection(useChatStore.getState().surfaceSessionsByKey[surface.sessionKey]).nodes?.some(item => item.message.id === mid)).toBe(true);
    expect(fixtureMessages(cid).some(message => message.id === mid)).toBe(false);
    const view = mount(); await waitFor(() => expect(root()).toHaveAttribute('data-message-id', mid)); root().focus();
    const liveSurface = useChatStore.getState().surfaceSessionsByKey[surface.sessionKey];
    act(() => useChatStore.setState(state => ({ surfaceSessionsByKey: { ...state.surfaceSessionsByKey,
      [surface.sessionKey]: { ...liveSurface, surfaceOrigin: { ...surfaceOrigin, executionId: 'old-execution' } },
    } })));
    setFixtureSourceUnavailable(cid, true);
    fireEvent.keyDown(root(), { key: 'Enter' });
    expect(root()).not.toHaveAttribute('aria-modal');
    setFixtureSourceUnavailable(cid, false);
    act(() => useChatStore.setState(state => ({ surfaceSessionsByKey: { ...state.surfaceSessionsByKey,
      [surface.sessionKey]: liveSurface,
    } })));
    expect(request('chat.message.menu.open')).toBe(false);
    expect(request('chat.message.reasoning.toggle')).toBe(false);
    fireEvent.keyDown(root(), { key: 'Enter' });
    expect(root()).toHaveAttribute('aria-modal', 'true');
    expect(document.activeElement).toHaveAttribute('role', 'document');
    expect(root().querySelector('.chat-message')).not.toHaveAttribute('aria-busy', 'true');
    emit('chat:stream', {
      conversationId: cid, turnId: 'turn-live', messageId: mid, delta: ' segundo chunk', sequence: 1, surfaceOrigin,
    });
    publishSurfaceProjection('primeiro chunk segundo chunk', true);
    await waitFor(() => expect(root().textContent).toContain('segundo chunk'));
    expect(root()).toHaveAttribute('aria-modal', 'true');
    expect(document.activeElement).toHaveAttribute('role', 'document');
    expect(root().querySelector('.chat-message')).not.toHaveAttribute('aria-busy', 'true');
    fireEvent.keyDown(document.activeElement!, { key: 'Escape' });
    expect(root()).not.toHaveAttribute('aria-modal');
    expect(root().querySelector('.chat-message')).toHaveAttribute('aria-busy', 'true');
    expect(document.activeElement).toBe(root());
    fireEvent.keyDown(root(), { key: 'Enter' });
    expect(root()).toHaveAttribute('aria-modal', 'true');
    expect(document.activeElement).toHaveAttribute('role', 'document');
    emit('chat:done', {
      conversationId: cid, turnId: 'turn-live', assistantMessageId: mid, hadToolCalls: false, surfaceOrigin,
      turnPatch: { message: {
        id: mid, conversationId: cid, turnId: 'turn-live', role: 'assistant',
        content: 'primeiro chunk segundo chunk', createdAt: '2026-09-30T12:00:00Z', timestamp: 1,
      } },
    });
    publishSurfaceProjection('primeiro chunk segundo chunk', false);
    await waitFor(() => expect(useChatStore.getState().surfaceSessionsByKey[surface.sessionKey]?.isLoading).toBe(false));
    expect(root()).toHaveAttribute('aria-modal', 'true');
    expect(document.activeElement).toHaveAttribute('role', 'document');
    expect(root().querySelector('.chat-message')).not.toHaveAttribute('aria-busy', 'true');
    fireEvent.keyDown(document.activeElement!, { key: 'Escape' });
    expect(root()).not.toHaveAttribute('aria-modal');
    expect(document.activeElement).toBe(root());
    fireEvent.keyDown(root(), { key: 'Enter' });
    expect(root()).toHaveAttribute('aria-modal', 'true');
    fireEvent.keyDown(document.activeElement!, { key: 'Escape' });

    // Uma projeção antiga remontada não ganha autoridade após fechar a fonte.
    setFixtureSourceUnavailable(cid, true);
    view.unmount();
    act(() => useChatStore.setState(state => ({
      conversationInfoById: { [cid]: withFixtureProjection({ id: cid, title: 'Chat' }, { nodes: [] }) },
      surfaceSessionsByKey: { ...state.surfaceSessionsByKey, [surface.sessionKey]: liveSurface },
    })));
    mount(); root().focus();
    fireEvent.keyDown(root(), { key: 'Enter' });
    expect(root()).not.toHaveAttribute('aria-modal');
  });
  it.each(['wrong projection', 'wrong conversation context', 'stream ended and removed'] as const)(
    'does not open reading for transient message with %s', async kind => {
      const { surfaceOrigin } = await startSurfaceStream();
      const liveSurface = useChatStore.getState().surfaceSessionsByKey[surface.sessionKey];
      const streamingNode = fixtureProjection(liveSurface).nodes!.find(item => item.message.id === mid)!;
      render(<MemoryRouter initialEntries={['/chat']}><WorkspacePanelProvider value={{ tab, isActive: true }}>
        <ChatSessionProvider surface={surface}>
          <MessageNode node={streamingNode} commandPathname="/chat" />
        </ChatSessionProvider>
      </WorkspacePanelProvider></MemoryRouter>);
      root().focus();
      const validTarget = captureChatNavigationTarget(() => '/chat', 'chat.message.read.open');
      expect(validTarget?.canOpen('chat.message.read.open')).toBe(true);
      validTarget?.dispose();
      act(() => useChatStore.setState(state => ({ surfaceSessionsByKey: {
        ...state.surfaceSessionsByKey,
        [surface.sessionKey]: withFixtureProjection(
          {
            ...liveSurface,
            ...(kind === 'wrong conversation context' ? { conversationId: 'other-conversation' } : {}),
          },
          {
            ...(kind === 'wrong projection' ? { nodes: [node()] } : {}),
            ...(kind === 'stream ended and removed' ? { nodes: [] } : {}),
          },
        ),
      } })));
      expect(getChatEventControllerExecutionId(cid)).toBe(surfaceOrigin.executionId);
      fireEvent.keyDown(root(), { key: 'Enter' });
      expect(root()).not.toHaveAttribute('aria-modal');
      expect(executed).not.toHaveBeenCalled();
    },
  );
  it('does not treat a formerly canonical message removed during streaming as a transient surface message', async () => {
    const { surfaceOrigin } = await startSurfaceStream();
    const liveSurface = useChatStore.getState().surfaceSessionsByKey[surface.sessionKey];
    const streamingNode = fixtureProjection(liveSurface).nodes!.find(item => item.message.id === mid)!;
    act(() => replaceTree([streamingNode]));
    mount(); root().focus();
    const validTarget = captureChatNavigationTarget(() => '/chat', 'chat.message.read.open');
    expect(validTarget?.canOpen('chat.message.read.open')).toBe(true);
    validTarget?.dispose();
    act(() => replaceTree([]));
    expect(getChatEventControllerExecutionId(cid)).toBe(surfaceOrigin.executionId);
    fireEvent.keyDown(root(), { key: 'Enter' });
    expect(root()).not.toHaveAttribute('aria-modal');
    expect(executed).not.toHaveBeenCalled();
  });
  it('recusa clone arbitrário renderizado fora da projeção registrada mesmo com ID e streaming iguais', () => {
    const canonicalNode = node(); canonicalNode.message.isStreaming = true;
    const arbitraryNode = node(); arbitraryNode.message.isStreaming = true;
    const conversation = withFixtureProjection({ id: cid, title: 'Chat' }, { nodes: [canonicalNode] });
    useChatStore.setState({
      conversationInfoById: { [cid]: conversation },
      surfaceSessionsByKey: {
        ['conversation:' + cid]: { ...createEmptyChatSurfaceSession(cid) },
        [surface.sessionKey]: withFixtureProjection(
          { ...createEmptyChatSurfaceSession(cid, surface.sessionKey) },
          { nodes: [canonicalNode] }
        ),
      },
    });
    render(<MemoryRouter initialEntries={['/chat']}><WorkspacePanelProvider value={{ tab, isActive: true }}>
      <ChatSessionProvider surface={surface}>
        <MessageNode node={arbitraryNode} commandPathname="/chat" />
      </ChatSessionProvider>
    </WorkspacePanelProvider></MemoryRouter>);
    root().focus(); fireEvent.keyDown(root(), { key: 'Enter' });
    expect(root()).not.toHaveAttribute('aria-modal');
    expect(executed).not.toHaveBeenCalled();
  });
  it('recusa a leitura se a mensagem foi removida da timeline canônica', () => {
    const original = node();
    const conversation = withFixtureProjection({ id: cid, title: 'Chat' }, { nodes: [original] });
    useChatStore.setState({
      conversationInfoById: { [cid]: conversation },
      surfaceSessionsByKey: {
        ['conversation:' + cid]: { ...createEmptyChatSurfaceSession(cid) },
        [surface.sessionKey]: withFixtureProjection(
          { ...createEmptyChatSurfaceSession(cid, surface.sessionKey) },
          { nodes: [original] }
        ),
      },
    });
    mount(); root().focus();
    act(() => useChatStore.setState({
      conversationInfoById: { [cid]: withFixtureProjection({ id: cid, title: 'Chat' }, { nodes: [] }) },
    }));
    fireEvent.keyDown(root(), { key: 'Enter' });
    expect(root()).not.toHaveAttribute('aria-modal');
    expect(executed).not.toHaveBeenCalled();
  });
  it('remoção/recriação da sessão UI invalida lease mesmo com timeline intacta', () => {
    mount(); root().focus(); const lease = captureChatNavigationTarget(() => '/chat', 'chat.message.reasoning.toggle')!;
    const sessions = useChatStore.getState().surfaceSessionsByKey;
    act(() => { useChatStore.setState({ surfaceSessionsByKey: {} }); useChatStore.setState({ surfaceSessionsByKey: sessions }); });
    expect(lease.open('chat.message.reasoning.toggle')).toBe(false);
    expect(useChatStore.getState().isConversationReasoningExpanded(cid, mid, surface.sessionKey)).toBe(false);
  });
  it.each(['teclado', 'clique'])('abre um link interno por %s e encerra a leitura de uma mensagem longa', modo => {
    function Local() { return <output data-testid="rota">{useLocation().pathname}</output>; }
    const message = node();
    const content = 'texto '.repeat(1500) + '[Histórico](assistente://navigate/history)';
    message.message.content = content;
    message.message.turnSegments = [{ type: 'text', content }];
    seed([message]);
    const view = render(<MemoryRouter initialEntries={['/chat']}><Local /><WorkspacePanelProvider value={{ tab, isActive: true }}>
      <ChatSessionProvider surface={surface}><Tree /></ChatSessionProvider></WorkspacePanelProvider></MemoryRouter>);
    root().focus();
    fireEvent.keyDown(root(), { key: 'Enter' });
    expect(root()).toHaveAttribute('aria-modal', 'true');
    const link = root().querySelector<HTMLAnchorElement>('a[data-deep-link]')!;
    link.focus();
    if (modo === 'teclado') fireEvent.keyDown(link, { key: 'Enter' });
    else fireEvent.click(link);
    expect(view.getByTestId('rota')).toHaveTextContent('/history');
    expect(root()).not.toHaveAttribute('aria-modal');
    expect(document.querySelector('[data-rendered-content-inert]')).toBeNull();
  });
  it.each([['Tab', false], ['Tab', true], ['PageDown', false], ['PageUp', false]] as const)(
    'permite ao resolvedor receber Ctrl+%s durante a leitura (Shift=%s)', (key, shiftKey) => {
      seed([node()]);
      mount();
      root().focus();
      fireEvent.keyDown(root(), { key: 'Enter' });
      const link = root().querySelector('a')!;
      link.focus();
      const received = vi.fn();
      window.addEventListener('keydown', received);
      try {
        const event = createEvent.keyDown(link, { key, ctrlKey: true, shiftKey });
        fireEvent(link, event);
        expect(received).toHaveBeenCalledOnce();
        expect(event.defaultPrevented).toBe(false);
      } finally {
        window.removeEventListener('keydown', received);
      }
    },
  );
  it('libera o destino quando um painel em leitura fica oculto e não reabre ao voltar', () => {
    seed([node()]);
    const view = (active: boolean) => <MemoryRouter initialEntries={['/chat']}>
      <button id="destino">Destino</button><div hidden={!active}>
        <WorkspacePanelProvider value={{ tab, isActive: active }}><ChatSessionProvider surface={surface}><Tree /></ChatSessionProvider></WorkspacePanelProvider>
      </div></MemoryRouter>;
    const { rerender } = render(view(true));
    root().focus();
    fireEvent.keyDown(root(), { key: 'Enter' });
    const destination = document.getElementById('destino')!;
    expect(destination).toHaveAttribute('inert');
    rerender(view(false));
    expect(destination).not.toHaveAttribute('inert');
    expect(root()).not.toHaveAttribute('aria-modal');
    destination.focus();
    rerender(view(true));
    expect(destination).toHaveFocus();
    expect(root()).not.toHaveAttribute('aria-modal');
  });
  it('permite abrir o raciocínio pelo botão da própria mensagem em leitura', () => {
    const message = node(); message.message.turnSegments = [{type: 'reasoning', content: 'x'.repeat(10000) + '\n\n[fonte](https://example.org)'}]; seed([message]); mount();
    root().focus();
    fireEvent.keyDown(root(), { key: 'Enter' });
    expect(root()).toHaveAttribute('aria-modal', 'true');
    const button = root().querySelector<HTMLButtonElement>('.reasoning-section__header')!;
    expect(button.tabIndex).toBe(0);
    button.focus();
    fireEvent.keyDown(button, { key: 'Enter' });
    expect(button).toHaveAttribute('aria-expanded', 'true');
    expect(root().querySelector('.reasoning-section__content a')?.getAttribute('tabindex')).not.toBe('-1');
    expect(root().querySelector('.reasoning-section__content a')).toHaveTextContent('fonte');
    expect(button).toHaveFocus();
    expect(request('chat.message.menu.open')).toBe(false);
  });
  it('botão reasoning em streaming usa conteúdo transitório da sessão antes de persistir', () => {
    const message = node(); message.message.turnSegments = []; message.message.isStreaming = true; seed([message]); mount();
    act(() => useChatStore.setState(state => ({ surfaceSessionsByKey: { ...state.surfaceSessionsByKey,
      [surface.sessionKey]: { ...state.surfaceSessionsByKey[surface.sessionKey], streamingMessageId: mid, streamingReasoning: 'Raciocínio em progresso' } } })));
    act(() => useChatStore.setState(state => patchChatConversation(state, cid, conversation => (withFixtureProjection({ ...conversation }, { nodes: fixtureProjection(conversation).nodes!.map(node => ({ ...node, message: messageFixture({ ...node.message, turnSegments: [{type: 'reasoning', content: 'Raciocínio em progresso'}] }) })) })))));
    const button = root().querySelector<HTMLButtonElement>('.reasoning-section__header')!;
    expect(button).not.toBeNull(); fireEvent.click(button);
    expect(useChatStore.getState().isConversationReasoningExpanded(cid, mid, surface.sessionKey)).toBe(true);
    expect(executed).toHaveBeenCalledExactlyOnceWith('chat.message.reasoning.toggle', true);
  });
});
