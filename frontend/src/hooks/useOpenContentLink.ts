import { createContext, useCallback, useContext } from 'react';
import { flushSync } from 'react-dom';
import { useNavigate } from 'react-router-dom';
import { useModalId } from '../components/ui/Modal';
import { queueWorkspacePanelFocus } from '../components/workspace/workspacePanelFocusRegistry';
import { getModalRegistrySnapshot, isModalOpen } from '../lib/modalRegistry';
import { openContentLink } from '../lib/deepLinks';
import type { ChatSurfaceIdentity } from '../services/chatSessionRegistry';
import { useWorkspaceChatModalStore } from '../store/workspaceChatModalStore';
import { useWorkspaceStore } from '../store/workspaceStore';

export const ChatLinkSource = createContext<ChatSurfaceIdentity | null>(null);

export const ExitLinkReading = createContext<(() => void) | undefined>(undefined);

export function useOpenContentLink() {
  const source = useContext(ChatLinkSource);
  const exitReading = useContext(ExitLinkReading);
  const modalId = useModalId();
  const navigate = useNavigate();
  return useCallback((url: string) => {
    const workspaceId = useWorkspaceStore.getState().workspace?.id;
    let previousFocus = document.activeElement;
    const sourceMessage = previousFocus?.closest('.message-node');
    openContentLink(url, {
      navigate,
      focusTab: tabId => {
        const current = () => {
          const ws = useWorkspaceStore.getState().workspace;
          return !!ws && ws.id === workspaceId && ws.activeTabId === tabId && !isModalOpen() &&
            (window.location.hash === '' || window.location.hash.split('?')[0] === '#/') &&
            (document.activeElement === previousFocus || document.activeElement === sourceMessage || document.activeElement === document.body);
        };
        const focusSelectedTab = () => {
          if (!current()) return;
          const selected = document.querySelector<HTMLButtonElement>('.ws-tabs button[role="tab"][aria-selected="true"]');
          if (selected?.dataset.tabValue === tabId) selected.focus();
        };
        if (useWorkspaceStore.getState().workspace?.activeTabId === tabId) {
          queueWorkspacePanelFocus(tabId, current, undefined, focusSelectedTab, undefined, true);
        }
      },
    }, () => {
      if (source?.surfaceType !== 'modal') {
        exitReading?.();
        return true;
      }
      const modal = useWorkspaceChatModalStore.getState();
      const registry = getModalRegistrySnapshot();
      if (!modal.isOpen || !modalId || registry.topID !== modalId || registry.ids.length !== 1 ||
        modal.boundTabId !== source.tabId || modal.boundConversationId !== source.conversationId ||
        modal.boundSurface?.sessionKey !== source.sessionKey) return false;
      flushSync(() => modal.close());
      previousFocus = document.activeElement;
      return !isModalOpen();
    });
  }, [exitReading, modalId, navigate, source]);
}
