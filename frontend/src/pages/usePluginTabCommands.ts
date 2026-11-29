import { flushSync } from 'react-dom';
import type { RefObject } from 'react';
import { PLUGIN_TAB_COMMAND_IDS, usePagePresentationCommands } from '../lib/commandPagePresentation';

export function usePluginTabCommands(root: RefObject<HTMLElement>, list: RefObject<HTMLElement>, active: string, editor = false) {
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
      next.focus();
      return true;
    },
  });
}
