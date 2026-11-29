import { flushSync } from 'react-dom';
import type { RefObject } from 'react';
import { PLUGIN_TAB_COMMAND_IDS, usePagePresentationCommands } from '../lib/commandPagePresentation';

export function usePluginTabCommands(root: RefObject<HTMLElement>, list: RefObject<HTMLElement>, active: string, editor = false) {
  const focusPanel = () => {
    const selected = list.current?.querySelector('[role="tab"][aria-selected="true"]');
    const panel = document.getElementById(selected?.getAttribute('aria-controls') ?? '');
    if (!panel || panel.hidden) return false;
    const activeCell = panel.querySelector<HTMLElement>('[role="gridcell"][tabindex="0"]');
    const entry = (editor ? activeCell?.closest('[role="row"]')?.querySelector<HTMLElement>('[role="gridcell"]') : activeCell)
      ?? panel.querySelector<HTMLElement>('[role="gridcell"]')
      ?? panel.querySelector<HTMLElement>('[data-landmark-entry]:not(:disabled), input:not(:disabled), button:not(:disabled), textarea:not(:disabled)');
    if (entry && !entry.closest('[inert]')) entry.focus();
    if (!panel.contains(document.activeElement)) {
      panel.tabIndex = -1;
      panel.focus();
    }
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
