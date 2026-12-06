import type { TFunction } from 'i18next';
import { usePluginTabCommands } from './usePluginTabCommands';
import { repositoryError } from './pluginRepositoryError';
import { useCallback, useEffect, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import { useResourceEditRequest } from '../hooks/useResourceEditRequest';
import { useNavigationStore } from '../store/navigationStore';
import { create } from 'zustand';
import { useTranslation } from 'react-i18next';
import { AddReviewedRepository, ProviderRemovalPreview, PreviewProviderSource, PreviewProviderReplacement, ReplaceProvider, TransferProviderSource, UninstallReviewed, CreateListFromReviewedTemplate, CreateListFromTemplate, ChangeInstallation, DiscardPreview, InstalledComponents, SyncSavedProvider, InstallReviewed, InstallReviewedWithProviders, InstallReviewedWithJobs, InstallReviewedForUse, ListInstalled, RecoverMCPData, PreviewLocal, PreviewLocalZIP, RegisterProvider, ReuseProvider, RegisterMCP, PrepareMCPOAuth, CancelMCPOAuth, ReplaceMCPOAuth, ReplaceMCPTransport, ReuseMCP, RemoveMCP, ReuseProfile, ReuseSkill, SetJobContinuation, PrepareJob, SetAgentActive, SetProfileActive, SetSkillActive, SyncMCP, SyncPendingJobs } from '@wailsjs/go/wailsapi/Plugins';
import type { database, jobs, plugins, wailsapi } from '@wailsjs/go/models';
import { Button } from '../components/ui/Button';
import { DataGrid } from '../components/ui/DataGrid';
import { ChatGPTConnection } from '../components/settings/ChatGPTConnection';
import { Modal } from '../components/ui/Modal';
import { trackRepositoryWrite } from './pluginRepositoryWrites';
import PluginRepositories from './PluginRepositories';
import PluginProjects from './PluginProjects';
import { Tabs, Tab, TabList, TabPanel } from '../components/ui/tabs/Tabs';
import { DecisionDialog } from '../components/ui/DecisionDialog';
import { usePagePresentationCommands } from '../lib/commandPagePresentation';
import { restoreDefaultFocus } from '../hooks/useDefaultFocus';
import { useGridPageLandmarks } from '../hooks/useGridPageLandmarks';
import { Toolbar } from '../components/ui/Toolbar';
import { useConfirm } from '../hooks/useConfirm';
import { useAnnouncer } from '../hooks/useAnnouncer';
import { logger } from '../utils/logger';
import { useAuthStore } from '../store/authStore';
import { useWorkspaceStore } from '../store/workspaceStore';
import { DecideToolHook } from '@wailsjs/go/wailsapi/Plugins';

type InstallationRow = Pick<database.PluginInstallation, 'id' | 'origin' | 'name' | 'version' | 'digest' | 'disabled' | 'description'>;

function triggerParameter(trigger: jobs.Trigger) {
  switch (trigger.type) {
    case 'interval': return trigger.every;
    case 'cron': return trigger.expression;
    case 'event': return trigger.listen;
    case 'hotkey': return trigger.keys;
    case 'webhook': return trigger.path;
  }
}

function connectionLabel(component: plugins.Component, authenticationLabel: string) {
  const endpoint = component.processArgs?.length ? JSON.stringify([component.endpoint, ...component.processArgs]) : component.endpoint;
  return [component.transport, endpoint, component.requiresAuthentication && authenticationLabel].filter(Boolean).join(' · ');
}

function MCPSource({ component }: { component: plugins.Component }) {
  const { t } = useTranslation();
  if (component.kind !== 'mcp' || !component.entry || component.key === 'manifest/' + component.entry) return null;
  return <p>{t('plugins.packageFile')} · {component.entry}</p>;
}

function componentLabel(kind: string) {
  switch (kind) {
    case 'hook': return 'plugins.hook';
    case 'agent': return 'plugins.agent';
    case 'lsp': return 'plugins.languageServer';
    case 'hostRequirement': return 'plugins.hostRequirement';
    case 'contextRule': return 'contextRules.rule';
    case 'skill': return 'plugins.skill';
    case 'mcp': return 'plugins.mcp';
    case 'tasklistTemplate': return 'plugins.tasklistTemplate';
    case 'job': return 'plugins.job';
    case 'provider': return 'plugins.provider';
    case 'profile': return 'plugins.profile';
    default: return 'plugins.invalid';
  }
}

function ComponentConsumers({component}: {component: plugins.Component}) {
  const {t} = useTranslation();
  const consumers = component.profileConsumers ?? component.templateConsumers ?? component.skillConsumers;
  if (!consumers?.length) return null;
  return <ul aria-label={t(component.profileConsumers?.length ? 'plugins.profileConsumers' : component.templateConsumers?.length ? 'plugins.templateConsumers' : 'plugins.skillInstallations')}>{consumers.map(name => <li key={name}>{name}</li>)}</ul>;
}

const providerFieldLabels: Readonly<Record<string, string>> = {
  name: 'providerForm.name', type: 'providerForm.providerType', base_url: 'providerForm.baseUrl',
  auth_mode: 'providerForm.authMode', default_model: 'providerForm.defaultModel',
  api_format: 'providerForm.apiProtocol', reasoning_content_mode: 'providerForm.reasoningContentMode',
  model_aliases: 'providerForm.aliases.title', server_profile_id: 'providerForm.serverProfile',
  acp_command: 'providerForm.agent.command', acp_args: 'providerForm.agent.args',
  acp_agent_id: 'providerForm.agent.picker.label', stream_idle_timeout_seconds: 'providerForm.streamIdleTimeout',
};

function consumerNames(review: {consumers?: string[]; acpConversations?: string[]; inheritedConversations?: string[]}, acpLabel: string, inheritedLabel: string) {
  const names = [...(review.consumers ?? [])];
  for (const [label, conversations] of [[acpLabel, review.acpConversations], [inheritedLabel, review.inheritedConversations]] as const) {
    if (conversations?.length) names.push(label + ' (' + conversations.length + '):\n' +
      conversations.map((title, index) => (index + 1) + '. ' + title).join('\n'));
  }
  return names;
}

function ProviderChangedFields({component}: {component: plugins.Component}) {
  const {t} = useTranslation();
  const fields = (component.providerChangedFields ?? []).map(field => {
    const label = providerFieldLabels[field];
    return label ? t(label) : field;
  });
  const conversations = component.acpConversations ?? [];
  const inherited = component.inheritedConversations ?? [];
  if (!fields.length && !conversations.length && !inherited.length) return null;
  return <>
    {component.replacementBlocker && <p>{t('plugins.providerNamedDependency', {name:component.replacementBlocker})}</p>}
    {fields.length > 0 && <p>{t('plugins.providerChangedFields', { fields: fields.join(', ') })}</p>}
    {inherited.length > 0 && <><p>{t('plugins.inheritedModelConversations')}</p>
      <ul>{inherited.map((name, index) => <li key={index}>{name}</li>)}</ul></>}
    {conversations.length > 0 && <><p>{t('plugins.providerACPConversations')}</p>
      <ul>{conversations.map((name, index) => <li key={index}>{name}</li>)}</ul></>}
  </>;
}

function MCPConflictDetails({component}: {component: plugins.Component}) {
  const {t} = useTranslation();
  if (component.reason !== 'mcpConflict') return null;
  const labels: Record<string, string> = {transport: 'mcp.general.transport', url: 'mcp.connection.serverUrl', authentication: 'mcp.connection.authType'};
  const fields = (component.mcpChangedFields ?? []).map(field => t(labels[field] ?? field));
  return <>
    {component.mcpExistingSlug && <p>{t('plugins.mcpExistingSlug', {slug: component.mcpExistingSlug})}</p>}
    {!!fields.length && <p>{t('plugins.providerChangedFields', {fields: fields.join(', ')})}</p>}
    {([['plugins.mcpPluginConsumers', component.mcpPluginConsumers],
       ['plugins.mcpJobConsumers', component.mcpJobConsumers],
       ['plugins.mcpProfileConsumers', component.mcpProfileConsumers]] as const).map(([label, names]) =>
      names?.length ? <div key={label}><p>{t(label)}</p><ul>{names.map((name,index) => <li key={index}>{name}</li>)}</ul></div> : null)}
    {component.mcpReviewIncomplete && <p>{t('plugins.mcpReviewIncomplete')}</p>}
  </>;
}

function providerDifference(reason?: string) {
  switch (reason) {
    case 'providerACPSessionRequired':
    case 'providerInheritedModelEndpoint':
    case 'providerDefinitionChanged':
    case 'providerPackageChanged':
    case 'providerLocalChanged':
    case 'providerBothChanged':
      return `plugins.${reason}` as const;
  }
}

function hookConsentDescription(
  t: TFunction,
  component: plugins.Component,
  source: { name: string; version?: string; origin: string; digest: string },
  workspace: string,
) {
  const key = component.name === 'postToolUse' ? 'plugins.postHookConsent' : 'plugins.hookConsent';
  const text = t(key, {
    name: source.name, version: source.version, origin: source.origin,
    digest: source.digest, script: component.hookScript, workspace,
  });
  return component.name === 'PreToolUse' ? text + ' ' + t('plugins.hookRewriteConsent') : text;
}

function componentRequirement(component: plugins.Component) {
  if (component.hookScript && !component.reason) return undefined;
  if (component.reason === 'templateConflict') return 'plugins.templateConflict';
  if (component.reason === 'templateAlreadyAvailable') return 'plugins.templateAlreadyAvailable';
  if (component.reason === 'requiredHookUnavailable') return 'plugins.requiredHookUnavailable';
  if (component.reason === 'hookExecutionPending') return 'plugins.hookExecutionPending';
  if (component.reason === 'hookInspectionLimit') return 'plugins.hookInspectionLimit';
  if (component.reason === 'hookConfiguration') return 'plugins.hookConfiguration';
  if (component.reason === 'nativeSkillAvailable') return 'plugins.nativeSkillAvailable';
  if (component.reason === 'localSkillDiscoveryUnavailable') return 'plugins.localSkillDiscoveryUnavailable';
  if (component.reason === 'localSkillUnavailable') return 'plugins.localSkillUnavailable';
  if (component.reason === 'skillConflict') return 'plugins.skillConflict';
  if (component.reason === 'profileConflict') return 'plugins.profileConflict';
  if (component.reason === 'profileDiscoveryUnavailable') return 'plugins.profileDiscoveryUnavailable';
  if (component.reason === 'profileAlreadyAvailable') return 'plugins.profileAlreadyAvailable';
  if (component.reason === 'skillAlreadyAvailable') return 'plugins.skillAlreadyAvailable';
  if (component.reason === 'mcpAlreadyAvailable') return 'plugins.mcpAlreadyAvailable';
  if (component.reason === 'missingPackageFile') return 'plugins.missingPackageFile';
  if (component.reason === 'mcpConflict') return 'plugins.mcpConflict';
  if (component.reason === 'mcpAmbiguous') return 'plugins.mcpAmbiguous';
  const difference = providerDifference(component.reason);
  if (difference) return difference;
  if (component.reason === 'providerInUse') return 'plugins.providerInUse';
  if (component.reason === 'providerAlreadyAvailable') return 'plugins.providerAlreadyAvailable';
  if (component.reason === 'providerSlugTaken') return 'plugins.providerSlugTaken';
  if (component.reason === 'invalidProvider') return 'plugins.invalidProvider';
  if (component.reason === 'invalidJob') return 'plugins.invalidJob';
  if (component.reason === 'invalidProfile') return 'plugins.invalidProfile';
  if (component.reason === 'shellCommands') return 'plugins.shellPending';
  if (component.reason === 'supportingFiles') return 'plugins.filesPending';
  if (component.reason === 'missingTemplate') return 'plugins.missingTemplate';
  if (component.reason === 'invalidTemplate') return 'plugins.invalidTemplate';
  if (component.reason === 'gemini.excludeTools') return 'plugins.geminiExcludeTools';
  if (component.reason === 'gemini.includeTools') return 'plugins.geminiIncludeTools';
  if (component.reason === 'gemini.timeout') return 'plugins.geminiTimeout';
  if (component.reason === 'manifestConfiguration') return 'plugins.manifestPending';
  if (component.reason === 'packagePaths') return 'plugins.packagePathsPending';
  if (component.reason === 'agentTooLarge') return 'plugins.agentTooLarge';
  if (component.reason === 'agentConfiguration') return 'plugins.agentConfiguration';
  if (component.reason === 'rootSkill') return 'plugins.rootSkillPending';
  if (component.reason === 'frontmatter' || component.reason === 'supportingFilesFrontmatter') return 'plugins.fieldsPending';
  if (component.kind === 'mcp' && component.transport === 'stdio' && component.reason === 'transport') return 'plugins.packagedStdioRequired';
  if (component.reason === 'configuration') return 'plugins.mcpConfigRequired';
  if ((component.kind === 'agent' || component.kind === 'mcp' || component.kind === 'profile' || component.kind === 'job' || component.kind === 'provider' || component.kind === 'tasklistTemplate') && !component.reason) return undefined;
  return component.kind === 'skill' || component.kind === 'contextRule' ? undefined : 'plugins.unavailable';
}

function AgentDefinition({component}: {component: plugins.Component}) {
  const {t} = useTranslation();
  if (component.agentProblemField) return <p>{t('plugins.agentField', {field: component.agentProblemField})}</p>;
  if (!component.agentInstructions) return null;
  const tools = component.agentTools;
  const permissions = tools == null ? t('plugins.agentInherits') : tools.length
    ? t('plugins.agentTools', {names: tools.join(', ')}) : t('plugins.agentNoTools');
  return <>
    <p>{permissions}</p>
    <details><summary>{t('plugins.agentInstructions')}</summary><pre>{component.agentInstructions}</pre></details>
  </>;
}

function JobRequirements({component}: {component: plugins.Component}) {
  const {t} = useTranslation();
  if (!component.tool) return null;
  return <p>
    {t('plugins.jobTool', {name: component.tool})}
    <span> · {component.jobMaxRunsPerHour ? t('plugins.jobRate', {limit: component.jobMaxRunsPerHour}) : t('plugins.jobDefaultRate')}</span>
    {component.jobTriggers?.map((trigger, index) => <span key={index}> · {t(`plugins.jobTrigger.${trigger.type}`)} {triggerParameter(trigger)} {trigger.when}</span>)}
  </p>;
}

function installationError(cause: unknown, fallback = 'plugins.installError') {
  const message = String(cause);
  if (message.includes('PLUGIN_HOOK_WORKSPACE_CHANGED')) return 'plugins.hookWorkspaceChanged';
  if (message.includes('PLUGIN_MCP_DATA_CANCELED')) return 'plugins.dataRemovalCanceled';
  if (message.includes('PLUGIN_MCP_REVIEW_CHANGED')) return 'plugins.mcpReviewChanged';
  if (message.includes('PLUGIN_JOB_PROFILE_REVIEW_REQUIRED')) return 'plugins.jobProfileReviewRequired';
  if (message.includes('PLUGIN_MCP_SYNC_PENDING') || message.includes('PLUGIN_JOB_SYNC_PENDING')) return 'plugins.syncPending';
  if (message.includes('PLUGIN_PROVIDER_REPLACEMENT_REQUIREMENTS')) return 'plugins.providerReplacementRequirements';
  if (message.includes('PLUGIN_PROVIDER_INHERITED_MODEL_ENDPOINT')) return 'plugins.providerInheritedModelEndpoint';
  if (message.includes('PLUGIN_PROVIDER_REVIEW_CHANGED')) return 'plugins.providerReviewChanged';
  if (message.includes('PLUGIN_PROVIDER_SOURCE_INCOMPATIBLE')) return 'plugins.sourceIncompatible';
  if (message.includes('PLUGIN_PROVIDER_SLUG_TAKEN')) return 'plugins.providerSlugTaken';
  if (message.includes('PLUGIN_PROVIDER_SYNC_PENDING')) return 'plugins.providerSyncPending';
  if (message.includes('PLUGIN_COMPONENT_EDITED')) return 'plugins.edited';
  return repositoryError(cause, fallback);
}

// Cleanup can outlive the session that owned the preview. The backend still
// checks the owner and the exact token for every discard.
function discardAbandonedPreview(token: string) {
  void DiscardPreview(token).catch(() => logger.warn('Unable to discard an abandoned plugin preview'));
}

// Confirmed inventory writes outlive the page that submitted them.
const listRequests = new Map<string, string>();

const publications = new Map<string, Promise<void>>();
type SyncDomain = 'mcp' | 'jobs';
const domains: SyncDomain[] = ['mcp', 'jobs'];
const pendingCode = {mcp: 'PLUGIN_MCP_SYNC_PENDING', jobs: 'PLUGIN_JOB_SYNC_PENDING'};
const usePendingLifecycleSync = create<ReadonlyMap<string, {generation: symbol; deferred: boolean; dataRecovery?: boolean; needsAccountSync?: boolean}>>(() => new Map());

interface PendingProvider {
  providerId: string;
  session: string;
  installationId: string;
  installationName: string;
  slug: string;
  label: string;
}
type JobNotice = {session:string; origin:string; plugin:string; digest:string; key:string; name:string; reason:string};
const usePendingJobNotices = create<readonly JobNotice[]>(() => []);
function sameJobSource(notice:JobNotice, session:string, source:{origin:string;name:string}) {
  return notice.session === session && notice.origin === source.origin && notice.plugin === source.name;
}
const usePendingProviders = create<readonly PendingProvider[]>(() => []);
useAuthStore.subscribe((state, previous) => {
  if (state.user?.sessionId === previous.user?.sessionId) return;
  listRequests.clear();
  usePendingJobNotices.setState([],true);
  usePendingProviders.setState([],true);
});
function syncKey(session: string, domain: SyncDomain) {
  return session + '/' + domain;
}

function rememberPending(session: string, cause: unknown, discovery = false, needsAccountSync = false) {
  const next = new Map(usePendingLifecycleSync.getState());
  for (const domain of domains) {
    const key = syncKey(session, domain);
    if (String(cause).includes(pendingCode[domain]) && !(discovery && next.has(key))) {
      next.set(key, {generation: Symbol(), deferred: false, dataRecovery: discovery && domain === 'mcp', needsAccountSync: needsAccountSync || next.get(key)?.needsAccountSync});
    }
  }
  usePendingLifecycleSync.setState(next, true);
}

async function reconcile(session: string, domain: SyncDomain, operation: Promise<void>, syncsAccount = false) {
  const key = syncKey(session, domain);
  const pending = usePendingLifecycleSync.getState().get(key);
  await operation;
  if (pending && (!pending.needsAccountSync || syncsAccount) && usePendingLifecycleSync.getState().get(key)?.generation === pending.generation) {
    const next = new Map(usePendingLifecycleSync.getState());
    next.delete(key);
    usePendingLifecycleSync.setState(next, true);
  }
}

async function synchronize(session: string, selected: SyncDomain[]) {
  const results = await Promise.allSettled(selected.map(domain =>
    reconcile(session, domain, domain === 'jobs' ? SyncPendingJobs(session) : SyncMCP(session), true)
  ));
  const failed = selected.filter((_, index) => results[index].status === 'rejected');
  if (failed.length) throw new Error(failed.map(domain => pendingCode[domain]).join(' '));
}

async function publish(session: string, operation: Promise<unknown>, lifecycle = false) {
  const before = usePendingLifecycleSync.getState();
  const pending = operation.then(async () => {
    const current = usePendingLifecycleSync.getState();
    const outstanding = domains.filter(domain => {
      const key = syncKey(session, domain);
      return before.has(key) && before.get(key)?.generation === current.get(key)?.generation;
    });
    await synchronize(session, outstanding);
  }).catch(cause => {
    const message = installationError(cause, lifecycle ? 'plugins.componentError' : 'plugins.installError');
    if (message === 'plugins.syncPending') rememberPending(session, cause);
    throw message;
  });
  publications.set(session, pending);
  try {
    await pending;
  } finally {
    if (publications.get(session) === pending) publications.delete(session);
  }
}

export default function PluginsPage() {
  const session = useAuthStore(state => state.user?.sessionId);
  return session ? <InstalledPlugins key={session} session={session} /> : null;
}

function InstalledPlugins({ session }: { session: string }) {
  const workspace = useWorkspaceStore(state => state.workspace);
  const [hookDecision, setHookDecision] = useState<{component: plugins.Component; installation: InstallationRow; workspaceId: string; workspaceName: string} | null>(null);
  const { t } = useTranslation();
  const [section, setSection] = useState('installed');
  const { announce } = useAnnouncer();
  const confirm = useConfirm();
  const catalogOpener = useRef<HTMLElement | null>(null);
  const [items, setItems] = useState<InstallationRow[] | null>(null);
  const [focusedId, setFocusedId] = useState('');
  const focused = items?.find(row => row.id === focusedId);
  const [preview, setPreview] = useState<wailsapi.PluginPreview | null>(null);
  const [chatGPTSlug, setChatGPTSlug] = useState('');
  const [chatGPTCloseBlocked, setChatGPTCloseBlocked] = useState(false);
  const [details, setDetails] = useState<{ installation: InstallationRow; components: plugins.Component[] } | null>(null);
  const jobNotice = usePendingJobNotices().filter(n => n.session === session).map(n => t('plugins.jobNeeds.' + n.reason, { name:n.name })).join(' ');
  const [listError, setListError] = useState('');
  const [operationError, setError] = useState<string | {key:string; name:string}>('');
  const pending = usePendingLifecycleSync();
  const pendingSync = domains.some(domain => pending.has(syncKey(session, domain)));
  const newPending = domains.some(domain => pending.get(syncKey(session, domain))?.deferred === false);
  const acknowledgePending = () => {
    restoreAfterSync.current = true;
    const next = new Map(usePendingLifecycleSync.getState());
    for (const domain of domains) {
      const key = syncKey(session, domain);
      const shown = pending.get(key);
      if (shown && shown.generation === next.get(key)?.generation) next.set(key, {...shown, deferred:true});
    }
    usePendingLifecycleSync.setState(next, true);
  };
  const providerPendings = usePendingProviders();
  const visibleProviders = providerPendings.filter(p => p.session === session && (!details || details.installation.id === p.installationId));
  const providerNotice = visibleProviders.length ? t('plugins.providerUpdateSync',{name:visibleProviders.map(p => details ? p.label : p.installationName + ' / ' + p.label).join(', ')}) : '';
  const error = operationError || (pendingSync ? 'plugins.syncPending' : '');
  const [oauthRequest, setOAuthRequest] = useState('');
  const activeOAuthRequest = useRef('');
  const cancelOAuthButton = useRef<HTMLButtonElement>(null);
  useEffect(() => { if (oauthRequest) cancelOAuthButton.current?.focus(); }, [oauthRequest]);
  useEffect(() => () => {
    const request = activeOAuthRequest.current;
    if (request) void CancelMCPOAuth(request).catch(() => undefined);
  }, []);
  const cancelOAuthLogin = () => {
    const current = activeOAuthRequest.current;
    if (current) void CancelMCPOAuth(current).catch(() => setError('plugins.listError'));
  };
  const [busy, setBusy] = useState(true);
  const errorText = typeof error === 'string' ? (error && t(error)) : t(error.key, {name:error.name});
  useEffect(() => {
    const message = [errorText, providerNotice, jobNotice].filter(Boolean).join(' ');
    if (message) announce(message, 'assertive');
  }, [errorText, providerNotice, jobNotice, announce]);
  const detailsOpener = useRef<HTMLElement | null>(null);
  const listErrorText = listError ? t(listError) : '';
  useEffect(() => {
    if (listErrorText) announce(listErrorText, 'assertive');
  }, [listErrorText, announce]);
  const mounted = useRef(false);
  const [providerRemoval, setProviderRemoval] = useState<{ versions: Awaited<ReturnType<typeof ProviderRemovalPreview>>; opener: HTMLButtonElement } | null>(null);
  const preserveNavigationAfterCreate = useRef(false);
  const lifecycleOpener = useRef<HTMLElement | null>(null);
  const componentsHeading = useRef<HTMLHeadingElement>(null);
  const openToken = useRef<string | null>(null);
  const chooseButton = useRef<HTMLButtonElement>(null);
  const restoreFocus = useRef(false);
  const retryButton = useRef<HTMLButtonElement>(null);
  const detailsAction = useRef<HTMLButtonElement>(null);
  const tabList = useRef<HTMLDivElement>(null);
  const restoreAfterSync = useRef(false);
  const restoreAfterReload = useRef(false);
  const reloadButton = useRef<HTMLButtonElement>(null);
  const [choosingSource, setChoosingSource] = useState(false);
  const cancelSource = () => { restoreFocus.current = true; setChoosingSource(false); };
  const [storeFormOpen,setStoreFormOpen] = useState(false);
  const syncDialogOpen = newPending && !storeFormOpen && !choosingSource && !busy && !preview && !providerRemoval && !chatGPTSlug;
  const entryOrigin = useRef(document.activeElement);
  const entered = useRef(false);
  useEffect(() => {
    if (entered.current) return;
    if (section !== 'installed' || syncDialogOpen || choosingSource || details || preview) {
      entered.current = true;
      return;
    }
    if (busy) return;
    entered.current = true;
    if (document.activeElement === document.body || document.activeElement === entryOrigin.current) {
      restoreDefaultFocus();
    }
  }, [busy, section, syncDialogOpen, choosingSource, details, preview]);
  const activeTab = () => tabList.current?.querySelector<HTMLElement>('[aria-selected="true"]');
  useEffect(() => {
    if (!busy && details && lifecycleOpener.current) {
      const opener = lifecycleOpener.current;
      const focused = document.activeElement;
      const target = opener.isConnected ? opener : componentsHeading.current;
      const focusOnDialog = focused === target?.closest('.modal-content') || focused === target?.closest('[role="dialog"], [role="alertdialog"]');
      if (!preserveNavigationAfterCreate.current || !focused || focused === document.body || focused === opener || !focused.isConnected || focusOnDialog) {
        target?.focus();
      }
    }
    if (!busy) {
      lifecycleOpener.current = null;
      preserveNavigationAfterCreate.current = false;
    }
    if (!details && !preview && !busy && detailsOpener.current) {
      const opener = detailsOpener.current;
      detailsOpener.current = null;
      if (opener.isConnected) opener.focus(); else chooseButton.current?.focus();
    }
    if (!preview && !choosingSource && !syncDialogOpen && !busy && restoreFocus.current) {
      restoreFocus.current = false;
      if (catalogOpener.current?.isConnected) catalogOpener.current.focus(); else (chooseButton.current ?? activeTab())?.focus();
      catalogOpener.current = null;
    }
    if (!syncDialogOpen && !busy && restoreAfterReload.current) {
      restoreAfterReload.current = false;
      if (document.activeElement === document.body) {
        const cell = chooseButton.current?.closest('[role="tabpanel"]')?.querySelector<HTMLElement>('[role="gridcell"][tabindex="0"]');
        (reloadButton.current ?? cell ?? chooseButton.current ?? activeTab())?.focus();
      }
    }
    if (!syncDialogOpen && !busy && restoreAfterSync.current) {
      restoreAfterSync.current = false;
      if (document.activeElement === document.body) {
        (retryButton.current ?? detailsAction.current ?? chooseButton.current ?? activeTab())?.focus();
      }
    }
  }, [preview, details, busy, syncDialogOpen, choosingSource]);
  const refresh = useCallback(async (failureMessage = 'plugins.listError') => {
    const pending = publications.get(session);
    if (pending) {
      try {
        await pending;
      } catch (cause) {
        if (mounted.current && cause !== 'plugins.dataRemovalCanceled' && !(cause === 'plugins.syncPending' && domains.some(domain => usePendingLifecycleSync.getState().has(syncKey(session, domain))))) setError(String(cause));
      }
    }
    if (!mounted.current) return false;
    try {
      const rows = await ListInstalled();
      if (mounted.current) { setItems(rows ?? []); setListError(''); }
      return true;
    } catch {
      if (mounted.current) setListError(failureMessage);
      return false;
    }
  }, [session]);
  useEffect(() => {
    mounted.current = true;
    const previousCleanup = usePendingLifecycleSync.getState().get(syncKey(session, 'mcp'))?.dataRecovery;
    const cleanup = RecoverMCPData(session);
    // Recovery alone can clear an outstanding data purge. Other MCP changes
    // require full runtime synchronization, even when there is no data to purge.
    void (previousCleanup ? reconcile(session, 'mcp', cleanup) : cleanup).catch(cause => {
      if (String(cause).includes(pendingCode.mcp)) rememberPending(session, cause, true);
    });
    void reconcile(session, 'jobs', SyncPendingJobs(session)).catch(() => {
      rememberPending(session, pendingCode.jobs, true);
      if (mounted.current) setError('plugins.syncPending');
    });
    void refresh()
      .finally(() => { if (mounted.current) setBusy(false); });
    return () => {
      mounted.current = false;
      if (openToken.current) discardAbandonedPreview(openToken.current);
      openToken.current = null;
    };
  }, [refresh]);
  const reloadList = async () => {
    restoreAfterReload.current = true;
    setBusy(true);
    try { await refresh(); }
    finally { if (mounted.current) setBusy(false); }
  };
  const inspect = async (zip: boolean) => {
    setChoosingSource(false);
    setBusy(true);
    setError('');
    try {
      const next = await (zip ? PreviewLocalZIP() : PreviewLocal());
      if (!mounted.current) {
        if (next) discardAbandonedPreview(next.token);
        return;
      }
      if (next) {
        openToken.current = next.token;
        setPreview(next);
      } else restoreFocus.current = true;
    } catch {
      restoreFocus.current = true;
      if (mounted.current) setError('plugins.inspectError');
    } finally {
      if (mounted.current) setBusy(false);
    }
  };
  const discard = async () => {
    if (!preview || busy) return;
    setError('');
    setBusy(true);
    try {
      await DiscardPreview(preview.token);
      openToken.current = null;
    } catch {
      if (mounted.current) setError('plugins.discardError');
      return;
    } finally {
      if (mounted.current) setBusy(false);
    }
    if (mounted.current) {
      restoreFocus.current = true;
      setPreview(null);
    }
  };
  const openDetails = async (installation: InstallationRow, trigger?: HTMLElement) => {
    if (busy) return;
    setCreatedList('');
    detailsOpener.current = trigger ?? (document.activeElement instanceof HTMLElement
      ? document.activeElement.closest<HTMLElement>('[role="gridcell"]') ?? document.activeElement : null);
    setBusy(true);
    setError('');
    try {
      const components = await InstalledComponents(installation.id, installation.digest);
      if (mounted.current) setDetails({ installation, components: components ?? [] });
    } catch { if (mounted.current) setError('plugins.listError'); }
    finally { if (mounted.current) setBusy(false); }
  };
  useResourceEditRequest('plugins', {
    ready: !busy,
    onEdit: id => {
      const installation = items?.find(item => item.id === id);
      if (installation) void openDetails(installation);
      else setError('plugins.originUnavailable');
    },
  });
  const refreshDetails = async (installation: InstallationRow) => {
    const components = await InstalledComponents(installation.id, installation.digest);
    if (mounted.current) setDetails({ installation, components: components ?? [] });
  };
  const closeChatGPT = async () => {
    if (!details || chatGPTCloseBlocked) return;
    setChatGPTSlug('');
    setBusy(true);
    try { await refreshDetails(details.installation); }
    catch { if (mounted.current) setError('plugins.listError'); }
    finally { if (mounted.current) setBusy(false); }
  };
  const [createdList, setCreatedList] = useState('');
  const confirmProviderReplacement = (title: string, review: plugins.ProviderReplacementReview) => {
    const consumers = consumerNames(review, t('plugins.providerACPConversations'), t('plugins.inheritedModelConversations'));
    return confirm({title, message: t('plugins.replaceProviderQuestion'), readingRegions: [
      {id: 'current', label: t('plugins.currentProviderDefinition'), content: <pre>{review.current}</pre>, autoFocus: true},
      {id: 'candidate', label: t('plugins.packageProviderDefinition'), content: <pre>{review.candidate}</pre>},
      {id: 'consumers', label: t('plugins.providerConsumers'), content: consumers.length
        ? <ul>{consumers.map((name, index) => <li key={index}>{name}</li>)}</ul> : t('plugins.noConsumers')},
    ], confirmText: title, cancelText: t('common.cancel')});
  };
  const changeComponent = async (component: plugins.Component, preserve = false, replaceProvider = false) => {
    if (!details || busy || error === 'plugins.syncPendingStale') return;
    setBusy(true);
    setError('');
    const { installation } = details;
    try {
      if (component.kind === 'tasklistTemplate') {
        const key = JSON.stringify([session, installation.id, installation.digest, component.key]);
        setCreatedList('');
        const request = listRequests.get(key) ?? crypto.randomUUID();
        if (component.reason === 'templateAlreadyAvailable') {
          const title = t('plugins.useSharedTemplate', { name: component.name });
          const accepted = await confirm({ title, message: t('plugins.confirmSharedTemplate', { consumers: component.templateConsumers?.join(', ') }), confirmText: title, cancelText: t('common.cancel') });
          if (!accepted || !mounted.current || !component.templateReview) return;
          listRequests.set(key, request);
          await CreateListFromReviewedTemplate(installation.id, installation.digest, component.key, request, component.templateReview);
        } else {
          listRequests.set(key, request);
          await CreateListFromTemplate(installation.id, installation.digest, component.key, request);
        }
        if (listRequests.get(key) === request) listRequests.delete(key);
        if (mounted.current) {
          setCreatedList(component.name);
          announce(t('plugins.createdList', { name: component.name }));
          try { await refreshDetails(installation); }
          catch {
            if (mounted.current) {
              setDetails(null);
              setError('plugins.componentReloadError');
            }
          }
        }
        return;
      }
      if (component.kind === 'mcp') {
        if (component.reason === 'mcpConflict' && (component.mcpTransportReview || component.mcpOAuthReview)) {
          const oauth = component.mcpOAuthReview;
          const title = t(oauth ? 'plugins.replaceMcpOAuth' : 'plugins.replaceMcpTransport', {name:component.mcpExistingSlug});
          const requested = component.mcpRequestedOAuth;
          const automatic = t('plugins.automaticClient');
          const message = oauth
            ? t('plugins.replaceMcpOAuthQuestion', {
              from: component.mcpPreviousEndpoint, to: component.endpoint,
              client: requested?.oauth2ClientId || automatic, authorize: requested?.oauth2AuthUrl || automatic,
              token: requested?.oauth2TokenUrl || automatic, device: requested?.oauth2DeviceAuthUrl || automatic,
              registration: requested?.oauth2RegistrationUrl || automatic, scopes: requested?.oauth2Scopes?.join(', ') || automatic,
              callback: [requested?.oauth2CallbackHost || automatic, requested?.oauth2CallbackPort].filter(Boolean).join(':'),
            })
            : t('plugins.replaceMcpTransportQuestion',{slug:component.mcpExistingSlug,endpoint:component.endpoint,from:component.mcpExistingTransport,to:component.transport});
          const accepted = await confirm({title, message, confirmText:title,cancelText:t('common.cancel')});
          if (!accepted || !mounted.current) return;
          const request = oauth ? await PrepareMCPOAuth(component.mcpExistingSlug || '',oauth) : '';
          if (oauth && !mounted.current) { await CancelMCPOAuth(request); return; }
          if (oauth && request) { activeOAuthRequest.current = request; setOAuthRequest(request); }
          try {
            if (oauth) await ReplaceMCPOAuth(installation.id, installation.digest, component.key, oauth, request);
            else await ReplaceMCPTransport(installation.id, installation.digest, component.key, component.mcpTransportReview || '');
          } catch (cause) {
            rememberPending(session,cause,false,true);
            throw cause;
          } finally {
            if (request) { activeOAuthRequest.current = ''; if (mounted.current) setOAuthRequest(''); }
          }
          lifecycleOpener.current = componentsHeading.current;
        } else if (component.reason === 'mcpAlreadyAvailable') {
          const title = t('plugins.reuseMcp', {name:component.name});
          const accepted = await confirm({title,message:connectionLabel(component,t('plugins.destinationSignIn')),confirmText:title,cancelText:t('common.cancel')});
          if (!accepted || !mounted.current) return;
          await ReuseMCP(installation.id, installation.digest, component.key, component.mcpRevision ?? '');
        } else if (component.active) {
          preserve = preserve || !!component.preserveServer;
          const accepted = await confirm({ title: t(component.preserveServer ? 'plugins.unlinkServer' : preserve ? 'plugins.keepServer' : 'plugins.removeServer', { name: component.name }), message: t(preserve ? 'plugins.keepConfirm' : 'plugins.removeConfirm', { name: component.name }), confirmText: t(component.preserveServer ? 'plugins.unlinkServer' : preserve ? 'plugins.keepServer' : 'plugins.removeServer', { name: component.name }), cancelText: t('common.cancel') });
          if (!accepted || !mounted.current) return;
          await reconcile(session, 'mcp', RemoveMCP(installation.id, installation.digest, component.key, preserve));
        } else {
          await reconcile(session, 'mcp', RegisterMCP(installation.id, installation.digest, component.key));
        }
      } else if (component.kind === 'provider' && component.canTransferProvider) {
        const review = await PreviewProviderSource(installation.id, installation.digest, component.key);
        if (!mounted.current) return;
        const title = t('plugins.transferProvider', { name: component.name, slug: component.slug });
        const accepted = await confirm({ title, message: t('plugins.transferProviderQuestion', {
          from: review.from, to: review.to, consumers: consumerNames(review, t('plugins.providerACPConversations'), t('plugins.inheritedModelConversations')).join('\n'),
        }), confirmText: title, cancelText: t('common.cancel') });
        if (!accepted || !mounted.current) return;
        await TransferProviderSource(installation.id, installation.digest, component.key, review.token);
        lifecycleOpener.current = componentsHeading.current;
      } else if (component.kind === 'provider' && replaceProvider) {
        const review = await PreviewProviderReplacement(installation.id, installation.digest, component.key);
        if (!mounted.current) return;
        const title = t('plugins.replaceProvider', {name: component.name, slug: component.slug});
        const accepted = await confirmProviderReplacement(title, review);
        if (!accepted || !mounted.current) return;
        await ReplaceProvider(installation.id, installation.digest, component.key, review.token);
        lifecycleOpener.current = componentsHeading.current;
      } else if (component.kind === 'provider') {
        const reuse = component.reason === 'providerAlreadyAvailable';
        const title = t(reuse ? 'plugins.reuseProvider' : component.active ? 'plugins.syncProvider' : 'plugins.registerProvider', { name: component.name });
        const accepted = await confirm({ title, message: component.active ? t('plugins.syncLocalProvider', { name: component.name }) : connectionLabel(component,t('plugins.destinationSignIn')), confirmText: title, cancelText: t('common.cancel') });
        if (!accepted || !mounted.current) return;
        if (reuse) await ReuseProvider(installation.id, installation.digest, component.key, component.providerRevision ?? '');
        else await RegisterProvider(installation.id, installation.digest, component.key);
      } else if (component.kind === 'job') {
        await PrepareJob(installation.id, installation.digest, component.key);
        usePendingJobNotices.setState(current => current.filter(n => !(sameJobSource(n,session,installation) && n.digest === installation.digest && n.key === component.key)),true);
      } else if (component.kind === 'agent') {
        await SetAgentActive(installation.id, installation.digest, component.key, !component.active);
      } else if (component.kind === 'profile') {
        if (component.reason === 'profileAlreadyAvailable' && component.profileReuseToken) {
          const title = t('plugins.reuseProfile', {name:component.name});
          const accepted = await confirm({title, message:t('plugins.profileAlreadyAvailable'), confirmText:title, cancelText:t('common.cancel')});
          if (!accepted || !mounted.current) return;
          await ReuseProfile(installation.id, installation.digest, component.key, component.profileReuseToken);
        } else {
          await SetProfileActive(installation.id, installation.digest, component.key, !component.active);
        }
       } else if (component.kind === 'skill' && (component.reason === 'skillAlreadyAvailable' || component.reason === 'nativeSkillAvailable')) {
        const title = t('plugins.reuseSkill',{name:component.name});
        const accepted = await confirm({title,message:component.reason === 'nativeSkillAvailable' ? t('plugins.confirmNativeSkill',{name:component.name}) : t('plugins.confirmReuseSkill',{name:component.name,consumers:component.skillConsumers?.join(', ')}),confirmText:title,cancelText:t('common.cancel')});
        if (!accepted || !mounted.current) return;
        await ReuseSkill(installation.id,installation.digest,component.key,component.skillReuseToken ?? '');
      } else {
        await SetSkillActive(installation.id, installation.digest, component.key, !component.active);
      }
      if (component.kind === 'provider' && !component.canTransferProvider) {
        usePendingProviders.setState(current => current.filter(p => p.session !== session || p.installationId !== installation.id || p.slug !== component.slug),true);
      }
      if (!mounted.current) return;
      try {
        await refreshDetails(installation);
        if (mounted.current) {
          announce(t(component.canTransferProvider ? 'plugins.providerSourceChanged' : component.kind === 'provider' ? 'plugins.providerRegistered' : component.kind === 'job' ? 'plugins.jobPrepared' : component.kind === 'mcp' ? 'plugins.serverChanged' : component.active ? 'plugins.deactivated' : 'plugins.activated', { name: component.name }));
        }
      } catch {
        if (mounted.current) {
          setDetails(null);
          setError('plugins.componentReloadError');
        }
      }
    } catch (cause) {
      if (!mounted.current) return;
      const profileChanged = component.kind === 'profile' && String(cause).includes('PLUGIN_PROFILE_REVIEW_CHANGED');
      if (profileChanged || (component.kind === 'tasklistTemplate' && String(cause).includes('PLUGIN_TEMPLATE_REVIEW_CHANGED'))) {
        if (!profileChanged) listRequests.delete(JSON.stringify([session, installation.id, installation.digest, component.key]));
        try {
          await refreshDetails(installation);
          if (mounted.current) setError(profileChanged ? 'plugins.profileReviewChanged' : 'plugins.templateChanged');
        } catch {
          if (mounted.current) { setDetails(null); setError(profileChanged ? 'plugins.componentReloadError' : 'plugins.templateReviewReloadError'); }
        }
        return;
      }
      if (String(cause).includes('PLUGIN_MCP_LOGIN_CANCELED')) {
        announce(t('plugins.mcpLoginCanceled'));
        return;
      }
      const reviewError = installationError(cause);
      if (reviewError === 'plugins.providerReviewChanged' || reviewError === 'plugins.mcpReviewChanged') {
        await refresh();
        if (mounted.current) {
          setDetails(null);
          setError(reviewError);
        }
      } else if (installationError(cause) === 'plugins.syncPending') {
        rememberPending(session, cause);
        try {
          await refreshDetails(installation);
          if (mounted.current) setError('plugins.syncPending');
        } catch { if (mounted.current) setError('plugins.syncPendingStale'); }
      } else if (String(cause).includes('PLUGIN_LIST_CAPACITY')) setError('plugins.listCapacity');
      else {
        const blocked = /PLUGIN_PROVIDER_REPLACEMENT_REQUIREMENTS: ([\s\S]+)$/.exec(String(cause));
        if (blocked) {
          setError({key: 'plugins.providerNamedDependency', name: blocked[1]});
          return;
        }
        const missing = /PLUGIN_PROFILE_(PROVIDER|ALLOWLIST)_MISSING: (.+)$/.exec(String(cause));
        if (missing) {
          setError({ key: missing[1] === 'ALLOWLIST' ? 'plugins.missingProfileAllowlist' : 'plugins.missingProfileProvider', name: missing[2] });
          return;
        }
        const dependency = /PLUGIN_JOB_(PROFILE_UNAVAILABLE|PIPELINE_UNAVAILABLE|TOOL_UNAVAILABLE|TOOL_AMBIGUOUS): (.+)$/.exec(String(cause));
        if (dependency) setError({key: 'plugins.jobDependency.' + dependency[1], name:dependency[2]});
        else setError(installationError(cause, 'plugins.componentError'));
      }
    }
    finally { if (mounted.current) setBusy(false); }
  };
  const retryPendingSync = async () => {
    if (busy) return;
    restoreAfterSync.current = true;
    setBusy(true);
    try {
      const needed = domains.filter(domain => usePendingLifecycleSync.getState().has(syncKey(session, domain)));
      await synchronize(session, needed);
      if (!mounted.current) return;
      setError('');
      if (details) {
        try {
          await refreshDetails(details.installation);
        } catch {
          if (mounted.current) { setDetails(null); setError('plugins.syncReloadError'); }
          return;
        }
      } else if (!await refresh('plugins.syncReloadError')) {
        return;
      }
      if (mounted.current) announce(providerNotice || t('plugins.synchronized'));
    } catch {
      if (!mounted.current) return;
      if (!details && listError) {
        setError('');
        setListError('plugins.syncFailedStale');
      } else if (error !== 'plugins.syncPendingStale') {
        setError('plugins.syncFailed');
      }
    }
    finally { if (mounted.current) setBusy(false); }
  };
  const syncAction = pendingSync && <Button ref={retryButton} disabled={busy} onClick={() => void retryPendingSync()}>{t('plugins.retrySync')}</Button>;
  const changeInstallation = async (action: 'enable' | 'disable' | 'uninstall', opener: HTMLButtonElement, decision?: {choice: 'detach' | 'remove'; versions: Awaited<ReturnType<typeof ProviderRemovalPreview>>}) => {
    if (busy || !details || error === 'plugins.syncPendingStale') return;
    setBusy(true);
    setError('');
    const { installation } = details;
    lifecycleOpener.current = opener;
    try {
      if (action === 'uninstall' && !decision) {
        const versions = await ProviderRemovalPreview(installation.id, installation.digest);
        if (!mounted.current) return;
        if (versions.length > 0) { setProviderRemoval({ versions, opener }); return; }
      }
      const accepted = decision || await confirm({
        title: t('plugins.' + action, { name: installation.name }),
        message: [t('plugins.' + action + 'Confirm'), t('plugins.origin') + ': ' + installation.origin].join('\n'),
        confirmText: t('plugins.' + action, { name: installation.name }),
        cancelText: t('common.cancel'),
      });
      if (!accepted || !mounted.current) return;
      let syncPending = false;
      try {
        await publish(session, decision ? UninstallReviewed(installation.id, installation.digest, decision.choice, decision.versions) : ChangeInstallation(installation.id, installation.digest, action), true);
      } catch (cause) {
        if (cause !== 'plugins.syncPending') throw cause;
        syncPending = true;
      }
      if (action === 'uninstall' || action === 'disable') {
        usePendingJobNotices.setState(current => current.filter(n => !sameJobSource(n,session,installation)),true);
      }
      if (action === 'uninstall') {
        usePendingProviders.setState(current => current.filter(p => p.session !== session || p.installationId !== installation.id),true);
      }
      if (!mounted.current) return;
      setItems(rows => rows === null ? null : action === 'uninstall'
        ? rows.filter(row => row.id !== installation.id)
        : rows.map(row => row.id === installation.id ? { ...row, disabled: action === 'disable' } : row));
      setDetails(null);
      if (!syncPending) announce(t('plugins.' + action + 'Done', { name: installation.name }));
      await refresh();
    } catch (cause) {
      if (!mounted.current) return;
      if (cause === 'plugins.dataRemovalCanceled') {
        requestAnimationFrame(() => { if (mounted.current && opener.isConnected) opener.focus(); });
        return;
      }
      if (cause === 'plugins.edited') {
        try {
          await refreshDetails(installation);
          if (mounted.current) setError('plugins.editedLifecycle');
        } catch {
          if (mounted.current) { setDetails(null); setError('plugins.listError'); }
        }
      } else setError('plugins.componentError');
    } finally { if (mounted.current) setBusy(false); }
  };
  const [providerChoices, setProviderChoices] = useState<{token: string; keys: string[]}>();
  const selectedProviders = providerChoices?.token === preview?.token ? providerChoices?.keys ?? [] : [];
  const replacementOptions = preview?.components?.filter(component => preview.providerReplacements?.[component.key]) ?? [];
  const chooseReplacement = async (key: string) => {
    const review = preview?.providerReplacements?.[key];
    const component = replacementOptions.find(item => item.key === key);
    if (!preview || !review || !component || busy) return;
    const token = preview.token;
    if (selectedProviders.includes(key)) {
      setProviderChoices({token, keys: selectedProviders.filter(item => item !== key)});
      announce(t('plugins.keepProviderChoice', {name: component.name}));
      return;
    }
    setBusy(true);
    try {
      const title = t('plugins.replaceProvider', {name: component.name, slug: component.slug});
      if (await confirmProviderReplacement(title, review) && mounted.current && openToken.current === token) {
        setProviderChoices({token, keys: [...selectedProviders, key]});
        announce(t('plugins.chosenProviderReplacement', {name:component.name}));
      }
    } finally {
      if (mounted.current) setBusy(false);
    }
  };
  const synchronizeSavedProvider = async (pending: PendingProvider, opener: HTMLButtonElement) => {
    if (busy) return;
    lifecycleOpener.current = opener;
    setBusy(true);
    setError('');
    try {
      await SyncSavedProvider(pending.providerId);
      usePendingProviders.setState(current => current.filter(p => p !== pending), true);
      if (mounted.current) {
        lifecycleOpener.current = componentsHeading.current;
        announce(t('plugins.synchronized'));
      }
    } catch {
      if (mounted.current) setError('plugins.syncFailed');
    } finally {
      if (mounted.current) setBusy(false);
    }
  };
  const sameRevision = Boolean(preview && preview.previousDigest === preview.digest);
  const editedServers = preview?.editedMcpServers ?? [];
  const previewDescription = editedServers.length ? 'plugins.editedUpdate'
    : preview?.affectedMcpServers?.length ? 'plugins.disconnectUpdate'
    : sameRevision ? 'plugins.current'
    : preview?.previousDigest ? 'plugins.updateNotice' : 'plugins.inactive';
  const jobChoices = sameRevision ? [] : preview?.jobChoices ?? [];
  const jobNames = preview?.components?.filter(component => jobChoices.includes(component.key)).map(component => component.name || component.key);
  const agentsForUse = preview?.components?.filter(c => c.kind === 'agent' && !c.reason) ?? [];
  const hooksForUse = preview?.components?.filter(c => c.kind === 'hook' && c.hookScript && !c.reason) ?? [];
  const offersActivation = !preview?.previousDisabled && !sameRevision && (agentsForUse.length > 0 || hooksForUse.length > 0);
  const hookWorkspace = workspace?.id && workspace.id === preview?.hookWorkspace ? workspace : undefined;
  const canActivate = !hooksForUse.length || Boolean(hookWorkspace);
  const install = async (enableJobs?: boolean, useComponents = false) => {
    if (!preview || busy || sameRevision || editedServers.length > 0 || (useComponents && !canActivate)) return;
    setError('');
    setBusy(true);
    const clearPreviousJobNotices = () => usePendingJobNotices.setState(current => current.filter(n => !sameJobSource(n,session,preview) || n.digest === preview.digest),true);
    const pendingProviders: PendingProvider[] = [];
    const installationId = preview.previousInstallationId;
    const updateProviderNotices = () => {
      if (!installationId || !selectedProviders.length || useAuthStore.getState().user?.sessionId !== session) return;
      usePendingProviders.setState(current => [
        ...current.filter(p => p.session !== session || p.installationId !== installationId || !selectedProviders.includes('providers/' + p.slug)),
        ...pendingProviders,
      ],true);
    };
    try {
      openToken.current = null;
      const choices = useComponents ? InstallReviewedForUse(preview.token, selectedProviders, preview.hookWorkspace ?? '')
        : enableJobs !== undefined ? InstallReviewedWithJobs(preview.token, selectedProviders, enableJobs) : undefined;
      const operation = choices ? choices.then(result => {
        if (useAuthStore.getState().user?.sessionId === session) {
          const notices = Object.entries(result.pending ?? {}).map(([key, reason]) => ({
            session, origin:preview.origin, plugin:preview.name, digest:preview.digest, key, reason,
            name:preview.components.find(component => component.key === key)?.name ?? key,
          }));
          usePendingJobNotices.setState(current => [...current.filter(n => !sameJobSource(n,session,preview)), ...notices],true);
        }
        if (result.syncError) throw new Error(result.syncError);
      })
        : selectedProviders.length ? InstallReviewedWithProviders(preview.token, selectedProviders) : InstallReviewed(preview.token);
      await publish(session, operation.catch(cause => {
        for (const c of replacementOptions) {
          if (installationId && c.slug && selectedProviders.includes(c.key) && String(cause).includes('PLUGIN_PROVIDER_RELOAD[' + c.slug + ']')) {
            pendingProviders.push({providerId:preview.providerReplacements![c.key].providerId, session, installationId, installationName:preview.name, slug:c.slug, label:c.name + ' (' + c.slug + ')'});
          }
        }
        throw cause;
      }));
      updateProviderNotices();
      clearPreviousJobNotices();
      if (!mounted.current) return;
      announce(t('plugins.installedNotice', { name: preview.name }));
      await refresh();
    } catch (cause) {
      const failure = String(cause);
      if (failure === 'plugins.syncPending' || failure === 'plugins.providerSyncPending') {
        updateProviderNotices();
        clearPreviousJobNotices();
      }
      if (!mounted.current) return;
      setError(pendingProviders.length && failure === 'plugins.providerSyncPending' ? '' : failure);
      if (failure === 'plugins.syncPending' || failure === 'plugins.providerSyncPending') await refresh();
    } finally {
      if (mounted.current) { restoreFocus.current = true; setBusy(false); setPreview(null); }
    }
  };
  const pageRoot = useRef<HTMLElement>(null);
  const focusPluginPanel = usePluginTabCommands(pageRoot, tabList, section);
  useGridPageLandmarks({
    pageClass: 'plugins-page',
    contentLandmark: {
      id: 'grid', label: t('landmarks.grid'),
      focus: () => {
        const previous = document.activeElement;
        if (!focusPluginPanel()) return false;
        // Sem linhas, a ação inicial pertence à barra. Permita que F6 avance
        // para a próxima região quando a pessoa já está nessa ação.
        return previous !== document.activeElement || !previous?.closest('[role="toolbar"]');
      },
      contains: () => {
        const focus = document.activeElement;
        return !!focus?.closest('.plugins-page [role="tabpanel"]') && !focus.closest('[role="toolbar"]');
      },
    },
  });
  const canInstall = () => section === 'installed' && !busy && !details && !choosingSource && !preview && !syncDialogOpen;
  const {request} = usePagePresentationCommands({
    root: pageRoot, pathname: '/plugins', allowedCommands: ['plugins.create.open'], readTarget: () => session,
    isCurrent: () => mounted.current && section === 'installed',
    canOpen: id => id === 'plugins.create.open' && canInstall(),
    open: id => {
      if (id !== 'plugins.create.open' || !canInstall()) return false;
      setChoosingSource(true);
      return true;
    },
  });
  return <section ref={pageRoot} className="plugins-page" aria-label={t('menu.plugins')}>
    <h1 className="page-toolbar__title">{t('menu.plugins')}</h1>
    <Tabs onActivate={focusPluginPanel} value={section} onValueChange={setSection}>
      <TabList listRef={tabList} ariaLabel={t('menu.plugins')}>{['installed','catalog','repositories','builder'].map(value => <Tab value={value} key={value}>{t('plugins.' + value)}</Tab>)}</TabList>
      <TabPanel value="installed">{section === 'installed' && <>
    <Toolbar ariaLabel={t('plugins.installed')} left={<h2>{t('plugins.installed')}</h2>}
      right={<><Button ref={chooseButton} onClick={() => request('plugins.create.open')} disabled={busy}>{t('plugins.choose')}</Button>
        <Button disabled={busy || !focused} onClick={() => { if (focused) void openDetails(focused); }}>{t('plugins.pluginDetails')}</Button>{!details && !preview && syncAction}
        {listError && <Button ref={reloadButton} disabled={busy} onClick={() => void reloadList()}>{t('plugins.reloadList')}</Button>}</>} />
    {items && items.length > 0 ? <DataGrid items={items} autoFocusOnMount={false} onFocusChange={row => setFocusedId(row?.id ?? '')}
      getRowActions={(row, trigger) => [{id: 'open', label: t('plugins.pluginDetails'), disabled: busy, action: () => void openDetails(row, trigger)}]} onActivate={row => void openDetails(row)} getItemId={row => row.id} label={t('plugins.installed')}
      columns={[{ key: 'name', label: t('plugins.name') }, { key: 'description', label: t('common.description') }, { key: 'version', label: t('plugins.version') }, { key: 'origin', label: t('plugins.origin') }]} />
      : items && !busy && !error && !listError && <p>{t('plugins.empty')}</p>}
      </>}</TabPanel>
      {['catalog','repositories'].map(value => <TabPanel key={value} value={value}>{section === value && <PluginRepositories onFormOpenChange={setStoreFormOpen} key={value} session={session} parentBusy={busy} catalog={value === 'catalog'} onPreview={(selection, opener) => { catalogOpener.current = opener; openToken.current = selection.token; setError(''); setPreview(selection); }} />}</TabPanel>)}
      <TabPanel value="builder">{section === 'builder' && <PluginProjects session={session} />}</TabPanel>
    </Tabs>
    {!preview && !details && error && <p>{errorText}</p>}
    {!preview && !details && jobNotice && <div><p>{jobNotice}</p>
      <Button onClick={() => { usePendingJobNotices.setState(current => current.filter(n => n.session !== session),true); focusPluginPanel(); }}>{t('plugins.dismissJobNotices')}</Button>
    </div>}
    {!preview && !details && providerNotice && <p>{providerNotice}</p>}
    {listErrorText && <p>{listErrorText}</p>}
    {details && <Modal isOpen title={details.installation.name} onClose={() => { if (oauthRequest) cancelOAuthLogin(); else setDetails(null); }} allowClose={!busy || !!oauthRequest} readingMode>
      {error && <p>{errorText}</p>}
      {oauthRequest && <Button ref={cancelOAuthButton} onClick={cancelOAuthLogin}>{t('plugins.cancelMcpSignIn')}</Button>}
      {syncAction}
      <p>{t('plugins.origin')}: {details.installation.origin}</p>
      {details.installation.disabled && <p>{t('plugins.disabledNotice')}</p>}
      <Button ref={detailsAction} disabled={busy || error === 'plugins.syncPendingStale'} onClick={event => void changeInstallation(details.installation.disabled ? 'enable' : 'disable', event.currentTarget)}>
        {t(details.installation.disabled ? 'plugins.enable' : 'plugins.disable', { name: details.installation.name })}
      </Button>
      <Button disabled={busy || error === 'plugins.syncPendingStale'} onClick={event => void changeInstallation('uninstall', event.currentTarget)}>{t('plugins.uninstall', { name: details.installation.name })}</Button>
      {createdList && <p>{t('plugins.createdList', { name: createdList })}</p>}
      {providerNotice && <p>{providerNotice}</p>}
      {visibleProviders.map(p => <Button key={p.providerId} disabled={busy} onClick={event => void synchronizeSavedProvider(p, event.currentTarget)}>
        {t('plugins.syncProvider', {name:p.label})}
      </Button>)}
      {details.components.some(c => c.kind === 'contextRule' && !c.reason) && <Link state={{focusSettingsContent:true}} onClick={() => setDetails(null)} to={'/settings/context-rules?plugin='+encodeURIComponent(details.installation.id)}>{t('contextRules.viewPlugin')}</Link>}
      <h2 ref={componentsHeading} tabIndex={-1}>{t('plugins.components')}</h2>
      {details.components.length === 0 ? <p>{t('plugins.noComponents')}</p> : <ul>{details.components.map(component => <li key={component.key}>
        <strong>{component.name}</strong> · {t(componentLabel(component.kind))}{component.hookScript && <code>{component.hookScript}</code>}<ComponentConsumers component={component} /><ProviderChangedFields component={component} /><MCPConflictDetails component={component} /><MCPSource component={component} /><AgentDefinition component={component} /><JobRequirements component={component} />
        {component.editedServer && <p>{t('plugins.editedServer', { name: component.editedServer })}</p>}
        {component.retainsSkillSelection && <p>{t('plugins.retainsSkillSelection')}</p>}{component.pendingSkill && <p>{t('plugins.pendingProfileSkill',{name:component.pendingSkill})}</p>}{component.pendingProvider && <p>{t('plugins.pendingProfileProvider',{name:component.pendingProvider})}</p>}{component.missingAllowlist && <p>{t('plugins.missingProfileAllowlist',{name:component.missingAllowlist})}</p>}{component.missingProvider && <p>{t('plugins.missingProfileProvider',{name:component.missingProvider})}</p>}{component.profileDefinition && <details><summary>{t('plugins.profileSettings')}</summary><pre>{component.profileDefinition}</pre></details>}{(component.kind === 'mcp' || component.kind === 'provider') && <p>{connectionLabel(component,t('plugins.destinationSignIn'))}</p>}
        {component.kind === 'skill' && component.requestsShell && <p>{t('plugins.commandPolicy')}</p>}
        {component.kind === 'hook' && component.hookScript && !component.reason ?
          <Button disabled={busy || details.installation.disabled || !workspace} onClick={() => workspace && setHookDecision({component,installation:details.installation,workspaceId:workspace.id,workspaceName:workspace.name})}>{t('plugins.hookPermission')}</Button>
          : component.kind === 'provider' && component.canTransferProvider ?
          <><p>{t('plugins.providerInUse')}</p><Button disabled={busy || details.installation.disabled || error === 'plugins.syncPendingStale'} onClick={event => {
            lifecycleOpener.current = event.currentTarget;
            void changeComponent(component);
          }}>{t('plugins.transferProvider', {name:component.name, slug:component.slug})}</Button></>
          : component.kind === 'provider' && component.reason === 'providerAlreadyAvailable' ?
          <><p>{t('plugins.providerAlreadyAvailable')}</p><Button disabled={busy || details.installation.disabled || !component.providerRevision} onClick={() => void changeComponent(component)}>{t('plugins.reuseProvider',{name:component.name})}</Button></>
          : component.kind === 'provider' && (!component.reason || (component.active && providerDifference(component.reason))) ?
          <>{component.active && <p>{t(providerDifference(component.reason) ?? 'plugins.providerRegistered', { name: component.name })}</p>}
            {!visibleProviders.some(p => p.slug === component.slug) && <Button disabled={busy || details.installation.disabled || error === 'plugins.syncPendingStale'} onClick={() => void changeComponent(component)}>{t(component.active ? 'plugins.syncProvider' : 'plugins.registerProvider', { name: component.name })}</Button>}
            {component.active && ['providerLocalChanged', 'providerBothChanged', 'providerPackageChanged'].includes(component.reason ?? '') &&
              <Button disabled={busy || details.installation.disabled || error === 'plugins.syncPendingStale'} onClick={event => {
                lifecycleOpener.current = event.currentTarget;
                void changeComponent(component, false, true);
              }}>{t('plugins.replaceProvider', {name: component.name, slug: component.slug})}</Button>}</>
          : component.kind === 'job' && !component.reason ?
          (component.active && component.slug ?
            <><Link to="/jobs" onClick={() => useNavigationStore.getState().requestResourceEdit('jobs', component.slug!)}>{t('plugins.editJob', {name:component.name})}</Link>
              {component.sharedJobId && <Button disabled={busy} onClick={async event => {
                const opener = event.currentTarget;
                const jobID = component.sharedJobId;
                if (!jobID) return;
                const installation = details.installation;
                const allow = !component.jobContinuationAuthorized;
                const title = t(allow ? 'plugins.allowJobContinuation' : 'plugins.revokeJobContinuation', {name: component.name});
                if (!await confirm({title, message:t('plugins.jobContinuationExplanation'), confirmText:title, cancelText:t('common.cancel')}) || !mounted.current) return;
                lifecycleOpener.current = opener;
                preserveNavigationAfterCreate.current = true;
                setBusy(true);
                try {
                  await SetJobContinuation(installation.id, installation.digest, component.key, jobID, allow);
                  await refreshDetails(installation);
                } catch (cause) {
                  if (mounted.current) setError(installationError(cause, 'plugins.componentError'));
                } finally { if (mounted.current) setBusy(false); }
              }}>{t(component.jobContinuationAuthorized ? 'plugins.revokeJobContinuation' : 'plugins.allowJobContinuation', {name:component.name})}</Button>}
            </> :
            <Button disabled={busy || details.installation.disabled || error === 'plugins.syncPendingStale'} onClick={() => void changeComponent(component)}>{t('plugins.prepareJob', {name:component.name})}</Button>)
          : component.kind === 'tasklistTemplate' && (!component.reason || component.reason === 'templateAlreadyAvailable') ?
          <Button disabled={busy || details.installation.disabled || error === 'plugins.syncPendingStale'} onClick={event => { preserveNavigationAfterCreate.current = true; lifecycleOpener.current = event.currentTarget; void changeComponent(component); }}>{t('plugins.createList', { name: component.name })}</Button>
          : component.active && (component.kind === 'agent' && component.reason || component.kind === 'skill' && component.reason === 'localSkillUnavailable') ?
          <><p>{t(componentRequirement(component) ?? 'plugins.unavailable', {path:component.entry})}</p><Button disabled={busy || details.installation.disabled || error === 'plugins.syncPendingStale'} onClick={event => {
            lifecycleOpener.current = event.currentTarget;
            void changeComponent(component);
          }}>{t('plugins.deactivate',{name:component.name})}</Button></>
          : component.kind === 'profile' && component.reason === 'profileAlreadyAvailable' ?
          <><p>{t('plugins.profileAlreadyAvailable')}</p><Button disabled={busy || details.installation.disabled || !component.profileReuseToken || !!(component.pendingSkill || component.pendingProvider || component.missingProvider || component.missingAllowlist)} onClick={() => void changeComponent(component)}>{t('plugins.reuseProfile',{name:component.name})}</Button></>
          : component.kind === 'skill' && (component.reason === 'skillAlreadyAvailable' || component.reason === 'nativeSkillAvailable') ?
          <><p>{t(component.reason === 'nativeSkillAvailable' ? 'plugins.nativeSkillAvailable' : 'plugins.skillAlreadyAvailable')}</p><Button disabled={busy || details.installation.disabled || !component.skillReuseToken} onClick={() => void changeComponent(component)}>{t('plugins.reuseSkill',{name:component.name})}</Button></>
          : (component.kind === 'profile' || component.kind === 'skill'  || component.kind === 'agent') && !component.reason ? <>
          {component.kind === 'profile' && component.canCreateChatGPT && component.missingProvider && !details.components.some(c => c.kind === 'provider' && c.slug === component.missingProvider) &&
            <Button disabled={busy || details.installation.disabled || error === 'plugins.syncPendingStale'} onClick={() => setChatGPTSlug(component.missingProvider!)}>{t('plugins.createProfileChatGPT', { name: component.missingProvider })}</Button>}
          {component.active && component.kind === 'agent' && <code>{component.slug}</code>}
          {component.active && component.kind === 'skill' && <code> /{component.slug}</code>}
          <Button disabled={busy || details.installation.disabled || (!component.active && !!(component.pendingSkill || component.pendingProvider || component.missingProvider || component.missingAllowlist)) || error === 'plugins.syncPendingStale'} onClick={() => void changeComponent(component)}>{t(component.active ? 'plugins.deactivate' : 'plugins.activate', { name: component.name })}</Button>
        </> : component.kind === 'mcp' && component.reason === 'mcpAlreadyAvailable' ?
          <><p>{t('plugins.mcpAlreadyAvailable')}</p><Button disabled={busy || details.installation.disabled || !component.mcpRevision} onClick={() => void changeComponent(component)}>{t('plugins.reuseMcp',{name:component.name})}</Button></>
          : component.kind === 'mcp' && component.reason === 'mcpConflict' && (component.mcpTransportReview || component.mcpOAuthReview) ?
            <Button disabled={busy || details.installation.disabled || error === 'plugins.syncPendingStale'} onClick={event => { lifecycleOpener.current = event.currentTarget; void changeComponent(component); }}>{t(component.mcpOAuthReview ? 'plugins.replaceMcpOAuth' : 'plugins.replaceMcpTransport',{name:component.mcpExistingSlug})}</Button>
          : component.kind === 'mcp' && !component.reason ? <>
          <Button disabled={busy || details.installation.disabled || error === 'plugins.syncPendingStale'} onClick={() => void changeComponent(component)}>{t(component.active ? (component.preserveServer ? 'plugins.unlinkServer' : 'plugins.removeServer') : 'plugins.registerServer', { name: component.name })}</Button>
          {component.active && !component.preserveServer && component.transport !== 'stdio' && <Button disabled={busy || error === 'plugins.syncPendingStale'} onClick={() => void changeComponent(component, true)}>{t('plugins.keepServer', { name: component.name })}</Button>}
        </> : <p>{t(componentRequirement(component) ?? 'plugins.unavailable', { path: component.entry })}</p>}
      </li>)}</ul>}
    </Modal>}
    {hookDecision && <DecisionDialog isOpen title={t('plugins.hookPermission')}
      description={hookConsentDescription(t, hookDecision.component, hookDecision.installation, hookDecision.workspaceName)}
      actions={[{id:'workspace',label:t('plugins.hookHere'),primary:true}, {id:'global',label:t('plugins.hookGlobal')}, {id:'denyWorkspace',label:t('plugins.hookDenyHere')}, {id:'cancel',label:t('common.cancel')}]}
      onCancel={() => setHookDecision(null)} onAction={async choice => {
        const decision = hookDecision;
        setHookDecision(null);
        if (choice === 'cancel') return;
        setError('');
        setBusy(true);
        try {
          await DecideToolHook(decision.installation.id, decision.installation.digest, decision.component.key, decision.component.hookGeneration!, session, decision.workspaceId, choice);
          if (mounted.current) announce(t('plugins.hookSaved'));
        } catch {
          if (mounted.current) setError('plugins.hookSaveFailed');
        } finally { if (mounted.current) setBusy(false); }
      }} />}
    {choosingSource && <DecisionDialog isOpen title={t('plugins.choose')} description={t('plugins.sourcePrompt')}
      actions={[{id:'folder', label:t('plugins.folderSource'), primary:true}, {id:'zip',label:t('plugins.zipSource')}, {id:'cancel', label:t('common.cancel')}]}
      onAction={id => { if (id === 'cancel') cancelSource(); else void inspect(id === 'zip'); }}
      onCancel={cancelSource} />}
    {syncDialogOpen && <DecisionDialog isOpen
      title={t('plugins.syncQuestion')} description={[providerNotice,t('plugins.syncPrompt')].filter(Boolean).join(' ')}
      actions={[{id:'retry', label:t('plugins.syncNow'), primary:true}, {id:'later', label:t('plugins.syncLater')}]}
      onAction={id => { acknowledgePending(); if (id === 'retry') void retryPendingSync(); }}
      onCancel={acknowledgePending} />}
    {chatGPTSlug && details && <Modal isOpen title={t('chatgpt.title')} allowClose={!chatGPTCloseBlocked}
      onClose={() => void closeChatGPT()}>
      <ChatGPTConnection profileSlug={chatGPTSlug} onCloseBlockedChange={setChatGPTCloseBlocked}
        onClose={() => void closeChatGPT()} />
    </Modal>}
    {providerRemoval && details && <DecisionDialog isOpen
      title={t('plugins.uninstall', {name: details.installation.name})}
      description={[t('plugins.uninstallConfirm'), t('plugins.origin') + ': ' + details.installation.origin, ...[...providerRemoval.versions].sort((a,b) => a.slug.localeCompare(b.slug)).map(({slug,item}) => {
        const consumers = consumerNames(item, t('plugins.providerACPConversations'), t('plugins.inheritedModelConversations'));
        return t(item.preserve ? (consumers.length ? 'plugins.providerUsedBy' : 'plugins.providerKept') : 'plugins.providerExclusive', {name:slug, consumers:consumers.join(', ')});
      })].join('\n')}
      actions={[
        {id:'detach', label:t('plugins.detachProviders'), primary:true},
        {id:'remove', label:t('plugins.removeProviders'), disabled: providerRemoval.versions.every(({item}) => item.preserve)},
        {id:'cancel', label:t('common.cancel')},
      ]}
      onCancel={() => setProviderRemoval(null)}
      onAction={choice => {
        setProviderRemoval(null);
        if (choice === 'detach' || choice === 'remove') void changeInstallation('uninstall', providerRemoval.opener, {choice, versions:providerRemoval.versions});
      }} />}
    {preview?.repository && <DecisionDialog isOpen title={t('plugins.storeDetected')} description={[t('plugins.storeDetectedPrompt',{name:preview.name,origin:preview.origin}),error && errorText].filter(Boolean).join('\n')}
      allowClose={!busy} actions={[{id:'add',label:t('plugins.addRepo'),primary:true,disabled:busy},{id:'cancel',label:t('common.cancel'),disabled:busy}]}
      onCancel={() => void discard()} onAction={async id => {
        if (id !== 'add') { await discard(); return; }
        setBusy(true);
        openToken.current = null;
        try {
          await trackRepositoryWrite(session,AddReviewedRepository(preview.token).then(() => true));
          if (mounted.current) { announce(t('plugins.repoUpdated')); setSection('repositories'); }
        } catch (cause) { if (mounted.current) setError(repositoryError(cause,'plugins.repositoryReadError')); }
        finally { if (mounted.current) { restoreFocus.current = true; setPreview(null); setBusy(false); } }
      }} />}
    {preview && !preview.repository && <DecisionDialog isOpen title={t('plugins.preview', { name: preview.name })}
      description={[!((jobChoices.length || offersActivation) && previewDescription === 'plugins.inactive') && t(previewDescription), preview.previousDigest && !sameRevision && t('plugins.preserveJobNotice'), jobChoices.length > 0 && t('plugins.jobsInstallQuestion', { names: jobNames?.join(', ') }), offersActivation && agentsForUse.length > 0 && t('plugins.useAgents', {names: agentsForUse.map(c => c.name).join(', ')}), offersActivation && hooksForUse.length > 0 && (hookWorkspace ? t('plugins.useHooks', {name: hookWorkspace.name, names: hooksForUse.map(c => c.name).join(', ')}) : t('plugins.useNeedsWorkspace'))].filter(Boolean).join(' ')} allowClose={!busy} size="lg"
      body={replacementOptions.length ? <div>{replacementOptions.map(c =>
        <Button key={c.key} disabled={busy || editedServers.length > 0} onClick={() => void chooseReplacement(c.key)}>
          {t(selectedProviders.includes(c.key) ? 'plugins.undoProviderChoice' : 'plugins.reviewProviderChoice',{name:c.name, slug:c.slug})}
        </Button>
      )}</div> : undefined}
      actions={[
        { id: 'install', label: t(offersActivation ? 'plugins.installForUse' : jobChoices.length ? 'plugins.applyEnableJobs' : preview.previousDigest ? 'plugins.update' : 'plugins.install'), primary: true, polarity: 'affirmative', disabled: busy || sameRevision || editedServers.length > 0 || (offersActivation && !canActivate) },
        ...(offersActivation && jobChoices.length ? [{ id: 'jobs-only', label: t('plugins.onlyEnableJobs'), disabled: busy || editedServers.length > 0 }] : []),
        ...(jobChoices.length || offersActivation ? [{ id:'install-paused', label:t(offersActivation ? 'plugins.onlyInstall' : 'plugins.applyPausedJobs'), disabled:busy || sameRevision || editedServers.length > 0 }] : []),
        { id: 'cancel', label: t('common.cancel'), disabled: busy },
      ]}
      onAction={id => { if (id === 'install') void install(jobChoices.length ? true : undefined, offersActivation); else if (id === 'jobs-only') void install(true); else if (id === 'install-paused') void install(jobChoices.length ? false : undefined); else void discard(); }}
      onCancel={() => void discard()}
      readingRegions={[{ id: 'package', label: t('plugins.preview', { name: preview.name }), content: <>
      {error && <p>{errorText}</p>}
      <dl>
        <dt>{t('plugins.origin')}</dt><dd>{preview.origin}</dd>
        {preview.description && <><dt>{t('common.description')}</dt><dd>{preview.description}</dd></>}
        {preview.version && <><dt>{t('plugins.version')}</dt><dd>{preview.version}</dd></>}
        {preview.previousDigest && <><dt>{t('plugins.previous')}</dt><dd>{preview.previousDigest}</dd></>}
        {preview.authentication && <><dt>{t('plugins.authentication')}</dt><dd>{preview.authentication}</dd></>}
        <dt>SHA-256</dt><dd>{preview.digest}</dd>
      </dl>
      {(preview.components ?? []).length > 0 && <ul aria-label={t('plugins.components')}>{preview.components.map(component => <li key={component.key}>{component.name} · {t(componentLabel(component.kind))}{component.hookScript && <code>{component.hookScript}</code>}{component.kind === 'hook' && component.hookScript && !component.reason && hookWorkspace && <p>{hookConsentDescription(t, component, preview, hookWorkspace.name)}</p>}<ComponentConsumers component={component} /><ProviderChangedFields component={component} /><MCPConflictDetails component={component} /><MCPSource component={component} /><AgentDefinition component={component} /><JobRequirements component={component} />{component.requestsShell && <span> · {t('plugins.commandPolicy')}</span>}{component.retainsSkillSelection && <p>{t('plugins.retainsSkillSelection')}</p>}{component.pendingSkill && <p>{t('plugins.pendingProfileSkill',{name:component.pendingSkill})}</p>}{component.pendingProvider && <p>{t('plugins.pendingProfileProvider',{name:component.pendingProvider})}</p>}{component.missingAllowlist && <p>{t('plugins.missingProfileAllowlist',{name:component.missingAllowlist})}</p>}{component.missingProvider && <p>{t('plugins.missingProfileProvider',{name:component.missingProvider})}</p>}{component.profileDefinition && <details><summary>{t('plugins.profileSettings')}</summary><pre>{component.profileDefinition}</pre></details>}{(component.kind === 'mcp' || component.kind === 'provider') && <p>{connectionLabel(component,t('plugins.destinationSignIn'))}</p>}{componentRequirement(component) && <p>{t(componentRequirement(component)!, { path: component.entry })}</p>}</li>)}</ul>}
      {(preview.diagnostics ?? []).length > 0 && <details>
        <summary>{t('plugins.warnings', { count: preview.diagnostics.length })}</summary>
        <ul>{preview.diagnostics.map(warning => {
          const prefix = 'unknown manifest field: ';
          const message = warning.startsWith(prefix)
            ? t('plugins.unknownField', { field: warning.slice(prefix.length) })
            : warning === 'invalid extensions object' ? t('plugins.invalidExtensions')
            : warning === 'invalid agents declaration' ? t('plugins.invalidAgentPaths') : t('plugins.unsupportedMetadata');
          return <li key={warning}>{message}</li>;
        })}</ul>
      </details>}
      <details><summary>{t('plugins.files', { count: preview.files.length })}</summary><ul>{preview.files.map(path => <li key={path}>{path}</li>)}</ul></details>
      </> }, ...(preview.affectedMcpServers?.length ? [{
        id: 'affected-mcp', label: t('plugins.affectedServers'), content: <>
          <p>{t('plugins.affectedServersNotice')}</p>
          <ul>{preview.affectedMcpServers.map(name => <li key={name}>{name}</li>)}</ul>
        </>,
      }] : []), ...(editedServers.length ? [{
        id: 'edited-mcp', label: t('plugins.editedServers'), content: <>
          <p>{t('plugins.editedServersNotice')}</p>
          <ul>{editedServers.map(name => <li key={name}>{name}</li>)}</ul>
        </>,
      }] : [])]} />}
  </section>;
}
