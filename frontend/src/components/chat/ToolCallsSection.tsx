import React, { useMemo } from 'react';
import { CheckCircleOutlined, CloseCircleOutlined, LoadingOutlined, ToolOutlined } from '@ant-design/icons';
import { useTranslation } from 'react-i18next';
import type { ToolInvocationSummary } from '../../lib/chatMessageTree';
import { formatToolPresentation, presentTool } from '../../lib/toolPresentation';
import { formatDuration } from '../../utils/format';
import { announce } from '../../hooks/useAnnouncer';
import { openToolNavigationTarget } from '../../lib/toolTargetNavigation';
import { Button } from '../ui/Button';
import { ToolInvocationDialogsProvider, useToolInvocationDialogs, displayToolStatus } from './ToolInvocationDialogs';
import './ToolCallsSection.css';

export interface ToolCallsSectionProps {
  toolInvocations?: ToolInvocationSummary[];
  tabNavigationEnabled?: boolean;
}


const ToolCallItem = React.memo(function ToolCallItem({ call, tabNavigationEnabled }: {
  call: ToolInvocationSummary;
  tabNavigationEnabled: boolean;
}) {
  const { t } = useTranslation();
  const dialogs = useToolInvocationDialogs();
  const [expanded, setExpanded] = React.useState(false);
  const header = React.useRef<HTMLButtonElement>(null);
  const actionsId = React.useId();
  const tabIndex = tabNavigationEnabled ? 0 : -1;
  const presentation = useMemo(() => presentTool(call.name, call.origin, call.serverLabel, call.inputPreview, call.catalogAction),
    [call.name, call.origin, call.serverLabel, call.inputPreview, call.catalogAction]);
  const status = displayToolStatus(call.status);
  const label = formatToolPresentation(presentation, (key, values) => t(key, values), status === 'succeeded');
  const active = status === 'running';
  const target = presentation.target;
  const openTarget = async () => {
    if (!target) return;
    try {
      await openToolNavigationTarget(target);
    } catch {
      announce(t('chat.toolTargetOpenFailed'), 'assertive');
    }
  };
  return (
    <div role="listitem" className={`tool-calls-section__item tool-calls-section__item--${status}`} onContextMenu={event => {
      event.preventDefault();
      event.stopPropagation();
      dialogs?.openDetails(call, header.current ?? undefined);
    }}>
      <button ref={header} type="button" className="tool-calls-section__item-header" tabIndex={tabIndex}
        aria-expanded={expanded} aria-controls={expanded ? actionsId : undefined} onClick={() => setExpanded(value => !value)}>
        <span aria-hidden="true">{expanded ? '▾' : '▸'}</span>
        <span className="tool-calls-section__status-icon" aria-hidden="true">{active ? <LoadingOutlined spin /> : status === 'failed' || status === 'cancelled' ? <CloseCircleOutlined /> : status === 'succeeded' ? <CheckCircleOutlined /> : <ToolOutlined />}</span>
        <span className="tool-calls-section__intent">{label}</span>
        <span className={`tool-calls-section__state tool-calls-section__state--${status}`}>{t(`chat.toolStatus${status.charAt(0).toUpperCase()}${status.slice(1)}`)}</span>
        {(call.securityOutcome === 'approved' || call.securityOutcome === 'blocked') && <span className={`tool-calls-section__security tool-calls-section__security--${call.securityOutcome}`}>{t(call.securityOutcome === 'approved' ? 'chat.toolSecurityApproved' : 'chat.toolSecurityBlocked')}</span>}
        {!!call.durationMs && <span className="tool-calls-section__duration">{formatDuration(call.durationMs)}</span>}
        {active && !!call.outputPreview && <span className="tool-calls-section__result-summary">{t('chat.partialOutputAvailable')}</span>}
      </button>
      {expanded && <div id={actionsId}>
        {target && <Button type="button" variant="ghost" size="sm" tabIndex={tabIndex} onClick={() => void openTarget()}>{t(target.kind === 'file' ? 'chat.toolOpenFile' : 'chat.toolOpenURL')}</Button>}
        {call.hasSearchResults && <Button type="button" variant="ghost" size="sm" tabIndex={tabIndex} onClick={event => void dialogs?.openSearchResults(call, event.currentTarget)}>{t('chat.viewSearchResults', { count: call.searchResultCount ?? 0 })}</Button>}
        <Button type="button" variant="ghost" size="sm" tabIndex={tabIndex} onClick={event => void dialogs?.openDetails(call, event.currentTarget)}>{t('chat.technicalDetails')}</Button>
      </div>}
    </div>
  );
});

function ToolCallsSectionContent({ toolInvocations, tabNavigationEnabled = false }: ToolCallsSectionProps) {
  const { t } = useTranslation();
  if (!toolInvocations?.length) return null;
  return <div className="tool-calls-section" role="list" aria-label={t('chat.toolActivity')}>
    {toolInvocations.map(call => <ToolCallItem key={call.invocationId} call={call} tabNavigationEnabled={tabNavigationEnabled} />)}
  </div>;
}

export function ToolCallsSection(props: ToolCallsSectionProps) {
  const existingDialogs = useToolInvocationDialogs();
  const calls = props.toolInvocations;
  if (existingDialogs) return <ToolCallsSectionContent {...props} />;
  return <ToolInvocationDialogsProvider currentCalls={calls ?? []}><ToolCallsSectionContent {...props} /></ToolInvocationDialogsProvider>;
}
