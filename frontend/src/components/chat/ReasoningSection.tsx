import React from 'react';
import { BulbOutlined, DownOutlined } from '@ant-design/icons';
import { useTranslation } from 'react-i18next';
import { markdownBlockBoundaries } from '../../lib/markdownToHtml';
import { MarkdownRenderer } from '../ui/MarkdownRenderer';
import './ReasoningSection.css';

// O tamanho do lote limita o trabalho de Markdown por atualização da leitura.
const BATCH = 8192;
const ReadingBlock = React.memo(function ReadingBlock({ content, literal, tabNavigationEnabled, header, references }: {
  content: string; literal: boolean; tabNavigationEnabled: boolean;
  header: React.RefObject<HTMLButtonElement>;
  references?: ReturnType<typeof markdownBlockBoundaries>['references'];
}) {
  const bindMarkdown = useReturnFocus(header);
  if (literal) return <span className="reasoning-section__text">{content}</span>;
  return <div ref={bindMarkdown}><MarkdownRenderer content={content} fallbackFocusRef={header} references={references}
    tabNavigation={tabNavigationEnabled ? 'enabled' : 'disabled'} /></div>;
});

function ContinuousReading({ text, streaming, tabNavigationEnabled, header }: {
  text: string; streaming: boolean; tabNavigationEnabled: boolean; header: React.RefObject<HTMLButtonElement>;
}) {
  // Durante a geração o índice do prefixo é imutável. A cauda fica disponível
  // desde o primeiro render sem reprocessar toda a cadeia a cada fragmento.
  const truncated = text.length > BATCH * 2;
  const head = truncated ? text.slice(0, BATCH * 2) : text;
  // Uma linha incompleta pode conter o destino de um link por referência.
  const initialPrefix = truncated ? head.slice(0, head.lastIndexOf('\n') + 1) : head;
  const initialIndex = React.useMemo(() => markdownBlockBoundaries(initialPrefix), [initialPrefix]);
  const fullText = !streaming && truncated ? text : null;
  const finalIndex = React.useMemo(() => fullText === null ? null : markdownBlockBoundaries(fullText), [fullText]);
  const ready = !finalIndex || finalIndex.covers(text.length);
  const index = ready && finalIndex ? finalIndex : initialIndex;
  const prefix = ready && finalIndex ? text : initialPrefix;
  const [visible, setVisible] = React.useState(BATCH * 2);
  const target = Math.min(text.length, visible);
  const [revision, advance] = React.useReducer(n => n + 1, 0);
  const [formatted, setFormatted] = React.useState({ index, end: BATCH * 2 });
  const formattedEnd = formatted.index === index ? formatted.end : BATCH * 2;
  React.useEffect(() => {
    if (!ready || formattedEnd >= prefix.length) return;
    const timer = window.setTimeout(() => setFormatted({ index, end: formattedEnd + BATCH * 2 }), 0);
    return () => window.clearTimeout(timer);
  }, [ready, index, formattedEnd, prefix.length]);
  React.useEffect(() => {
    if (ready && target >= text.length) return;
    const timer = window.setTimeout(() => {
      if (!ready && finalIndex) { finalIndex.advance(); advance(); }
      if (target < text.length) setVisible(n => n + BATCH * 2);
    }, 0);
    return () => window.clearTimeout(timer);
  }, [finalIndex, ready, target, text.length, visible, revision]);
  const blocks = [];
  for (let start = 0; start < target;) {
    let end = Math.min(start < prefix.length ? prefix.length : text.length, start + BATCH);
    let literal = start >= prefix.length || end > formattedEnd || !index.covers(end);
    if (!literal) {
      const crossing = index.crossing(end);
      if (crossing) {
        if (crossing.start > start) end = crossing.start;
        else if (crossing.end - start <= 2 * BATCH) end = crossing.end;
        else literal = true;
      }
      if (index.crossing(start)) literal = true;
    }
    if (end < text.length && /[\uDC00-\uDFFF]/.test(text[end]) && /[\uD800-\uDBFF]/.test(text[end - 1])) end++;
    const content = text.slice(start, end);
    blocks.push(<ReadingBlock key={start} content={content} literal={literal}
      references={literal ? undefined : index.references}
      tabNavigationEnabled={tabNavigationEnabled} header={header} />);
    start = end;
  }
  return <>{blocks}</>;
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
  const summaryText = React.useMemo(() => {
    if (isStreaming) return t('chat.thinking');
    return `${reasoning.length} ${t('chat.characters')}, ${(reasoning.match(/\n/g) || []).length + 1} ${t('chat.lines')}`;
  }, [isStreaming, reasoning, t]);
  if (!reasoning && !isStreaming) return null;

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
          {reasoning ? <ContinuousReading text={reasoning} streaming={isStreaming}
            tabNavigationEnabled={tabNavigationEnabled} header={header} /> :
            <span className="reasoning-section__cursor">▋</span>}
        </div>
      )}
    </div>
  );
});
