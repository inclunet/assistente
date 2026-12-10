import { logger } from '../utils/logger';
import type { RetainMessageInteraction } from '../components/chat/MessageInteractionContext';
import { useState, useCallback, useEffect, useLayoutEffect, useRef } from 'react';
import { Message, useChatStore } from '../store/chatStore';
import { MenuItem } from '../components/menu';
import { getMessageMenuItems, MenuItemsOptions } from '../lib/messageMenuItems';
import { ttsService } from '../services/tts';
import { VoiceRole } from '../services/tts/index';
import { messageAudioService } from '../services/messageAudio';
import { stripMarkdown } from '../lib/stripMarkdown';
import { isBackendId } from '../lib/idUtils';
import { translateBackendErrorDiagnostic } from '../lib/providerErrorMessage';
import i18next from 'i18next';

export interface UseContextMenuResult {
  menuVisible: boolean;
  menuPosition: { x: number; y: number };
  menuItems: MenuItem[];
  showMenu: (event: React.MouseEvent, message: Message, isUser: boolean, retain?: RetainMessageInteraction) => void;
  hideMenu: () => void;
}

export function useContextMenu(options: MenuItemsOptions): UseContextMenuResult {
  const [menuVisible, setMenuVisible] = useState(false);
  const [menuPosition, setMenuPosition] = useState({ x: 0, y: 0 });
  const [menuItems, setMenuItems] = useState<MenuItem[]>([]);
  // Guarda referência ao elemento que abriu o menu para restaurar foco
  const triggerElementRef = useRef<HTMLElement | null>(null);
  const triggerConversationIdRef = useRef<string | null>(null);
  const releaseInteractionRef = useRef<(() => void) | null>(null);
  const restoreTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  useEffect(() => () => {
    if (restoreTimerRef.current !== null) clearTimeout(restoreTimerRef.current);
    releaseInteractionRef.current?.();
  }, []);
  const latestOptionsRef = useRef(options);

  // Mantém as ações abertas pelo menu atuais sem recriar os callbacks a cada
  // render. A escrita acontece no layout effect para que um callback disparado
  // depois do commit nunca leia opções de um render concorrente incompleto.
  useLayoutEffect(() => {
    latestOptionsRef.current = options;
  }, [options]);

  const showMenu = useCallback((event: React.MouseEvent, message: Message, isUser: boolean, retain?: RetainMessageInteraction) => {
    event.preventDefault();
    if (restoreTimerRef.current !== null) clearTimeout(restoreTimerRef.current);
    const releasePrevious = releaseInteractionRef.current;
    releaseInteractionRef.current = retain?.() ?? null;
    releasePrevious?.();

    // Guarda o elemento que abriu o menu (ou o target do evento)
    triggerElementRef.current = (event.currentTarget as HTMLElement) || (event.target as HTMLElement);
    triggerConversationIdRef.current = String(message.conversationId || '') || null;

    // Verifica estado de expansão do reasoning no momento de mostrar o menu
    const currentOptions = latestOptionsRef.current;
    const reasoningExpanded = currentOptions.isReasoningExpanded
      ? (typeof currentOptions.isReasoningExpanded === 'function'
          ? currentOptions.isReasoningExpanded(message.id)
          : currentOptions.isReasoningExpanded)
      : false;

    const items = getMessageMenuItems(message, {
      ...currentOptions,
      isUser,
      onAnnounce: currentOptions.onAnnounce,
      isReasoningExpanded: reasoningExpanded,
    });

    setMenuItems(items);
    setMenuPosition({ x: event.clientX, y: event.clientY });
    setMenuVisible(true);
  }, []);

  const hideMenu = useCallback(() => {
    setMenuVisible(false);
    
    // Restaura foco ao elemento que abriu o menu (exceto se edição foi iniciada)
    if (restoreTimerRef.current !== null) clearTimeout(restoreTimerRef.current);
    const focusAtDismiss = document.activeElement;
    restoreTimerRef.current = setTimeout(() => {
      restoreTimerRef.current = null;
      // Verifica se deve pular a restauração de foco (ex: edição iniciada)
      const conversationId = triggerConversationIdRef.current;
      const sessionKey = options.sessionKey;
      const shouldSkip = conversationId && sessionKey
        ? useChatStore.getState().consumeSkipFocusRestore(conversationId, sessionKey)
        : false;
      if (shouldSkip) {
        triggerElementRef.current = null;
        triggerConversationIdRef.current = null;
        releaseInteractionRef.current?.();
        releaseInteractionRef.current = null;
        return;
      }
      
      if (triggerElementRef.current) {
        // A leitura virtual já assumiu o foco; não sair do documento ao
        // terminar o timer de fechamento do menu que abriu essa leitura.
        const active = document.activeElement;
        const reading = active instanceof Element && active.closest('[role="document"],.message-node--reading');
        if (!reading && triggerElementRef.current.isConnected && !triggerElementRef.current.closest('[hidden], [inert], [aria-hidden="true"]') &&
          (!active || active === focusAtDismiss || active === document.body || active === triggerElementRef.current || active.closest('[role="menu"]'))) triggerElementRef.current.focus();
        triggerElementRef.current = null;
      }
      triggerConversationIdRef.current = null;
      releaseInteractionRef.current?.();
      releaseInteractionRef.current = null;
    }, 10);
  }, [options.sessionKey]);

  const readOnly = !!options.isReadOnly?.();
  useLayoutEffect(() => {
    if (menuVisible && readOnly && menuItems.some(item => item.id !== 'read-mode')) hideMenu();
  }, [menuVisible, readOnly, menuItems, hideMenu]);

  // Fecha o menu quando clicar fora (já tratado no ContextMenu, mas como fallback)
  useEffect(() => {
    if (menuVisible) {
      const handleClick = () => hideMenu();
      document.addEventListener('click', handleClick);
      return () => document.removeEventListener('click', handleClick);
    }
  }, [menuVisible, hideMenu]);

  return {
    menuVisible,
    menuPosition,
    menuItems,
    showMenu,
    hideMenu,
  };
}

export interface UseMessageActionsOptions {
  onAnnounce?: (message: string) => void;
}

export function useMessageActions(options: UseMessageActionsOptions = {}) {
  const { onAnnounce } = options;

  const copyMessage = useCallback(
    async (message: Pick<Message, 'content'>, asMarkdown: boolean, isCurrent?: () => boolean) => {
      if (isCurrent && !isCurrent()) throw new Error('chat-message-stale');
      try {
        const text = asMarkdown ? message.content : stripMarkdown(message.content || '');
        await navigator.clipboard.writeText(text);
        if (!isCurrent || isCurrent()) onAnnounce?.(i18next.t('chat.contentCopied'));
      } catch (err) {
        logger.error('Erro ao copiar:', err);
        if (isCurrent) throw err;
        onAnnounce?.(i18next.t('chat.copyFailed'));
      }
    },
    [onAnnounce]
  );

  const speakMessage = useCallback(
    async (message: Pick<Message, 'id' | 'content' | 'role'>, isCurrent?: () => boolean, onStarted?: () => void) => {
      if (isCurrent && !isCurrent()) throw new Error('chat-message-stale');
      if (!message.content || !message.id) return;

      const role: VoiceRole = message.role === 'user' ? 'user' : 'assistant';
      const prefix =
        message.role === 'user'
          ? i18next.t('chat.you')
          : message.role === 'system'
            ? i18next.t('chat.system')
            : i18next.t('chat.assistant');

      const voiceCtx = ttsService.getVoiceContext(role);
      const speechContent = message.role === 'assistant'
        ? translateBackendErrorDiagnostic(message.content, voiceCtx?.language)
        : message.content;
      const plain = stripMarkdown(speechContent);
      if (!voiceCtx) {
        onAnnounce?.(`${prefix}: ${plain}`);
        onStarted?.();
        return;
      }

      messageAudioService.stopCurrentAudio();
      ttsService.stop();

      const backendId = isBackendId(message.id) ? message.id : '';

      if (backendId) {
        const volume = ttsService.getVolume();
        const played = await messageAudioService.speakMessage(backendId, volume, voiceCtx, isCurrent, onStarted);
        if (isCurrent && !isCurrent()) throw new Error('chat-message-stale');
        if (played) return;
      }

      // Fallback: speakAsRole (WebSpeech/SAPI5/SpeakPreview)
      try {
        await ttsService.speakAsRole(plain, role, isCurrent, onStarted);
      } catch (error) {
        if (isCurrent) throw error;
        onAnnounce?.(`${prefix}: ${plain}`);
      }
    },
    [onAnnounce]
  );

  return {
    copyMessage,
    speakMessage,
  };
}
