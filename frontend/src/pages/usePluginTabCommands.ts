import { DATAGRID_ENTRY_SELECTOR } from '../components/ui/DataGrid';
import { flushSync } from 'react-dom';
import { useLayoutEffect, type RefObject } from 'react';
import { PLUGIN_TAB_COMMAND_IDS, usePagePresentationCommands } from '../lib/commandPagePresentation';

function focusPluginContent(panel: HTMLElement, editor: boolean) {
  const gridEntry = panel.querySelector<HTMLElement>(DATAGRID_ENTRY_SELECTOR);
  // No editor, a primeira coluna da linha informa a inclusão do recurso.
  const selectionCell = editor && gridEntry
    ? (gridEntry.closest('[role="row"]') ?? gridEntry).querySelector<HTMLElement>('[role="gridcell"]')
    : null;
  const loading = panel.querySelector('[aria-busy="true"]') || panel.closest('[aria-busy="true"]');
  const entry = selectionCell ?? gridEntry ?? (loading ? null :
    panel.querySelector<HTMLElement>('[data-content-entry]:not(:disabled)') ??
    panel.querySelector<HTMLElement>('[data-landmark-entry]:not(:disabled)')
      ?? panel.querySelector<HTMLElement>('input:not(:disabled), button:not(:disabled), textarea:not(:disabled)'));
  if (entry && !entry.closest('[inert]')) entry.focus();
  else {
    panel.tabIndex = -1;
    panel.focus();
  }
}

// A consulta pode terminar depois da navegação. Só complete o pedido se o
// painel ainda detiver o foco, preservando a busca e qualquer diálogo aberto.
export function useLoadedPluginGrid(root: RefObject<HTMLElement>, loading: boolean, editor = false) {
  useLayoutEffect(() => {
    const panel = editor ? root.current?.querySelector<HTMLElement>('[role="tabpanel"]:not([hidden])')
      : root.current?.closest<HTMLElement>('[role="tabpanel"]');
    if (!loading && panel && !panel.hidden && document.activeElement === panel) focusPluginContent(panel, editor);
  }, [loading, root, editor]);
}

export function usePluginTabCommands(root: RefObject<HTMLElement>, list: RefObject<HTMLElement>, active: string, editor = false) {
  const focusPanel = () => {
    const selected = list.current?.querySelector('[role="tab"][aria-selected="true"]');
    const panel = document.getElementById(selected?.getAttribute('aria-controls') ?? '');
    if (!panel || panel.hidden) return false;
    focusPluginContent(panel, editor);
    return true;
  };
  usePagePresentationCommands({
    root, pathname: '/plugins', pluginEditor: editor, allowedCommands: PLUGIN_TAB_COMMAND_IDS,
    readTarget: () => active, isCurrent: () => Boolean(list.current),
    canOpen: () => Boolean(list.current),
    open: command => {
      const tabs = Array.from(list.current?.querySelectorAll<HTMLButtonElement>('[role="tab"]:not(:disabled)') ?? []);
      const current = tabs.findIndex(tab => tab.dataset.tabValue === active);
      if (current < 0 || tabs.length < 2) return false;
      const direction = command === 'plugins.tab.next' ? 1 : -1;
      const next = tabs[(current + direction + tabs.length) % tabs.length];
      flushSync(() => next.click());
      focusPanel();
      return true;
    },
  });
  return focusPanel;
}
