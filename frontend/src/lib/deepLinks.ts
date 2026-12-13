import type { NavigateFunction } from 'react-router-dom';
import { canonicalSettingsRoute } from './settingsRoutes';
import { useChatStore } from '../store/chatStore';
import { useWorkspaceStore, type WorkspaceTab } from '../store/workspaceStore';
import { useEditorStore } from '../store/editorStore';
import {
  useNavigationStore,
  type EditableResource,
  type ProfileEditSection,
  type WorkspaceNavigationCaller,
} from '../store/navigationStore';
import { useUIStore } from '../store/uiStore';
import { useTerminalStore } from '../store/terminalStore';
import { announce } from '../hooks/useAnnouncer';
import { SaveBuilderLink } from '@wailsjs/go/wailsapi/Plugins';
import { EditorReadFile } from '@wailsjs/go/wailsapi/Editor';
import { normalizeEditorDocumentResult } from './editorContent';
import { RunTerminalCommand } from '@wailsjs/go/wailsapi/Terminal';
import { GetProfile, SetConversationProfile } from '@wailsjs/go/wailsapi/Profiles';
import { BrowserOpenURL } from '@wailsjs/runtime/runtime';
import { isBackendId } from './idUtils';
import i18n from './i18n';
import { buildChatSurfaceParams } from './chatSurface';
import { createChatSurfaceIdentity, createChatSurfaceOrigin } from '../services/chatSessionRegistry';

// ─── Protocol ────────────────────────────────────────────────────────
import { contentLinkKind, DEEP_LINK_PREFIX, isDeepLink } from './contentLinkKind';
export { DEEP_LINK_PREFIX, DEEP_LINK_PROTOCOL, isDeepLink } from './contentLinkKind';

// ─── Action types ────────────────────────────────────────────────────
export type TabType = 'tasklist' | 'editor' | 'terminal';

export type DeepLinkAction =
  | { type: 'plugin-builder:export'; id: string; revision: number; digest: string }
  | { type: 'conversation:open'; conversationId: string; title?: string; profile?: string }
  | { type: 'conversation:new'; message?: string; title?: string; profile?: string }
  | { type: 'conversation:send'; conversationId: string; message: string; profile?: string }
  | { type: 'navigate'; route: string }
  | {
      type: 'resource:edit';
      resource: EditableResource;
      resourceId: string;
      tab?: ProfileEditSection;
    }
  | { type: 'resource:new'; resource: EditableResource; initial?: Record<string, string> }
  | { type: 'tab:open'; tabType: TabType; contentId: string; title?: string }
  | { type: 'tab:new'; tabType: TabType; title?: string; file?: string; cmd?: string };

// Routes the app actually supports (validated in navigate action)
const VALID_ROUTES = new Set([
  '', 'settings', 'settings/providers', 'settings/mcp', 'settings/skills', 'settings/context-rules',
  'settings/channels', 'settings/contacts', 'settings/credentials',
  'settings/permissions',
  'settings/appearance', 'settings/restore-defaults',
  'settings/data',
  'profiles', 'history', 'memories', 'tasklists', 'help', 'about', 'update',
]);

const EDITABLE_RESOURCES = new Set<EditableResource>([
  'profiles', 'providers', 'credentials', 'allowlists',
  'skills', 'mcp', 'channels', 'memories', 'tasklists',
]);

const TAB_RESOURCES = new Set<TabType>(['tasklist', 'editor', 'terminal']);
const PROFILE_EDIT_SECTIONS = new Set<ProfileEditSection>(['voice']);

function isValidResourceTab(
  resource: EditableResource,
  tab: string | undefined,
): tab is ProfileEditSection | undefined {
  if (!tab) return true;
  return resource === 'profiles' && PROFILE_EDIT_SECTIONS.has(tab as ProfileEditSection);
}

// Tipos de credencial aceitos como valor inicial via deep link.
const CREDENTIAL_NEW_TYPES = new Set(['bearer', 'basic', 'custom', 'secret']);

/**
 * Sanitiza valores iniciais para o formulário de criação — hoje somente
 * `credentials` aceita (`pattern` + `type` bearer/basic/custom/secret).
 * Segurança: allowlist explícita por recurso; segredos (token, senhas,
 * valores de header) nunca passam, pois vazariam para histórico de chat e
 * logs. Retorna undefined quando nada válido resta.
 */
function sanitizeResourceNewInitial(
  resource: EditableResource,
  initial: Record<string, string> | undefined,
): Record<string, string> | undefined {
  if (!initial || resource !== 'credentials') return undefined;
  const safe: Record<string, string> = {};
  const pattern = (initial.pattern || '').trim();
  if (pattern) safe.pattern = pattern;
  const type = (initial.type || '').trim().toLowerCase();
  if (type && CREDENTIAL_NEW_TYPES.has(type)) safe.type = type;
  return Object.keys(safe).length > 0 ? safe : undefined;
}

/**
 * Extrai valores iniciais para o formulário de criação a partir dos query
 * params. Valores inválidos são ignorados (formulário abre em branco) em
 * vez de falhar o link.
 */
function parseResourceNewInitial(
  resource: EditableResource,
  params: URLSearchParams,
): Record<string, string> | undefined {
  if (resource !== 'credentials') return undefined;
  return sanitizeResourceNewInitial(resource, {
    pattern: params.get('pattern') || '',
    type: params.get('type') || '',
  });
}

function defaultTitleForNewTab(tabType: TabType): string {
  const typeLabel = i18n.t(`workspace.tabType.${tabType}`);
  return i18n.t('deepLink.newTab', { type: typeLabel });
}

// Human-readable labels per route (keys into i18n menu namespace)
const ROUTE_I18N_KEYS: Record<string, string> = {
  '': 'menu.chat',
  settings: 'menu.settings',
  'settings/providers': 'menu.providers',
  'settings/mcp': 'menu.mcp',
  'settings/context-rules': 'contextRules.title',
  'settings/skills': 'menu.skills',
  'settings/channels': 'menu.channels',
  'settings/contacts': 'settingsPage.tabs.contacts',
  'settings/credentials': 'menu.credentials',
  'settings/permissions': 'settingsPage.tabs.permissions',
  'settings/appearance': 'appearance.pageTitle',
  'settings/restore-defaults': 'menu.restoreDefaults',
  'settings/data': 'settingsPage.tabs.data',
  profiles: 'menu.profiles',
  history: 'menu.history',
  memories: 'menu.memories',
  tasklists: 'menu.tasklists',
  help: 'menu.help',
  about: 'menu.about',
  update: 'menu.update',
};

// ─── Detection ───────────────────────────────────────────────────────


// ─── Parser ──────────────────────────────────────────────────────────

export function parseDeepLink(uri: string): DeepLinkAction | null {
  if (!isDeepLink(uri)) return null;

  try {
    const withoutProtocol = uri.slice(DEEP_LINK_PREFIX.length);
    const [pathAndQuery] = withoutProtocol.split('#');
    const [pathPart, queryPart] = pathAndQuery.split('?');
    const segments = pathPart.split('/').filter(Boolean);
    const params = new URLSearchParams(queryPart || '');

    if (segments.length === 0) return null;

    const resource = segments[0];

    if (resource === 'plugin-builder') {
      const [, action, id] = segments;
      const revision = Number(params.get('revision'));
      const digest = params.get('digest') ?? '';
      if (segments.length !== 3 || action !== 'export' || !isBackendId(id) ||
          !Number.isSafeInteger(revision) || revision < 1 || !/^[a-f0-9]{64}$/.test(digest)) return null;
      return { type: 'plugin-builder:export', id, revision, digest };
    }

    if (resource === 'conversation') {
      // Parâmetro opcional para forçar o perfil da conversa-alvo
      // (ex.: ?profile=programacao). Vazio = mantém cascata aba/workspace/global.
      const profile = params.get('profile') || undefined;

      // assistente://conversation/new?message=...&title=...&profile=...
      if (segments[1] === 'new') {
        return {
          type: 'conversation:new',
          message: params.get('message') || undefined,
          title: params.get('title') || undefined,
          profile,
        };
      }

      const id = segments[1] || '';
      if (!isBackendId(id)) return null;

      // assistente://conversation/{id}/send?message=...&profile=...
      if (segments[2] === 'send') {
        const message = params.get('message');
        if (!message) return null;
        return { type: 'conversation:send', conversationId: id, message, profile };
      }

      // assistente://conversation/{id}?profile=...
      return { type: 'conversation:open', conversationId: id, profile };
    }

    if (resource === 'navigate') {
      const route = canonicalSettingsRoute(segments.slice(1).join('/'));
      if (!VALID_ROUTES.has(route)) return null;
      return { type: 'navigate', route };
    }

    // assistente://tasklist/new, assistente://editor/new, assistente://editor/open, assistente://terminal/new
    if (TAB_RESOURCES.has(resource as TabType)) {
      if (segments[1] === 'new') {
        return {
          type: 'tab:new',
          tabType: resource as TabType,
          title: params.get('title') || undefined,
          cmd: resource === 'terminal' ? (params.get('cmd') || undefined) : undefined,
        };
      }
      if (resource === 'editor' && segments[1] === 'open') {
        const file = params.get('file');
        if (!file) return null;
        return { type: 'tab:new', tabType: 'editor', file, title: params.get('title') || undefined };
      }
      // assistente://tasklist/{id}, assistente://editor/{id}, assistente://terminal/{id}
      if (segments[1]) {
        return { type: 'tab:open', tabType: resource as TabType, contentId: decodeURIComponent(segments[1]) };
      }
    }

    // assistente://{resource}/edit/{id} or assistente://{resource}/new
    if (EDITABLE_RESOURCES.has(resource as EditableResource)) {
      const action = segments[1];
      if (action === 'new') {
        const initial = parseResourceNewInitial(resource as EditableResource, params);
        return {
          type: 'resource:new',
          resource: resource as EditableResource,
          ...(initial ? { initial } : {}),
        };
      }
      if (action === 'edit' && segments[2]) {
        const resourceId = decodeURIComponent(segments.slice(2).join('/'));
        const tabParam = params.get('tab');
        if (params.has('tab') && !tabParam) return null;
        if (!isValidResourceTab(resource as EditableResource, tabParam || undefined)) return null;
        return {
          type: 'resource:edit',
          resource: resource as EditableResource,
          resourceId,
          ...(tabParam ? { tab: tabParam as ProfileEditSection } : {}),
        };
      }
    }

    return null;
  } catch {
    return null;
  }
}

// ─── Builder ─────────────────────────────────────────────────────────

export function buildDeepLink(action: DeepLinkAction): string {
  switch (action.type) {
    case 'plugin-builder:export': return `${DEEP_LINK_PREFIX}plugin-builder/export/${action.id}?revision=${action.revision}&digest=${action.digest}`;
    case 'conversation:open': {
      const params = new URLSearchParams();
      if (action.profile) params.set('profile', action.profile);
      const qs = params.toString();
      return `${DEEP_LINK_PREFIX}conversation/${action.conversationId}${qs ? `?${qs}` : ''}`;
    }

    case 'conversation:new': {
      const params = new URLSearchParams();
      if (action.message) params.set('message', action.message);
      if (action.title) params.set('title', action.title);
      if (action.profile) params.set('profile', action.profile);
      const qs = params.toString();
      return `${DEEP_LINK_PREFIX}conversation/new${qs ? `?${qs}` : ''}`;
    }

    case 'conversation:send': {
      const params = new URLSearchParams();
      params.set('message', action.message);
      if (action.profile) params.set('profile', action.profile);
      return `${DEEP_LINK_PREFIX}conversation/${action.conversationId}/send?${params}`;
    }

    case 'navigate':
      return `${DEEP_LINK_PREFIX}navigate/${canonicalSettingsRoute(action.route)}`;

    case 'resource:edit': {
      if (!isValidResourceTab(action.resource, action.tab)) {
        throw new Error('Invalid resource editor tab');
      }
      const params = new URLSearchParams();
      if (action.tab) params.set('tab', action.tab);
      const qs = params.toString();
      return `${DEEP_LINK_PREFIX}${action.resource}/edit/${encodeURIComponent(action.resourceId)}${qs ? `?${qs}` : ''}`;
    }

    case 'resource:new': {
      // Sanitiza pela mesma allowlist do parser: o builder nunca deve
      // serializar segredos (token, senhas) para uma URI.
      const params = new URLSearchParams();
      const safe = sanitizeResourceNewInitial(action.resource, action.initial);
      if (safe) {
        for (const [key, value] of Object.entries(safe)) {
          params.set(key, value);
        }
      }
      const qs = params.toString();
      return `${DEEP_LINK_PREFIX}${action.resource}/new${qs ? `?${qs}` : ''}`;
    }

    case 'tab:open':
      return `${DEEP_LINK_PREFIX}${action.tabType}/${encodeURIComponent(action.contentId)}`;

    case 'tab:new': {
      if (action.file) {
        const params = new URLSearchParams();
        params.set('file', action.file);
        if (action.title) params.set('title', action.title);
        return `${DEEP_LINK_PREFIX}editor/open?${params}`;
      }
      const params = new URLSearchParams();
      if (action.title) params.set('title', action.title);
      if (action.cmd) params.set('cmd', action.cmd);
      const qs = params.toString();
      return `${DEEP_LINK_PREFIX}${action.tabType}/new${qs ? `?${qs}` : ''}`;
    }
  }
}

// ─── Label for display ───────────────────────────────────────────────

export function getDeepLinkLabel(action: DeepLinkAction): string {
  const t = i18n.t.bind(i18n);

  switch (action.type) {
    case 'plugin-builder:export': return t('plugins.exportZIP');
    case 'conversation:open':
      return t('deepLink.openConversation', { id: action.conversationId });
    case 'conversation:new':
      return action.title || t('deepLink.newConversation');
    case 'conversation:send':
      return t('deepLink.sendMessage', { id: action.conversationId });
    case 'navigate': {
      const key = ROUTE_I18N_KEYS[canonicalSettingsRoute(action.route)];
      const label = key ? t(key) : action.route;
      return t('deepLink.navigateTo', { page: label });
    }
    case 'resource:edit': {
      const rKey = ROUTE_I18N_KEYS[action.resource];
      const rLabel = rKey ? t(rKey) : action.resource;
      return t('deepLink.editResource', { page: rLabel, id: action.resourceId });
    }
    case 'resource:new': {
      const rKey = ROUTE_I18N_KEYS[action.resource];
      const rLabel = rKey ? t(rKey) : action.resource;
      return t('deepLink.newResource', { page: rLabel });
    }
    case 'tab:open':
      return t('deepLink.openTab', { type: action.tabType, id: action.contentId });
    case 'tab:new':
      return t('deepLink.newTab', { type: action.tabType });
  }
}

// CSS class suffix per action type (used by the markdown plugin)
export function getDeepLinkTypeClass(action: DeepLinkAction): string {
  switch (action.type) {
    case 'plugin-builder:export': return 'deep-link--navigate';
    case 'conversation:open': return 'deep-link--conversation';
    case 'conversation:new': return 'deep-link--new-conversation';
    case 'conversation:send': return 'deep-link--send';
    case 'navigate': return 'deep-link--navigate';
    case 'resource:edit': return 'deep-link--resource-edit';
    case 'resource:new': return 'deep-link--resource-new';
    case 'tab:open': return `deep-link--${action.tabType}`;
    case 'tab:new': return `deep-link--${action.tabType}-new`;
  }
}

// ─── Executor ────────────────────────────────────────────────────────

export interface DeepLinkDeps {
  navigate: NavigateFunction;
  caller?: WorkspaceNavigationCaller;
  focusTab?: (tabId: string) => void;
}

export async function executeDeepLink(
  action: DeepLinkAction,
  deps: DeepLinkDeps,
): Promise<void> {
  const t = i18n.t.bind(i18n);

  const wsStore = useWorkspaceStore.getState();

  const openOrCreateChatTab = async (conversationId: string, title?: string): Promise<WorkspaceTab> => {
    const existing = (wsStore.workspace?.tabs || []).find(
      (tab) => tab.type === 'chat' && tab.conversationId === conversationId,
    );
    if (existing) {
      await wsStore.setActiveTab(existing.id);
      return existing;
    } else {
      const tabId = await wsStore.addTab('chat', title || t('chat.newConversation'), { conversationId });
      return {
        id: tabId,
        type: 'chat',
        title: title || t('chat.newConversation'),
        position: wsStore.workspace?.tabs.length ?? 0,
        conversationId,
      };
    }
  };

  const buildChatTabSendContext = (
    tab: WorkspaceTab,
    conversationId: string,
    profileSlugOverride?: string,
  ) => {
    const profileSlug = profileSlugOverride;
    const identity = createChatSurfaceIdentity({
      conversationId,
      surfaceType: 'page',
      tabId: tab.id,
    });
    return {
      origin: createChatSurfaceOrigin(identity),
      params: buildChatSurfaceParams(tab, { profileSlug }),
    };
  };

  const applyConversationProfile = async (
    conversationId: string,
    profile: string | undefined,
  ): Promise<string | undefined> => {
    if (!profile) return undefined;
    try {
      await GetProfile(profile);
    } catch (err) {
      // Distingue "perfil inexistente" de falhas inesperadas (ex.: erro ao
      // ler/parsear o JSON do perfil) para não exibir um aviso enganoso. Em
      // ambos os casos seguimos sem override — o backend cai no perfil ativo.
      const message = err instanceof Error ? err.message : String(err);
      const notFound = /not found/i.test(message);
      const msgKey = notFound ? 'deepLink.invalidProfile' : 'deepLink.profileLoadError';
      useUIStore.getState().addToast(t(msgKey, { profile }), notFound ? 'warning' : 'error', undefined, undefined, {
        suppressAnnounce: true,
      });
      announce(t(msgKey, { profile }));
      return undefined;
    }
    await SetConversationProfile(conversationId, profile);
    return profile;
  };

  switch (action.type) {
    case 'plugin-builder:export': {
      try {
        if (await SaveBuilderLink(action.id, action.revision, action.digest)) {
          const message = t('plugins.builderSaved');
          useUIStore.getState().addToast(message, 'success', undefined, undefined, { suppressAnnounce: true });
          announce(message);
        }
      } catch (error) {
        const stale = /PLUGIN_(PROJECT|BUILDER)_CHANGED/.test(String(error));
        const key = stale ? 'plugins.builderChanged' : String(error).includes('PLUGIN_BUILDER_DESTINATION') ? 'plugins.builderDestination' : 'plugins.builderError';
        useUIStore.getState().addToast(t(key), 'error');
      }
      return;
    }
    case 'conversation:open': {
      const tab = await openOrCreateChatTab(action.conversationId, action.title);
      await applyConversationProfile(action.conversationId, action.profile);
      deps.navigate('/');
      deps.focusTab?.(tab.id);
      announce(t('deepLink.announcedOpen', { id: action.conversationId }));
      break;
    }

    case 'conversation:new': {
      const title = action.title || t('chat.newConversation');
      const conversationId = await useChatStore.getState().createConversation(title);
      const tabId = await wsStore.addTab('chat', title, { conversationId });
      const appliedProfile = await applyConversationProfile(conversationId, action.profile);
      deps.navigate('/');
      deps.focusTab?.(tabId);
      if (action.message) {
        const tab: WorkspaceTab = {
          id: tabId,
          type: 'chat' as const,
          title,
          position: 0,
          conversationId,
        };
        const { origin, params } = buildChatTabSendContext(tab, conversationId, appliedProfile);
        await useChatStore.getState().sendMessageToConversation(conversationId, action.message, undefined, params, { origin });
      }
      announce(title);
      break;
    }

    case 'conversation:send': {
      const tab = await openOrCreateChatTab(action.conversationId);
      const appliedProfile = await applyConversationProfile(action.conversationId, action.profile);
      deps.navigate('/');
      deps.focusTab?.(tab.id);
      await useChatStore.getState().loadConversationSession(action.conversationId);
      const { origin, params } = buildChatTabSendContext(tab, action.conversationId, appliedProfile);
      await useChatStore.getState().sendMessageToConversation(action.conversationId, action.message, undefined, params, { origin });
      announce(t('deepLink.announcedSent', { id: action.conversationId }));
      break;
    }

    case 'navigate': {
      const route = canonicalSettingsRoute(action.route);
      const path = route ? `/${route}` : '/';
      deps.navigate(path);
      const key = ROUTE_I18N_KEYS[route];
      const label = key ? t(key) : action.route;
      announce(t('deepLink.announcedNavigate', { page: label }));
      break;
    }

    case 'resource:edit': {
      if (!isValidResourceTab(action.resource, action.tab)) {
        throw new Error('Invalid resource editor tab');
      }
      const navStore = useNavigationStore.getState();
      if (action.tab || deps.caller) {
        navStore.requestResourceEdit(action.resource, action.resourceId, 'edit', {
          ...(action.tab ? { tab: action.tab } : {}),
          ...(deps.caller ? { caller: deps.caller } : {}),
        });
      } else {
        navStore.requestResourceEdit(action.resource, action.resourceId, 'edit');
      }
      const settingsResources = new Set(['providers', 'mcp', 'skills', 'channels', 'credentials', 'allowlists']);
      const path = action.resource === 'allowlists' ? '/settings/permissions' : settingsResources.has(action.resource) ? `/settings/${action.resource}` : `/${action.resource}`;
      deps.navigate(path);
      announce(t('deepLink.announcedEditResource', { id: action.resourceId }));
      break;
    }

    case 'resource:new': {
      const navStore = useNavigationStore.getState();
      // Sanitiza de novo na execução: a ação pode ter sido construída por
      // código (sem passar pelo parser/builder), e segredos nunca entram no
      // estado de navegação.
      const initial = sanitizeResourceNewInitial(action.resource, action.initial);
      if (initial || deps.caller) {
        navStore.requestResourceEdit(action.resource, '', 'new', {
          ...(initial ? { initial } : {}),
          ...(deps.caller ? { caller: deps.caller } : {}),
        });
      } else {
        navStore.requestResourceEdit(action.resource, '', 'new');
      }
      const settingsResources = new Set(['providers', 'mcp', 'skills', 'channels', 'credentials', 'allowlists']);
      const path = action.resource === 'allowlists' ? '/settings/permissions' : settingsResources.has(action.resource) ? `/settings/${action.resource}` : `/${action.resource}`;
      deps.navigate(path);
      announce(t('deepLink.announcedNewResource'));
      break;
    }

    case 'tab:open': {
      if (action.tabType === 'terminal') {
        const sessionsLoaded = await useTerminalStore.getState().loadSessions();
        if (!sessionsLoaded) {
          const message = t('deepLink.terminalListFailed');
          useUIStore.getState().addToast(message, 'error', undefined, undefined, {
            suppressAnnounce: true,
          });
          announce(message);
          break;
        }
        const isLive = useTerminalStore.getState().sessions.some(
          (session) => session.id === action.contentId,
        );
        if (!isLive) {
          const message = t('deepLink.terminalUnavailable', { id: action.contentId });
          useUIStore.getState().addToast(message, 'warning', undefined, undefined, {
            suppressAnnounce: true,
          });
          announce(message);
          break;
        }
      }
      const tabs = wsStore.workspace?.tabs || [];
      // Find existing tab by type-specific content identifier
      const existing = tabs.find((tab) => {
        if (tab.type !== action.tabType) return false;
        if (action.tabType === 'tasklist') return tab.state?.tasklistId === action.contentId;
        if (action.tabType === 'terminal') return tab.state?.sessionId === action.contentId;
        return false;
      });
      let tabId: string;
      if (existing) {
        tabId = existing.id;
        await wsStore.setActiveTab(tabId);
      } else {
        const title = action.title || `${action.tabType} ${action.contentId}`;
        if (action.tabType === 'tasklist') {
          tabId = await wsStore.addTab(action.tabType, title, { tasklistId: action.contentId });
        } else if (action.tabType === 'terminal') {
          tabId = await wsStore.addTab(action.tabType, title, { sessionId: action.contentId });
        } else {
          tabId = await wsStore.addTab(action.tabType, title);
        }
      }
      deps.navigate('/');
      deps.focusTab?.(tabId);
      announce(t('deepLink.announcedOpenTab', { type: action.tabType, id: action.contentId }));
      break;
    }

    case 'tab:new': {
      let tabId: string;
      if (action.file && action.tabType === 'editor') {
        let loaded: ReturnType<typeof normalizeEditorDocumentResult>;
        try {
          loaded = normalizeEditorDocumentResult(await EditorReadFile(action.file), action.file);
        } catch {
          const message = t('editor.toast.openFailed');
          useUIStore.getState().addToast(message, 'error', undefined, undefined, {
            suppressAnnounce: true,
          });
          announce(message);
          break;
        }
        const fileName = action.file.split(/[/\\]/).pop() || i18n.t('editor.prompts.file');
        const title = action.title || fileName;
        tabId = await wsStore.addTab('editor', title, { filePath: action.file });
        useEditorStore.getState().createDocument({
          id: tabId,
          title,
          markdown: loaded.content,
          mode: loaded.readOnly ? 'view' : 'markdown',
          filePath: action.file,
          readOnly: loaded.readOnly,
          projection: loaded.projected
            ? { format: loaded.format, pages: loaded.pages, warnings: loaded.warnings, warningCode: loaded.warningCode }
            : null,
        });
      } else if (action.tabType === 'terminal') {
        const sessionId = await useTerminalStore.getState().createSession(action.title);
        if (!sessionId) {
          const message = t('terminal.announce.createFailed');
          useUIStore.getState().addToast(message, 'error');
          announce(message);
          break;
        }
        tabId = await wsStore.addTab(
          'terminal',
          action.title || i18n.t('terminal.pageTitle'),
          { sessionId },
        );
        if (action.cmd) {
          await RunTerminalCommand(sessionId, action.cmd);
        }
      } else {
        tabId = await wsStore.addTab(action.tabType, action.title || defaultTitleForNewTab(action.tabType));
      }
      deps.navigate('/');
      deps.focusTab?.(tabId);
      announce(t('deepLink.announcedNewTab', { type: action.tabType }));
      break;
    }
  }
}

/** Encaminha links internos ao roteador e URLs web ao navegador do sistema. */
export function openContentLink(url: string, deps: DeepLinkDeps, beforeNavigate?: () => boolean): void {
  const kind = contentLinkKind(url);
  if (kind === 'internal') {
    const action = parseDeepLink(url);
    if (action && (!beforeNavigate || beforeNavigate())) void executeDeepLink(action, deps);
  } else if (kind === 'web') {
    BrowserOpenURL(url);
  }
}

export const openTaskLink = openContentLink;
