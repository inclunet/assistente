import { useCallback, useId, useLayoutEffect, useRef, type RefObject } from 'react';
import { resolveAppPage } from './commandAppPage';
import { useAuthStore } from '../store/authStore';
import { useWorkspaceStore } from '../store/workspaceStore';
import { ReadFocusContext, ReadProfileContext } from './commandContextProviders';
import { getModalRegistrySnapshot } from './modalRegistry';
import type { LocalCommandContextLease } from './commandLocalKeyboard';

export const COMMAND_SETTINGS_CREATE_COMMAND_ID = 'command_settings.create.open';

export const WORKSPACE_LIST_COMMAND_IDS = ['workspaces.rename.open', 'workspaces.delete.open'] as const;
export const SETTINGS_TAB_COMMAND_IDS = ['settings.tab.next', 'settings.tab.previous'] as const;
export const PLUGIN_TAB_COMMAND_IDS = ['plugins.tab.next', 'plugins.tab.previous'] as const;
export const PLUGIN_DETAILS_COMMAND_IDS = [...PLUGIN_TAB_COMMAND_IDS, 'plugins.details.preview', 'plugins.details.cancel'] as const;
export const FILE_RULE_COMMAND_IDS = ['context_rules.create.open', 'context_rules.edit.open', 'context_rules.state.open', 'context_rules.delete.open'] as const;
export const PAGE_PRESENTATION_COMMAND_IDS = [
  ...FILE_RULE_COMMAND_IDS,
  ...WORKSPACE_LIST_COMMAND_IDS,
  ...SETTINGS_TAB_COMMAND_IDS,
  ...PLUGIN_DETAILS_COMMAND_IDS,
	'allowlists.create.open',
  COMMAND_SETTINGS_CREATE_COMMAND_ID,
  'providers.create.open', 'providers.api.create.open', 'providers.acp.create.open', 'providers.chatgpt.create.open',
  'tasklists.create.open', 'tasklists.edit.open', 'tasklists.search.focus',
  'tasklist.task.create.open',
  'plugins.create.open',
  'profiles.create.open', 'profiles.edit.open', 'profiles.search.focus',
  'terminal.sessions.open', 'terminal.focus.input', 'terminal.focus.history',
] as const;
export type PagePresentationCommandID = typeof PAGE_PRESENTATION_COMMAND_IDS[number];
export const PAGE_PRESENTATION_COMMAND_EVENT = 'commands:page-presentation';
export function isPagePresentationCommand(id: string): id is PagePresentationCommandID {
  return (PAGE_PRESENTATION_COMMAND_IDS as readonly string[]).includes(id);
}
export interface PagePresentationOptions {
  root: RefObject<HTMLElement>;
  pathname: string;
  tabId?: string;
  /** Only explicitly registered managers may own this narrow topmost scope. */
  settingsManager?: boolean;
  workspaceManager?: boolean;
  pluginEditor?: boolean;
  pluginDetails?: boolean;
  allowedCommands: readonly PagePresentationCommandID[];
  readTarget(): unknown;
  isCurrent(): boolean;
  canOpen(id: PagePresentationCommandID): boolean;
  open(id: PagePresentationCommandID): boolean;
  subscribe?(changed: () => void): () => void;
}
interface Source { instanceId: string; root: HTMLElement; options(): PagePresentationOptions; listeners: Set<() => void> }
const sources = new Set<Source>();
export interface PagePresentationTarget {
  isCurrent(): boolean;
  canOpen(id: string): boolean;
  open(id: string): boolean;
  dispose(): void;
}
function identity(source: Source): string | undefined {
  const options = source.options();
  const auth = useAuthStore.getState();
  const ws = useWorkspaceStore.getState().workspace;
  const modal = getModalRegistrySnapshot();
  const managerRoot = source.root.closest('[data-modal-id]');
  const ownsSettingsManager = options.settingsManager === true &&
    options.allowedCommands.length === 1 && (
      (options.pathname === '/settings/commands' && options.allowedCommands[0] === COMMAND_SETTINGS_CREATE_COMMAND_ID) ||
      (options.pathname === '/settings/permissions' && options.allowedCommands[0] === 'allowlists.create.open')
    ) &&
    modal.topID !== null && managerRoot?.getAttribute('data-modal-id') === modal.topID &&
    managerRoot.contains(document.activeElement);
  const ownsWorkspaceManager = options.workspaceManager === true &&
    options.allowedCommands.length === WORKSPACE_LIST_COMMAND_IDS.length &&
    options.allowedCommands.every(id => (WORKSPACE_LIST_COMMAND_IDS as readonly string[]).includes(id)) &&
    modal.topID !== null && managerRoot?.getAttribute('data-modal-id') === modal.topID &&
    managerRoot.contains(document.activeElement);
  const pluginModal = options.pluginDetails && options.allowedCommands === PLUGIN_DETAILS_COMMAND_IDS ||
    options.pluginEditor && options.allowedCommands === PLUGIN_TAB_COMMAND_IDS;
  const ownsPluginModal = pluginModal && options.pathname === '/plugins' &&
    modal.topID !== null &&
    managerRoot?.getAttribute('data-modal-id') === modal.topID && managerRoot.contains(document.activeElement);
  if (!auth.isAuthenticated || !auth.user || !ws || !options.isCurrent() ||
      !source.root.isConnected || source.root.closest('[hidden],[inert],[aria-hidden="true"]') ||
      ((options.settingsManager || options.workspaceManager || options.pluginEditor || options.pluginDetails) ? !(ownsSettingsManager || ownsWorkspaceManager || ownsPluginModal) : modal.topID !== null) ||
      (options.tabId && ws.activeTabId !== options.tabId)) return;
  for (let element: HTMLElement | null = source.root; element; element = element.parentElement) {
    const style = getComputedStyle(element);
    if (style.display === 'none' || style.visibility === 'hidden' || style.visibility === 'collapse') return;
  }
  return JSON.stringify([auth.user.userId, auth.user.sessionId, ws.id, ws.activeTabId, options.pathname, options.tabId, modal.generation]);
}

/** A modal scope carries only this presentation command, never backend authority. */
export function captureCommandSettingsKeyboardContext(readPathname: () => string): LocalCommandContextLease | undefined {
  const path = readPathname();
  const commandID: PagePresentationCommandID = path === '/settings/permissions' ? 'allowlists.create.open' : COMMAND_SETTINGS_CREATE_COMMAND_ID;
  if (!document.hasFocus() || ReadFocusContext().composition === 'active') return;
  const candidates = [...sources].filter(source =>
    (source.options().workspaceManager || source.options().settingsManager || source.options().pluginEditor || source.options().pluginDetails) &&
    source.options().pathname === path && identity(source) &&
    source.options().allowedCommands.some(id => source.options().canOpen(id)));
  if (candidates.length !== 1) return;
  const source = candidates[0];
  const workspaceManager = source.options().workspaceManager === true;
  const allowed = source.options().pluginDetails ? PLUGIN_DETAILS_COMMAND_IDS : source.options().pluginEditor ? PLUGIN_TAB_COMMAND_IDS : workspaceManager ? WORKSPACE_LIST_COMMAND_IDS : [commandID];
  const appPage = resolveAppPage(path);
  if (!appPage) return;
  const capturedIdentity = identity(source);
  const target = source.options().readTarget();
  const profile = ReadProfileContext()?.slug;
  const focus = document.activeElement;
  return {
    surfaceId: 'command-toolbar',
    surfaceType: source.options().pluginDetails ? 'plugin-details' : workspaceManager ? 'workspaces' : commandID === 'allowlists.create.open' ? 'allowlists' : 'toolbar', appPage,
    ...(profile ? { profile } : {}), allowedCommandIds: allowed,
    isCurrent: () => sources.has(source) && path === readPathname() &&
      identity(source) === capturedIdentity && source.options().readTarget() === target &&
      document.hasFocus() && document.activeElement === focus &&
      ReadFocusContext().composition !== 'active' && ReadProfileContext()?.slug === profile &&
      allowed.some(id => source.options().canOpen(id)),
  };
}
export function capturePagePresentationTarget(readPathname: () => string, commandID: string, instanceId?: string): PagePresentationTarget | undefined {
  try { return captureTarget(readPathname, commandID, instanceId); } catch { return undefined; }
}
function captureTarget(readPathname: () => string, commandID: string, instanceId?: string): PagePresentationTarget | undefined {
  if (!isPagePresentationCommand(commandID) || !document.hasFocus() || ReadFocusContext().composition === 'active') return;
  const path = readPathname();
  const origin = document.activeElement;
  if (!instanceId && origin?.closest('[role="menu"],[role="listbox"],[role="combobox"]:not([aria-expanded="false"]),textarea[aria-autocomplete="list"][aria-controls]')) return;
  const candidates = [...sources].filter(source => {
    const options = source.options();
    return options.pathname === path && options.allowedCommands.includes(commandID) && identity(source) &&
      (!instanceId || source.instanceId === instanceId) && options.canOpen(commandID);
  });
  if (candidates.length !== 1) return;
  const source = candidates[0];
  const capturedIdentity = identity(source);
  if (!capturedIdentity) return;
  const target = source.options().readTarget();
  const modalGeneration = getModalRegistrySnapshot().generation;
  let disposed = false;
  const cleanups: (() => void)[] = [];
  const dispose = () => { if (disposed) return; disposed = true; cleanups.splice(0).forEach(cleanup => cleanup()); };
  const isCurrent = () => {
    if (disposed) return false;
    try {
      const valid = sources.has(source) && identity(source) === capturedIdentity && source.options().readTarget() === target &&
        path === readPathname() && getModalRegistrySnapshot().generation === modalGeneration &&
        document.hasFocus() && ReadFocusContext().composition !== 'active';
      if (!valid) dispose();
      return valid;
    } catch { dispose(); return false; }
  };
  const changed = () => { isCurrent(); };
  source.listeners.add(changed);
  cleanups.push(() => source.listeners.delete(changed), useAuthStore.subscribe(changed), useWorkspaceStore.subscribe(changed));
  try {
    const off = source.options().subscribe?.(changed);
    if (off) { if (disposed) off(); else cleanups.push(off); }
  } catch { dispose(); return; }
  if (disposed) return;
  window.addEventListener('blur', dispose);
  document.addEventListener('compositionstart', dispose, true);
  cleanups.push(() => window.removeEventListener('blur', dispose), () => document.removeEventListener('compositionstart', dispose, true));
  const canOpen = (id: string) => {
    try { return id === commandID && isCurrent() && source.options().canOpen(commandID); }
    catch { dispose(); return false; }
  };
  return { isCurrent, canOpen, dispose, open(id) {
    if (!canOpen(id)) return false;
    try { return source.options().open(commandID) === true; } catch { return false; } finally { dispose(); }
  } };
}

export function usePagePresentationCommands(options: PagePresentationOptions): { request: (id: PagePresentationCommandID) => boolean } {
  const instanceId = useId();
  const latest = useRef(options);
  latest.current = options;
  const registration = useRef<Source>();
  useLayoutEffect(() => {
    if (registration.current?.root !== options.root.current) {
      if (registration.current) {
        sources.delete(registration.current);
        [...registration.current.listeners].forEach(changed => changed());
      }
      registration.current = options.root.current ? {
        instanceId, root: options.root.current, options: () => latest.current, listeners: new Set(),
      } : undefined;
      if (registration.current) sources.add(registration.current);
    }
    [...(registration.current?.listeners ?? [])].forEach(changed => changed());
  });
  useLayoutEffect(() => () => {
    if (registration.current) {
      sources.delete(registration.current);
      [...registration.current.listeners].forEach(changed => changed());
      registration.current = undefined;
    }
  }, []);
  const request = useCallback((commandID: PagePresentationCommandID) => {
    const event = new CustomEvent(PAGE_PRESENTATION_COMMAND_EVENT, { detail: { commandID, instanceId }, cancelable: true });
    window.dispatchEvent(event);
    return event.defaultPrevented;
  }, [instanceId]);
  return { request };
}
