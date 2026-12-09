import React from 'react';
import { BulbOutlined, DownOutlined } from '@ant-design/icons';
import { useTranslation } from 'react-i18next';
import { markdownBlockBoundaries } from '../../lib/markdownToHtml';
import { announce } from '../../hooks/useAnnouncer';
import { Button } from '../ui/Button';
import { MarkdownRenderer } from '../ui/MarkdownRenderer';
import './ReasoningSection.css';

// Cada página mantém offsets estáveis enquanto o provedor acrescenta texto.
// Um par substituto UTF-16 pertence à página onde começa.
const PAGE_SIZE = 8192;
function pageBoundary(text: string, offset: number) {
  if (offset > 0 && offset < text.length && /[\uDC00-\uDFFF]/.test(text[offset]) &&
      /[\uD800-\uDBFF]/.test(text[offset - 1])) return offset + 1;
  return offset;
}

function useReturnFocus(header: React.RefObject<HTMLButtonElement>) {
  const previous = React.useRef<HTMLDivElement | null>(null);
  return React.useCallback((element: HTMLDivElement | null) => {
    if (!element && previous.current?.contains(document.activeElement)) header.current?.focus({ preventScroll: true });
    previous.current = element;
  }, [header]);
}

export interface ReasoningSectionProps {
  reasoning: string;
  isStreaming?: boolean;
  isExpanded?: boolean; // Controlado externamente
  onToggle?: () => void; // Callback para toggle
  tabNavigationEnabled?: boolean;
}

export const ReasoningSection = React.memo<ReasoningSectionProps>(function ReasoningSection({
  reasoning,
  isStreaming = false,
  isExpanded = false,
  onToggle,
  tabNavigationEnabled = false,
}) {
  const { t } = useTranslation();
  const regionId = React.useId();
  const header = React.useRef<HTMLButtonElement>(null);
  const bindRegion = useReturnFocus(header);
  const bindMarkdown = useReturnFocus(header);
  const bindPager = useReturnFocus(header);
  const [requestedPage, setPage] = React.useState(0);
  const lastStart = Math.floor(Math.max(0, reasoning.length - 1) / PAGE_SIZE) * PAGE_SIZE;
  const pageCount = Math.max(1, lastStart / PAGE_SIZE + (pageBoundary(reasoning, lastStart) < reasoning.length ? 1 : 0));
  const page = Math.min(requestedPage, pageCount - 1);
  if (requestedPage !== page) setPage(page);
  const paged = pageCount > 1;
  const summaryText = React.useMemo(() => {
    if (isStreaming) return t('chat.thinking');
    return `${reasoning.length} ${t('chat.characters')}, ${(reasoning.match(/\n/g) || []).length + 1} ${t('chat.lines')}`;
  }, [isStreaming, reasoning, t]);
  // A primeira página tem contexto Markdown conhecido. Enquanto o segmento
  // ainda cresce, uma página posterior pode começar no meio de um bloco.
  const formatted = !isStreaming || (tabNavigationEnabled && page === 0);
  const start = pageBoundary(reasoning, page * PAGE_SIZE);
  const end = pageBoundary(reasoning, (page + 1) * PAGE_SIZE);
  const indexed = isExpanded && !isStreaming && paged ? reasoning : '';
  const index = React.useMemo(() => markdownBlockBoundaries(indexed), [indexed]);
  const pageText = isExpanded ? reasoning.slice(start, end) : '';
  const target = indexed && pageText.includes('[') ? indexed.length : end;
  const [, refresh] = React.useReducer(count => count + 1, 0);
  React.useEffect(() => {
    if (index.covers(target)) return;
    // Se a geração terminou numa página avançada, repartir a indexação
    // entre tarefas e permitir que a navegação cancele o trabalho.
    const advance = () => {
      index.advance();
      if (index.covers(target)) refresh();
      else timer = window.setTimeout(advance, 0);
    };
    let timer = window.setTimeout(advance, 0);
    return () => window.clearTimeout(timer);
  }, [index, target]);
  // Blocos que atravessam o corte permanecem literais. Somente o miolo
  // constituído por blocos completos passa pelo renderer.
  const from = Math.min(end, index.covers(target) ? index.crossing(start)?.end ?? start : end);
  const to = Math.max(from, index.crossing(end)?.start ?? end);
  const leading = indexed ? reasoning.slice(start, from) : '';
  const trailing = indexed ? reasoning.slice(to, end) : '';
  const markdown = indexed ? reasoning.slice(from, to) : pageText;
  if (!reasoning && !isStreaming) return null;

  const goToPage = (next: number) => {
    if (next < 0 || next >= pageCount || next === page) return;
    setPage(next);
    announce(t('chat.reasoningPage', { page: next + 1, total: pageCount }));
  };

  const handleToggle = () => {
    onToggle?.();
  };

  const handleKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      handleToggle();
    }
  };

  return (
    <div 
      className={`reasoning-section ${isExpanded ? 'reasoning-section--expanded' : ''} ${isStreaming ? 'reasoning-section--streaming' : ''}`}
      aria-label={isStreaming ? t('chat.modelThinking') : t('chat.modelReasoning')}
      tabIndex={-1}
    >
      <button
        ref={header}
        className="reasoning-section__header"
        onClick={handleToggle}
        onKeyDown={handleKeyDown}
        aria-expanded={isExpanded}
        aria-controls={isExpanded ? regionId : undefined}
        type="button"
        tabIndex={tabNavigationEnabled ? 0 : -1}
      >
        <span className="reasoning-section__icon" aria-hidden="true">
          <BulbOutlined />
        </span>
        <span className="reasoning-section__title">
          {isStreaming ? t('chat.thinking') : t('chat.reasoning')}
        </span>
        <span className="reasoning-section__summary">
          {summaryText}
        </span>
        <span 
          className={`reasoning-section__chevron ${isExpanded ? 'reasoning-section__chevron--expanded' : ''}`}
          aria-hidden="true"
        >
          <DownOutlined />
        </span>
      </button>
      
      {isExpanded && (
        <div 
          ref={bindRegion}
          id={regionId}
          className="reasoning-section__content"
          role="region"
          aria-label={t('chat.reasoningContent')}
        >
          {paged && (
            <div ref={bindPager}>
              <Button type="button" variant="ghost" size="sm" tabIndex={tabNavigationEnabled ? 0 : -1}
                aria-disabled={page === 0} onClick={() => goToPage(page - 1)}>{t('chat.previousPage')}</Button>
              <span>{t('chat.reasoningPage', { page: page + 1, total: pageCount })}</span>
              <Button type="button" variant="ghost" size="sm" tabIndex={tabNavigationEnabled ? 0 : -1}
                aria-disabled={page === pageCount - 1} onClick={() => goToPage(page + 1)}>{t('chat.nextPage')}</Button>
            </div>
          )}
          {leading && <div className="reasoning-section__text">{leading}</div>}
          {markdown && formatted ? (
            <div key="markdown" ref={bindMarkdown}>
              <MarkdownRenderer fallbackFocusRef={header} references={indexed ? index.references : undefined}
              content={markdown}
              tabNavigation={tabNavigationEnabled ? 'enabled' : 'disabled'}
              />
            </div>
          ) : markdown ? (
            <div className="reasoning-section__text">{markdown}</div>
          ) : !pageText && <span className="reasoning-section__cursor">▋</span>}
          {trailing && <div className="reasoning-section__text">{trailing}</div>}
        </div>
      )}
    </div>
  );
});
