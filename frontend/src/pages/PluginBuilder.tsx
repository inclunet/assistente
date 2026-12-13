import { flushSync } from 'react-dom';
import { useLoadedPluginGrid, usePluginTabCommands } from './usePluginTabCommands';
import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  BuilderProviders, BuilderMCPServers, ChooseBuilderMCPDistribution,
  BuilderJobs, BuilderRules, BuilderSourceComponents,
  BuilderProfileNames,
  BuilderSkillNames,
  PreviewBuilder,
  SaveBuilder,
} from '@wailsjs/go/wailsapi/Plugins';
import { GetProfiles } from '@wailsjs/go/wailsapi/Profiles';
import { GetSelectableSkills } from '@wailsjs/go/wailsapi/Skills';
import { GetAllTaskLists } from '@wailsjs/go/wailsapi/Tasklist';
import { plugins, type database, type wailsapi } from '@wailsjs/go/models';
import { useAnnouncer } from '../hooks/useAnnouncer';
import { DocumentReadingRegion, DocumentReadingRegionGroup } from '../components/ui/DocumentReadingRegion';
import { Modal } from '../components/ui/Modal';
import { DataGrid } from '../components/ui/DataGrid';
import { Button } from '../components/ui/Button';
import { ResourceSelectionContent, resourceSelectionColumn } from '../components/profiles/ResourceSelectionSection';
import { Checkbox } from '../components/ui/Checkbox';
import { DialogActions } from '../components/ui/DialogActions';
import { Tabs, Tab, TabList, TabPanel } from '../components/ui/tabs/Tabs';
import { Input } from '../components/ui/Input';

interface ResourceOption { descriptionInLabel?: boolean; entry?: string; scope?: string; requiresAuthentication?: boolean; localMCP?: boolean; id: string; label: string; description?: string; unavailableReason?: string }

function sourceRows(catalog: plugins.BuilderSourceCatalog): ResourceOption[] {
  return (catalog.options ?? []).map(item => ({
    id: item.slug, label: item.name, entry: item.entry, description: item.description, scope: item.type, unavailableReason: item.unavailableReason,
  }));
}

interface EditorProps {
  forExport?: boolean;
  initial?: plugins.BuilderRequest;
  project?: plugins.BuilderProject;
  saveProject: (request: plugins.BuilderRequest) => Promise<void>;
  onProjectChanged?: () => void;
  onCancel: () => void;
  onDirty: () => void;
  onBusy: (busy: boolean) => void;
}
export default function PluginBuilder({
  initial,
  project,
  forExport = false,
  saveProject,
  onProjectChanged,
  onCancel,
  onDirty,
  onBusy,
}: EditorProps) {
  const [tab, setTab] = useState(forExport ? 'contents' : 'general');
  const formRoot = useRef<HTMLFormElement>(null);
  const tabList = useRef<HTMLDivElement>(null);
  const focusPluginPanel = usePluginTabCommands(formRoot, tabList, tab, true);
  const needsPreview = useRef(true);
  const [readingFile, setReadingFile] = useState('');
  const fileOpener = useRef<HTMLElement | null>(null);
  const openFile = (file: string, opener = document.activeElement) => {
    fileOpener.current = opener instanceof HTMLElement ? opener : null;
    setReadingFile(file);
  };
  const closeFile = () => {
    const opener = fileOpener.current;
    setReadingFile('');
    requestAnimationFrame(() => { if (opener?.isConnected && document.activeElement === document.body) opener.focus(); });
  };
  const { t } = useTranslation();
  const { announce } = useAnnouncer();
  const [lists, setLists] = useState<database.TaskList[]>([]);
  const [providerOptions, setProviderOptions] = useState<ResourceOption[]>([]);
  const [providerSelection, setProviderSelection] = useState<string[]>(initial?.providers ?? []);
  const [mcpOptions, setMCPOptions] = useState<ResourceOption[]>([]);
  const [mcpSelection, setMCPSelection] = useState<string[]>(initial?.mcpServers ?? []);
  const [distributionTokens, setDistributionTokens] = useState<Record<string,string>>({});
  const [focusDistribution, setFocusDistribution] = useState('');
  const distributionButtons = useRef(new Map<string,HTMLButtonElement>());
  const [sourceOptions, setSourceOptions] = useState<ResourceOption[]>([]);
  const [sourceSelection, setSourceSelection] = useState<string[]>(initial?.sourceComponents ?? []);
  const [jobOptions, setJobOptions] = useState<ResourceOption[]>([]);
  const [jobSelection, setJobSelection] = useState<string[]>(initial?.jobs ?? []);
  const [profileOptions, setProfileOptions] = useState<ResourceOption[]>([]);
  const [profileSelection, setProfileSelection] = useState<string[]>(initial?.profiles ?? []);
  const [ruleOptions, setRuleOptions] = useState<ResourceOption[]>([]);
  const [ruleNames, setRuleNames] = useState<Record<string,string>>(initial?.contextRules ?? {});
  const [skillOptions, setSkillOptions] = useState<ResourceOption[]>([]);
  const [skillSelection, setSkillSelection] = useState<string[]>(initial?.skills ?? []);
  const [name, setName] = useState(initial?.name ?? '');
  const [description, setDescription] = useState(initial?.description ?? '');
  const [version, setVersion] = useState(initial?.version ?? '');
  const [selected, setSelected] = useState<Record<string, plugins.BuilderTaskList>>(() =>
    Object.fromEntries((initial?.tasklists ?? []).map((item) => [item.id, item]))
  );
  const [preview, setPreview] = useState<wailsapi.BuilderPreview | null>(null);
  const [failedResource, setFailedResource] = useState('');
  const [otherSourcesIncomplete, setOtherSourcesIncomplete] = useState(false);
  const [sourceComponentsIncomplete, setSourceComponentsIncomplete] = useState(false);
  const sourcesIncomplete = otherSourcesIncomplete || sourceComponentsIncomplete;
  const [status, setStatus] = useState('');
  const [publishing, setPublishing] = useState(false);
  const [loadingSources, setLoadingSources] = useState(true);
  useLoadedPluginGrid(formRoot, loadingSources, true);
  const busy = publishing || loadingSources;
  const mounted = useRef(false);
  useEffect(() => {
    mounted.current = true;
    void Promise.allSettled([
      GetAllTaskLists(),
      BuilderSkillNames(),
      BuilderProfileNames(),
      BuilderJobs(),
      BuilderProviders(), BuilderMCPServers(),
      Promise.resolve().then(GetSelectableSkills),
      Promise.resolve().then(GetProfiles),
      BuilderRules(), BuilderSourceComponents(),
    ]).then(([items, names, profileList, jobList, providerList, mcpList, skillDetails, profileDetails, ruleList, sourceList]) => {
      if (!mounted.current) return;
      if (items.status === 'fulfilled') setLists(items.value ?? []);
      if (profileList.status === 'fulfilled') {
        const bySlug = new Map((profileDetails.status === 'fulfilled' ? profileDetails.value ?? [] : []).map(item => [item.slug, item]));
        setProfileOptions((profileList.value.names ?? []).map(id => ({
          id, label: bySlug.get(id)?.name || id, description: bySlug.get(id)?.description,
        })));
      }
      if (sourceList.status === 'fulfilled') setSourceOptions(sourceRows(sourceList.value));
      if (ruleList.status === 'fulfilled') setRuleOptions((ruleList.value ?? []).map(rule => ({id: rule.slug, label: rule.name, description: rule.description, scope: rule.type})));
      if (names.status === 'fulfilled') {
        const bySlug = new Map((skillDetails.status === 'fulfilled' ? skillDetails.value ?? [] : []).map(item => [item.slug, item]));
        setSkillOptions((names.value.names ?? []).map(id => ({
          id, label: bySlug.get(id)?.displayName || bySlug.get(id)?.name || id, description: bySlug.get(id)?.description,
        })));
      }
      if (mcpList.status === 'fulfilled') setMCPOptions((mcpList.value ?? []).map(item => ({
        id: item.slug, label: item.name || item.slug, description: item.description, requiresAuthentication: item.type === 'basic' || item.type === 'bearer' || item.type === 'oauth2_pkce', unavailableReason: item.unavailableReason, localMCP: item.type === 'stdio',
      })));
      if (jobList.status === 'fulfilled') setJobOptions((jobList.value ?? []).map(item => ({
        id: item.slug, label: item.name || item.slug, description: item.description,
      })));
      if (providerList.status === 'fulfilled') setProviderOptions((providerList.value ?? []).map(item => ({
        id: item.slug, label: item.name || item.slug, description: item.type,
      })));
      setLoadingSources(false);
      setSourceComponentsIncomplete(sourceList.status === 'rejected' || sourceList.value.partial);
      setOtherSourcesIncomplete(
        ruleList.status === 'rejected' || skillDetails.status === 'rejected' || profileDetails.status === 'rejected' ||
          providerList.status === 'rejected' || mcpList.status === 'rejected' ||
          jobList.status === 'rejected' ||
          profileList.status === 'rejected' ||
          profileList.value.partial ||
          items.status === 'rejected' ||
          names.status === 'rejected' ||
          names.value.partial
      );
    });
    return () => {
      mounted.current = false;
    };
  }, []);
  useEffect(() => {
    if (sourcesIncomplete) announce(t('plugins.builderSourcesError'));
  }, [sourcesIncomplete, announce, t]);
  useEffect(() => {
    if (status) announce(t(status, { name: failedResource }));
  }, [status, failedResource, t, announce]);

  const invalidate = () => {
    onDirty();
    needsPreview.current = true;
    setPreview(null);
    setStatus('');
  };
  const change = (id: string, item?: plugins.BuilderTaskList) => {
    invalidate();
    setSelected((previous) => {
      const next = { ...previous };
      if (item) next[id] = item;
      else delete next[id];
      return next;
    });
  };
  useEffect(() => {
    if (focusDistribution && !busy && tab === 'builderMCP') {
      distributionButtons.current.get(focusDistribution)?.focus();
      setFocusDistribution('');
    }
  }, [focusDistribution, busy, tab]);
  const run = async (action: 'save' | 'preview' | 'export') => {
    if (busy) return;
    const missing = mcpOptions.find(o => o.localMCP && mcpSelection.includes(o.id) && !distributionTokens[o.id]);
    if (action !== 'save' && missing) {
      setFocusDistribution(missing.id);
      setTab('builderMCP');
      setStatus('plugins.distributionRequired');
      return;
    }
    setPublishing(true);
    onBusy(true);
    setStatus('');
    const request = new plugins.BuilderRequest({
      name,
      version,
      description,
      providers: providerSelection,
      mcpServers: mcpSelection,
      mcpDistributionTokens: action === 'save' ? undefined : distributionTokens,
      jobs: jobSelection,
      skills: skillSelection,
      contextRules: ruleNames,
      sourceComponents: sourceSelection,
      profiles: profileSelection,
      tasklists: Object.values(selected),
    });
    try {
      if (action === 'save') {
        await saveProject(request);
      } else if (action === 'export') {
        if (!preview) return;
        const saved = await SaveBuilder(new plugins.BuilderProject({id: project?.id ?? '', revision: project?.revision ?? 0, selection: request}), preview.digest);
        if (mounted.current && saved) setStatus('plugins.builderSaved');
      } else {
        const next = await PreviewBuilder(request);
        if (mounted.current) {
          setPreview(next);
          setStatus('plugins.builderReady');
        }
      }
    } catch (cause) {
      if (!mounted.current) return;
      const message = String(cause);
      if (action === 'save') {
        setStatus(
          message.includes('PLUGIN_PROJECT_CHANGED')
            ? 'plugins.projectChanged'
            : 'plugins.projectSaveError'
        );
      } else if (message.includes('PLUGIN_PROJECT_CHANGED')) {
        onProjectChanged?.();
        setPreview(null);
        setStatus('plugins.projectChanged');
      } else if (message.includes('PLUGIN_BUILDER_DESTINATION')) {
        setStatus('plugins.builderDestination');
      } else {
        setPreview(null);
        if (message.includes('PLUGIN_BUILDER_SELECTION')) setStatus('plugins.builderSelectionError');
        else if (message.includes('PLUGIN_BUILDER_SOURCE_UNAVAILABLE:')) {
          try {
            const catalog = await BuilderSourceComponents();
            if (!mounted.current) return;
            setSourceOptions(sourceRows(catalog));
            setSourceComponentsIncomplete(catalog.partial);
          } catch {
            if (!mounted.current) return;
            setSourceComponentsIncomplete(true);
          }
          const ref = sourceSelection.find(value => message.endsWith(':' + value));
          setFailedResource(sourceOptions.find(option => option.id === ref)?.label || ref?.split('/').slice(2).join('/') || '');
          setStatus('plugins.builderSourceChanged');
        } else if (message.includes('PLUGIN_BUILDER_RULE_UNAVAILABLE:')) {
          const id = Object.keys(ruleNames).find(key => message.endsWith(':' + key));
          setFailedResource(id ? ruleNames[id] : '');
          setStatus('plugins.builderRuleUnavailable');
        } else if (message.includes('PLUGIN_BUILDER_NAME')) setStatus('plugins.invalidPackageName');
        else if (message.includes('PLUGIN_BUILDER_DISTRIBUTION:')) {
          setFocusDistribution(mcpSelection.find(id => message.endsWith(':' + id)) ?? '');
          setTab(current => current === 'contents' ? 'builderMCP' : current);
          setStatus('plugins.distributionRequired');
        } else if (message.includes('PLUGIN_BUILDER_MCP_UNAVAILABLE:')) {
          setFailedResource(mcpSelection.find(id => message.endsWith(':' + id)) ?? '');
          setStatus('plugins.builderMCPUnavailable');
        } else if (message.includes('PLUGIN_BUILDER_CHANGED')) setStatus('plugins.builderChanged');
        else if (message.includes('PLUGIN_BUILDER_KEY')) setStatus('plugins.builderInvalidKey');
        else if (message.includes('PLUGIN_BUILDER_PROVIDER_UNAVAILABLE:')) {
          setFailedResource(/PLUGIN_BUILDER_PROVIDER_UNAVAILABLE:\s*([a-z0-9-]+)/.exec(message)?.[1] ?? '');
          setStatus('plugins.builderProviderError');
        } else if (message.includes('PLUGIN_BUILDER_PROFILE_UNAVAILABLE:')) {
          setFailedResource(
            /PLUGIN_BUILDER_PROFILE_UNAVAILABLE:([a-z0-9-]+)/.exec(message)?.[1] ?? ''
          );
          setStatus('plugins.builderNamedProfileError');
        } else if (message.includes('PLUGIN_BUILDER_SKILL_UNAVAILABLE')) {
          const key = /PLUGIN_BUILDER_SKILL_UNAVAILABLE:([a-z0-9-]+)/.exec(message)?.[1];
          setFailedResource(key ?? '');
          setStatus(key ? 'plugins.builderNamedSkillError' : 'plugins.builderSkillError');
        } else if (message.includes('PLUGIN_BUILDER_JOB_PROFILE_REQUIRED:')) {
          setFailedResource(/PLUGIN_BUILDER_JOB_PROFILE_REQUIRED:([a-z0-9-]+)/.exec(message)?.[1] ?? '');
          setStatus('plugins.builderJobProfileRequired');
        } else if (message.includes('PLUGIN_BUILDER_JOB_UNAVAILABLE:')) {
          setFailedResource(
            jobSelection.find((key) =>
              message.endsWith('PLUGIN_BUILDER_JOB_UNAVAILABLE: ' + key)
            ) ?? ''
          );
          setStatus('plugins.builderJobError');
        } else setStatus('plugins.builderError');
      }
    } finally {
      if (mounted.current) {
        setPublishing(false);
        onBusy(false);
      }
    }
  };
  const count =
    Object.keys(selected).length +
    sourceSelection.length + Object.keys(ruleNames).length + skillSelection.length +
    profileSelection.length +
    mcpSelection.length + providerSelection.length +
    jobSelection.length;
  const pendingExport = useRef(forExport);
  useEffect(() => {
    if (tab !== 'contents' || busy) return;
    if (pendingExport.current && !count) {
      pendingExport.current = false;
      setTab('builderMCP');
      setStatus('plugins.builderSelectionError');
      return;
    }
    pendingExport.current = false;
    if (!needsPreview.current || !name.trim() || !count) return;
    needsPreview.current = false;
    void run('preview');
  });
  const titles = new Set<string>();
  const duplicates = new Set<string>();
  for (const list of lists) {
    if (titles.has(list.title)) duplicates.add(list.title);
    titles.add(list.title);
  }
  const listOptions = [
    ...lists,
    ...Object.values(selected)
      .filter((item) => !lists.some((list) => list.id === item.id))
      .map((item) => ({
        id: item.id,
        title: item.key || item.id,
        slug: item.key,
        description: '',
      })),
  ].map((list, index) => ({
    ...list,
    label: duplicates.has(list.title)
      ? [
          t('plugins.builderListPosition', { name: list.title, position: index + 1 }),
          list.slug,
          list.description,
        ]
          .filter(Boolean)
          .join(' · ')
      : list.title,
  }));
  const groups = [
    { tab: 'builderMCP', packagePrefix: 'mcp', options: mcpOptions.map(option => option.requiresAuthentication ? { ...option, description: [option.description, t('plugins.destinationSignIn')].filter(Boolean).join(' · ') } : option), selection: mcpSelection, update: setMCPSelection, hint: 'builderMCPHint' },
    {
      tab: 'builderProviders', packagePrefix: 'providers',
      options: providerOptions,
      selection: providerSelection,
      update: setProviderSelection,
    },
    {
      tab: 'builderJobs', packagePrefix: 'jobs',
      options: jobOptions,
      selection: jobSelection,
      update: setJobSelection,
      hint: 'builderJobInputs',
    },
    {
      tab: 'builderProfiles', packagePrefix: 'profiles',
      options: profileOptions,
      selection: profileSelection,
      update: setProfileSelection,
      hint: 'builderProfileFields',
    },
    {
      tab: 'builderSkills', packagePrefix: 'skills',
      options: skillOptions,
      selection: skillSelection,
      update: setSkillSelection,
    },
    {
      tab: 'builderRules', packagePrefix: 'rules', options: ruleOptions.map(rule => ({...rule, description: [t('contextRules.'+rule.scope),rule.description].filter(Boolean).join(' · ')})),
      selection: Object.keys(ruleNames),
      update: (ids: string[]) => setRuleNames(Object.fromEntries(ids.map(id =>
        [id, ruleNames[id] ?? ruleOptions.find(option => option.id === id)!.label]))),
    },
    { tab: 'builderSourceComponents', packagePrefix: 'sources', options: sourceOptions.map(option => ({ ...option, description: [t('plugins.' + (option.scope === 'hook' ? 'builderSourceHook' : 'builderSourceAgent')), option.description].join(' · ') })), selection: sourceSelection, update: setSourceSelection, hint: 'builderSourceHint' },
  ];
  const componentEntries = new Map(preview?.components?.map(component => {
    if ((component.kind === 'agent' || component.kind === 'hook') && component.slug) return ['sources/' + component.slug, component.entry] as const;
    if (component.kind === 'contextRule' && component.slug) return ['rules/' + component.slug, component.entry] as const;
    const key = component.slug && (component.kind === 'job' || component.kind === 'mcp')
      ? (component.kind === 'job' ? 'jobs/' : 'mcp/') + component.slug : component.key;
    return [key, component.entry] as const;
  }));
  const sourceClients = new Map(preview?.components?.filter(component => component.builderClient).map(component => [component.slug, component.builderClient]));
  const cursorManifest = preview?.files?.includes('.cursor-plugin/plugin.json');
  const sharedManifest = preview?.files?.includes('.claude-plugin/plugin.json');
  const clients = ['Agent Plugins'];
  if (sharedManifest) clients.push('Claude Code');
  if (cursorManifest) clients.push('Cursor');
  const codexFolder = preview?.files?.includes('codex/.codex-plugin/plugin.json');
  if (codexFolder) clients.push('Codex');
  if (preview?.files?.some(file => file.startsWith('com.github.copilot/agents/'))) clients.push('Copilot CLI');
  if (preview?.files?.includes('gemini-extension.json')) clients.push('Gemini CLI');
  const nativeCategory = (label: string) => clients.length > 1 ? t('plugins.nativePackageCategory', { category: label }) : label;
  const included = [
    ...groups.flatMap(group => {
      const names = new Map(identifyResourceOptions(group.options).map(row => [row.id,row.label]));
      return group.selection.map(id => ({
      id: group.tab + '/' + id,
      file: componentEntries.get(group.packagePrefix + '/' + id) ?? '',
      name: names.get(id) || (group.tab === 'builderRules' && ruleNames[id]) || id,
      category: group.packagePrefix === 'sources' && sourceClients.has(id)
        ? t('plugins.builderClientCategory', {category:t('plugins.' + group.tab), client:sourceClients.get(id)})
        : group.packagePrefix === 'sources' ? t('plugins.nativePackageCategory', {category:t('plugins.' + group.tab)})
        : (group.packagePrefix === 'rules' && cursorManifest) || group.packagePrefix === 'skills' || group.packagePrefix === 'mcp'
        ? t('plugins.' + group.tab) : nativeCategory(t('plugins.' + group.tab)),
      remove: () => { invalidate(); group.update(group.selection.filter(value => value !== id)); },
      }));
    }),
    ...Object.values(selected).map(item => ({
      id: 'builderLists/' + item.id,
      file: componentEntries.get('tasklists/' + item.key) ?? '',
      name: listOptions.find(list => list.id === item.id)?.label || item.key || item.id,
      category: nativeCategory(t('plugins.builderLists')),
      remove: () => change(item.id),
    })),
  ];
  const componentFiles = new Set(included.map(row => row.file));
  const dependencies = (preview?.components ?? []).filter(component =>
    component.entry && !componentFiles.has(component.entry) && ['profile', 'provider', 'skill'].includes(component.kind)
  ).map(component => ({
    id: 'dependency/' + component.key, name: component.name || component.slug || component.key,
    file: component.entry, category: t('plugins.jobPackageDependency', { kind: t('plugins.' + component.kind) }), remove: undefined,
  }));
  dependencies.forEach(row => componentFiles.add(row.file));
  const packageRows = [
    ...included,
    ...dependencies,
    ...(preview?.files ?? []).filter(file => !componentFiles.has(file)).map(file => ({
      id: 'file/' + file, name: file.split('/').pop() ?? file, file, category: t('plugins.packageFile'), remove: undefined,
    })),
  ];
  const removeIncluded = (remove: () => void) => {
    flushSync(remove);
    if (included.length === 1) {
      setStatus('plugins.builderSelectionError');
      tabList.current?.querySelector<HTMLElement>('[aria-selected="true"]')?.focus();
    }
  };
  const resources = [...groups.map((group) => group.tab), 'builderLists'];
  return (
    <form ref={formRoot} aria-busy={loadingSources}
      noValidate
      onSubmit={(event) => {
        event.preventDefault();
        if (name.trim()) void run('save');
      }}
    >
      {sourcesIncomplete && <p>{t('plugins.builderSourcesError')}</p>}
      <Tabs onActivate={focusPluginPanel} value={tab} onValueChange={setTab}>
        <TabList listRef={tabList} ariaLabel={t('plugins.projectEditor')}>
          <Tab value="general">{t('plugins.projectGeneral')}</Tab>
          {resources.map((key) => (
            <Tab key={key} value={key}>
              {t('plugins.' + key)}
            </Tab>
          ))}
          <Tab value="contents">{t('plugins.builderContents')}</Tab>
        </TabList>
        <TabPanel value="general">
          <Input
            id="plugin-project-name"
            label={t('plugins.packageName')}
            value={name}
            required
            disabled={publishing}
            onChange={(event) => {
              invalidate();
              setName(event.target.value);
            }}
          />
          <Input label={t('common.description')} value={description} disabled={publishing}
            onChange={(event) => { invalidate(); setDescription(event.target.value); }} />
          <Input
            label={t('plugins.version')}
            value={version}
            disabled={busy}
            onChange={(event) => {
              invalidate();
              setVersion(event.target.value);
            }}
          />
        </TabPanel>
        {groups.map((group) => (
          <TabPanel key={group.tab} value={group.tab}>
            {group.hint && <p>{t('plugins.' + group.hint)}</p>}
            <BuilderResourceGrid
              label={t('plugins.' + group.tab)}
              disabled={busy}
              rows={[...group.options, ...group.selection.filter(id => !group.options.some(option => option.id === id)).map(id => ({ id, label: (group.tab === 'builderRules' && ruleNames[id]) || id }))]}
              selection={group.selection}
              onChange={(ids) => {
                invalidate();
                group.update(ids);
              }}
            />
            {group.tab === 'builderMCP' && mcpOptions.filter(o => o.localMCP && mcpSelection.includes(o.id)).map(o => (
              <Button key={o.id} ref={el => { if (el) distributionButtons.current.set(o.id,el); else distributionButtons.current.delete(o.id); }} type="button" disabled={busy} onClick={async () => {
                setPublishing(true);
                onBusy(true);
                try {
                  const token = await ChooseBuilderMCPDistribution(o.id);
                  if (token && mounted.current) {
                    setDistributionTokens(previous => ({...previous,[o.id]:token}));
                    needsPreview.current = true;
                    setPreview(null);
                    setStatus('plugins.distributionSelected');
                  }
                } catch {
                  if (mounted.current) setStatus('plugins.distributionRequired');
                } finally {
                  if (mounted.current) { setPublishing(false); onBusy(false); }
                }
              }}>{t(distributionTokens[o.id] ? 'plugins.replaceDistribution' : 'plugins.chooseDistribution', { name:mcpOptions.filter(other => other.label === o.label).length > 1 ? o.label + " (" + o.id + ")" : o.label })}</Button>
            ))}
          </TabPanel>
        ))}
        <TabPanel value="builderLists">
          <BuilderResourceGrid
            label={t('plugins.builderLists')}
            disabled={busy}
            rows={listOptions}
            selection={Object.keys(selected)}
            onChange={(ids) => {
              invalidate();
              setSelected(
                Object.fromEntries(
                  ids.map((id) => [
                    id,
                    selected[id] ??
                      new plugins.BuilderTaskList({
                        id,
                        key: listOptions.find((list) => list.id === id)?.slug || '',
                        includeTasks: false,
                      }),
                  ])
                )
              );
            }}
          />
          {Object.keys(selected).length > 0 && (
            <fieldset disabled={busy}>
              <legend>{t('plugins.listOptions')}</legend>
              {listOptions
                .filter((list) => selected[list.id])
                .map((list) => {
                  const item = selected[list.id];
                  const label = list.label;
                  return (
                    <div key={list.id}>
                      <Input
                        label={t('plugins.templateKey', { name: label })}
                        required
                        pattern="[a-z0-9]+(-[a-z0-9]+)*"
                        maxLength={64}
                        value={item.key}
                        onChange={(event) =>
                          change(
                            list.id,
                            new plugins.BuilderTaskList({ ...item, key: event.target.value })
                          )
                        }
                      />
                      <Checkbox
                        label={t('plugins.builderTasks', { name: label })}
                        checked={item.includeTasks}
                        onChange={(event) =>
                          change(
                            list.id,
                            new plugins.BuilderTaskList({
                              ...item,
                              includeTasks: event.target.checked,
                            })
                          )
                        }
                      />
                    </div>
                  );
                })}
            </fieldset>
          )}
        </TabPanel>
        <TabPanel value="contents">
          <DataGrid items={packageRows} getItemId={row => row.id} label={t('plugins.components')}
            autoFocusOnMount={false}
            columns={[{key:'name', label:t('plugins.name')}, {key:'category', label:t('plugins.resourceType')},
              {key:'file', label:t('plugins.packageFile'), activatesRow:row => !!row.file},
              {key:'actions', label:t('common.actions')}]}
            onActivate={row => { if (row.file) openFile(row.file); }}
            getRowActions={({name, remove, file}, trigger) => [
              ...(file ? [{id:'read', label:t('plugins.inspectFile'), action:() => openFile(file, trigger ?? document.activeElement)}] : []),
              ...(remove ? [{id:'remove', label:t('plugins.removeFromPackage', {name}),
                disabled:busy, action:() => removeIncluded(remove)}] : []),
            ]} />
          <Button type="button" onClick={() => void run('export')} disabled={busy || !preview}>
            {t('plugins.builderSave')}
          </Button>
          {!preview && !busy && !needsPreview.current && !!count && !!name.trim() &&
            <Button type="button" onClick={() => void run('preview')}>{t('plugins.retryPreview')}</Button>}
          {preview && (
            <section aria-label={t('plugins.builderContents')}>
              <p>{preview.name}</p>
              <p>{t('plugins.builderManifests', { clients: clients.join(', ') })}</p>
              {codexFolder && <p>{t('plugins.builderCodexFolder')}</p>}
              {preview.components?.filter(item => item.kind === 'skill' && (item.reason === 'supportingFiles' || item.reason === 'supportingFilesFrontmatter')).map(item =>
                <p key={item.key}><span>{t('plugins.builderDocumentedSkill', {name: item.name})}</span> {t(item.reason === 'supportingFilesFrontmatter' ? 'plugins.fieldsPending' : 'plugins.filesPending')}</p>
              )}
              <p>SHA-256 · {preview.digest}</p>
              {readingFile && <Modal isOpen title={readingFile} initialFocusSelector="[data-document-reading-anchor]" onClose={closeFile}>
                <DocumentReadingRegionGroup>
                  <DocumentReadingRegion id="package-file" label={readingFile}>
                    {typeof preview.contents[readingFile] === 'string'
                      ? <pre>{preview.contents[readingFile]}</pre>
                      : <p>{t('plugins.binaryIncluded')}</p>}
                  </DocumentReadingRegion>
                </DocumentReadingRegionGroup>
              </Modal>}
            </section>
          )}
        </TabPanel>
      </Tabs>
      <DialogActions
        primary={
          <Button type="submit" disabled={busy || !name.trim()}>
            {t('plugins.saveProject')}
          </Button>
        }
        secondary={
          <Button type="button" variant="secondary" disabled={busy} onClick={onCancel}>
            {t('common.cancel')}
          </Button>
        }
      />
      {status && <p>{t(status, { name: failedResource })}</p>}
      {status === 'plugins.builderSourceChanged' && <Button type="button" onClick={() => {
        flushSync(() => setTab('builderSourceComponents'));
        focusPluginPanel();
      }}>{t('plugins.builderSourceComponents')}</Button>}
      {status === 'plugins.builderNamedSkillError' && <Button type="button" onClick={() => {
        flushSync(() => setTab('builderSkills'));
        focusPluginPanel();
      }}>{t('plugins.reviewSkillSelection')}</Button>}
    </form>
  );
}

function identifyResourceOptions(rows: ResourceOption[]) {
  const labels = new Set<string>();
  const ambiguous = new Set<string>();
  for (const row of rows) {
    if (labels.has(row.label)) ambiguous.add(row.label);
    labels.add(row.label);
  }
  const qualified = rows.map(row => {
    if (ambiguous.has(row.label) && (row.scope === 'agent' || row.scope === 'hook') && row.description) {
      return { ...row, label: row.label + ' · ' + row.description, descriptionInLabel: true };
    }
    return row;
  });
  const counts = new Map<string, number>();
  for (const row of qualified) counts.set(row.label, (counts.get(row.label) ?? 0) + 1);
  return qualified.map(row => counts.get(row.label)! > 1 ? { ...row, label: row.label + ' (' + row.id + ')' } : row);
}

function BuilderResourceGrid({
  label,
  rows,
  selection,
  disabled,
  onChange,
}: {
  label: string;
  rows: ResourceOption[];
  selection: string[];
  disabled: boolean;
  onChange: (ids: string[]) => void;
}) {
  const { t } = useTranslation();
  const [search, setSearch] = useState('');
  const identified = identifyResourceOptions(rows);
  const filtered = identified.filter((row) =>
    [row.label, row.id, row.description].some(value => value?.toLocaleLowerCase().includes(search.trim().toLocaleLowerCase()))
  );
  const selected = new Set(selection);
  const filteredIds = new Set(filtered.map((row) => row.id));
  const unavailableMessage = (row: ResourceOption) => row.unavailableReason && t(
    (row.scope === 'agent' || row.scope === 'hook' ? 'plugins.' : 'plugins.builderBlocked.') + row.unavailableReason,
    { path: row.entry, defaultValue: t('plugins.builderSourceUnavailable') },
  );
  const eligibleIds = new Set(filtered.filter(row => !row.unavailableReason).map(row => row.id));
  return (
    <fieldset disabled={disabled} {...(disabled ? { inert: '' } : {})}>
      <legend>{label}</legend>
      <ResourceSelectionContent
        rows={filtered}
        gridLabel={label}
        getItemId={(row) => row.id}
        hasItems={rows.length > 0}
        hint=""
        searchValue={search}
        onSearchChange={setSearch}
        searchPlaceholder={t('plugins.filterResources')}
        searchLabel={t('plugins.filterResources')}
        toolbarLabel={label}
        disabled={disabled}
        showSelectAll={filtered.some(row => !row.unavailableReason && !selected.has(row.id))}
        showDeselectAll={filtered.some((row) => selected.has(row.id))}
        onSelectFiltered={() => onChange([...new Set([...selection, ...eligibleIds])])}
        onDeselectFiltered={() => onChange(selection.filter((id) => !filteredIds.has(id)))}
        selectAllLabel={t('plugins.includeFiltered')}
        deselectAllLabel={t('plugins.excludeFiltered')}
        noResultsMessage={t('plugins.emptyResources')}
        emptyMessage={t('plugins.emptyResources')}
        columns={[
          resourceSelectionColumn<ResourceOption>(t('plugins.inPlugin'), row => selected.has(row.id),
            row => [t(selected.has(row.id) ? 'plugins.includedRow' : 'plugins.excludedRow', { name: row.label }),
              !row.descriptionInLabel && (row.scope === 'agent' || row.scope === 'hook') && row.description,
              unavailableMessage(row)].filter(Boolean).join(' · '),
            row => Boolean(row.unavailableReason) && !selected.has(row.id)),
          { key: 'label', label: t('plugins.name') },
          { key: 'description', label: t('common.description'), format: (_, row) =>
            [row.description, unavailableMessage(row)].filter(Boolean).join(' · ') },
        ]}
        canCheckItem={row => !row.unavailableReason}
        selectedIds={selected}
        onSelectionChange={(ids) => {
          if (disabled) return;
          const kept = selection.filter((id) => !filteredIds.has(id) || ids.has(id));
          const added = Array.from(ids, String).filter(
            (id) => eligibleIds.has(id) && !selected.has(id)
          );
          if (added.length || kept.length !== selection.length) onChange([...kept, ...added]);
        }}
        getRowActions={(row) => [
          {
            id: 'toggle',
            label: t(
              selection.includes(row.id) ? 'plugins.excludeResource' : 'plugins.includeResource'
            ),
            disabled: disabled || (!!row.unavailableReason && !selected.has(row.id)),
            onClick: () => {
              if (!disabled)
                onChange(
                  selection.includes(row.id)
                    ? selection.filter((id) => id !== row.id)
                    : [...selection, row.id]
                );
            },
          },
        ]}
      />
    </fieldset>
  );
}
