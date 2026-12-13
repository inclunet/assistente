import { useEditorTabClosing } from '../../lib/editorTabClose';
import { Suspense, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useActiveTab, useWorkspaceTabs, useWorkspaceStore, type WorkspaceTab } from '../../store/workspaceStore';
import { WorkspacePanelProvider } from './WorkspacePanelContext';
import { WorkspaceDomainPanel } from './workspacePanelRegistry';
import './WorkspaceContent.css';

const Loading = () => (
  <div className="ws-content__loading" aria-busy="true" />
);

function WorkspaceTabPanel({ tab, isActive }: { tab: WorkspaceTab; isActive: boolean }) {
  const closing = useEditorTabClosing(tab.id);
  const panelRef = useRef<HTMLDivElement>(null);

  useLayoutEffect(() => {
    const panel = panelRef.current;
    if (!closing || !panel) return;
    const focused = document.activeElement;
    panel.inert = true;
    return () => {
      panel.inert = false;
      if (useWorkspaceStore.getState().workspace?.activeTabId === tab.id &&
          panel.isConnected && panel.dataset.active === 'true' &&
          document.activeElement === document.body && focused instanceof HTMLElement &&
          panel.contains(focused) && document.hasFocus()) focused.focus();
    };
  }, [closing, tab.id]);

  useLayoutEffect(() => {
    if (isActive) return;
    const focused = document.activeElement as HTMLElement | null;
    if (focused && panelRef.current?.contains(focused)) {
      focused.blur();
    }
  }, [isActive]);

  return (
    <div
      ref={panelRef}
      className="ws-content__panel"
      data-tab-id={tab.id}
      data-tab-type={tab.type}
      role="group"
      aria-label={tab.title}
      tabIndex={-1}
      data-active={isActive ? 'true' : 'false'}
      aria-busy={closing || undefined}
      hidden={!isActive}
      aria-hidden={!isActive}
    >
      <WorkspacePanelProvider value={{ tab, isActive, rootRef: panelRef }}>
        <Suspense fallback={<Loading />}>
          <WorkspaceDomainPanel
            tab={tab}
            tabId={tab.id}
            isActive={isActive}
            state={tab.state ?? {}}
          />
        </Suspense>
      </WorkspacePanelProvider>
    </div>
  );
}

export function WorkspaceContent() {
  const { t } = useTranslation();
  const activeTab = useActiveTab();
  const tabs = useWorkspaceTabs();
  const [visitedTabIds, setVisitedTabIds] = useState<Set<string>>(new Set());

  useEffect(() => {
    if (!activeTab) return;
    setVisitedTabIds((prev) => {
      if (prev.has(activeTab.id)) return prev;
      const next = new Set(prev);
      next.add(activeTab.id);
      return next;
    });
  }, [activeTab?.id]);

  useEffect(() => {
    setVisitedTabIds((prev) => {
      if (prev.size === 0) return prev;
      const openIds = new Set(tabs.map((tab) => tab.id));
      let changed = false;
      const next = new Set<string>();
      for (const id of prev) {
        if (openIds.has(id)) {
          next.add(id);
        } else {
          changed = true;
        }
      }
      return changed ? next : prev;
    });
  }, [tabs]);

  const mountedPanels = useMemo(() => {
    const panels: Array<{ key: string; tab: WorkspaceTab }> = [];

    for (const tab of tabs) {
      const shouldMount = tab.id === activeTab?.id || visitedTabIds.has(tab.id);
      if (!shouldMount) continue;

      panels.push({ key: tab.id, tab });
    }

    return panels;
  }, [activeTab?.id, tabs, visitedTabIds]);

  if (!activeTab) {
    return (
      <div className="ws-content ws-content--empty">
        <p>{t('workspace.noTabs', 'Nenhuma aba aberta')}</p>
      </div>
    );
  }

  return (
    <div className="ws-content" data-tab-type={activeTab.type}>
      {mountedPanels.map(({ key, tab }) => (
        <WorkspaceTabPanel
          key={key}
          tab={tab}
          isActive={tab.id === activeTab.id}
        />
      ))}
    </div>
  );
}
