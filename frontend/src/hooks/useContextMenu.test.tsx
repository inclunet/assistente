/** @vitest-environment jsdom */
import { describe, it, expect, vi, beforeAll, beforeEach, afterEach } from 'vitest';
import i18next from 'i18next';
import { act, renderHook } from '@testing-library/react';
import type { MouseEvent as ReactMouseEvent } from 'react';

import { useContextMenu, useMessageActions } from './useContextMenu';
import { messageFixture } from '../test/chatPresentationFixture';
import type { MenuItem } from '../components/menu';

const getMessageMenuItemsMock = vi.hoisted(() => vi.fn());
const consumeSkipFocusRestoreMock = vi.hoisted(() => vi.fn());

const ttsServiceMock = vi.hoisted(() => ({
  getVolume: vi.fn(() => 0.75),
  hasVoiceConfig: vi.fn(() => true),
  getVoiceContext: vi.fn((): { providerId: string; voiceId: string; model: string; rate: number; language?: string } => ({
    providerId: 'test-provider',
    voiceId: 'test-voice',
    model: 'tts-1',
    rate: 1.0,
  })),
  speakAsRole: vi.fn(async () => {}),
  stop: vi.fn(),
}));

const messageAudioServiceMock = vi.hoisted(() => ({
  speakMessage: vi.fn(),
  stopCurrentAudio: vi.fn(),
  playAudioBase64: vi.fn(),
  playAudioBlob: vi.fn(),
}));

vi.mock('../lib/messageMenuItems', () => ({
  getMessageMenuItems: (...args: unknown[]) => getMessageMenuItemsMock(...args),
}));

vi.mock('../store/chatStore', () => ({
  useChatStore: {
    getState: () => ({ consumeSkipFocusRestore: consumeSkipFocusRestoreMock }),
  },
}));

vi.mock('../services/tts', () => ({
  ttsService: ttsServiceMock,
}));

vi.mock('../services/messageAudio', () => ({
  messageAudioService: messageAudioServiceMock,
}));

describe('useContextMenu', () => {
  beforeEach(() => {
    getMessageMenuItemsMock.mockReturnValue([{ id: 'copy' } as MenuItem]);
    consumeSkipFocusRestoreMock.mockReturnValue(false);
  });

  afterEach(() => {
    vi.clearAllMocks();
  });

  it('exibe menu com posicao e itens', () => {
    const { result } = renderHook(() => useContextMenu({}));

    const target = document.createElement('button');
    const event = {
      preventDefault: vi.fn(),
      currentTarget: target,
      target,
      clientX: 12,
      clientY: 24,
    } as unknown as ReactMouseEvent;

    act(() => {
      result.current.showMenu(event, { id: 1, content: 'Oi' } as never, true);
    });

    expect(result.current.menuVisible).toBe(true);
    expect(result.current.menuPosition).toEqual({ x: 12, y: 24 });
    expect(result.current.menuItems).toHaveLength(1);
  });

  it('mantém showMenu estável e usa as ações da opção mais recente', () => {
    const firstDelete = vi.fn();
    const latestDelete = vi.fn();
    const firstOptions = { onDelete: firstDelete };
    const { result, rerender } = renderHook(
      ({ options }) => useContextMenu(options),
      { initialProps: { options: firstOptions } },
    );
    const stableShowMenu = result.current.showMenu;

    rerender({ options: { onDelete: latestDelete } });

    const target = document.createElement('button');
    const event = {
      preventDefault: vi.fn(),
      currentTarget: target,
      target,
      clientX: 1,
      clientY: 2,
    } as unknown as ReactMouseEvent;
    act(() => {
      result.current.showMenu(event, { id: 1, content: 'Oi' } as never, true);
    });

    expect(result.current.showMenu).toBe(stableShowMenu);
    expect(getMessageMenuItemsMock).toHaveBeenLastCalledWith(
      expect.anything(),
      expect.objectContaining({ onDelete: latestDelete }),
    );
    expect(getMessageMenuItemsMock).not.toHaveBeenLastCalledWith(
      expect.anything(),
      expect.objectContaining({ onDelete: firstDelete }),
    );
  });

  it('fecha o menu completo na perda de sincronização e mantém aberto o menu de leitura', () => {
    vi.useFakeTimers();
    const trigger = document.createElement('button');
    const entry = document.createElement('button');
    document.body.append(trigger, entry);
    const release = vi.fn();
    const message = messageFixture({ content: 'Oi' });
    const event = { preventDefault() {}, currentTarget: trigger, clientX: 0, clientY: 0 } as unknown as ReactMouseEvent;
    const { result, rerender, unmount } = renderHook(({ readOnly }) => useContextMenu({ isReadOnly: () => readOnly }),
      { initialProps: { readOnly: false } });
    try {
      act(() => result.current.showMenu(event, message, true, () => release));
      expect(result.current.menuVisible).toBe(true);
      entry.focus();
      rerender({ readOnly: true });
      expect(result.current.menuVisible).toBe(false);
      expect(release).not.toHaveBeenCalled();
      act(() => vi.runAllTimers());
      expect(trigger).toHaveFocus();
      expect(release).toHaveBeenCalledTimes(1);

      getMessageMenuItemsMock.mockReturnValueOnce([{ id: 'read-mode' }]);
      act(() => result.current.showMenu(event, message, true, () => release));
      rerender({ readOnly: true });
      act(() => vi.runAllTimers());
      expect(result.current.menuVisible).toBe(true);
      expect(release).toHaveBeenCalledTimes(1);
    } finally {
      unmount();
      trigger.remove();
      entry.remove();
      vi.useRealTimers();
    }
  });

  it('restaura foco ao esconder menu', async () => {
    vi.useFakeTimers();
    const { result } = renderHook(() => useContextMenu({}));

    const target = document.createElement('button');
    target.tabIndex = 0;
    document.body.appendChild(target);
    target.focus();

    const event = {
      preventDefault: vi.fn(),
      currentTarget: target,
      target,
      clientX: 0,
      clientY: 0,
    } as unknown as ReactMouseEvent;

    act(() => {
      result.current.showMenu(event, { id: 1, content: 'Oi' } as never, true);
      result.current.hideMenu();
    });

    act(() => {
      vi.runAllTimers();
    });

    expect(document.activeElement).toBe(target);

    vi.useRealTimers();
  });

  it('nao restaura foco quando store sinaliza skip', () => {
    consumeSkipFocusRestoreMock.mockReturnValue(true);
    vi.useFakeTimers();
    const { result } = renderHook(() => useContextMenu({ sessionKey: 'surface:conversation-1' }));

    const target = document.createElement('button');
    target.tabIndex = 0;

    const event = {
      preventDefault: vi.fn(),
      currentTarget: target,
      target,
      clientX: 0,
      clientY: 0,
    } as unknown as ReactMouseEvent;

    act(() => {
      result.current.showMenu(event, { id: 1, conversationId: 'conversation-1', content: 'Oi' } as never, true);
      result.current.hideMenu();
    });

    act(() => {
      vi.runAllTimers();
    });

    expect(document.activeElement).not.toBe(target);
    expect(consumeSkipFocusRestoreMock).toHaveBeenCalledWith('conversation-1', 'surface:conversation-1');
    vi.useRealTimers();
  });

  it('não retira foco do documento aberto pela ação do menu após o timer', () => {
    vi.useFakeTimers();
    const { result } = renderHook(() => useContextMenu({}));
    const trigger = document.createElement('button');
    const reading = document.createElement('div');
    reading.setAttribute('role', 'document'); reading.tabIndex = -1;
    document.body.append(trigger, reading);
    const event = { preventDefault: vi.fn(), currentTarget: trigger, target: trigger, clientX: 0, clientY: 0 } as unknown as ReactMouseEvent;
    act(() => {
      result.current.showMenu(event, { id: 1, content: 'Oi' } as never, false);
      reading.focus(); result.current.hideMenu(); vi.runAllTimers();
    });
    expect(reading).toHaveFocus();
    trigger.remove(); reading.remove(); vi.useRealTimers();
  });
});

describe('useMessageActions', () => {
  beforeAll(async () => {
    // The hook now translates feedback; keep this fixture's original UX assertion.
    await i18next.init({
      lng: 'pt-BR',
      resources: {
        'pt-BR': { translation: {
          chat: {
            contentCopied: 'Mensagem copiada.',
            copyFailed: 'Erro ao copiar mensagem.',
            errors: {
              agentResponseFailed: 'Falha na resposta do agente:',
              providerErrors: {
                authentication: 'O provedor recusou a autenticação. Confira a credencial configurada.',
              },
            },
          },
        } },
        es: { translation: {
          chat: { errors: {
            agentResponseFailed: 'Falló la respuesta del agente:',
            providerErrors: {
              authentication: 'El proveedor rechazó la autenticación. Comprueba la credencial configurada.',
            },
          } },
        } },
      },
    });
  });
  beforeEach(() => {
    vi.clearAllMocks();
    ttsServiceMock.getVolume.mockReturnValue(0.75);
    ttsServiceMock.getVoiceContext.mockReturnValue({
      providerId: 'test-provider',
      voiceId: 'test-voice',
      model: 'tts-1',
      rate: 1.0,
    });
    Object.defineProperty(globalThis.navigator, 'clipboard', {
      value: {
        writeText: vi.fn().mockResolvedValue(undefined),
      },
      configurable: true,
    });
  });

  it('copia mensagem e anuncia sucesso', async () => {
    const announce = vi.fn();
    const { result } = renderHook(() => useMessageActions({ onAnnounce: announce }));

    await act(async () => {
      await result.current.copyMessage({ content: 'Teste' } as never, false);
    });

    expect(navigator.clipboard.writeText).toHaveBeenCalledWith('Teste');
    expect(announce).toHaveBeenCalledWith('Mensagem copiada.');
  });

  it('reproduz audio do banco quando disponivel', async () => {
    messageAudioServiceMock.speakMessage.mockResolvedValue(true);
    ttsServiceMock.hasVoiceConfig.mockReturnValue(true);

    const { result } = renderHook(() => useMessageActions());

    await act(async () => {
      await result.current.speakMessage({ id: '01926b90-7a5a-7c4e-8d3f-00000000000a', content: 'Ola', role: 'assistant' } as never);
    });

    expect(messageAudioServiceMock.speakMessage).toHaveBeenCalledWith('01926b90-7a5a-7c4e-8d3f-00000000000a', 0.75, {
      providerId: 'test-provider',
      voiceId: 'test-voice',
      model: 'tts-1',
      rate: 1.0,
    }, undefined, undefined);
    expect(ttsServiceMock.speakAsRole).not.toHaveBeenCalled();
  });

  it('usa speakAsRole quando backend falha', async () => {
    messageAudioServiceMock.speakMessage.mockResolvedValue(false);
    ttsServiceMock.hasVoiceConfig.mockReturnValue(true);

    const { result } = renderHook(() => useMessageActions());

    await act(async () => {
      await result.current.speakMessage({ id: '01926b90-7a5a-7c4e-8d3f-00000000000b', content: 'Teste', role: 'assistant' } as never);
    });

    expect(ttsServiceMock.speakAsRole).toHaveBeenCalledWith('Teste', 'assistant', undefined, undefined);
  });

  it('fala o diagnóstico do provider traduzido no fallback WebSpeech', async () => {
    messageAudioServiceMock.speakMessage.mockResolvedValue(false);
    ttsServiceMock.getVoiceContext.mockReturnValue({ providerId: 'test-provider', voiceId: 'voice', model: 'tts-1', rate: 1, language: 'es-ES' });
    await i18next.changeLanguage('pt-BR');
    const { result } = renderHook(() => useMessageActions());

    await act(async () => {
      await result.current.speakMessage({
        id: '1712345678901-diagnostic',
        content: 'Falha na resposta do agente: provider_error:v1:authentication:',
        role: 'assistant',
      } as never);
    });

    expect(ttsServiceMock.speakAsRole).toHaveBeenCalledWith(
      'Falló la respuesta del agente: El proveedor rechazó la autenticación. Comprueba la credencial configurada.',
      'assistant', undefined, undefined,
    );
  });

  it('não reproduz quando sem config de voz', async () => {
    ttsServiceMock.getVoiceContext.mockReturnValue(undefined as never);

    const { result } = renderHook(() => useMessageActions());

    await act(async () => {
      await result.current.speakMessage({ id: '01926b90-7a5a-7c4e-8d3f-00000000000c', content: 'Teste', role: 'assistant' } as never);
    });

    expect(messageAudioServiceMock.speakMessage).not.toHaveBeenCalled();
    expect(ttsServiceMock.speakAsRole).not.toHaveBeenCalled();
  });

  it('usa fallback para IDs não-UUID (não chama backend)', async () => {
    ttsServiceMock.hasVoiceConfig.mockReturnValue(true);

    const { result } = renderHook(() => useMessageActions());

    await act(async () => {
      await result.current.speakMessage({ id: '1712345678901-abc3d5e9f', content: 'Teste', role: 'assistant' } as never);
    });

    expect(messageAudioServiceMock.speakMessage).not.toHaveBeenCalled();
    expect(ttsServiceMock.speakAsRole).toHaveBeenCalledWith('Teste', 'assistant', undefined, undefined);
  });

  it('usa SpeakMessage para IDs UUID', async () => {
    messageAudioServiceMock.speakMessage.mockResolvedValue(true);
    ttsServiceMock.hasVoiceConfig.mockReturnValue(true);

    const { result } = renderHook(() => useMessageActions());

    await act(async () => {
      await result.current.speakMessage({ id: '01926b90-7a5a-7c4e-8d3f-00000000002a', content: 'Ola', role: 'assistant' } as never);
    });

    expect(messageAudioServiceMock.speakMessage).toHaveBeenCalledWith('01926b90-7a5a-7c4e-8d3f-00000000002a', 0.75, {
      providerId: 'test-provider',
      voiceId: 'test-voice',
      model: 'tts-1',
      rate: 1.0,
    }, undefined, undefined);
    expect(ttsServiceMock.speakAsRole).not.toHaveBeenCalled();
  });
});
