import { ChatSessionView } from './ChatSessionView';
import type { ChatToolbarConversationChangeHandler } from './ChatToolbar';
import type { ChatSurfaceIdentity } from '../../services/chatSessionRegistry';
import type {
  ChatSurfaceSendContext,
  ChatSurfaceSendHandler,
} from './ChatSurfaceController';
import { useChatConversationInfo } from './ChatSurfaceController';

export type ChatPanelSendContext = ChatSurfaceSendContext;
export type ChatPanelSendHandler = ChatSurfaceSendHandler;

/**
 * Solicitação de troca de conversa originada no HistoryPicker do toolbar. A
 * superfície de chat é "controlada": ela não decide o que trocar a conversa
 * significa — apenas notifica o dono (página, modal, etc.), que reage atualizando
 * a identidade da superfície que passa para baixo (ex.: `tab.conversation_id` na
 * página; `setBoundConversation` no modal embutido).
 *
 * Alias do tipo do `ChatToolbar` (origem do contrato) para não driftar.
 */
export type ChatPanelConversationChangeHandler = ChatToolbarConversationChangeHandler;

export interface ChatPanelProps {
  surface: ChatSurfaceIdentity;
  onSend: ChatPanelSendHandler;
  onRequestConversationChange?: ChatPanelConversationChangeHandler;
  showShortcutsHelp?: boolean;
  profileSlug?: string;
}

export function useEffectiveProfileSlug(conversationId?: string | null): string | undefined {
  return useChatConversationInfo(conversationId)?.profileSlug;
}

export function ChatPanel({
  surface,
  onSend,
  onRequestConversationChange,
  showShortcutsHelp,
  profileSlug,
}: ChatPanelProps) {
  const variant = surface.surfaceType === 'embedded' || surface.surfaceType === 'modal'
    ? 'embedded'
    : 'page';
  const effectiveProfileSlug = useEffectiveProfileSlug(surface.conversationId) ?? profileSlug;

  return (
    <ChatSessionView
      variant={variant}
      surface={surface}
      onSend={(content, mediaFiles, origin, command) => onSend(content, mediaFiles, {
        conversationId: surface.conversationId || origin.conversationId || null,
        origin,
        command,
      })}
      onRequestConversationChange={onRequestConversationChange}
      showShortcutsHelp={showShortcutsHelp}
      profileSlug={effectiveProfileSlug}
    />
  );
}
