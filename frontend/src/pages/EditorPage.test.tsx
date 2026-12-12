import { describe, it, expect, vi, beforeEach } from 'vitest';
import type { ReactNode } from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { EditorGetFileInfo, EditorReadFile, EditorWriteFile } from '@wailsjs/go/wailsapi/Editor';
import { GetProfile } from '@wailsjs/go/wailsapi/Profiles';

const openToolbarMenuSpy = vi.fn();
const updateWorkspaceTabSpy = vi.hoisted(() => vi.fn().mockResolvedValue(undefined));
const editorPageMocks = vi.hoisted(() => {
  const revealSlideMarkdown = '## Slide 2\nselected rich text';
  const runtimeHandlers: Record<string, Array<(data: unknown) => void>> = {};
  const offsetToPosition = (text: string, offset: number) => {
    const safeOffset = Math.max(0, Math.min(offset, text.length));
    const before = text.slice(0, safeOffset);
    const lines = before.split('\n');
    return { lineNumber: lines.length, column: lines[lines.length - 1].length + 1 };
  };
  const positionToOffset = (text: string, position: { lineNumber: number; column: number }) => {
    const lines = text.split('\n');
    let offset = 0;
    for (let i = 0; i < Math.max(0, position.lineNumber - 1); i += 1) {
      offset += (lines[i]?.length ?? 0) + 1;
    }
    return offset + Math.max(0, position.column - 1);
  };
  const state = {
    registeredAdapter: null as unknown,
    editorContentAreaProps: null as Record<string, unknown> | null,
    mountEditorsAutomatically: true,
    initialRevealSlideIndex: 0,
    markdownModelValue: '',
    markdownSelectionStartOffset: 0,
    markdownSelectionEndOffset: 0,
    markdownCursorOffset: 0,
    markdownHasFocus: true,
    markdownSelectionListener: null as (() => void) | null,
    markdownModelContentListener: null as (() => void) | null,
    richSelectionListener: null as (() => void) | null,
    richDocText: 'selected rich text',
    markdownEditor: null as unknown,
    markdownDomNode: null as HTMLElement | null,
    markdownFocus: vi.fn(),
    markdownSetSelection: vi.fn(),
    markdownSetPosition: vi.fn(),
    markdownRevealRangeInCenter: vi.fn(),
    markdownRevealPositionInCenter: vi.fn(),
    richChainFocus: vi.fn(),
    richSetTextSelection: vi.fn(),
    richInsertContent: vi.fn(),
    richRun: vi.fn().mockReturnValue(true),
    richViewFocus: vi.fn(),
    requestQuestionnaire: vi.fn(),
    richEditor: null as unknown,
    editorListeners: new Set<(state: unknown) => void>(),
    workspaceState: {
      id: 'ws-1',
      tabs: [] as Array<{ id: string; type: string }>,
      activeTabId: null as string | null,
    },
    authState: {
      user: null as { userId: string; sessionId: string; role: string } | null,
      isAuthenticated: false,
    },
    commandSurfaceGetter: null as (() => unknown) | null,
    commandSurfaceSubscribe: null as ((invalidate: () => void) => () => void) | null,
    chatModalIsOpen: true,
    chatModalConversationId: 'conv-1',
    chatModalListeners: new Set<() => void>(),
    requestOpen: vi.fn(),
    closeModal: vi.fn(),
    setAdapterError: vi.fn(),
    bumpFocus: vi.fn(),
    waitForChatDone: vi.fn(),
    waitForEditorPatch: vi.fn(),
    getMaxMessageId: vi.fn(),
    runtimeHandlers,
    emitRuntimeEvent: (name: string, data: unknown) => {
      for (const handler of [...(runtimeHandlers[name] ?? [])]) {
        handler(data);
      }
    },
    emitMarkdownModelContentChange: () => {
      state.markdownModelContentListener?.();
    },
    notifyEditorStore: () => {
      for (const listener of [...state.editorListeners]) listener(editorStoreState);
    },
  };
  state.markdownEditor = {
    getModel: () => ({
      getValue: () => state.markdownModelValue,
      getValueInRange: () => state.markdownModelValue.slice(state.markdownSelectionStartOffset, state.markdownSelectionEndOffset),
      getOffsetAt: (position: { lineNumber: number; column: number }) => positionToOffset(state.markdownModelValue, position),
      getPositionAt: (offset: number) => offsetToPosition(state.markdownModelValue, offset),
    }),
    getSelection: () => ({
      getStartPosition: () => offsetToPosition(state.markdownModelValue, state.markdownSelectionStartOffset),
      getEndPosition: () => offsetToPosition(state.markdownModelValue, state.markdownSelectionEndOffset),
    }),
    getPosition: () => offsetToPosition(state.markdownModelValue, state.markdownCursorOffset),
    hasTextFocus: () => state.markdownHasFocus,
    onDidChangeCursorSelection: (listener: () => void) => {
      state.markdownSelectionListener = listener;
      return {
        dispose: () => {
          if (state.markdownSelectionListener === listener) state.markdownSelectionListener = null;
        },
      };
    },
    onDidChangeModelContent: (listener: () => void) => {
      state.markdownModelContentListener = listener;
      return {
        dispose: () => {
          if (state.markdownModelContentListener === listener) state.markdownModelContentListener = null;
        },
      };
    },
    focus: state.markdownFocus,
    getDomNode: () => state.markdownDomNode,
    setSelection: state.markdownSetSelection,
    setPosition: state.markdownSetPosition,
    revealRangeInCenter: state.markdownRevealRangeInCenter,
    revealPositionInCenter: state.markdownRevealPositionInCenter,
  };
  state.richEditor = {
    state: {
      selection: {
        from: 1,
        to: 19,
        empty: false,
      },
      doc: {
        content: { size: revealSlideMarkdown.length },
        textBetween: (from: number, to: number) => {
          const text = state.richDocText || revealSlideMarkdown;
          const start = Math.max(0, from - 1);
          const end = Math.max(start, to - 1);
          return text.slice(start, end);
        },
        descendants: (callback: (node: { text?: string }, pos: number) => void) => {
          callback({ text: state.richDocText }, 1);
        },
        cut: () => ({ markdown: revealSlideMarkdown }),
      },
    },
    storage: {
      markdown: {
        serializer: {
          serialize: (node: { markdown?: string }) => node.markdown || '',
        },
        getMarkdown: () => revealSlideMarkdown,
      },
    },
    commands: { focus: vi.fn() },
    chain: () => {
      const chain = {
        focus: (position?: unknown) => {
          state.richChainFocus(position);
          return chain;
        },
        setTextSelection: (range: { from: number; to: number }) => {
          state.richSetTextSelection(range);
          return chain;
        },
        insertContent: (content: unknown) => {
          state.richInsertContent(content);
          return chain;
        },
        run: () => state.richRun(),
      };
      return chain;
    },
    view: { focus: state.richViewFocus, hasFocus: () => true },
    isFocused: true,
    on: (event: string, listener: () => void) => {
      if (event === 'selectionUpdate') state.richSelectionListener = listener;
    },
    off: (event: string, listener: () => void) => {
      if (event === 'selectionUpdate' && state.richSelectionListener === listener) {
        state.richSelectionListener = null;
      }
    },
  };
  return state;
});

const editorStoreState = {
  documents: {} as Record<
    string,
    { id: string; title: string; markdown: string; mode: string; filePath?: string | null; draftId?: string | null; isDirty?: boolean; readOnly?: boolean }
  >,
  autoSaveEnabled: true,
  editorProfileSlug: 'editor-texto',
  createDocument: vi.fn(),
  setDocMarkdown: vi.fn(),
  renameDocument: vi.fn(),
  setDocFilePath: vi.fn(),
  setDocDraftId: vi.fn(),
  setDocDirty: vi.fn(),
  setDocProjection: vi.fn(),
  toggleAutoSave: vi.fn(),
  setEditorProfileSlug: vi.fn(),
  hydrate: vi.fn(),
  setDocMode: vi.fn(),
  getDocument: vi.fn(),
  removeDocument: vi.fn(),
  workspaceHydration: { workspaceId: 'ws-1', status: 'loaded' as const },
  claimWorkspaceHydration: vi.fn(() => false),
  completeWorkspaceHydration: vi.fn(),
  cancelWorkspaceHydration: vi.fn(),
};

vi.mock('react-i18next', () => ({
  initReactI18next: { type: '3rdParty', init: () => {} },
  useTranslation: () => ({
    t: (_key: string, fallback?: string) => fallback ?? _key,
  }),
}));

vi.mock('../store/settingsStore', () => ({
  useSettingsStore: (selector: (state: unknown) => unknown) =>
    selector({
      config: {
        decisionAlertSound: false,
        editor: { externalChange: 'autoReload' },
      },
    }),
}));

vi.mock('../store/editorStore', () => ({
  useEditorStore: Object.assign(
    (selector: (state: typeof editorStoreState) => unknown) => selector(editorStoreState),
    {
      getState: () => editorStoreState,
      subscribe: (listener: (state: unknown) => void) => {
        editorPageMocks.editorListeners.add(listener);
        return () => editorPageMocks.editorListeners.delete(listener);
      },
    }
  ),
}));

vi.mock('../store/authStore', () => ({
  useAuthStore: Object.assign(
    (selector: (state: typeof editorPageMocks.authState) => unknown) => selector(editorPageMocks.authState),
    {
      getState: () => editorPageMocks.authState,
      subscribe: () => () => {},
    },
  ),
}));

vi.mock('../store/workspaceStore', () => ({
  useWorkspaceStore: Object.assign(
    (selector: (state: Record<string, unknown>) => unknown) => selector({
      addTab: vi.fn(),
      updateTab: updateWorkspaceTabSpy,
      workspace: { ...editorPageMocks.workspaceState, profile: undefined },
      getActiveTab: () => undefined,
      isInitialized: true,
    }),
    { getState: () => ({ workspace: editorPageMocks.workspaceState, addTab: vi.fn(), getActiveTab: () => undefined }), subscribe: () => () => {} }
  ),
  useActiveTab: () => undefined,
}));

vi.mock('../components/workspace/useWorkspaceCommandSurface', () => ({
  useWorkspaceCommandSurface: (
    _surfaceType: string,
    getter: () => unknown,
    subscribe?: (invalidate: () => void) => () => void,
  ) => {
    editorPageMocks.commandSurfaceGetter = getter;
    editorPageMocks.commandSurfaceSubscribe = subscribe ?? null;
  },
}));

vi.mock('../store/chatStore', () => ({
  useChatStore: Object.assign(
    (selector?: (s: Record<string, unknown>) => unknown) => {
      const state: Record<string, unknown> = {
        conversationInfoById: { 'conv-1': { id: 'conv-1', title: 'Chat' } },
        createConversation: vi.fn(),
        getConversationMessages: () => [],
      };
      return typeof selector === 'function' ? selector(state) : state;
    },
    { getState: () => ({ conversationInfoById: { 'conv-1': { id: 'conv-1', title: 'Chat' } }, loadConversationSession: vi.fn().mockResolvedValue(undefined), createConversation: vi.fn(), getConversationMessages: () => [] }), subscribe: () => () => {} },
  ),
}));

vi.mock('../store/questionnaireUIStore', () => ({
  useQuestionnaireUIStore: (selector?: (s: { request: () => void }) => unknown) => {
    const state = { request: editorPageMocks.requestQuestionnaire };
    return selector ? selector(state) : state;
  },
}));

vi.mock('../store/uiStore', () => ({
  useUIStore: (selector?: (s: Record<string, unknown>) => unknown) => {
    const s = { addToast: vi.fn() };
    return selector ? selector(s) : s;
  },
}));

vi.mock('../hooks/useEditorTabsKeyboardShortcuts', () => ({
  useEditorTabsKeyboardShortcuts: () => {},
}));

vi.mock('../hooks/useEditorInlineChatPatch', () => ({
  useEditorInlineChatPatch: () => ({
    waitForChatDone: editorPageMocks.waitForChatDone,
    waitForEditorPatch: editorPageMocks.waitForEditorPatch,
    getMaxMessageId: editorPageMocks.getMaxMessageId,
  }),
}));

vi.mock('./useRichEditorFlushEvents', () => ({
  useRichEditorFlushEvents: () => {},
}));

vi.mock('../hooks/useDebouncedValue', () => ({
  useDebouncedValue: (value: unknown) => value,
}));

vi.mock('../hooks/useAnchoredContextMenu', () => ({
  useAnchoredContextMenu: () => ({
    menu: { visible: false, x: 0, y: 0, items: [], ariaLabel: 'Menu' },
    openForTrigger: openToolbarMenuSpy,
    closeMenu: vi.fn(),
    onSelectItem: vi.fn(),
    triggerElementRef: { current: null },
  }),
}));

vi.mock('../components/ui/Toolbar', async () => {
  const React = await import('react');
  return {
    Toolbar: ({ left, right, actions }: { left?: ReactNode; right?: ReactNode; actions?: Array<{ key: string; label: string; onClick?: () => void; onMouseDown?: () => void; disabled?: boolean }> }) => (
      <div>
        {left}
        {right}
        {actions?.map((action) => (
          <button key={action.key} onClick={action.onClick} onMouseDown={action.onMouseDown} disabled={action.disabled}>
            {action.label}
          </button>
        ))}
      </div>
    ),
    ToolbarButton: React.forwardRef<HTMLButtonElement, { label: string; onClick?: (event: React.MouseEvent<HTMLButtonElement>) => void; onMouseDown?: (event: React.MouseEvent<HTMLButtonElement>) => void; disabled?: boolean }>(
      ({ label, onClick, onMouseDown, disabled }, ref) => (
        <button ref={ref} type="button" onClick={onClick} onMouseDown={onMouseDown} disabled={disabled}>
          {label}
        </button>
      )
    ),
  };
});

vi.mock('../components/editor/EditorTabs', () => ({
  EditorTabs: () => <div>Tabs</div>,
}));

vi.mock('../components/editor/EditorContentArea', async () => {
  const React = await import('react');
  return {
    EditorContentArea: (props: Record<string, unknown>) => {
      editorPageMocks.editorContentAreaProps = props;
      React.useEffect(() => {
        if (editorPageMocks.mountEditorsAutomatically) {
          (props.onMonacoMount as ((editor: unknown, monaco: unknown) => void) | undefined)?.(editorPageMocks.markdownEditor, {});
          (props.onRichEditorReady as ((editor: unknown) => void) | undefined)?.(editorPageMocks.richEditor);
        }
        (props.onRevealSlideIndexChange as ((index: number) => void) | undefined)?.(editorPageMocks.initialRevealSlideIndex);
        return () => {
          (props.onRichEditorReady as ((editor: unknown) => void) | undefined)?.(null);
        };
      }, []);
      return <div>Content</div>;
    },
  };
});

vi.mock('../components/pickers/ProfilePicker', () => ({
  ProfilePicker: ({ label }: { label: string }) => <div>{label}</div>,
}));

vi.mock('../components/ui/CodeEditor', () => ({
  CodeEditor: () => <div>Editor</div>,
}));

vi.mock('../components/editor/RichTextEditor', async () => {
  const React = await import('react');
  return {
    RichTextEditor: React.forwardRef<HTMLDivElement>(() => <div>Rich</div>),
  };
});

vi.mock('../components/ui/MarkdownRenderer', () => ({
  MarkdownRenderer: () => <div>Preview</div>,
}));

vi.mock('../components/editor/MermaidEditorModal', () => ({
  MermaidEditorModal: () => null,
}));

vi.mock('../store/workspaceChatModalStore', () => ({
  useWorkspaceChatModalStore: Object.assign(
    (selector?: (s: { isOpen: boolean }) => unknown) => {
      const state = { isOpen: editorPageMocks.chatModalIsOpen };
      return typeof selector === 'function' ? selector(state) : state;
    },
    {
      subscribe: (listener: () => void) => {
        editorPageMocks.chatModalListeners.add(listener);
        return () => { editorPageMocks.chatModalListeners.delete(listener); };
      },
      getState: () => ({
        isOpen: editorPageMocks.chatModalIsOpen,
        boundTabId: 'tab-1',
        boundConversationId: editorPageMocks.chatModalConversationId,
        requestOpen: editorPageMocks.requestOpen,
        close: editorPageMocks.closeModal,
        setAdapterError: editorPageMocks.setAdapterError,
        bumpFocus: editorPageMocks.bumpFocus,
      }),
    },
  ),
}));

vi.mock('../hooks/useRegisterWorkspaceChatAdapter', () => ({
  useRegisterWorkspaceChatAdapter: vi.fn((_tabId: string | undefined, adapter: unknown) => {
    editorPageMocks.registeredAdapter = adapter;
  }),
}));

vi.mock('../components/menu', () => ({
  Menu: () => null,
}));

vi.mock('@wailsjs/runtime/runtime', () => ({
  EventsOn: (name: string, handler: (data: unknown) => void) => {
    const handlers = editorPageMocks.runtimeHandlers[name] ?? [];
    handlers.push(handler);
    editorPageMocks.runtimeHandlers[name] = handlers;
    return () => {
      const current = editorPageMocks.runtimeHandlers[name] ?? [];
      editorPageMocks.runtimeHandlers[name] = current.filter((item) => item !== handler);
    };
  },
}));

vi.mock('@wailsjs/go/wailsapi/Editor', () => ({
  EditorDeleteDraft: vi.fn(),
  EditorGetFileInfo: vi.fn(),
  // Throw síncrono (não Promise rejeitada): setSessionLoaded roda no effect
  // dentro do act(render). Promise rejeitada deixa sessionLoaded=false na
  // closure de syncAssistedChangeForTab e quebra os testes de tool edit_file.
  EditorLoadState: vi.fn(() => {
    throw new Error('editor state unavailable in test');
  }),
  EditorOpenFile: vi.fn(),
  EditorReadDraft: vi.fn(),
  EditorReadFile: vi.fn(),
  EditorSaveFileDialog: vi.fn(),
  EditorSaveState: vi.fn().mockResolvedValue(undefined),
  EditorUnwatchFile: vi.fn().mockResolvedValue(undefined),
  EditorWatchFile: vi.fn().mockResolvedValue(undefined),
  EditorWriteDraft: vi.fn(),
  EditorWriteFile: vi.fn(),
}));

vi.mock('@wailsjs/go/wailsapi/Profiles', () => ({
  GetProfile: vi.fn(),
}));

import EditorPage from './EditorPage';
import {
  canFocusWorkspacePanelImmediately,
  getWorkspacePanelImmediateFocusHandler,
  requestWorkspacePanelFocus,
} from '../components/workspace/workspacePanelFocusRegistry';
import { captureEditorPresentationTarget } from '../lib/commandEditorPresentation';
import { captureEditorModeTarget, captureEditorViewFocusTarget } from '../lib/commandEditorMode';

describe('EditorPage', () => {
  beforeEach(() => {
    editorStoreState.documents = {};
    editorPageMocks.editorListeners.clear();
    editorPageMocks.workspaceState = { id: 'ws-1', tabs: [], activeTabId: null };
    editorPageMocks.authState = { user: null, isAuthenticated: false };
    editorPageMocks.commandSurfaceGetter = null;
    editorPageMocks.commandSurfaceSubscribe = null;
    editorPageMocks.registeredAdapter = null;
    editorPageMocks.editorContentAreaProps = null;
    editorPageMocks.markdownDomNode?.remove();
    editorPageMocks.markdownDomNode = document.createElement('textarea');
    document.body.append(editorPageMocks.markdownDomNode);
    editorPageMocks.mountEditorsAutomatically = true;
    editorPageMocks.initialRevealSlideIndex = 0;
    editorPageMocks.markdownModelValue = '';
    editorPageMocks.markdownSelectionStartOffset = 0;
    editorPageMocks.markdownSelectionEndOffset = 0;
    editorPageMocks.markdownCursorOffset = 0;
    editorPageMocks.markdownHasFocus = true;
    editorPageMocks.chatModalIsOpen = true;
    editorPageMocks.chatModalConversationId = 'conv-1';
    editorPageMocks.chatModalListeners.clear();
    editorPageMocks.markdownSelectionListener = null;
    editorPageMocks.markdownModelContentListener = null;
    editorPageMocks.richSelectionListener = null;
    editorPageMocks.richDocText = 'selected rich text';
    editorPageMocks.markdownFocus.mockReset();
    editorPageMocks.markdownFocus.mockImplementation(() => editorPageMocks.markdownDomNode?.focus());
    editorPageMocks.markdownSetSelection.mockReset();
    editorPageMocks.markdownSetPosition.mockReset();
    editorPageMocks.markdownRevealRangeInCenter.mockReset();
    editorPageMocks.markdownRevealPositionInCenter.mockReset();
    editorPageMocks.richChainFocus.mockReset();
    editorPageMocks.richSetTextSelection.mockReset();
    editorPageMocks.richInsertContent.mockReset();
    editorPageMocks.richRun.mockReset();
    editorPageMocks.richRun.mockReturnValue(true);
    editorPageMocks.richViewFocus.mockReset();
    editorPageMocks.requestQuestionnaire.mockReset();
    editorPageMocks.requestQuestionnaire.mockResolvedValue({ cancelled: false });
    editorPageMocks.requestOpen.mockReset();
    editorPageMocks.closeModal.mockReset();
    editorPageMocks.closeModal.mockImplementation(() => {
      editorPageMocks.chatModalIsOpen = false;
    });
    editorPageMocks.setAdapterError.mockReset();
    editorPageMocks.bumpFocus.mockReset();
    editorPageMocks.waitForChatDone.mockReset();
    editorPageMocks.waitForChatDone.mockResolvedValue({ conversationId: 'conv-1', reason: 'completed', itemId: 'response', turnId: 'turn', assistantMessageId: 'assistant' });
    editorPageMocks.waitForEditorPatch.mockReset();
    editorPageMocks.waitForEditorPatch.mockResolvedValue({ ok: false, error: 'Nenhum patch encontrado' });
    editorPageMocks.getMaxMessageId.mockReset();
    editorPageMocks.getMaxMessageId.mockReturnValue('');
    for (const key of Object.keys(editorPageMocks.runtimeHandlers)) {
      delete editorPageMocks.runtimeHandlers[key];
    }
    const richEditor = editorPageMocks.richEditor as {
      state: { selection: { from: number; to: number; empty: boolean } };
      isFocused: boolean;
      view: { hasFocus: () => boolean };
    };
    richEditor.state.selection.from = 1;
    richEditor.state.selection.to = 19;
    richEditor.state.selection.empty = false;
    richEditor.isFocused = true;
    richEditor.view.hasFocus = () => true;
    openToolbarMenuSpy.mockReset();
    updateWorkspaceTabSpy.mockClear();
    editorStoreState.setDocMarkdown.mockReset();
    editorStoreState.setDocMarkdown.mockImplementation((tabId: string, markdown: string) => {
      const tab = editorStoreState.documents[tabId];
      if (tab) tab.markdown = markdown;
      if (tab?.mode === 'markdown') editorPageMocks.markdownModelValue = markdown;
    });
    editorStoreState.setDocDirty.mockReset();
    editorStoreState.setDocProjection.mockReset();
    editorStoreState.setDocMode.mockReset();
    vi.mocked(EditorReadFile).mockReset();
    vi.mocked(EditorReadFile).mockResolvedValue('Alpha\nselected markdown\nOmega' as never);
    vi.mocked(EditorWriteFile).mockReset();
    vi.mocked(EditorGetFileInfo).mockReset();
    vi.mocked(EditorGetFileInfo).mockResolvedValue({ exists: true, isDir: false, size: 20, modTimeMs: 2000 } as never);
    vi.mocked(GetProfile).mockReset();
    vi.mocked(GetProfile).mockResolvedValue({ chat: { disable_tools: false } } as Awaited<ReturnType<typeof GetProfile>>);
  });

  it('getter do command surface relê documento e recusa ausência ou retarget sem render/notify', () => {
    const tab = { id: 'tab-1', type: 'editor' as const, title: 'Doc', position: 0 };
    editorPageMocks.workspaceState = { id: 'ws-1', tabs: [tab], activeTabId: tab.id };
    editorStoreState.documents = {
      'tab-1': { id: 'tab-1', title: 'Doc', markdown: 'A', mode: 'markdown' },
    };

    const { unmount } = render(<EditorPage documentId="tab-1" workspaceTab={tab} />);
    const getter = editorPageMocks.commandSurfaceGetter;
    expect(getter).toBeTypeOf('function');
    expect(getter?.()).toMatchObject({
      surfaceType: 'editor',
      surfaceId: 'tab-1',
      metadata: { documentId: 'tab-1', mode: 'markdown' },
    });

    editorStoreState.documents = {};
    expect(getter?.()).toBeNull();

    editorStoreState.documents = {
      'tab-2': { id: 'tab-2', title: 'Novo', markdown: 'B', mode: 'markdown' },
    };
    editorPageMocks.workspaceState = {
      id: 'ws-1',
      tabs: [{ id: 'tab-2', type: 'editor' }],
      activeTabId: 'tab-2',
    };
    expect(getter?.()).toBeNull();
    unmount();
  });

  it.each([
    ['editor.menu.file.open', 'markdown', 'editor.aria.fileMenu'],
    ['editor.menu.format.open', 'rich', 'editor.aria.formatMenu'],
    ['editor.menu.mode.open', 'markdown', 'editor.aria.modeMenu'],
    ['editor.slides.open', 'rich', 'editor.presentation.goToSlide'],
  ] as const)('%s abre o menu existente a partir do botão da paleta, sem mutar documento', async (commandID, mode, menuLabel) => {
    const tab = { id: 'tab-1', type: 'editor' as const, title: 'Deck', position: 0 };
    editorPageMocks.workspaceState = { id: 'ws-1', tabs: [tab], activeTabId: tab.id };
    editorPageMocks.authState = { user: { userId: 'owner-1', sessionId: 'session-1', role: 'user' }, isAuthenticated: true };
    editorStoreState.documents = { 'tab-1': { id: 'tab-1', title: 'Deck', mode,
      markdown: '<!-- .slide: class="title-slide" -->\n\n# Primeiro\n\n---\n\n## Segundo', filePath: 'deck.md' } };
    const view = render(<><header className="topbar"><button>Paleta de teste</button></header>
      <EditorPage documentId="tab-1" workspaceTab={tab} /></>);
    try {
      const paletteButton = screen.getByRole('button', { name: 'Paleta de teste' });
      paletteButton.focus();
      await waitFor(() => {
        const probe = captureEditorPresentationTarget(() => '/');
        expect(probe?.canOpen(commandID, paletteButton)).toBe(true);
        probe?.dispose();
      });
      const lease = captureEditorPresentationTarget(() => '/')!;
      openToolbarMenuSpy.mockClear();
      vi.mocked(EditorWriteFile).mockClear();
      editorStoreState.setDocMode.mockClear();
      editorStoreState.setDocMarkdown.mockClear();
      // Sem dispatcher, o evento antigo não pode abrir slides por fora do mapa.
      fireEvent.keyDown(paletteButton, { key: 's', code: 'KeyS', altKey: true });
      expect(openToolbarMenuSpy).not.toHaveBeenCalled();
      act(() => { expect(lease.open(commandID)).toBe(true); });
      expect(openToolbarMenuSpy).toHaveBeenCalledExactlyOnceWith(expect.any(HTMLButtonElement), menuLabel, expect.any(Array));
      expect(lease.open(commandID)).toBe(false);
      expect(EditorWriteFile).not.toHaveBeenCalled();
      expect(editorStoreState.setDocMode).not.toHaveBeenCalled();
      expect(editorStoreState.setDocMarkdown).not.toHaveBeenCalled();
    } finally { view.unmount(); }
  });

  it('fullscreen usa o pedido do renderer e F5 não conserva listener paralelo', () => {
    const tab = { id: 'tab-1', type: 'editor' as const, title: 'Deck', position: 0 };
    editorPageMocks.workspaceState = { id: 'ws-1', tabs: [tab], activeTabId: tab.id };
    editorPageMocks.authState = { user: { userId: 'owner-1', sessionId: 'session-1', role: 'user' }, isAuthenticated: true };
    editorStoreState.documents = { 'tab-1': { id: 'tab-1', title: 'Deck', mode: 'view',
      markdown: '<!-- .slide: class="title-slide" -->\n\n# Primeiro\n\n---\n\n## Segundo', filePath: 'deck.md' } };
    const view = render(<EditorPage documentId="tab-1" workspaceTab={tab} />);
    try {
      const button = screen.getByRole('button', { name: /editor.presentation.fullscreen/ });
      button.focus();
      const before = Number(editorPageMocks.editorContentAreaProps?.revealFullscreenRequestNonce);
      fireEvent.keyDown(button, { key: 'F5', code: 'F5' });
      expect(editorPageMocks.editorContentAreaProps?.revealFullscreenRequestNonce).toBe(before);
      const lease = captureEditorPresentationTarget(() => '/')!;
      act(() => { expect(lease.open('editor.presentation.fullscreen')).toBe(true); });
      expect(editorPageMocks.editorContentAreaProps?.revealFullscreenRequestNonce).toBe(before + 1);
      expect(lease.open('editor.presentation.fullscreen')).toBe(false);
    } finally { view.unmount(); }
  });

  it('registra a superfície real do editor e recusa target externo ou capacidade stale', () => {
    const tab = { id: 'tab-1', type: 'editor' as const, title: 'Doc', position: 0 };
    editorPageMocks.workspaceState = { id: 'ws-1', tabs: [tab], activeTabId: tab.id };
    editorPageMocks.authState = {
      user: { userId: 'owner-1', sessionId: 'session-1', role: 'user' },
      isAuthenticated: true,
    };
    editorStoreState.documents = {
      'tab-1': { id: 'tab-1', title: 'Doc', markdown: 'A', mode: 'markdown', readOnly: false },
    };

    const { unmount, rerender } = render(<EditorPage documentId="tab-1" workspaceTab={tab} />);
    const lease = captureEditorPresentationTarget(() => '/')!;
    expect(lease).toBeDefined();
    expect(lease.documentId).toBe('tab-1');
    expect(lease.canOpen('editor.menu.file.open', document.body)).toBe(true);
    const callsBeforeLegacyAltI = openToolbarMenuSpy.mock.calls.length;
    fireEvent.keyDown(window, { key: 'i', altKey: true, ctrlKey: false, metaKey: false, shiftKey: false });
    expect(openToolbarMenuSpy).toHaveBeenCalledTimes(callsBeforeLegacyAltI);
    expect(lease.canOpen('editor.menu.insert.open', document.body)).toBe(true);
    expect(lease.open('editor.menu.insert.open')).toBe(true);
    expect(openToolbarMenuSpy).toHaveBeenCalledTimes(callsBeforeLegacyAltI + 1);

    const foreign = document.createElement('input');
    document.body.append(foreign);
    expect(lease.canOpen('editor.menu.file.open', foreign)).toBe(false);

    editorStoreState.documents['tab-1'].readOnly = true;
    editorPageMocks.notifyEditorStore();
    expect(lease.isCurrent()).toBe(false);
    expect(lease.open('editor.menu.file.open')).toBe(false);

    editorStoreState.documents['tab-1'].readOnly = false;
    rerender(<EditorPage documentId="tab-1" workspaceTab={tab} />);
    const renewedLease = captureEditorPresentationTarget(() => '/')!;
    expect(renewedLease.canOpen('editor.menu.file.open', document.body)).toBe(true);
    editorStoreState.documents['tab-1'].mode = 'view';
    rerender(<EditorPage documentId="tab-1" workspaceTab={tab} />);
    const viewLease = captureEditorPresentationTarget(() => '/')!;
    expect(viewLease.canOpen('editor.menu.insert.open', document.body)).toBe(false);
    rerender(<EditorPage documentId="tab-1" workspaceTab={tab} isPanelActive={false} />);
    expect(captureEditorPresentationTarget(() => '/')).toBeUndefined();
    unmount();
    foreign.remove();
  });

  it('subscribe invalida modo A→B→A, mas ignora apenas markdown', () => {
    const tab = { id: 'tab-1', type: 'editor' as const, title: 'Doc', position: 0 };
    editorPageMocks.workspaceState = { id: 'ws-1', tabs: [tab], activeTabId: tab.id };
    editorStoreState.documents = {
      'tab-1': { id: 'tab-1', title: 'Doc', markdown: 'A', mode: 'markdown' },
    };
    const { unmount } = render(<EditorPage documentId="tab-1" workspaceTab={tab} />);
    const subscribe = editorPageMocks.commandSurfaceSubscribe;
    expect(subscribe).toBeTypeOf('function');
    const invalidate = vi.fn();
    const unsubscribe = subscribe?.(invalidate);

    editorStoreState.documents['tab-1'].mode = 'rich';
    editorPageMocks.notifyEditorStore();
    expect(invalidate).toHaveBeenCalledTimes(1);

    editorStoreState.documents['tab-1'].mode = 'markdown';
    editorPageMocks.notifyEditorStore();
    expect(invalidate).toHaveBeenCalledTimes(2);

    editorStoreState.documents['tab-1'].markdown = 'conteúdo alterado';
    editorPageMocks.notifyEditorStore();
    expect(invalidate).toHaveBeenCalledTimes(2);

    unsubscribe?.();
    unmount();
  });

  async function createEditorChatSendPlan(markdown = 'Alpha\nselected markdown\nOmega') {
    const selectedText = 'selected markdown';
    const selectionStart = markdown.indexOf(selectedText);
    editorPageMocks.markdownModelValue = markdown;
    editorPageMocks.markdownSelectionStartOffset = selectionStart;
    editorPageMocks.markdownSelectionEndOffset = selectionStart + selectedText.length;
    editorPageMocks.markdownCursorOffset = selectionStart;
    editorStoreState.documents = {
      'tab-1': {
        id: 'tab-1',
        title: 'Doc',
        markdown,
        mode: 'markdown',
        filePath: 'doc.md',
      },
    };

    const mounted = render(
      <EditorPage
        workspaceTab={{
          id: 'tab-1',
          type: 'editor',
          title: 'Doc',
          position: 0,
          conversationId: 'conv-1',
          state: { filePath: 'doc.md' },
        }}
      />
    );

    const adapter = editorPageMocks.registeredAdapter as {
      prepare: () => Promise<{ ok: true; meta: unknown }>;
      send: (
        instruction: string,
        media: undefined,
        meta: unknown,
        session: { tabId: string; conversationId: string },
      ) => Promise<{ onSendError?: (error: unknown) => void; onSendRejected?: () => void; afterSend?: () => Promise<void>; onExecutionStarted?: (id: string) => void } | null>;
    };
    const prepared = await adapter.prepare();
    const plan = await adapter.send('Altere o trecho', undefined, prepared.meta, {
      tabId: 'tab-1',
      conversationId: 'conv-1',
    });

    expect(plan?.afterSend).toBeDefined();
    plan?.onExecutionStarted?.('editor-execution');
    return Object.assign(plan!, { rerenderModal: () => mounted.rerender(<EditorPage workspaceTab={{
      id: 'tab-1', type: 'editor', title: 'Doc', position: 0, conversationId: 'conv-1', state: { filePath: 'doc.md' },
    }} />) });
  }

  async function createRichEditorChatSendPlan(markdown = '## Slide 2\nselected rich text') {
    vi.mocked(EditorReadFile).mockResolvedValue(markdown as never);
    editorStoreState.documents = {
      'tab-1': {
        id: 'tab-1',
        title: 'Doc',
        markdown,
        mode: 'rich',
        filePath: 'doc.md',
      },
    };

    render(
      <EditorPage
        workspaceTab={{
          id: 'tab-1',
          type: 'editor',
          title: 'Doc',
          position: 0,
          conversationId: 'conv-1',
          state: { filePath: 'doc.md' },
        }}
      />
    );

    const adapter = editorPageMocks.registeredAdapter as {
      prepare: () => Promise<{ ok: true; meta: unknown }>;
      send: (
        instruction: string,
        media: undefined,
        meta: unknown,
        session: { tabId: string; conversationId: string },
      ) => Promise<{ onSendError?: (error: unknown) => void; onSendRejected?: () => void; afterSend?: () => Promise<void>; onExecutionStarted?: (id: string) => void } | null>;
    };
    const prepared = await adapter.prepare();
    const plan = await adapter.send('Altere o trecho rico', undefined, prepared.meta, {
      tabId: 'tab-1',
      conversationId: 'conv-1',
    });

    expect(plan?.afterSend).toBeDefined();
    plan?.onExecutionStarted?.('editor-execution');
    return plan!;
  }

  it('desabilita botoes de formato/inserir/modo sem aba ativa', () => {
    render(<EditorPage />);

    expect(screen.getByRole('button', { name: 'editor.buttons.format' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'editor.buttons.insert' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'editor.buttons.mode' })).toBeDisabled();
  });

  it('abre menu de arquivo ao clicar no botao', async () => {
    const user = userEvent.setup();
    render(<EditorPage />);

    const fileButton = screen.getByRole('button', { name: 'editor.buttons.file' });
    await user.click(fileButton);

    expect(openToolbarMenuSpy).toHaveBeenCalled();
  });

  it('desabilita inserir quando modo view', () => {
    editorStoreState.documents = {
      'tab-1': { id: 'tab-1', title: 'Doc', markdown: 'text', mode: 'view' },
    };

    render(<EditorPage documentId="tab-1" />);

    expect(screen.getByRole('button', { name: 'editor.buttons.insert' })).toBeDisabled();
  });

  it('foca o Monaco somente depois do onMount assíncrono', async () => {
    vi.useFakeTimers();
    editorPageMocks.chatModalIsOpen = false;
    editorPageMocks.mountEditorsAutomatically = false;
    editorStoreState.documents = {
      'tab-1': { id: 'tab-1', title: 'Doc', markdown: 'text', mode: 'markdown' },
    };

    try {
      render(<EditorPage documentId="tab-1" />);

      expect(editorPageMocks.markdownFocus).not.toHaveBeenCalled();

      act(() => {
        (editorPageMocks.editorContentAreaProps?.onMonacoMount as (
          editor: unknown,
          monaco: unknown,
        ) => void)(editorPageMocks.markdownEditor, {});
      });
      await act(async () => {
        await vi.advanceTimersByTimeAsync(20);
      });

      expect(editorPageMocks.markdownFocus).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });

  it('não rouba foco de outro campo quando o Monaco termina de montar', async () => {
    vi.useFakeTimers();
    editorPageMocks.chatModalIsOpen = false;
    editorPageMocks.mountEditorsAutomatically = false;
    editorStoreState.documents = {
      'tab-1': { id: 'tab-1', title: 'Doc', markdown: 'text', mode: 'markdown' },
    };
    const otherField = document.createElement('input');
    document.body.append(otherField);

    try {
      render(<EditorPage documentId="tab-1" />);
      otherField.focus();

      act(() => {
        (editorPageMocks.editorContentAreaProps?.onMonacoMount as (
          editor: unknown,
          monaco: unknown,
        ) => void)(editorPageMocks.markdownEditor, {});
      });
      await act(async () => {
        await vi.advanceTimersByTimeAsync(20);
      });

      expect(otherField).toHaveFocus();
      expect(editorPageMocks.markdownFocus).not.toHaveBeenCalled();
    } finally {
      otherField.remove();
      vi.useRealTimers();
    }
  });

  it('não executa mais o listener legado Alt+I', () => {
    editorStoreState.documents = {
      'tab-1': { id: 'tab-1', title: 'Doc', markdown: 'text', mode: 'markdown' },
    };

    render(<EditorPage documentId="tab-1" />);

    const insertButton = screen.getByRole('button', { name: 'editor.buttons.insert' });
    fireEvent.keyDown(window, { key: 'i', altKey: true });

    expect(insertButton).toBeInTheDocument();
    expect(openToolbarMenuSpy).not.toHaveBeenCalled();
  });

  it('não mantém listener legado para Alt+1, Alt+2 e Alt+3', () => {
    editorStoreState.documents = {
      'tab-1': { id: 'tab-1', title: 'Doc', markdown: 'text', mode: 'rich' },
    };

    render(<EditorPage documentId="tab-1" />);

    fireEvent.keyDown(window, { key: '1', altKey: true });
    fireEvent.keyDown(window, { key: '2', altKey: true });
    fireEvent.keyDown(window, { key: '3', altKey: true });

    expect(editorStoreState.setDocMode).not.toHaveBeenCalled();
    expect(updateWorkspaceTabSpy).not.toHaveBeenCalled();
  });

  it('reutiliza o pedido de leitura ao receber foco da troca de aba', async () => {
    editorPageMocks.chatModalIsOpen = false;
    editorStoreState.documents = {
      'tab-1': {
        id: 'tab-1',
        title: 'Doc',
        markdown: 'text',
        mode: 'view',
      },
    };

    render(<EditorPage documentId="tab-1" isPanelActive />);
    expect(editorPageMocks.editorContentAreaProps?.renderedReadingRequest).toBeNull();

    act(() => {
      expect(requestWorkspacePanelFocus('tab-1')).toBe(true);
    });

    await waitFor(() => {
      expect(editorPageMocks.editorContentAreaProps?.renderedReadingRequest).toEqual({ nonce: 1 });
    });
  });

  it('reativa o pedido de leitura quando a navegação só pode focar a âncora de view', async () => {
    editorPageMocks.chatModalIsOpen = false;
    editorStoreState.documents = {
      'tab-1': {
        id: 'tab-1',
        title: 'Doc',
        markdown: 'text',
        mode: 'view',
      },
    };

    const { container } = render(<EditorPage documentId="tab-1" isPanelActive />);
    const root = container.querySelector('.editor-page');
    expect(root).not.toBeNull();
    const anchor = document.createElement('div');
    anchor.dataset.editorRenderedAnchor = 'true';
    anchor.dataset.readingActive = 'false';
    anchor.tabIndex = 0;
    anchor.innerHTML = '<div data-editor-rendered-document="true"></div>';
    root?.append(anchor);

    const immediate = getWorkspacePanelImmediateFocusHandler('tab-1');
    expect(canFocusWorkspacePanelImmediately('tab-1')).toBe(true);

    act(() => {
      expect(immediate?.()).toBe(true);
    });

    expect(anchor).toHaveFocus();
    await waitFor(() => {
      expect(editorPageMocks.editorContentAreaProps?.renderedReadingRequest).toEqual({ nonce: 1, fromFocusedAnchor: true });
    });
    anchor.remove();
  });

  it('recusa foco da troca de aba enquanto o chat modal está aberto', () => {
    editorStoreState.documents = {
      'tab-1': {
        id: 'tab-1',
        title: 'Doc',
        markdown: 'text',
        mode: 'view',
      },
    };

    render(<EditorPage documentId="tab-1" isPanelActive />);

    act(() => {
      expect(requestWorkspacePanelFocus('tab-1')).toBe(false);
    });
    expect(editorPageMocks.editorContentAreaProps?.renderedReadingRequest).toBeNull();
  });

  it('expõe foco imediato do Monaco e move o foco sincronicamente', () => {
    editorPageMocks.chatModalIsOpen = false;
    editorStoreState.documents = {
      'tab-1': { id: 'tab-1', title: 'Doc', markdown: 'text', mode: 'markdown' },
    };

    render(<EditorPage documentId="tab-1" isPanelActive />);
    const immediate = getWorkspacePanelImmediateFocusHandler('tab-1');
    expect(immediate).toBeTypeOf('function');
    expect(canFocusWorkspacePanelImmediately('tab-1')).toBe(true);
    editorPageMocks.markdownDomNode?.blur();

    act(() => {
      expect(immediate?.()).toBe(true);
    });
    expect(editorPageMocks.markdownDomNode).toHaveFocus();
  });

  it('recusa foco imediato do Editor quando a aba está inativa, modal aberto ou controle não está pronto', () => {
    editorStoreState.documents = {
      'tab-1': { id: 'tab-1', title: 'Doc', markdown: 'text', mode: 'markdown' },
    };

    const inactive = render(<EditorPage documentId="tab-1" isPanelActive={false} />);
    expect(canFocusWorkspacePanelImmediately('tab-1')).toBe(false);
    expect(getWorkspacePanelImmediateFocusHandler('tab-1')?.()).toBe(false);
    inactive.unmount();

    editorPageMocks.chatModalIsOpen = true;
    const modal = render(<EditorPage documentId="tab-1" isPanelActive />);
    expect(canFocusWorkspacePanelImmediately('tab-1')).toBe(false);
    expect(getWorkspacePanelImmediateFocusHandler('tab-1')?.()).toBe(false);
    modal.unmount();

    editorPageMocks.chatModalIsOpen = false;
    editorPageMocks.mountEditorsAutomatically = false;
    render(<EditorPage documentId="tab-1" isPanelActive />);
    expect(canFocusWorkspacePanelImmediately('tab-1')).toBe(false);
    expect(getWorkspacePanelImmediateFocusHandler('tab-1')?.()).toBe(false);
  });

  it('mantém pedido de foco pendente até o Monaco terminar de montar', async () => {
    editorPageMocks.chatModalIsOpen = false;
    editorPageMocks.mountEditorsAutomatically = false;
    editorStoreState.documents = {
      'tab-1': {
        id: 'tab-1',
        title: 'Doc',
        markdown: 'text',
        mode: 'markdown',
      },
    };

    render(<EditorPage documentId="tab-1" isPanelActive />);
    const externalInput = document.createElement('input');
    document.body.appendChild(externalInput);
    externalInput.focus();
    act(() => {
      expect(requestWorkspacePanelFocus('tab-1')).toBe(true);
    });
    expect(editorPageMocks.markdownFocus).not.toHaveBeenCalled();

    act(() => {
      (editorPageMocks.editorContentAreaProps?.onMonacoMount as (
        editor: unknown,
        monaco: unknown,
      ) => void)(editorPageMocks.markdownEditor, {});
    });

    await waitFor(() => {
      expect(editorPageMocks.markdownFocus).toHaveBeenCalled();
    });
    externalInput.remove();
  });

  it('não deixa foco atrasado do editor atravessar abertura de modal', async () => {
    vi.useFakeTimers();
    editorPageMocks.chatModalIsOpen = false;
    editorStoreState.documents = {
      'tab-1': {
        id: 'tab-1',
        title: 'Doc',
        markdown: 'text',
        mode: 'markdown',
      },
    };

    try {
      render(<EditorPage documentId="tab-1" isPanelActive />);
      await act(async () => {
        await vi.advanceTimersByTimeAsync(20);
      });
      editorPageMocks.markdownFocus.mockClear();

      act(() => {
        expect(requestWorkspacePanelFocus('tab-1')).toBe(true);
      });
      editorPageMocks.chatModalIsOpen = true;
      await act(async () => {
        await vi.advanceTimersByTimeAsync(20);
      });

      expect(editorPageMocks.markdownFocus).not.toHaveBeenCalled();
    } finally {
      vi.useRealTimers();
    }
  });

  it('emite o mesmo pedido explícito ao escolher visualização no menu', async () => {
    const user = userEvent.setup();
    editorStoreState.documents = {
      'tab-1': { id: 'tab-1', title: 'Doc', markdown: 'text', mode: 'markdown' },
    };

    render(<EditorPage documentId="tab-1" />);
    const modeRequest = vi.fn((event: Event) => event.preventDefault());
    window.addEventListener('commands:editor-mode', modeRequest);
    await user.click(screen.getByRole('button', { name: 'editor.buttons.mode' }));
    const lastMenuCall = openToolbarMenuSpy.mock.calls[openToolbarMenuSpy.mock.calls.length - 1];
    const menuItems = lastMenuCall?.[2] as Array<{
      id: string;
      action?: () => void;
    }>;

    act(() => menuItems.find((item) => item.id === 'mode-view')?.action?.());

    expect(modeRequest).toHaveBeenCalledTimes(1);
    expect((modeRequest.mock.calls[0]?.[0] as CustomEvent).detail).toEqual({
      commandID: 'editor.mode.view',
    });
    expect(editorStoreState.setDocMode).not.toHaveBeenCalled();
    expect(editorPageMocks.editorContentAreaProps?.renderedReadingRequest).toBeNull();
    window.removeEventListener('commands:editor-mode', modeRequest);
  });

  it('Alt+3 em view ativa a ilha de leitura ainda inativa sem persistir modo', () => {
    editorPageMocks.chatModalIsOpen = false;
    const tab = { id: 'tab-1', type: 'editor' as const, title: 'Doc', position: 0 };
    editorPageMocks.workspaceState = { id: 'ws-1', tabs: [tab], activeTabId: tab.id };
    editorPageMocks.authState = {
      user: { userId: 'owner-1', sessionId: 'session-1', role: 'user' },
      isAuthenticated: true,
    };
    editorStoreState.documents = {
      'tab-1': { id: 'tab-1', title: 'Doc', markdown: 'text', mode: 'view' },
    };

    render(<EditorPage documentId="tab-1" workspaceTab={tab} isPanelActive />);
    expect(editorPageMocks.editorContentAreaProps?.renderedReadingRequest).toBeNull();
    const focus = captureEditorViewFocusTarget(() => '/');
    expect(focus).toBeDefined();
    act(() => { expect(focus?.focus()).toBe(true); });
    expect(editorPageMocks.editorContentAreaProps?.renderedReadingRequest).toEqual({ nonce: 1 });
    expect(editorStoreState.setDocMode).not.toHaveBeenCalled();
    focus?.dispose();
  });

  it('aplica o modo confirmado sem roubar foco alterado durante o backend', () => {
    editorPageMocks.chatModalIsOpen = false;
    const tab = { id: 'tab-1', type: 'editor' as const, title: 'Doc', position: 0 };
    editorPageMocks.workspaceState = { id: 'ws-1', tabs: [tab], activeTabId: tab.id };
    editorPageMocks.authState = {
      user: { userId: 'owner-1', sessionId: 'session-1', role: 'user' },
      isAuthenticated: true,
    };
    editorStoreState.documents = {
      'tab-1': { id: 'tab-1', title: 'Doc', markdown: 'text', mode: 'rich' },
    };

    const { unmount } = render(<EditorPage documentId="tab-1" workspaceTab={tab} isPanelActive />);
    const capturedFocus = document.createElement('button');
    document.querySelector('.editor-page')?.append(capturedFocus);
    capturedFocus.focus();
    const lease = captureEditorModeTarget(() => '/', 'editor.mode.markdown');
    expect(lease?.prepare()).toBe(true);

    const otherFocus = document.createElement('input');
    document.body.append(otherFocus);
    otherFocus.focus();
    editorPageMocks.markdownFocus.mockClear();
    expect(lease?.applyCommitted()).toBe(true);
    expect(editorStoreState.setDocMode).toHaveBeenCalledWith('tab-1', 'markdown');
    expect(editorPageMocks.markdownFocus).not.toHaveBeenCalled();
    otherFocus.remove();
    unmount();
  });

  it('não executa atalhos de arquivo quando o painel está inativo', async () => {
    const user = userEvent.setup();
    editorStoreState.documents = {
      'tab-1': {
        id: 'tab-1',
        title: 'Doc',
        markdown: 'text',
        mode: 'markdown',
        filePath: 'doc.md',
      },
    };

    render(<EditorPage documentId="tab-1" isPanelActive={false} />);

    await user.keyboard('{Control>}s{/Control}');

    expect(EditorWriteFile).not.toHaveBeenCalled();
  });

  it('envia a seleção Markdown no SurfaceContext ao abrir pelo botão mesmo após perda de foco', async () => {
    const markdown = 'Alpha\nselected markdown\nOmega';
    const selectedText = 'selected markdown';
    const selectionStart = markdown.indexOf(selectedText);
    editorPageMocks.markdownModelValue = markdown;
    editorPageMocks.markdownSelectionStartOffset = selectionStart;
    editorPageMocks.markdownSelectionEndOffset = selectionStart + selectedText.length;
    editorPageMocks.markdownCursorOffset = selectionStart;
    editorStoreState.documents = {
      'tab-1': {
        id: 'tab-1',
        title: 'Doc',
        markdown,
        mode: 'markdown',
        filePath: 'doc.md',
      },
    };

    render(
      <EditorPage
        workspaceTab={{
          id: 'tab-1',
          type: 'editor',
          title: 'Doc',
          position: 0,
          conversationId: 'conv-1',
          state: { filePath: 'doc.md' },
        }}
      />
    );

    fireEvent.mouseDown(screen.getByRole('button', { name: 'editor.actions.askChat' }));
    editorPageMocks.markdownHasFocus = false;
    editorPageMocks.markdownSelectionEndOffset = editorPageMocks.markdownSelectionStartOffset;

    const adapter = editorPageMocks.registeredAdapter as {
      prepare: () => Promise<{ ok: true; meta: unknown }>;
      send: (
        instruction: string,
        media: undefined,
        meta: unknown,
        session: { tabId: string; conversationId: string },
      ) => Promise<{ paramsOverride?: { surfaceContextJson?: string } } | null>;
    };
    const prepared = await adapter.prepare();
    const plan = await adapter.send('Explique este trecho', undefined, prepared.meta, {
      tabId: 'tab-1',
      conversationId: 'conv-1',
    });
    const surfaceContext = JSON.parse(String(plan?.paramsOverride?.surfaceContextJson || '{}'));

    expect(surfaceContext.selection).toMatchObject({
      kind: 'text',
      text: selectedText,
      isEmpty: false,
      explicit: true,
    });
    expect(surfaceContext.selection.range.startOffset).toBe(selectionStart);
    expect(surfaceContext.selection.range.endOffset).toBe(selectionStart + selectedText.length);
  });

  it('envia a seleção Markdown preservada pelo listener de seleção usado no atalho', async () => {
    const markdown = 'Antes\ntexto do atalho\nDepois';
    const selectedText = 'texto do atalho';
    const selectionStart = markdown.indexOf(selectedText);
    editorPageMocks.markdownModelValue = markdown;
    editorPageMocks.markdownSelectionStartOffset = selectionStart;
    editorPageMocks.markdownSelectionEndOffset = selectionStart + selectedText.length;
    editorPageMocks.markdownCursorOffset = selectionStart;
    editorStoreState.documents = {
      'tab-1': {
        id: 'tab-1',
        title: 'Doc',
        markdown,
        mode: 'markdown',
        filePath: 'doc.md',
      },
    };

    render(
      <EditorPage
        workspaceTab={{
          id: 'tab-1',
          type: 'editor',
          title: 'Doc',
          position: 0,
          conversationId: 'conv-1',
          state: { filePath: 'doc.md' },
        }}
      />
    );
    await vi.waitFor(() => expect(editorPageMocks.markdownSelectionListener).toBeTruthy());
    act(() => {
      editorPageMocks.markdownSelectionListener?.();
    });
    editorPageMocks.markdownHasFocus = false;
    editorPageMocks.markdownSelectionEndOffset = editorPageMocks.markdownSelectionStartOffset;

    const adapter = editorPageMocks.registeredAdapter as {
      prepare: () => Promise<{ ok: true; meta: unknown }>;
      send: (
        instruction: string,
        media: undefined,
        meta: unknown,
        session: { tabId: string; conversationId: string },
      ) => Promise<{ paramsOverride?: { surfaceContextJson?: string } } | null>;
    };
    const prepared = await adapter.prepare();
    const plan = await adapter.send('Explique este trecho', undefined, prepared.meta, {
      tabId: 'tab-1',
      conversationId: 'conv-1',
    });
    const surfaceContext = JSON.parse(String(plan?.paramsOverride?.surfaceContextJson || '{}'));

    expect(surfaceContext.selection.text).toBe(selectedText);
    expect(surfaceContext.selection.explicit).toBe(true);
  });

  it('não reutiliza seleção Markdown antiga quando o editor está focado no cursor', async () => {
    const markdown = 'Antes\ntexto antigo\nDepois';
    const selectedText = 'texto antigo';
    const selectionStart = markdown.indexOf(selectedText);
    editorPageMocks.markdownModelValue = markdown;
    editorPageMocks.markdownSelectionStartOffset = selectionStart;
    editorPageMocks.markdownSelectionEndOffset = selectionStart + selectedText.length;
    editorPageMocks.markdownCursorOffset = selectionStart;
    editorStoreState.documents = {
      'tab-1': {
        id: 'tab-1',
        title: 'Doc',
        markdown,
        mode: 'markdown',
        filePath: 'doc.md',
      },
    };

    render(
      <EditorPage
        workspaceTab={{
          id: 'tab-1',
          type: 'editor',
          title: 'Doc',
          position: 0,
          conversationId: 'conv-1',
          state: { filePath: 'doc.md' },
        }}
      />
    );
    await vi.waitFor(() => expect(editorPageMocks.markdownSelectionListener).toBeTruthy());
    act(() => {
      editorPageMocks.markdownSelectionListener?.();
    });

    editorPageMocks.markdownHasFocus = true;
    editorPageMocks.markdownSelectionEndOffset = editorPageMocks.markdownSelectionStartOffset;

    const adapter = editorPageMocks.registeredAdapter as {
      prepare: () => Promise<{ ok: true; meta: unknown }>;
      send: (
        instruction: string,
        media: undefined,
        meta: unknown,
        session: { tabId: string; conversationId: string },
      ) => Promise<{ paramsOverride?: { surfaceContextJson?: string } } | null>;
    };
    const prepared = await adapter.prepare();
    const plan = await adapter.send('Explique o cursor', undefined, prepared.meta, {
      tabId: 'tab-1',
      conversationId: 'conv-1',
    });
    const surfaceContext = JSON.parse(String(plan?.paramsOverride?.surfaceContextJson || '{}'));

    expect(surfaceContext.selection.text).toBe('');
    expect(surfaceContext.selection.explicit).toBe(false);
  });

  it('envia a seleção rica preservada antes da perda de foco', async () => {
    editorStoreState.documents = {
      'tab-1': {
        id: 'tab-1',
        title: 'Doc',
        markdown: '## Slide 2\nselected rich text',
        mode: 'rich',
        filePath: 'doc.md',
      },
    };

    render(
      <EditorPage
        workspaceTab={{
          id: 'tab-1',
          type: 'editor',
          title: 'Doc',
          position: 0,
          conversationId: 'conv-1',
          state: { filePath: 'doc.md' },
        }}
      />
    );
    await vi.waitFor(() => expect(editorPageMocks.richSelectionListener).toBeTruthy());
    act(() => {
      editorPageMocks.richSelectionListener?.();
    });

    const richEditor = editorPageMocks.richEditor as {
      state: { selection: { from: number; to: number; empty: boolean } };
      isFocused: boolean;
      view: { hasFocus: () => boolean };
    };
    richEditor.isFocused = false;
    richEditor.view.hasFocus = () => false;
    richEditor.state.selection.to = richEditor.state.selection.from;
    richEditor.state.selection.empty = true;

    const adapter = editorPageMocks.registeredAdapter as {
      prepare: () => Promise<{ ok: true; meta: unknown }>;
      send: (
        instruction: string,
        media: undefined,
        meta: unknown,
        session: { tabId: string; conversationId: string },
      ) => Promise<{ paramsOverride?: { surfaceContextJson?: string } } | null>;
    };
    const prepared = await adapter.prepare();
    const plan = await adapter.send('Explique este trecho', undefined, prepared.meta, {
      tabId: 'tab-1',
      conversationId: 'conv-1',
    });
    const surfaceContext = JSON.parse(String(plan?.paramsOverride?.surfaceContextJson || '{}'));

    expect(surfaceContext.selection).toMatchObject({
      kind: 'text',
      text: 'selected rich text',
      markdown: '## Slide 2\nselected rich text',
      isEmpty: false,
      explicit: true,
    });
  });

  it('mantém o slide Reveal rico e o total do deck capturados no prepare ao enviar', async () => {
    editorPageMocks.initialRevealSlideIndex = 1;
    const richEditor = editorPageMocks.richEditor as {
      state: { selection: { from: number; to: number; empty: boolean } };
    };
    richEditor.state.selection.from = 1;
    richEditor.state.selection.to = 1;
    richEditor.state.selection.empty = true;
    editorStoreState.documents = {
      'tab-1': {
        id: 'tab-1',
        title: 'Deck',
        markdown: '<!-- .slide: class="title-slide" -->\n\n# Slide 1\n\n---\n\n## Slide 2\nselected rich text\n\n---\n\n## Slide 3\noutro slide',
        mode: 'rich',
        filePath: 'deck.md',
      },
    };

    render(
      <EditorPage
        workspaceTab={{
          id: 'tab-1',
          type: 'editor',
          title: 'Deck',
          position: 0,
          conversationId: 'conv-1',
          state: { filePath: 'deck.md' },
        }}
      />
    );

    const adapter = editorPageMocks.registeredAdapter as {
      prepare: () => Promise<{ ok: true; meta: unknown }>;
      send: (
        instruction: string,
        media: undefined,
        meta: unknown,
        session: { tabId: string; conversationId: string },
      ) => Promise<{ paramsOverride?: { surfaceContextJson?: string } } | null>;
    };
    const prepared = await adapter.prepare();
    const selection = prepared.meta as { revealSlideIndex?: number; revealSlideMarkdown?: string; revealSlideCount?: number };

    expect(selection.revealSlideIndex).toBe(1);
    expect(selection.revealSlideMarkdown).toContain('Slide 2');
    expect(selection.revealSlideCount).toBe(3);

    act(() => {
      editorStoreState.documents['tab-1'].markdown = '# Documento comum\n\nO conteúdo vivo deixou de ser um deck Reveal.';
      (editorPageMocks.editorContentAreaProps?.onRevealSlideIndexChange as (index: number) => void)(2);
    });
    const plan = await act(async () => {
      return adapter.send('Explique este trecho', undefined, selection, {
        tabId: 'tab-1',
        conversationId: 'conv-1',
      });
    });
    const surfaceContext = JSON.parse(String(plan?.paramsOverride?.surfaceContextJson || '{}'));

    expect(surfaceContext.metadata.currentSlideIndex).toBe(1);
    expect(surfaceContext.metadata.slideCount).toBe(3);
    expect(surfaceContext.focus.entity.slideIndex).toBe(1);
    expect(surfaceContext.content.markdown).toContain('Slide 2');
    expect(surfaceContext.content.markdown).not.toContain('Documento comum');
    expect(surfaceContext.content.markdown).not.toContain('Slide 3');
  });

  it('mantém o slide Reveal Markdown capturado no prepare ao enviar', async () => {
    const initialDeck = '<!-- .slide: class="title-slide" -->\n\n# Slide 1\n\n---\n\n## Slide 2\nselected markdown text\n\n---\n\n## Slide 3\noutro slide';
    const selectedText = 'selected markdown text';
    const selectionStart = initialDeck.indexOf(selectedText);
    editorPageMocks.markdownModelValue = initialDeck;
    editorPageMocks.markdownSelectionStartOffset = selectionStart;
    editorPageMocks.markdownSelectionEndOffset = selectionStart + selectedText.length;
    editorPageMocks.markdownCursorOffset = selectionStart;
    editorPageMocks.initialRevealSlideIndex = 1;
    editorStoreState.documents = {
      'tab-1': {
        id: 'tab-1',
        title: 'Deck',
        markdown: initialDeck,
        mode: 'markdown',
        filePath: 'deck.md',
      },
    };

    render(
      <EditorPage
        workspaceTab={{
          id: 'tab-1',
          type: 'editor',
          title: 'Deck',
          position: 0,
          conversationId: 'conv-1',
          state: { filePath: 'deck.md' },
        }}
      />
    );

    const adapter = editorPageMocks.registeredAdapter as {
      prepare: () => Promise<{ ok: true; meta: unknown }>;
      send: (
        instruction: string,
        media: undefined,
        meta: unknown,
        session: { tabId: string; conversationId: string },
      ) => Promise<{ paramsOverride?: { surfaceContextJson?: string } } | null>;
    };
    const prepared = await adapter.prepare();
    const selection = prepared.meta as { revealSlideIndex?: number; revealSlideMarkdown?: string };

    expect(selection.revealSlideIndex).toBe(1);
    expect(selection.revealSlideMarkdown).toContain('Slide 2');

    act(() => {
      editorStoreState.documents['tab-1'].markdown = '# Slide 1\n\n---\n\n## Slide 3\noutro slide alterado';
      (editorPageMocks.editorContentAreaProps?.onRevealSlideIndexChange as (index: number) => void)(2);
    });
    const plan = await act(async () => {
      return adapter.send('Explique este trecho', undefined, selection, {
        tabId: 'tab-1',
        conversationId: 'conv-1',
      });
    });
    const surfaceContext = JSON.parse(String(plan?.paramsOverride?.surfaceContextJson || '{}'));

    expect(surfaceContext.metadata.currentSlideIndex).toBe(1);
    expect(surfaceContext.focus.entity.slideIndex).toBe(1);
    expect(surfaceContext.content.markdown).toContain('Slide 2');
    expect(surfaceContext.content.markdown).not.toContain('Slide 3');
  });

  it('mantém o chat modal aberto quando o turno com tools termina com erro', async () => {
    editorPageMocks.waitForChatDone.mockRejectedValueOnce(new Error('falha do modelo'));
    const plan = await createEditorChatSendPlan();

    await act(async () => {
      await plan.afterSend?.();
    });

    expect(editorPageMocks.closeModal).not.toHaveBeenCalled();
    expect(editorPageMocks.setAdapterError).toHaveBeenCalledWith('editor.chatModal.requestChangeError');
  });

  it('mantém o chat modal aberto em resposta textual sem edição no editor', async () => {
    const plan = await createEditorChatSendPlan();

    await act(async () => {
      await plan.afterSend?.();
    });

    expect(editorPageMocks.closeModal).not.toHaveBeenCalled();
    expect(editorPageMocks.bumpFocus).toHaveBeenCalled();
  });

  it('mantém o chat modal aberto quando a tool termina sem alteração no arquivo', async () => {
    const plan = await createEditorChatSendPlan();
    editorPageMocks.emitRuntimeEvent('chat:tool_start', {
      surfaceOrigin: { executionId: 'editor-execution' },
      conversationId: 'conv-1',
      name: 'edit_file',
    });
    editorPageMocks.emitRuntimeEvent('chat:tool_end', {
      surfaceOrigin: { executionId: 'editor-execution' },
      conversationId: 'conv-1',
      name: 'edit_file',
      status: 'ok',
    });

    await act(async () => {
      await plan.afterSend?.();
    });

    expect(editorPageMocks.closeModal).not.toHaveBeenCalled();
    expect(editorPageMocks.bumpFocus).toHaveBeenCalled();
  });

  it.each(['error', 'cancelled'])('não fecha o modal por tool anterior quando o terminal é %s', async reason => {
    editorPageMocks.waitForChatDone.mockResolvedValueOnce({ conversationId: 'conv-1', reason });
    const plan = await createEditorChatSendPlan();
    editorPageMocks.emitRuntimeEvent('chat:tool_start', {
      conversationId: 'conv-1', name: 'edit_file', surfaceOrigin: { executionId: 'editor-execution' },
    });
    editorPageMocks.emitRuntimeEvent('chat:tool_end', {
      conversationId: 'conv-1', name: 'edit_file', status: 'ok', surfaceOrigin: { executionId: 'editor-execution' },
    });
    await act(async () => { await plan.afterSend?.(); });
    expect(editorPageMocks.closeModal).not.toHaveBeenCalled();
    expect(editorStoreState.setDocMarkdown).not.toHaveBeenCalled();
    expect(editorPageMocks.waitForEditorPatch).not.toHaveBeenCalled();
  });

  it('descarta patch tardio quando o modal fecha durante a leitura canônica', async () => {
    vi.mocked(GetProfile).mockResolvedValueOnce({ chat: { disable_tools: true } } as Awaited<ReturnType<typeof GetProfile>>);
    let finish!: (value: unknown) => void;
    const pending = new Promise(resolve => { finish = resolve; });
    editorPageMocks.waitForEditorPatch.mockReturnValueOnce(pending);
    const plan = await createEditorChatSendPlan();
    let afterSend!: Promise<void>;
    await act(async () => {
      afterSend = plan.afterSend!();
      await Promise.resolve();
    });
    expect(editorPageMocks.waitForEditorPatch).toHaveBeenCalledTimes(1);
    const signal = editorPageMocks.waitForEditorPatch.mock.calls[0][1] as AbortSignal;
    act(() => { editorPageMocks.chatModalIsOpen = false; plan.rerenderModal(); });
    expect(signal.aborted).toBe(true);
    await act(async () => {
      finish({ ok: true, patch: { replacement: 'não aplicar', format: 'plain' } });
      await afterSend;
    });
    expect(editorPageMocks.requestQuestionnaire).not.toHaveBeenCalled();
    expect(editorStoreState.setDocMarkdown).not.toHaveBeenCalled();
    expect(editorPageMocks.setAdapterError).not.toHaveBeenCalledWith(expect.any(String));
  });

  it.each(['leitura', 'confirmação'])('invalida o patch ao trocar conversa durante %s, mesmo voltando ao vínculo original', async phase => {
    vi.mocked(GetProfile).mockResolvedValueOnce({ chat: { disable_tools: true } } as Awaited<ReturnType<typeof GetProfile>>);
    let finish!: (value: unknown) => void;
    const pending = new Promise(resolve => { finish = resolve; });
    const patch = { ok: true, patch: { replacement: 'não aplicar', format: 'plain' } };
    if (phase === 'leitura') editorPageMocks.waitForEditorPatch.mockReturnValueOnce(pending);
    else {
      editorPageMocks.waitForEditorPatch.mockResolvedValueOnce(patch);
      editorPageMocks.requestQuestionnaire.mockReturnValueOnce(pending);
    }
    const plan = await createEditorChatSendPlan();
    let afterSend!: Promise<void>;
    await act(async () => { afterSend = plan.afterSend!(); });
    const signal = editorPageMocks.waitForEditorPatch.mock.calls[0][1] as AbortSignal;
    act(() => {
      editorPageMocks.chatModalConversationId = 'conv-other';
      for (const listener of [...editorPageMocks.chatModalListeners]) listener();
      editorPageMocks.chatModalConversationId = 'conv-1';
      for (const listener of [...editorPageMocks.chatModalListeners]) listener();
    });
    expect(signal.aborted).toBe(true);
    await act(async () => { finish(phase === 'leitura' ? patch : { cancelled: false }); await afterSend; });
    expect(editorPageMocks.requestQuestionnaire).toHaveBeenCalledTimes(phase === 'leitura' ? 0 : 1);
    expect(editorStoreState.setDocMarkdown).not.toHaveBeenCalled();
    expect(editorPageMocks.closeModal).not.toHaveBeenCalled();
    expect(editorPageMocks.chatModalListeners.size).toBe(0);
  });

  it.each(['error', 'rejected'])('descarta callback de envio %s após troca de vínculo', async kind => {
    const plan = await createEditorChatSendPlan();
    act(() => {
      editorPageMocks.chatModalConversationId = 'other';
      for (const listener of [...editorPageMocks.chatModalListeners]) listener();
    });
    editorPageMocks.setAdapterError.mockClear();
    await act(async () => {
      if (kind === 'error') plan.onSendError?.(new Error('chat-messaging-stale'));
      else plan.onSendRejected?.();
    });
    expect(editorPageMocks.setAdapterError).not.toHaveBeenCalled();
    expect(editorPageMocks.closeModal).not.toHaveBeenCalled();
    expect(editorPageMocks.chatModalListeners.size).toBe(0);
  });

  it('traduz falha da consulta canônica sem expor o erro técnico', async () => {
    vi.mocked(GetProfile).mockResolvedValueOnce({ chat: { disable_tools: true } } as Awaited<ReturnType<typeof GetProfile>>);
    editorPageMocks.waitForEditorPatch.mockRejectedValueOnce(new Error('Chat completion replaced or unavailable'));
    const plan = await createEditorChatSendPlan();
    await act(async () => { await plan.afterSend?.(); });
    expect(editorPageMocks.setAdapterError).toHaveBeenCalledWith('editor.chatModal.requestChangeError');
    expect(editorPageMocks.closeModal).not.toHaveBeenCalled();
    expect(editorStoreState.setDocMarkdown).not.toHaveBeenCalled();
  });

  it('restaura foco e seleção Markdown no trecho editado após aplicar patch inline local', async () => {
    vi.mocked(GetProfile).mockResolvedValueOnce({
      chat: { disable_tools: true },
    } as Awaited<ReturnType<typeof GetProfile>>);
    editorPageMocks.waitForEditorPatch.mockResolvedValueOnce({
      ok: true,
      patch: { replacement: 'texto restaurado', format: 'plain' },
    });
    const plan = await createEditorChatSendPlan();

    await act(async () => {
      await plan.afterSend?.();
    });

    await vi.waitFor(() => expect(editorPageMocks.markdownSetSelection).toHaveBeenCalled());

    expect(editorStoreState.setDocMarkdown).toHaveBeenCalledWith('tab-1', 'Alpha\ntexto restaurado\nOmega');
    expect(editorPageMocks.markdownSetSelection).toHaveBeenLastCalledWith({
      startLineNumber: 2,
      startColumn: 1,
      endLineNumber: 2,
      endColumn: 17,
    });
    expect(editorPageMocks.markdownRevealRangeInCenter).toHaveBeenLastCalledWith({
      startLineNumber: 2,
      startColumn: 1,
      endLineNumber: 2,
      endColumn: 17,
    });
    expect(editorPageMocks.markdownFocus).toHaveBeenCalled();
  });

  it('aguarda o Monaco sincronizar o model antes de restaurar a seleção Markdown', async () => {
    vi.mocked(GetProfile).mockResolvedValueOnce({
      chat: { disable_tools: true },
    } as Awaited<ReturnType<typeof GetProfile>>);
    editorPageMocks.waitForEditorPatch.mockResolvedValueOnce({
      ok: true,
      patch: { replacement: 'texto tardio', format: 'plain' },
    });
    editorStoreState.setDocMarkdown.mockImplementation((tabId: string, markdown: string) => {
      const tab = editorStoreState.documents[tabId];
      if (tab) tab.markdown = markdown;
    });
    const plan = await createEditorChatSendPlan();

    await act(async () => {
      await plan.afterSend?.();
    });

    expect(editorPageMocks.markdownSetSelection).not.toHaveBeenCalled();

    act(() => {
      editorPageMocks.markdownModelValue = 'Alpha\ntexto tardio\nOmega';
      editorPageMocks.emitMarkdownModelContentChange();
    });

    await vi.waitFor(() => expect(editorPageMocks.markdownSetSelection).toHaveBeenCalled());
    expect(editorPageMocks.markdownSetSelection).toHaveBeenLastCalledWith({
      startLineNumber: 2,
      startColumn: 1,
      endLineNumber: 2,
      endColumn: 13,
    });
    expect(editorPageMocks.markdownFocus).toHaveBeenCalled();
  });

  it('registra a restauração atrasada mesmo quando a edição esvazia o documento', async () => {
    vi.mocked(GetProfile).mockResolvedValueOnce({
      chat: { disable_tools: true },
    } as Awaited<ReturnType<typeof GetProfile>>);
    editorPageMocks.waitForEditorPatch.mockResolvedValueOnce({
      ok: true,
      patch: { replacement: '', format: 'plain' },
    });
    editorStoreState.setDocMarkdown.mockImplementation((tabId: string, markdown: string) => {
      const tab = editorStoreState.documents[tabId];
      if (tab) tab.markdown = markdown;
    });
    const plan = await createEditorChatSendPlan('selected markdown');

    await act(async () => {
      await plan.afterSend?.();
    });

    expect(editorPageMocks.markdownSetSelection).not.toHaveBeenCalled();

    act(() => {
      editorPageMocks.markdownModelValue = '';
      editorPageMocks.emitMarkdownModelContentChange();
    });

    await vi.waitFor(() => expect(editorPageMocks.markdownSetSelection).toHaveBeenCalled());
    expect(editorPageMocks.markdownSetSelection).toHaveBeenLastCalledWith({
      startLineNumber: 1,
      startColumn: 1,
      endLineNumber: 1,
      endColumn: 1,
    });
    expect(editorPageMocks.markdownFocus).toHaveBeenCalled();
  });

  it('trata falha do Monaco como best-effort durante restauração Markdown', async () => {
    vi.mocked(GetProfile).mockResolvedValueOnce({
      chat: { disable_tools: true },
    } as Awaited<ReturnType<typeof GetProfile>>);
    editorPageMocks.waitForEditorPatch.mockResolvedValueOnce({
      ok: true,
      patch: { replacement: 'texto best-effort', format: 'plain' },
    });
    const plan = await createEditorChatSendPlan();
    editorPageMocks.markdownSetSelection.mockImplementationOnce(() => {
      throw new Error('disposed editor');
    });

    await expect(
      act(async () => {
        await plan.afterSend?.();
      }),
    ).resolves.toBeUndefined();

    await vi.waitFor(() => expect(editorPageMocks.markdownSetSelection).toHaveBeenCalled());
  });

  it('restaura foco e seleção Markdown perto do trecho alterado após sync de edit_file', async () => {
    const plan = await createEditorChatSendPlan();
    vi.mocked(EditorReadFile).mockResolvedValue('Alpha\ntexto da tool\nOmega' as never);
    editorPageMocks.emitRuntimeEvent('chat:tool_start', {
      surfaceOrigin: { executionId: 'editor-execution' },
      conversationId: 'conv-1',
      name: 'edit_file',
    });
    editorPageMocks.emitRuntimeEvent('chat:tool_end', {
      surfaceOrigin: { executionId: 'editor-execution' },
      conversationId: 'conv-1',
      name: 'edit_file',
      status: 'ok',
    });

    await act(async () => {
      await plan.afterSend?.();
    });

    await vi.waitFor(() => expect(editorPageMocks.markdownSetSelection).toHaveBeenCalled());

    expect(editorStoreState.setDocMarkdown).toHaveBeenCalledWith('tab-1', 'Alpha\ntexto da tool\nOmega');
    expect(editorPageMocks.markdownSetSelection).toHaveBeenLastCalledWith({
      startLineNumber: 2,
      startColumn: 1,
      endLineNumber: 2,
      endColumn: 14,
    });
    expect(editorPageMocks.markdownRevealRangeInCenter).toHaveBeenLastCalledWith({
      startLineNumber: 2,
      startColumn: 1,
      endLineNumber: 2,
      endColumn: 14,
    });
    expect(editorPageMocks.markdownFocus).toHaveBeenCalled();
  });

  it('mantém a restauração ancorada na seleção quando a tool apenas acrescenta texto depois dela', async () => {
    const plan = await createEditorChatSendPlan();
    vi.mocked(EditorReadFile).mockResolvedValue('Alpha\nselected markdown\n\nNovo parágrafo\nOmega' as never);
    editorPageMocks.emitRuntimeEvent('chat:tool_start', {
      surfaceOrigin: { executionId: 'editor-execution' },
      conversationId: 'conv-1',
      name: 'edit_file',
    });
    editorPageMocks.emitRuntimeEvent('chat:tool_end', {
      surfaceOrigin: { executionId: 'editor-execution' },
      conversationId: 'conv-1',
      name: 'edit_file',
      status: 'ok',
    });

    await act(async () => {
      await plan.afterSend?.();
    });

    await vi.waitFor(() => expect(editorPageMocks.markdownSetSelection).toHaveBeenCalled());

    expect(editorPageMocks.markdownSetSelection).toHaveBeenLastCalledWith({
      startLineNumber: 2,
      startColumn: 1,
      endLineNumber: 2,
      endColumn: 18,
    });
  });

  it('inclui a expansão do trecho selecionado na restauração Markdown pós-tool', async () => {
    const plan = await createEditorChatSendPlan();
    vi.mocked(EditorReadFile).mockResolvedValue('Alpha\nselected markdown alterado\nOmega' as never);
    editorPageMocks.emitRuntimeEvent('chat:tool_start', {
      surfaceOrigin: { executionId: 'editor-execution' },
      conversationId: 'conv-1',
      name: 'edit_file',
    });
    editorPageMocks.emitRuntimeEvent('chat:tool_end', {
      surfaceOrigin: { executionId: 'editor-execution' },
      conversationId: 'conv-1',
      name: 'edit_file',
      status: 'ok',
    });

    await act(async () => {
      await plan.afterSend?.();
    });

    await vi.waitFor(() => expect(editorPageMocks.markdownSetSelection).toHaveBeenCalled());

    expect(editorPageMocks.markdownSetSelection).toHaveBeenLastCalledWith({
      startLineNumber: 2,
      startColumn: 1,
      endLineNumber: 2,
      endColumn: 27,
    });
  });

  it('restaura foco e seleção no editor rico após aplicar patch inline local', async () => {
    vi.mocked(GetProfile).mockResolvedValueOnce({
      chat: { disable_tools: true },
    } as Awaited<ReturnType<typeof GetProfile>>);
    editorPageMocks.waitForEditorPatch.mockResolvedValueOnce({
      ok: true,
      patch: { replacement: 'texto rico restaurado', format: 'plain' },
    });
    const plan = await createRichEditorChatSendPlan();

    await act(async () => {
      await plan.afterSend?.();
    });

    await vi.waitFor(() => expect(editorPageMocks.richSetTextSelection).toHaveBeenCalled());

    expect(editorPageMocks.richSetTextSelection).toHaveBeenNthCalledWith(1, { from: 1, to: 19 });
    expect(editorPageMocks.richInsertContent).toHaveBeenCalledWith('texto rico restaurado');
    expect(editorPageMocks.richSetTextSelection).toHaveBeenLastCalledWith({ from: 1, to: 1 });
    expect(editorPageMocks.richViewFocus).toHaveBeenCalled();
  });

  it('restaura foco e seleção rich após sync de tool edit_file', async () => {
    const plan = await createRichEditorChatSendPlan();
    vi.mocked(EditorReadFile).mockResolvedValue('## Slide 2\nselected rich text alterado' as never);
    editorPageMocks.richDocText = 'selected rich text alterado';
    editorPageMocks.emitRuntimeEvent('chat:tool_start', {
      surfaceOrigin: { executionId: 'editor-execution' },
      conversationId: 'conv-1',
      name: 'edit_file',
    });
    editorPageMocks.emitRuntimeEvent('chat:tool_end', {
      surfaceOrigin: { executionId: 'editor-execution' },
      conversationId: 'conv-1',
      name: 'edit_file',
      status: 'ok',
    });
    editorPageMocks.emitRuntimeEvent('editor:fileChanged', {
      path: 'doc.md',
      origin: 'assistant_tool',
      assisted: true,
    });
    await waitFor(() =>
      expect(editorStoreState.setDocMarkdown).toHaveBeenCalledWith(
        'tab-1',
        '## Slide 2\nselected rich text alterado',
      ),
    );

    await act(async () => {
      await plan.afterSend?.();
    });

    await vi.waitFor(() => expect(editorPageMocks.richSetTextSelection).toHaveBeenCalled());

    expect(editorStoreState.setDocMarkdown).toHaveBeenCalledWith('tab-1', '## Slide 2\nselected rich text alterado');
    expect(editorPageMocks.richSetTextSelection).toHaveBeenLastCalledWith({ from: 1, to: 19 });
    expect(editorPageMocks.richViewFocus).toHaveBeenCalled();
  });

  it('fecha o chat modal quando a edição aprovada altera o documento do editor', async () => {
    const plan = await createEditorChatSendPlan();
    editorPageMocks.emitRuntimeEvent('chat:tool_start', {
      surfaceOrigin: { executionId: 'editor-execution' },
      conversationId: 'conv-1',
      name: 'edit_file',
    });
    editorStoreState.documents['tab-1'].markdown = 'Alpha\nselected markdown alterado\nOmega';
    editorPageMocks.emitRuntimeEvent('editor:fileChanged', {
      path: 'doc.md',
      origin: 'assistant_tool',
      assisted: true,
    });
    editorPageMocks.emitRuntimeEvent('chat:tool_end', {
      surfaceOrigin: { executionId: 'editor-execution' },
      conversationId: 'conv-1',
      name: 'edit_file',
      status: 'ok',
    });

    await act(async () => {
      await plan.afterSend?.();
    });

    expect(editorPageMocks.closeModal).toHaveBeenCalledTimes(1);
    expect(editorPageMocks.setAdapterError).toHaveBeenCalledWith(null);
  });

  it('não fecha o chat modal quando quem editou foi o agente externo', async () => {
    const plan = await createEditorChatSendPlan();
    editorPageMocks.emitRuntimeEvent('chat:tool_start', {
      surfaceOrigin: { executionId: 'editor-execution' },
      conversationId: 'conv-1',
      name: 'edit_file',
      origin: 'acp_agent',
    });
    editorStoreState.documents['tab-1'].markdown = 'Alpha\nselected markdown alterado\nOmega';
    editorPageMocks.emitRuntimeEvent('editor:fileChanged', {
      path: 'doc.md',
      origin: 'assistant_tool',
      assisted: true,
    });
    editorPageMocks.emitRuntimeEvent('chat:tool_end', {
      surfaceOrigin: { executionId: 'editor-execution' },
      conversationId: 'conv-1',
      name: 'edit_file',
      status: 'ok',
      origin: 'acp_agent',
    });

    await act(async () => {
      await plan.afterSend?.();
    });

    expect(editorPageMocks.closeModal).not.toHaveBeenCalled();
  });

  it('fecha o chat modal quando a edição aprovada altera o arquivo mesmo sem auto-reload do editor', async () => {
    const plan = await createEditorChatSendPlan();
    vi.mocked(EditorReadFile).mockResolvedValue('Alpha\nselected markdown alterado no disco\nOmega' as never);
    editorPageMocks.emitRuntimeEvent('chat:tool_start', {
      surfaceOrigin: { executionId: 'editor-execution' },
      conversationId: 'conv-1',
      name: 'edit_file',
    });
    editorPageMocks.emitRuntimeEvent('chat:tool_end', {
      surfaceOrigin: { executionId: 'editor-execution' },
      conversationId: 'conv-1',
      name: 'edit_file',
      status: 'ok',
    });

    await act(async () => {
      await plan.afterSend?.();
    });

    expect(editorPageMocks.closeModal).toHaveBeenCalledTimes(1);
    expect(editorStoreState.setDocMarkdown).toHaveBeenCalledWith('tab-1', 'Alpha\nselected markdown alterado no disco\nOmega');
  });

  it('ignora evento assistido tardio depois de tool sem alteração no arquivo', async () => {
    const plan = await createEditorChatSendPlan();
    editorPageMocks.emitRuntimeEvent('chat:tool_start', {
      surfaceOrigin: { executionId: 'editor-execution' },
      conversationId: 'conv-1',
      name: 'edit_file',
    });
    editorPageMocks.emitRuntimeEvent('chat:tool_end', {
      surfaceOrigin: { executionId: 'editor-execution' },
      conversationId: 'conv-1',
      name: 'edit_file',
      status: 'ok',
    });

    await act(async () => {
      await plan.afterSend?.();
    });

    expect(editorPageMocks.closeModal).not.toHaveBeenCalled();

    act(() => {
      editorPageMocks.emitRuntimeEvent('editor:fileChanged', {
        path: 'doc.md',
        origin: 'assistant_tool',
        assisted: true,
      });
    });

    expect(editorPageMocks.closeModal).not.toHaveBeenCalled();
  });

  it('mantém o chat modal aberto quando a confirmação da edição é rejeitada', async () => {
    const plan = await createEditorChatSendPlan();
    editorPageMocks.emitRuntimeEvent('chat:tool_start', {
      surfaceOrigin: { executionId: 'editor-execution' },
      conversationId: 'conv-1',
      name: 'edit_file',
    });
    editorPageMocks.emitRuntimeEvent('editor:fileChanged', {
      path: 'doc.md',
      origin: 'assistant_tool',
      assisted: true,
    });
    editorPageMocks.emitRuntimeEvent('chat:tool_end', {
      surfaceOrigin: { executionId: 'editor-execution' },
      conversationId: 'conv-1',
      name: 'edit_file',
      status: 'error',
    });

    await act(async () => {
      await plan.afterSend?.();
    });

    expect(editorPageMocks.closeModal).not.toHaveBeenCalled();
    expect(editorStoreState.documents['tab-1'].markdown).toBe('Alpha\nselected markdown\nOmega');
  });

  it('mantém o chat modal aberto quando a policy não permite edit_file e nada muda', async () => {
    vi.mocked(GetProfile).mockResolvedValueOnce({
      chat: { disable_tools: false },
      enabled_tools: [],
    } as unknown as Awaited<ReturnType<typeof GetProfile>>);
    const plan = await createEditorChatSendPlan();

    await act(async () => {
      await plan.afterSend?.();
    });

    expect(editorPageMocks.closeModal).not.toHaveBeenCalled();
    expect(editorPageMocks.bumpFocus).toHaveBeenCalled();
  });

  it('sincroniza edição por tool antes de fechar o chat modal', async () => {
    editorPageMocks.markdownModelValue = 'antes da tool';
    editorStoreState.documents = {
      'tab-1': {
        id: 'tab-1',
        title: 'Doc',
        markdown: 'antes da tool',
        mode: 'markdown',
        filePath: 'doc.md',
        isDirty: false,
      },
    };
    vi.mocked(EditorReadFile).mockResolvedValue('antes da tool' as never);

    render(
      <EditorPage
        workspaceTab={{
          id: 'tab-1',
          type: 'editor',
          title: 'Doc',
          position: 0,
          conversationId: 'conv-1',
          state: { filePath: 'doc.md' },
        }}
      />
    );

    const adapter = editorPageMocks.registeredAdapter as {
      prepare: () => Promise<{ ok: true; meta: unknown }>;
      send: (
        instruction: string,
        media: undefined,
        meta: unknown,
        session: { tabId: string; conversationId: string },
      ) => Promise<{ onSendError?: (error: unknown) => void; onSendRejected?: () => void; afterSend?: () => Promise<void>; onExecutionStarted?: (id: string) => void } | null>;
    };
    const prepared = await adapter.prepare();
    const plan = await adapter.send('Reescreva', undefined, prepared.meta, {
      tabId: 'tab-1',
      conversationId: 'conv-1',
    });
    plan?.onExecutionStarted?.('editor-execution');
    vi.mocked(EditorReadFile).mockResolvedValue('depois da tool' as never);
    editorPageMocks.emitRuntimeEvent('chat:tool_start', {
      surfaceOrigin: { executionId: 'editor-execution' },
      conversationId: 'conv-1',
      name: 'edit_file',
    });
    editorPageMocks.emitRuntimeEvent('chat:tool_end', {
      surfaceOrigin: { executionId: 'editor-execution' },
      conversationId: 'conv-1',
      name: 'edit_file',
      status: 'ok',
    });

    await act(async () => {
      await plan?.afterSend?.();
    });

    expect(editorStoreState.setDocMarkdown).toHaveBeenCalledWith('tab-1', 'depois da tool');
    expect(editorPageMocks.closeModal).toHaveBeenCalled();
    expect(editorStoreState.setDocMarkdown.mock.invocationCallOrder[0]).toBeLessThan(
      editorPageMocks.closeModal.mock.invocationCallOrder[0]
    );
  });
});
