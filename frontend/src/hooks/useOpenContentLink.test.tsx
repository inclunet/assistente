import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { MemoryRouter } from 'react-router-dom';
import { ChatLinkSource, useOpenContentLink } from './useOpenContentLink';
import { createChatSurfaceIdentity } from '../services/chatSessionRegistry';
import { Modal } from '../components/ui/Modal';
import { registerWorkspacePanelFocus } from '../components/workspace/workspacePanelFocusRegistry';
import { useWorkspaceStore, flushWorkspaceNavigation } from '../store/workspaceStore';
import { useWorkspaceChatModalStore } from '../store/workspaceChatModalStore';

const cid = '01926b90-7a5a-7c4e-8d3f-000000000064';
const surface = createChatSurfaceIdentity({ surfaceType: 'modal', conversationId: 'origem', tabId: 'editor' });
function snapshot(active: string, sequence: string) {
  return { id: 'ws', name: 'Workspace', snapshot_epoch: 'epoch', snapshot_sequence: sequence,
    tabs: { active, items: [{ id: 'editor', type: 'editor', title: 'Editor', position: 0 },
      { id: 'chat', type: 'chat', conversation_id: cid, title: 'Chat', position: 1 }] } };
}
const { browserOpen } = vi.hoisted(() => ({ browserOpen: vi.fn() }));
vi.mock('@wailsjs/runtime/runtime', async original => ({
  ...await original<typeof import('@wailsjs/runtime/runtime')>(), BrowserOpenURL: browserOpen,
  EventsOn: () => () => {},
}));
vi.mock('@wailsjs/go/wailsapi/Workspace', () => ({
  GetActiveWorkspace: async () => snapshot('editor','1'), ListWorkspaces: async () => [],
}));
vi.mock('../lib/waitForWailsBridge', () => ({ waitForWailsBridge: async () => {} }));
vi.mock('../lib/workspaceNavigationWails', () => ({
  setActiveWorkspaceTabForWorkspace: async () => snapshot('chat','2'),
}));

function Links() {
  const open = useOpenContentLink();
  return <><button onClick={() => open('https://example.org')}>Web</button>
    <button onClick={() => open(`assistente://conversation/${cid}`)}>Conversa</button></>;
}
function Host() {
  const open = useWorkspaceChatModalStore(s => s.isOpen);
  return <MemoryRouter><div className="ws-tabs"><button role="tab" aria-selected="true" data-tab-value="chat">Aba de destino</button></div><button id="destino">Destino</button><Modal isOpen={open} title="Mensagem" onClose={() => {}}>
    <ChatLinkSource.Provider value={surface}><Links /></ChatLinkSource.Provider>
  </Modal></MemoryRouter>;
}
afterEach(cleanup);
it.each([true, false])('libera o modal e foca o destino conforme a prontidão do painel (%s)', async ready => {
  await useWorkspaceStore.getState().initialize();
  useWorkspaceChatModalStore.setState({ isOpen: true, boundSurface: surface, boundTabId: 'editor', boundConversationId: 'origem' });
  render(<Host />);
  const dest = document.getElementById('destino')!;
  const deferredFocus = vi.fn(() => false);
  const unregister = registerWorkspacePanelFocus('chat', deferredFocus, () => { dest.focus(); return document.activeElement === dest; }, () => ready);
  try {
    fireEvent.click(screen.getByRole('button', { name: 'Web' }));
    expect(browserOpen).toHaveBeenCalledWith('https://example.org');
    expect(useWorkspaceChatModalStore.getState().isOpen).toBe(true);
    const link = screen.getByRole('button', { name: 'Conversa' });
    link.focus();
    fireEvent.click(link);
    await act(flushWorkspaceNavigation);
    await waitFor(() => expect(ready ? dest : screen.getByRole('tab')).toHaveFocus());
    expect(useWorkspaceChatModalStore.getState().isOpen).toBe(false);
    expect(useWorkspaceStore.getState().workspace?.activeTabId).toBe('chat');
    expect(deferredFocus).not.toHaveBeenCalled();
  } finally { unregister(); }
});
