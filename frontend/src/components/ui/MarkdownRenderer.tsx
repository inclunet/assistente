import { logger } from '../../utils/logger';
import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useOpenContentLink } from '../../hooks/useOpenContentLink';
import MarkdownIt from 'markdown-it';
import type { MarkdownReferences } from '../../lib/markdownToHtml';
import DOMPurify from 'dompurify';
import type { editor as MonacoEditorNamespace } from 'monaco-editor';
import { Menu, type MenuItem } from '../menu';
import { useAnchoredContextMenu } from '../../hooks/useAnchoredContextMenu';
import { loadMonacoLanguage } from '../../lib/monacoLanguageLoader';
import { markdownItDeepLink } from '../../lib/markdownItDeepLink';
import { contentLinkKind } from '../../lib/contentLinkKind';
import { isDeepLink } from '../../lib/deepLinks';
import {
  createMermaidErrorContent,
  loadMermaid,
  renderAccessibleMermaid,
  type AccessibleMermaidResult,
} from '../../lib/accessibleMermaid';
import { ImageViewerModal, type ImageViewerImage } from './ImageViewerModal';
import {
  buildEditorDestinationSubmenu,
  type EditorSendTargetOption,
  type SendToEditorPayload,
} from '../../lib/editorSendMenu';
import './MarkdownRenderer.css';

type MonacoModule = typeof import('monaco-editor');
type MonacoEditor = MonacoEditorNamespace.IStandaloneCodeEditor;

type MarkdownFocus = { href: string; label: string } | 'fallback' | null;

interface MarkdownContentProps {
  fallbackFocusRef?: React.RefObject<HTMLElement>;
  containerRef: React.RefObject<HTMLDivElement>;
  className: string;
  html: string;
}

/** Preserva um link inequívoco que continua existindo após atualizar o HTML. */
class MarkdownContent extends React.Component<MarkdownContentProps, object, MarkdownFocus> {
  getSnapshotBeforeUpdate(previous: MarkdownContentProps): MarkdownFocus {
    if (previous.html === this.props.html) return null;
    const container = this.props.containerRef.current;
    const active = document.activeElement;
    if (!container || !active || !container.contains(active)) return null;
    if (!(active instanceof HTMLAnchorElement)) return 'fallback';
    const href = active.getAttribute('href');
    if (!href) return 'fallback';
    const label = active.textContent ?? '';
    const matches = [...container.querySelectorAll('a[href]')].filter(link => link.getAttribute('href') === href && link.textContent === label);
    return matches.length === 1 ? { href, label } : 'fallback';
  }

  componentDidUpdate(_previous: MarkdownContentProps, _state: object, snapshot: MarkdownFocus) {
    if (!snapshot || document.activeElement !== document.body ||
        this.props.containerRef.current?.closest('[hidden], [inert], [aria-hidden="true"]')) return;
    const matches = snapshot === 'fallback' ? [] : [...this.props.containerRef.current?.querySelectorAll<HTMLAnchorElement>('a[href]') ?? []]
      .filter(link => link.getAttribute('href') === snapshot.href && link.textContent === snapshot.label);
    const target = matches.length === 1 ? matches[0] : this.props.fallbackFocusRef?.current;
    target?.focus({ preventScroll: true });
  }

  render() {
    return <div ref={this.props.containerRef} className={this.props.className} dangerouslySetInnerHTML={{ __html: this.props.html }} />;
  }
}

export type RenderedContentTabNavigation = 'disabled' | 'enabled';

interface MarkdownRendererProps {
  references?: MarkdownReferences;
  fallbackFocusRef?: React.RefObject<HTMLElement>;
  content: string;
  className?: string;
  interactiveButtons?: boolean;
  /** Habilita a ordem natural de Tab somente em regiões de leitura explícitas. */
  tabNavigation?: RenderedContentTabNavigation;
  enableSendToEditorButtons?: boolean;
  editorTargets?: EditorSendTargetOption[];
  onSendToEditor?: (payload: SendToEditorPayload) => void;
}

const md = new MarkdownIt({
  html: false,
  xhtmlOut: false,
  breaks: false,
  linkify: true,
  typographer: true,
});

md.use(markdownItDeepLink);

const purifyConfig = {
  ALLOWED_TAGS: [
    'p',
    'br',
    'strong',
    'em',
    'b',
    'i',
    'u',
    's',
    'del',
    'h1',
    'h2',
    'h3',
    'h4',
    'h5',
    'h6',
    'ul',
    'ol',
    'li',
    'a',
    'img',
    'pre',
    'code',
    'blockquote',
    'table',
    'thead',
    'tbody',
    'tr',
    'th',
    'td',
    'hr',
    'div',
    'span',
  ],
  ALLOWED_ATTR: ['href', 'src', 'alt', 'title', 'class', 'target', 'rel', 'tabindex', 'data-deep-link', 'role', 'aria-label'],
  ALLOWED_URI_REGEXP: /^(?:(?:(?:f|ht)tps?|mailto|tel|callto|sms|cid|xmpp|assistente):|[^a-z]|[a-z+.\-]+(?:[^a-z+.\-:]|$))/i,
};

DOMPurify.addHook('afterSanitizeAttributes', (node: Element) => {
  if (node.tagName === 'A') {
    const href = node.getAttribute('href') || '';
    if (isDeepLink(href)) {
      node.removeAttribute('target');
      node.removeAttribute('rel');
    } else {
      node.setAttribute('target', '_blank');
      node.setAttribute('rel', 'noopener noreferrer');
    }
    // A instância decide depois da sanitização se está numa região de leitura.
    node.setAttribute('tabindex', '-1');
  }
});

export const MarkdownRenderer = React.memo(function MarkdownRenderer({
  content,
  className = '',
  interactiveButtons = false,
  tabNavigation = 'disabled',
  fallbackFocusRef,
  references,
  enableSendToEditorButtons = false,
  editorTargets = [],
  onSendToEditor,
}: MarkdownRendererProps) {
  const { t, i18n } = useTranslation();
  const containerRef = useRef<HTMLDivElement>(null);
  const [imageViewer, setImageViewer] = useState<{
    open: boolean;
    images: ImageViewerImage[];
    index: number;
  }>({ open: false, images: [], index: 0 });
  const editorsRef = useRef<Map<string, MonacoEditor>>(new Map());
  const monacoApiRef = useRef<MonacoModule | null>(null);
  const mermaidRenderRunRef = useRef(0);
  const openLink = useOpenContentLink();
  const tabStopsEnabled = tabNavigation === 'enabled';

  const canSendToEditor = Boolean(enableSendToEditorButtons && onSendToEditor);
  const sendToEditorActionLabel = t('editor.sendToEditor.action');
  const newDocumentLabel = t('editor.fallback.newDoc');
  const fallbackDocumentTitle = t('editor.fallback.title');
  const markdownFormatLabel = t('editor.sendToEditor.format.markdown');
  const htmlFormatLabel = t('editor.sendToEditor.format.html');
  const markdownTableTitle = t('editor.sendToEditor.title.markdownTable');
  const htmlTableTitle = t('editor.sendToEditor.title.htmlTable');
  const linkTitle = t('editor.sendToEditor.title.link');
  const mermaidTitle = t('editor.sendToEditor.title.mermaid');
  const mermaidDiagramLabel = t('editor.presentation.mermaidDiagramLabel');
  const mermaidErrorLabel = t('editor.presentation.mermaidErrorLabel');
  const mermaidRenderError = t('editor.presentation.mermaidRenderError');
  const mermaidRenderErrorMessage = t('editor.presentation.mermaidRenderErrorMessage');
  const mermaidErrorDetails = t('editor.presentation.mermaidErrorDetails');
  const mermaidUnknownError = t('editor.presentation.mermaidUnknownError');
  const mermaidTruncatedError = t('editor.presentation.mermaidTruncatedError');
  const mermaidCopyCode = t('editor.presentation.mermaidCopyCode');
  const mermaidCopyError = t('editor.presentation.mermaidCopyError');
  const mermaidRerender = t('editor.presentation.mermaidRerender');
  const mermaidViewDiagram = t('editor.presentation.mermaidViewDiagram');
  const mermaidViewCode = t('editor.presentation.mermaidViewCode');
  const mermaidHideEditor = t('editor.presentation.mermaidHideEditor');
  const mermaidOpenEditor = t('editor.presentation.mermaidOpenEditor');
  const mermaidActionsLabel = t('editor.presentation.mermaidActionsLabel');
  const mermaidErrorActionsLabel = t('editor.presentation.mermaidErrorActionsLabel');
  const codeTitle = useCallback((language: string) => t('editor.sendToEditor.title.code', { language }), [t]);

  const {
    menu: menuState,
    openAtPoint: openMenuAtPoint,
    closeMenu,
    onSelectItem: onSelectMenuItem,
  } = useAnchoredContextMenu();

  const openMenu = useCallback(
    (x: number, y: number, ariaLabel: string, items: MenuItem[]) => {
      openMenuAtPoint(x, y, ariaLabel, items);
    },
    [openMenuAtPoint]
  );

  const copyToClipboard = useCallback(async (value: string) => {
    try {
      await navigator.clipboard.writeText(value);
    } catch {
      // best-effort
    }
  }, []);

  const fencedCode = useCallback((language: string, code: string) => {
    const lang = String(language || '').trim();
    const body = String(code || '').replace(/\n$/, '');
    return `\n\`\`\`${lang}\n${body}\n\`\`\`\n`;
  }, []);

  const generateTableMarkdown = useCallback((tableEl: HTMLTableElement) => {
    const rows: string[] = [];
    tableEl.querySelectorAll('tr').forEach((tr: Element) => {
      const cells: string[] = [];
      tr.querySelectorAll('th, td').forEach((cell: Element) => {
        cells.push((cell.textContent || '').trim());
      });
      rows.push('| ' + cells.join(' | ') + ' |');
    });

    if (rows.length > 1) {
      const thCount = tableEl.querySelectorAll('th').length;
      const separators = Array(thCount > 0 ? thCount : Math.max(1, rows[0].split('|').length - 2)).fill('---');
      rows.splice(1, 0, '| ' + separators.join(' | ') + ' |');
    }

    return rows.join('\n');
  }, []);

  const generateTableHtml = useCallback((tableEl: HTMLTableElement) => {
    return tableEl.outerHTML;
  }, []);

  const loadMonaco = useCallback(async (): Promise<MonacoModule> => {
    if (monacoApiRef.current) return monacoApiRef.current;
    const mod = await import('monaco-editor');
    monacoApiRef.current = mod;
    return mod;
  }, []);

  const ensureMonacoEditor = useCallback(
    async (key: string, container: HTMLDivElement, initialValue: string, language: string) => {
      const existing = editorsRef.current.get(key);
      if (existing) {
        existing.setValue(initialValue);
        return existing;
      }

      await loadMonacoLanguage(language);
      const monaco = await loadMonaco();
      const editor = monaco.editor.create(container, {
        value: initialValue,
        language: language || 'plaintext',
        theme: 'vs-dark',
        readOnly: false,
        minimap: { enabled: false },
        lineNumbers: 'on',
        scrollBeyondLastLine: false,
        wordWrap: 'on',
        fontSize: 14,
        fontFamily: "'Fira Code', 'Consolas', monospace",
        padding: { top: 8, bottom: 8 },
        automaticLayout: true,
      });

      editorsRef.current.set(key, editor);
      return editor;
    },
    [loadMonaco]
  );

  const addContextMenus = useCallback(
    (cleanups: Array<() => void>) => {
      if (!containerRef.current) return;
      const root = containerRef.current;

      root.querySelectorAll('pre').forEach((pre: Element, index: number) => {
        const preEl = pre as HTMLPreElement;
        if (preEl.parentElement?.classList?.contains('code-block')) return;
        if (preEl.parentElement?.classList?.contains('mermaid-diagram')) return;

        const codeEl = preEl.querySelector('code');
        const classMatch = codeEl?.className?.match(/language-([^\s]+)/i);
        const lang = classMatch ? classMatch[1].toLowerCase() : '';
        if (lang === 'mermaid') return;

        const languageLabel = classMatch
          ? classMatch[1].charAt(0).toUpperCase() + classMatch[1].slice(1)
          : 'Código';

        const wrapper = document.createElement('div');
        wrapper.className = 'code-block';
        wrapper.setAttribute('role', 'group');
        wrapper.setAttribute('aria-label', languageLabel);
        preEl.parentNode!.insertBefore(wrapper, preEl);
        wrapper.appendChild(preEl);

        preEl.tabIndex = -1;

        const editorKey = interactiveButtons ? `code-${index}` : null;
        const monacoContainer = interactiveButtons
          ? (() => {
              const el = document.createElement('div');
              el.className = 'monaco-inline-container';
              el.style.display = 'none';
              wrapper.insertBefore(el, preEl);
              return el;
            })()
          : null;
        let isEditorMode = false;

        const onContextMenu = (e: MouseEvent) => {
          e.preventDefault();
          e.stopPropagation();

          const codeText = preEl.textContent || '';
          const items: MenuItem[] = [
            {
              id: `code-${index}-copy`,
              label: 'Copiar',
              ariaLabel: `Copiar código ${languageLabel}`,
              action: () => void copyToClipboard(codeText),
            },
          ];

          if (canSendToEditor) {
            items.push({
              id: `code-${index}-send`,
              label: sendToEditorActionLabel,
              submenu: buildEditorDestinationSubmenu({
                baseId: `code-${index}-send`,
                editorTargets,
                formats: [{
                  id: 'markdown',
                  label: markdownFormatLabel,
                  payload: {
                    format: 'markdown',
                    title: codeTitle(languageLabel),
                    content: fencedCode(lang || 'plaintext', codeText),
                  },
                }],
                onSendToEditor: (payload) => onSendToEditor?.(payload),
                newDocumentLabel,
                fallbackDocumentTitle,
              }),
            });
          }

          if (interactiveButtons && monacoContainer && editorKey) {
            items.push({ separator: true, id: `code-${index}-sep-1` });
            items.push({
              id: `code-${index}-toggle`,
              label: isEditorMode ? 'Visualizar' : 'Editar',
              action: () => {
                isEditorMode = !isEditorMode;
                if (isEditorMode) {
                  preEl.style.display = 'none';
                  monacoContainer.style.display = 'block';
                  void ensureMonacoEditor(
                    editorKey,
                    monacoContainer,
                    codeText,
                    lang || 'plaintext'
                  ).then((editor) => {
                    setTimeout(() => editor.focus(), 30);
                  });
                } else {
                  preEl.style.display = '';
                  monacoContainer.style.display = 'none';
                }
              },
            });
          }

          openMenu(e.clientX, e.clientY, `Ações: ${languageLabel}`, items);
        };

        wrapper.addEventListener('contextmenu', onContextMenu);
        cleanups.push(() => wrapper.removeEventListener('contextmenu', onContextMenu));
      });

      root.querySelectorAll('table').forEach((table: Element, index: number) => {
        const tableEl = table as HTMLTableElement;
        if (tableEl.parentElement?.classList?.contains('table-block')) return;

        const wrapper = document.createElement('div');
        wrapper.className = 'table-block';
        wrapper.setAttribute('role', 'group');
        wrapper.setAttribute('aria-label', 'Tabela');
        tableEl.parentNode!.insertBefore(wrapper, tableEl);
        const focused = document.activeElement instanceof HTMLElement && tableEl.contains(document.activeElement)
          ? document.activeElement : null;
        wrapper.appendChild(tableEl);
        if (focused && document.activeElement === document.body &&
            !focused.closest('[hidden], [inert], [aria-hidden="true"]')) {
          focused.focus({ preventScroll: true });
        }

        const editorKey = interactiveButtons ? `table-${index}` : null;
        const monacoContainer = interactiveButtons
          ? (() => {
              const el = document.createElement('div');
              el.className = 'monaco-inline-container';
              el.style.display = 'none';
              wrapper.insertBefore(el, tableEl);
              return el;
            })()
          : null;
        let isEditorMode = false;

        const onContextMenu = (e: MouseEvent) => {
          e.preventDefault();
          e.stopPropagation();

          const mdTable = generateTableMarkdown(tableEl);
          const htmlTable = generateTableHtml(tableEl);
          const items: MenuItem[] = [
            {
              id: `table-${index}-copy`,
              label: 'Copiar (Markdown)',
              action: () => void copyToClipboard(mdTable),
            },
          ];

          if (canSendToEditor) {
            items.push({
              id: `table-${index}-send`,
              label: sendToEditorActionLabel,
              submenu: buildEditorDestinationSubmenu({
                baseId: `table-${index}-send`,
                editorTargets,
                formats: [
                  {
                    id: 'markdown',
                    label: markdownFormatLabel,
                    payload: {
                      format: 'markdown',
                      title: markdownTableTitle,
                      content: `\n${mdTable}\n`,
                    },
                  },
                  {
                    id: 'html',
                    label: htmlFormatLabel,
                    payload: {
                      format: 'html',
                      title: htmlTableTitle,
                      content: htmlTable,
                    },
                  },
                ],
                onSendToEditor: (payload) => onSendToEditor?.(payload),
                newDocumentLabel,
                fallbackDocumentTitle,
              }),
            });
          }

          if (interactiveButtons && monacoContainer && editorKey) {
            items.push({ separator: true, id: `table-${index}-sep-1` });
            items.push({
              id: `table-${index}-toggle`,
              label: isEditorMode ? 'Ver tabela' : 'Ver código',
              action: () => {
                isEditorMode = !isEditorMode;
                if (isEditorMode) {
                  tableEl.style.display = 'none';
                  monacoContainer.style.display = 'block';
                  void ensureMonacoEditor(editorKey, monacoContainer, mdTable, 'markdown').then(
                    (editor) => {
                      setTimeout(() => editor.focus(), 30);
                    }
                  );
                } else {
                  tableEl.style.display = '';
                  monacoContainer.style.display = 'none';
                }
              },
            });
          }

          openMenu(e.clientX, e.clientY, 'Ações: Tabela', items);
        };

        wrapper.addEventListener('contextmenu', onContextMenu);
        cleanups.push(() => wrapper.removeEventListener('contextmenu', onContextMenu));
      });

      root.querySelectorAll('a').forEach((anchor: Element, index: number) => {
        const a = anchor as HTMLAnchorElement;
        const href = a.getAttribute('href') || '';
        if (!href) return;
        const text = (a.textContent || '').trim() || href;
        const mdLink = `[${text}](${href})`;

        const onContextMenu = (e: MouseEvent) => {
          e.preventDefault();
          e.stopPropagation();

          const items: MenuItem[] = [
            {
              id: `link-${index}-copy-url`,
              label: 'Copiar URL',
              action: () => void copyToClipboard(href),
            },
            {
              id: `link-${index}-copy-md`,
              label: 'Copiar link (Markdown)',
              action: () => void copyToClipboard(mdLink),
            },
          ];

          if (canSendToEditor) {
            items.push({
              id: `link-${index}-send`,
              label: sendToEditorActionLabel,
              submenu: buildEditorDestinationSubmenu({
                baseId: `link-${index}-send`,
                editorTargets,
                formats: [{
                  id: 'markdown',
                  label: markdownFormatLabel,
                  payload: {
                    format: 'markdown',
                    title: linkTitle,
                    content: mdLink,
                  },
                }],
                onSendToEditor: (payload) => onSendToEditor?.(payload),
                newDocumentLabel,
                fallbackDocumentTitle,
              }),
            });
          }

          openMenu(e.clientX, e.clientY, 'Ações: Link', items);
        };

        a.addEventListener('contextmenu', onContextMenu);
        cleanups.push(() => a.removeEventListener('contextmenu', onContextMenu));
      });
    },
    [
      canSendToEditor,
      codeTitle,
      copyToClipboard,
      editorTargets,
      ensureMonacoEditor,
      fallbackDocumentTitle,
      fencedCode,
      generateTableHtml,
      generateTableMarkdown,
      htmlFormatLabel,
      htmlTableTitle,
      interactiveButtons,
      linkTitle,
      markdownFormatLabel,
      markdownTableTitle,
      newDocumentLabel,
      onSendToEditor,
      openMenu,
      sendToEditorActionLabel,
    ]
  );

  const setupImages = useCallback(
    (cleanups: Array<() => void>) => {
      if (!containerRef.current) return;
      const root = containerRef.current;

      const imageElements = Array.from(root.querySelectorAll('img')) as HTMLImageElement[];
      if (imageElements.length === 0) return;

      // Constrói a lista apenas com imagens válidas (com src não vazio) e
      // mapeia o índice do elemento no DOM para o índice na lista filtrada,
      // garantindo que a navegação prev/next nunca caia numa imagem quebrada.
      const viewerEntries = imageElements
        .filter((img) => {
          const src = img.getAttribute('src') || '';
          const parentLink = img.closest<HTMLAnchorElement>('a[href]');
          return !!src && (!parentLink || !root.contains(parentLink));
        })
        .map((img) => ({
          element: img,
          image: {
            src: img.getAttribute('src')!,
            alt: img.getAttribute('alt') || undefined,
          },
        }));
      const viewerImages = viewerEntries.map(({ image }) => image);
      const viewerIndexByElement = new Map(
        viewerEntries.map(({ element }, index) => [element, index]),
      );

      imageElements.forEach((img) => {
        const src = img.getAttribute('src') || '';
        if (!src) return;

        const alt = img.getAttribute('alt') || undefined;
        const parentLink = img.closest<HTMLAnchorElement>('a[href]');
        if (parentLink && root.contains(parentLink)) {
          // Imagem envolvida por link preserva a ação e a semântica nativas do
          // link. O wrapper é a única parada de Tab; a imagem não abre viewer.
          parentLink.removeAttribute('role');
          parentLink.removeAttribute('aria-label');
          parentLink.classList.remove('markdown-image-link--interactive');
          img.classList.remove('markdown-image--interactive');
          img.removeAttribute('role');
          img.removeAttribute('tabindex');
          img.removeAttribute('aria-label');
          return;
        }

        const viewerIndex = viewerIndexByElement.get(img);
        if (viewerIndex === undefined) return;
        img.classList.add('markdown-image--interactive');
        const altText = alt?.trim();
        const imageAriaLabel = altText
          ? `${altText} — ${t('ui.imageViewer.openHint')}`
          : t('ui.imageViewer.openHint');
        img.setAttribute('role', 'button');
        img.setAttribute('tabindex', tabStopsEnabled ? '0' : '-1');
        img.setAttribute('aria-label', imageAriaLabel);

        const open = () => {
          setImageViewer({ open: true, images: viewerImages, index: viewerIndex });
        };

        const onClick = (e: MouseEvent) => {
          e.preventDefault();
          e.stopPropagation();
          open();
        };

        const onKeyDown = (e: KeyboardEvent) => {
          if (e.key === 'Enter' || e.key === ' ') {
            e.preventDefault();
            e.stopPropagation();
            open();
          }
        };

        img.addEventListener('click', onClick);
        img.addEventListener('keydown', onKeyDown);
        cleanups.push(() => {
          img.removeEventListener('click', onClick);
          img.removeEventListener('keydown', onKeyDown);
        });
      });
    },
    [t, tabStopsEnabled],
  );

  const configureLinkTabStops = useCallback(() => {
    const root = containerRef.current;
    if (!root) return;
    root.querySelectorAll<HTMLAnchorElement>('a[href]').forEach((anchor) => {
      if (contentLinkKind(anchor.getAttribute('href') ?? '')) anchor.removeAttribute('target');
      anchor.tabIndex = tabStopsEnabled ? 0 : -1;
    });
  }, [tabStopsEnabled]);

  const renderMermaidDiagrams = useCallback(
    async (cleanups: Array<() => void>) => {
      if (!containerRef.current) return;
      const mermaidBlocks = containerRef.current.querySelectorAll('code.language-mermaid');
      if (mermaidBlocks.length === 0) return;

      const runId = String(++mermaidRenderRunRef.current);
      const pendingBlocks = Array.from(mermaidBlocks).flatMap((codeBlock, index) => {
        const pre = codeBlock.parentElement as HTMLPreElement | null;
        if (!pre || pre.dataset.mermaidRendered === 'true') return [];

        pre.dataset.mermaidRendered = 'pending';
        pre.dataset.mermaidRenderRun = runId;
        cleanups.push(() => {
          if (pre.dataset.mermaidRendered === 'pending' && pre.dataset.mermaidRenderRun === runId) {
            pre.removeAttribute('data-mermaid-rendered');
            pre.removeAttribute('data-mermaid-render-run');
          }
        });

        return [{ codeBlock: codeBlock as HTMLElement, pre, index }];
      });
      if (pendingBlocks.length === 0) return;

      const getErrorText = (err: unknown) => {
        if (!err) return mermaidUnknownError;
        if (err instanceof Error) return String(err.message || mermaidUnknownError);
        if (typeof err === 'object' && err) {
          const maybeMessage = (err as { message?: unknown; str?: unknown }).message ?? (err as { str?: unknown }).str;
          if (maybeMessage) return String(maybeMessage);
        }
        try {
          return typeof err === 'string' ? err : JSON.stringify(err, null, 2);
        } catch {
          return String(err);
        }
      };

      const truncate = (text: string, maxChars = 8000) => {
        const s = String(text || '');
        if (s.length <= maxChars) return s;
        return s.slice(0, maxChars) + `\n${t('editor.presentation.mermaidTruncatedError', {
          count: s.length,
          defaultValue: mermaidTruncatedError,
        })}`;
      };

      for (const { codeBlock, pre, index: i } of pendingBlocks) {
        const mermaidCode = codeBlock.textContent || '';

        try {
          const diagramWrapper = document.createElement('div');
          diagramWrapper.className = 'mermaid-diagram';
          diagramWrapper.dataset.mermaidIndex = String(i);
          diagramWrapper.dataset.mermaidCode = mermaidCode;
          const mermaid = await loadMermaid();
          const accessibleResult: AccessibleMermaidResult = await renderAccessibleMermaid({
            chart: mermaidCode,
            container: diagramWrapper,
            mermaid,
            locale: i18n.resolvedLanguage ?? i18n.language,
            navigationEnabled: tabStopsEnabled,
            ariaLabel: mermaidDiagramLabel,
          });
          if (pre.dataset.mermaidRenderRun !== runId || !pre.isConnected || !pre.parentNode) {
            accessibleResult.cleanup();
            return;
          }
          cleanups.push(accessibleResult.cleanup);

          pre.parentNode!.insertBefore(diagramWrapper, pre);
          pre.style.display = 'none';
          pre.dataset.mermaidRendered = 'true';
          pre.dataset.mermaidRenderRun = runId;
          cleanups.push(() => {
            diagramWrapper.remove();
            if (pre.dataset.mermaidRenderRun === runId) {
              pre.style.display = '';
              pre.removeAttribute('data-mermaid-rendered');
              pre.removeAttribute('data-mermaid-render-run');
            }
          });

          const svgElement = accessibleResult.svg;
          const editorKey = interactiveButtons ? `mermaid-${i}` : null;
          const monacoContainer = interactiveButtons
            ? (() => {
                const el = document.createElement('div');
                el.className = 'monaco-inline-container';
                el.style.display = 'none';
                if (svgElement) diagramWrapper.insertBefore(el, svgElement);
                else diagramWrapper.appendChild(el);
                return el;
              })()
            : null;
          let isEditorMode = false;

          const onContextMenu = (e: MouseEvent) => {
            e.preventDefault();
            e.stopPropagation();

            const items: MenuItem[] = [
              {
                id: `mermaid-${i}-copy`,
                label: mermaidCopyCode,
                action: () => void copyToClipboard(mermaidCode),
              },
            ];

            if (canSendToEditor) {
              items.push({
                id: `mermaid-${i}-send`,
                label: sendToEditorActionLabel,
                submenu: buildEditorDestinationSubmenu({
                  baseId: `mermaid-${i}-send`,
                  editorTargets,
                  formats: [{
                    id: 'markdown',
                    label: markdownFormatLabel,
                    payload: {
                      format: 'markdown',
                      title: mermaidTitle,
                      content: fencedCode('mermaid', mermaidCode),
                    },
                  }],
                  onSendToEditor: (payload) => onSendToEditor?.(payload),
                  newDocumentLabel,
                  fallbackDocumentTitle,
                }),
              });
            }

            if (interactiveButtons && monacoContainer && editorKey) {
              items.push({ separator: true, id: `mermaid-${i}-sep-1` });
              items.push({
                id: `mermaid-${i}-toggle`,
                label: isEditorMode ? mermaidViewDiagram : mermaidViewCode,
                action: () => {
                  isEditorMode = !isEditorMode;
                  if (isEditorMode) {
                    if (svgElement) svgElement.style.display = 'none';
                    monacoContainer.style.display = 'block';
                    void ensureMonacoEditor(
                      editorKey,
                      monacoContainer,
                      mermaidCode,
                      'plaintext'
                    ).then((editor) => {
                      setTimeout(() => editor.focus(), 30);
                    });
                  } else {
                    if (svgElement) svgElement.style.display = '';
                    monacoContainer.style.display = 'none';
                  }
                },
              });
            }

            openMenu(e.clientX, e.clientY, mermaidActionsLabel, items);
          };

          diagramWrapper.addEventListener('contextmenu', onContextMenu);
          cleanups.push(() => diagramWrapper.removeEventListener('contextmenu', onContextMenu));
        } catch (err) {
          if (pre.dataset.mermaidRenderRun !== runId || !pre.isConnected || !pre.parentNode) return;
          logger.error('Erro ao renderizar Mermaid:', err);
          const errorText = truncate(getErrorText(err));

          const diagramWrapper = document.createElement('div');
          diagramWrapper.className = 'mermaid-diagram';
          diagramWrapper.dataset.mermaidIndex = String(i);
          diagramWrapper.dataset.mermaidCode = mermaidCode;
          const { details: detailsEl } = createMermaidErrorContent({
            container: diagramWrapper,
            ariaLabel: mermaidErrorLabel,
            title: mermaidRenderError,
            message: mermaidRenderErrorMessage,
            detailsLabel: mermaidErrorDetails,
            errorText,
            detailsTabbable: tabStopsEnabled,
          });

          const editorKey = interactiveButtons ? `mermaid-${i}` : null;
          const monacoContainer = interactiveButtons
            ? (() => {
                const el = document.createElement('div');
                el.className = 'monaco-inline-container';
                el.style.display = 'none';
                diagramWrapper.appendChild(el);
                return el;
              })()
            : null;
          let isEditorMode = false;

          const onContextMenu = (e: MouseEvent) => {
            e.preventDefault();
            e.stopPropagation();

            const items: MenuItem[] = [
              {
                id: `mermaid-${i}-err-copy-code`,
                label: mermaidCopyCode,
                action: () => void copyToClipboard(mermaidCode),
              },
              {
                id: `mermaid-${i}-err-copy-error`,
                label: mermaidCopyError,
                action: () => void copyToClipboard(errorText),
              },
              {
                id: `mermaid-${i}-err-rerender`,
                label: mermaidRerender,
                action: () => {
                  pre.style.display = '';
                  pre.removeAttribute('data-mermaid-rendered');
                  pre.removeAttribute('data-mermaid-render-run');
                  diagramWrapper.remove();
                  void renderMermaidDiagrams(cleanups);
                },
              },
            ];

            if (canSendToEditor) {
              items.push({ separator: true, id: `mermaid-${i}-err-sep-1` });
              items.push({
                id: `mermaid-${i}-err-send`,
                label: sendToEditorActionLabel,
                submenu: buildEditorDestinationSubmenu({
                  baseId: `mermaid-${i}-err-send`,
                  editorTargets,
                  formats: [{
                    id: 'markdown',
                    label: markdownFormatLabel,
                    payload: {
                      format: 'markdown',
                      title: mermaidTitle,
                      content: fencedCode('mermaid', mermaidCode),
                    },
                  }],
                  onSendToEditor: (payload) => onSendToEditor?.(payload),
                  newDocumentLabel,
                  fallbackDocumentTitle,
                }),
              });
            }

            if (interactiveButtons && monacoContainer && editorKey) {
              items.push({ separator: true, id: `mermaid-${i}-err-sep-2` });
              items.push({
                id: `mermaid-${i}-err-toggle`,
                label: isEditorMode ? mermaidHideEditor : mermaidOpenEditor,
                action: () => {
                  isEditorMode = !isEditorMode;
                  if (isEditorMode) {
                    detailsEl.style.display = 'none';
                    monacoContainer.style.display = 'block';
                    void ensureMonacoEditor(
                      editorKey,
                      monacoContainer,
                      mermaidCode,
                      'plaintext'
                    ).then((editor) => {
                      setTimeout(() => editor.focus(), 30);
                    });
                  } else {
                    detailsEl.style.display = '';
                    monacoContainer.style.display = 'none';
                  }
                },
              });
            }

            openMenu(e.clientX, e.clientY, mermaidErrorActionsLabel, items);
          };

          diagramWrapper.addEventListener('contextmenu', onContextMenu);
          cleanups.push(() => diagramWrapper.removeEventListener('contextmenu', onContextMenu));

          pre.parentNode!.insertBefore(diagramWrapper, pre);
          pre.style.display = 'none';
          pre.dataset.mermaidRendered = 'true';
          pre.dataset.mermaidRenderRun = runId;
          cleanups.push(() => {
            diagramWrapper.remove();
            if (pre.dataset.mermaidRenderRun === runId) {
              pre.style.display = '';
              pre.removeAttribute('data-mermaid-rendered');
              pre.removeAttribute('data-mermaid-render-run');
            }
          });
        }
      }
    },
    [
      canSendToEditor,
      copyToClipboard,
      editorTargets,
      ensureMonacoEditor,
      fallbackDocumentTitle,
      fencedCode,
      i18n.language,
      i18n.resolvedLanguage,
      interactiveButtons,
      markdownFormatLabel,
      mermaidActionsLabel,
      mermaidCopyCode,
      mermaidCopyError,
      mermaidDiagramLabel,
      mermaidErrorActionsLabel,
      mermaidErrorDetails,
      mermaidErrorLabel,
      mermaidHideEditor,
      mermaidOpenEditor,
      mermaidRenderError,
      mermaidRenderErrorMessage,
      mermaidRerender,
      mermaidTitle,
      mermaidTruncatedError,
      mermaidUnknownError,
      mermaidViewCode,
      mermaidViewDiagram,
      newDocumentLabel,
      onSendToEditor,
      openMenu,
      sendToEditorActionLabel,
      t,
      tabStopsEnabled,
    ]
  );

  const handleLinkClick = useCallback((event: MouseEvent) => {
    if (event.defaultPrevented || (event.type === 'auxclick' && event.button !== 1)) return;
    const link = event.target instanceof Element ? event.target.closest<HTMLAnchorElement>('a[href]') : null;
    if (!link) return;
    const url = link.getAttribute('data-deep-link') ?? link.getAttribute('href') ?? '';
    const kind = contentLinkKind(url);
    if (!kind) return;
    event.preventDefault();
    event.stopPropagation();
    if (event.type !== 'auxclick' || kind === 'web') openLink(url);
  }, [openLink]);

  const handleDeepLinkKeydown = useCallback((event: KeyboardEvent) => {
    if (event.key !== ' ' && event.key !== 'Enter') return;
    const link = event.target instanceof Element ? event.target.closest<HTMLAnchorElement>('a.deep-link') : null;
    if (!link) return;
    event.preventDefault();
    event.stopPropagation();
    if (!event.repeat) link.click();
  }, []);

  const html = useMemo(() => {
    const rendered = md.render(content || '', references ? { references: Object.create(references) } : {});
    return DOMPurify.sanitize(rendered, purifyConfig);
  }, [content, references]);

  useEffect(() => {
    const cleanups: Array<() => void> = [];
    closeMenu();

    if (containerRef.current) {
      containerRef.current
        .querySelectorAll('.code-buttons, .send-to-editor-link, .send-to-editor-inline')
        .forEach((el) => el.remove());
    }

    addContextMenus(cleanups);
    configureLinkTabStops();
    setupImages(cleanups);
    void renderMermaidDiagrams(cleanups);

    const container = containerRef.current;
    if (container) {
      container.addEventListener('click', handleLinkClick as EventListener);
      container.addEventListener('auxclick', handleLinkClick as EventListener);
      container.addEventListener('keydown', handleDeepLinkKeydown as EventListener);
      cleanups.push(() => {
        container.removeEventListener('click', handleLinkClick as EventListener);
        container.removeEventListener('auxclick', handleLinkClick as EventListener);
        container.removeEventListener('keydown', handleDeepLinkKeydown as EventListener);
      });
    }

    return () => {
      cleanups.forEach((fn) => fn());
      editorsRef.current.forEach((ed) => {
        try {
          ed.dispose();
        } catch {
          // ignore
        }
      });
      editorsRef.current.clear();
    };
  }, [addContextMenus, closeMenu, configureLinkTabStops, handleLinkClick, handleDeepLinkKeydown, html, renderMermaidDiagrams, setupImages]);

  return (
    <>
      <MarkdownContent fallbackFocusRef={fallbackFocusRef} containerRef={containerRef} className={`markdown-content ${className}`} html={html} />
      <Menu
        items={menuState.items}
        x={menuState.x}
        y={menuState.y}
        visible={menuState.visible}
        ariaLabel={menuState.ariaLabel}
        onClose={closeMenu}
        onSelect={onSelectMenuItem}
      />
      <ImageViewerModal
        isOpen={imageViewer.open}
        images={imageViewer.images}
        initialIndex={imageViewer.index}
        onClose={() => setImageViewer((prev) => ({ ...prev, open: false }))}
      />
    </>
  );
});

export default MarkdownRenderer;

