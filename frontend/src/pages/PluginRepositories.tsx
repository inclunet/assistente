import { flushSync } from 'react-dom';
import { useLoadedPluginGrid } from './usePluginTabCommands';
import { repositoryError } from './pluginRepositoryError';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import type { plugincatalog, plugins, wailsapi } from '@wailsjs/go/models';
import { AddGitRepository, AddIndexRepository, AddArchiveRepository, AddRemoteRepository, AddLocalRepository, ListRepositories, PreviewRepositoryEntry, RefreshRepository, RemoveRepository, DiscardPreview } from '@wailsjs/go/wailsapi/Plugins';
import { useAnnouncer } from '../hooks/useAnnouncer';
import { useConfirm } from '../hooks/useConfirm';
import { Button } from '../components/ui/Button';
import { Input } from '../components/ui/Input';
import { PLUGIN_DETAILS_COMMAND_IDS, usePagePresentationCommands } from '../lib/commandPagePresentation';
import { MenuButton } from '../components/layout/MenuButton';
import { Toolbar } from '../components/ui/Toolbar';
import { DataGrid } from '../components/ui/DataGrid';

import { DocumentReadingRegion, DocumentReadingRegionGroup } from '../components/ui/DocumentReadingRegion';
import { Modal } from '../components/ui/Modal';
import { Tab, TabList, TabPanel, Tabs } from '../components/ui/tabs/Tabs';
import { readingMarkdownToHtml } from '../lib/markdownToHtml';
import '../components/profiles/ProfileEditorTabs.css';
import { DialogActions } from '../components/ui/DialogActions';

import { pendingRepositoryWrites, trackRepositoryWrite } from './pluginRepositoryWrites';

import { useCatalogRefresh } from './useCatalogRefresh';

interface Props {
  session: string;
  parentBusy?: boolean;
  onFormOpenChange?: (open:boolean) => void;
  catalog: boolean;
  onPreview: (preview: wailsapi.PluginPreview, opener: HTMLElement | null) => void;
}

type CatalogVariant = plugincatalog.Entry & { format: string; store: string };

function catalogRows(repositories: plugins.Repository[]) {
  return repositories.flatMap(repo => {
    const groups = new Map<string, CatalogVariant[]>();
    for (const index of repo.indices) {
      for (const entry of index.entries) {
        // Only a resolved package path identifies the same source across indices.
        const id = JSON.stringify([repo.id, entry.name, entry.path ?? null, entry.gitSha || null, entry.gitSha ? null : entry.gitRef || null, entry.path ? null : index.format]);
        const variant = { ...entry, format: index.format, store: index.name };
        const group = groups.get(id);
        if (group) group.push(variant);
        else groups.set(id, [variant]);
      }
    }
    return Array.from(groups, ([id, variants]) => ({ id, repo, name: variants[0].name, variants }));
  });
}

function variantValues(variants: CatalogVariant[], field: 'description' | 'store' | 'format' | 'category' | 'authentication' | 'version' | 'author' | 'license') {
  return [...new Set(variants.map(variant => variant[field]).filter(Boolean))].join(', ');
}

function platformName(format: string) {
  return format === 'claude-code' ? 'Claude Code' : format === 'cursor' ? 'Cursor' : format === 'codex' ? 'Codex' : format === 'copilot-cli' ? 'GitHub Copilot CLI' : format;
}

function catalogStatus(diagnostic?: string) {
  if (diagnostic === 'policy') return 'plugins.catalogPolicy';
  if (diagnostic === 'configuration') return 'plugins.catalogConfig';
  return diagnostic ? 'plugins.catalogSource' : 'plugins.catalogAvailable';
}

function CatalogVariantDetails({ row, busy, install, close }: {
  row: ReturnType<typeof catalogRows>[number];
  busy: boolean;
  install: (variant: CatalogVariant) => void;
  close: () => void;
}) {
  const { t } = useTranslation();
  const [index, setIndex] = useState('0');
  const root = useRef<HTMLDivElement>(null);
  const variant = row.variants[Number(index)];
  const platform = platformName(variant.format);
  const description = useMemo(() => readingMarkdownToHtml(variant.description ?? ''), [variant.description]);
  const focusReading = () => {
    root.current?.querySelector<HTMLElement>('[data-document-reading-anchor]')?.focus();
    return true;
  };
  usePagePresentationCommands({
    root, pathname: '/plugins', pluginDetails: true, allowedCommands: PLUGIN_DETAILS_COMMAND_IDS,
    isCurrent: () => true, readTarget: () => variant,
    canOpen: command => !busy && (command === 'plugins.details.cancel' ||
      (command === 'plugins.details.preview' ? !variant.diagnostic : row.variants.length > 1)),
    open: command => {
      if (busy) return false;
      if (command === 'plugins.details.cancel') { close(); return true; }
      if (command === 'plugins.details.preview') {
        if (variant.diagnostic) return false;
        install(variant);
        return true;
      }
      const count = row.variants.length;
      if (count < 2) return false;
      const direction = command === 'plugins.tab.next' ? 1 : -1;
      flushSync(() => setIndex(String((Number(index) + direction + count) % count)));
      return focusReading();
    },
  });
  const content = <DocumentReadingRegionGroup key={index}>
    <DocumentReadingRegion id={`variant-${index}`} label={platform}>
      {description && <div dangerouslySetInnerHTML={{ __html: description }} />}
      <dl>
        <div><dt>{t('plugins.origin')}</dt><dd>{row.repo.origin}</dd></div>
        {([['version', 'plugins.version'], ['author', 'plugins.author'], ['category', 'plugins.category'],
          ['license', 'plugins.license'], ['store', 'plugins.store'], ['authentication', 'plugins.authentication']] as const)
          .map(([field, label]) => variant[field] && <div key={field}><dt>{t(label)}</dt><dd>{variant[field]}</dd></div>)}
      </dl>
      {variant.diagnostic && <p>{t(catalogStatus(variant.diagnostic))}</p>}
    </DocumentReadingRegion>
    <Button disabled={busy || !!variant.diagnostic} onClick={() => install(variant)}>
      {t('plugins.reviewPlatform', { platform })}
    </Button>
  </DocumentReadingRegionGroup>;
  if (row.variants.length === 1) return <div ref={root}>{content}</div>;
  return <div ref={root}>
    <Tabs value={index} onValueChange={setIndex} onActivate={focusReading}>
        <TabList className="profile-editor-tabs__list" ariaLabel={t('plugins.format')}>
          {row.variants.map((entry, i) => <Tab key={i} value={String(i)} className="profile-editor-tabs__tab" disabled={busy && String(i) !== index}>{platformName(entry.format)}</Tab>)}
        </TabList>
        {row.variants.map((_, i) => <TabPanel key={i} value={String(i)}>
          {String(i) === index && content}
        </TabPanel>)}
    </Tabs>
  </div>;
}

export default function PluginRepositories({ session, catalog, parentBusy, onFormOpenChange, onPreview }: Props) {
  const { t, i18n } = useTranslation();
  const { announce } = useAnnouncer();
  const confirm = useConfirm();
  const [repositories, setRepositories] = useState<plugins.Repository[]>([]);
  const [focusedId, setFocusedId] = useState('');
  const [adding, setAdding] = useState(false);
  const [choice, setChoice] = useState<{ row: ReturnType<typeof catalogRows>[number]; opener: HTMLElement | null } | null>(null);
  const formOpen = adding || !!choice;
  useEffect(() => {
    onFormOpenChange?.(formOpen);
    return () => onFormOpenChange?.(false);
  }, [formOpen,onFormOpenChange]);
  const [source, setSource] = useState<'add' | 'index' | 'zip' | 'remote' | 'git'>('add');
  const [url, setUrl] = useState('');
  const [authenticated, setAuthenticated] = useState(false);
  const [search, setSearch] = useState('');
  const [busy, setBusy] = useState(true);
  const [error, setError] = useState('');
  const mounted = useRef(false);
  const addButton = useRef<HTMLButtonElement>(null);
  const focusAfterRemoval = useRef(false);
  useEffect(() => {
    if (busy || !focusAfterRemoval.current) return;
    focusAfterRemoval.current = false;
    if (document.activeElement === document.body) addButton.current?.focus();
  }, [busy]);
  const cancelAdd = () => { setAdding(false); requestAnimationFrame(() => { if (document.activeElement === document.body) addButton.current?.focus(); }); };
  const listGeneration = useRef(0);
  const refresh = useCallback(async () => {
    const generation = ++listGeneration.current;
    const result = await ListRepositories();
    if (mounted.current && generation === listGeneration.current) setRepositories(result ?? []);
  }, []);
  const offline = useCatalogRefresh(session,repositories,busy || !!parentBusy || formOpen,refresh);
  useEffect(() => {
    mounted.current = true;
    let active = true;
    async function load() {
      let failure = '';
      try { await pendingRepositoryWrites.get(session); } catch (cause) { failure = repositoryError(cause, 'plugins.repositoryReadError'); }
      if (!active) return;
      try {
        const rows = await ListRepositories();
        if (active) setRepositories(rows ?? []);
      } catch { failure = 'plugins.repositoryReadError'; }
      if (active) { setError(failure); setBusy(false); }
    }
    void load();
    return () => { active = false; mounted.current = false; listGeneration.current++; };
  }, [session]);
  const offlineAnnounced = useRef(false);
  useEffect(() => {
    if (offline && !offlineAnnounced.current) announce(t('plugins.catalogOffline'));
    offlineAnnounced.current = offline;
  }, [offline,announce,t]);
  useEffect(() => { if (error) announce(t(error), 'assertive'); }, [error, t, announce]);

  const change = async (action: 'git' | 'index' | 'zip' | 'remote' | 'add' | 'refresh' | 'remove', repo?: plugins.Repository) => {
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      if (action === 'remove' && repo) {
        const accepted = await confirm({ title: t('plugins.removeRepo'), message: t('plugins.removeRepoConfirm', { origin: repo.origin }), confirmText: t('plugins.removeRepo'), cancelText: t('common.cancel') });
        if (!accepted || !mounted.current) return;
      }
      const pending = action === 'add' ? AddLocalRepository()
        : action === 'index' ? AddIndexRepository()
        : action === 'zip' ? AddArchiveRepository()
        : action === 'remote' || action === 'git' ? (action === 'git' ? AddGitRepository : AddRemoteRepository)(url.trim(), authenticated).then(() => true)
        : repo ? (action === 'remove' ? RemoveRepository : RefreshRepository)(repo.id, repo.revision).then(() => true)
        : undefined;
      if (!pending) return;
      if (!await trackRepositoryWrite(session,pending) || !mounted.current) return;
      if (['add','index','zip','remote','git'].includes(action)) { setAdding(false); focusAfterRemoval.current = true; }
      if (action === 'remote' || action === 'git') { setUrl(''); setAuthenticated(false); }
      if (action === 'remove' && repo) {
        focusAfterRemoval.current = repositories.length === 1;
        setRepositories(rows => rows.filter(row => row.id !== repo.id));
      }
      await refresh();
      if (mounted.current) announce(t('plugins.repoUpdated'));
    } catch (cause) { if (mounted.current) setError(repositoryError(cause, action === 'git' ? 'plugins.gitError' : action === 'remote' ? 'plugins.archiveDownloadError' : 'plugins.repositoryReadError')); }
    finally { if (mounted.current) setBusy(false); }
  };

  const allEntries = useMemo(() => catalogRows(repositories), [repositories]);
  const needle = search.toLocaleLowerCase();
  const entries = useMemo(() => allEntries.filter(row => row.variants.some(variant =>
    [variant.name, variant.description, variant.store, variant.format, variant.author, variant.license, row.repo.origin]
      .some(text => text?.toLocaleLowerCase().includes(needle)))), [allEntries, needle]);
  const preview = async (repo: plugins.Repository, entry: CatalogVariant, opener: HTMLElement | null) => {
    if (busy || parentBusy || entry.diagnostic) return;
    setBusy(true);
    setError('');
    try {
      const result = await PreviewRepositoryEntry(repo.id, repo.revision, entry.format, entry.name);
      if (mounted.current) { setChoice(null); onPreview(result, opener); }
      else await DiscardPreview(result.token);
    } catch (cause) { if (mounted.current) setError(repositoryError(cause, 'plugins.catalogPreviewError')); }
    finally { if (mounted.current) setBusy(false); }
  };
  const openRow = (row: typeof entries[number], opener: HTMLElement | null) => {
    if (busy || parentBusy) return;
    if (row.variants.length === 1) void preview(row.repo, row.variants[0], opener);
    else { setError(''); setChoice({ row, opener }); }
  };
  const root = useRef<HTMLDivElement>(null);
  useLoadedPluginGrid(root, busy);
  const canAdd = () => !catalog && !formOpen && !busy && !parentBusy;
  const {request} = usePagePresentationCommands({
    root, pathname: '/plugins', allowedCommands: ['plugins.create.open'], readTarget: () => session,
    isCurrent: () => mounted.current && !catalog,
    canOpen: id => id === 'plugins.create.open' && canAdd(),
    open: id => {
      if (id !== 'plugins.create.open' || !canAdd()) return false;
      setSource('add'); setUrl(''); setAuthenticated(false); setError(''); setAdding(true);
      return true;
    },
  });
  const focusedEntry = entries.find(row => row.id === focusedId);
  const focusedRepo = repositories.find(repo => repo.id === focusedId);
  const showDetails = (row: typeof entries[number], opener: HTMLElement | null) => {
    setError('');
    setChoice({row, opener});
  };
  const installOptions = (row: typeof entries[number], opener: HTMLElement | null) => row.variants.map(variant => ({
    id: variant.format, label: [platformName(variant.format), variant.version].filter(Boolean).join(' · '),
    disabled: busy || parentBusy || Boolean(variant.diagnostic),
    onClick: () => void preview(row.repo, variant, opener),
  }));
  const repositoryActions = (repo: plugins.Repository) => (['refresh', 'remove'] as const).map(action => ({
    id: action, label: t(action === 'refresh' ? 'plugins.refreshRepo' : 'plugins.removeRepoNamed', {origin: repo.origin}),
    disabled: busy || parentBusy, onClick: () => void change(action, repo),
  }));
  const closeDetails = () => {
    const opener = choice?.opener;
    setChoice(null);
    setError('');
    requestAnimationFrame(() => opener?.focus());
  };
  return <div ref={root} aria-busy={busy}>
    <Toolbar ariaLabel={t(catalog ? 'plugins.catalog' : 'plugins.repositories')} left={<h2>{t(catalog ? 'plugins.catalog' : 'plugins.repositories')}</h2>}
      actions={catalog ? [{key: 'open', label: t('plugins.pluginDetails'), disabled: !focusedEntry || busy || parentBusy,
        onClick: () => { if (focusedEntry) showDetails(focusedEntry, document.activeElement as HTMLElement); }}]
        : (focusedRepo ? repositoryActions(focusedRepo).map(({id, ...button}) => ({...button, key: id})) : [])}
      rightEnd={catalog && <MenuButton buttonLabel={t('plugins.installFromCatalog')} showLabel
        disabled={!focusedEntry || busy || parentBusy || focusedEntry.variants.every(item => !!item.diagnostic)}
        contextKey={JSON.stringify([session, focusedEntry?.id, focusedEntry?.repo.revision, busy, parentBusy])}
        items={focusedEntry ? installOptions(focusedEntry, root.current?.querySelector('[aria-haspopup="menu"]') ?? null) : []} />}
      right={catalog ? <Input data-landmark-entry label={t('plugins.searchCatalog')} value={search} onChange={event => setSearch(event.target.value)} /> :
        <Button ref={addButton} disabled={!canAdd()} onClick={() => request('plugins.create.open')}>{t('plugins.addRepo')}</Button>} />
    {adding && <Modal isOpen initialFocusSelector="#plugin-store-source" title={t('plugins.addRepo')} allowClose={!busy} onClose={cancelAdd}>
      <form onSubmit={event => { event.preventDefault(); void change(source); }}>
      <label htmlFor="plugin-store-source">{t('plugins.storeSource')}</label>
      <select id="plugin-store-source" disabled={busy} value={source}
        onChange={event => { setSource(event.target.value as typeof source); setAuthenticated(false); setError(''); }}>
        <option value="add">{t('plugins.folderSource')}</option>
        <option value="index">{t('plugins.indexSource')}</option>
        <option value="zip">{t('plugins.zipSource')}</option>
        <option value="git">{t('plugins.gitURL')}</option>
        <option value="remote">{t('plugins.archiveURL')}</option>
      </select>
      {(source === 'remote' || source === 'git') && <>
      <Input type="url" required label={t(source === 'git' ? 'plugins.gitURL' : 'plugins.archiveURL')} value={url} disabled={busy} onChange={event => { setUrl(event.target.value); setAuthenticated(false); }} />
      <label htmlFor="plugin-use-host-credential"><input id="plugin-use-host-credential" type="checkbox" checked={authenticated} disabled={busy} onChange={event => setAuthenticated(event.target.checked)} />{t('plugins.archiveCredential')}</label>
      </>}
      {error && <p>{t(error)}</p>}
      <DialogActions primary={<Button type="submit" disabled={busy || ((source === 'remote' || source === 'git') && !url.trim())}>{t(source === 'git' ? 'plugins.addGit' : source === 'remote' ? 'plugins.addRemoteRepo' : source === 'index' ? 'plugins.indexSource' : source === 'zip' ? 'plugins.zipSource' : 'plugins.folderSource')}</Button>}
        secondary={<Button type="button" disabled={busy} onClick={cancelAdd}>{t('common.cancel')}</Button>} />
    </form></Modal>}
    {offline && <p>{t('plugins.catalogOffline')}</p>}
    {choice && <Modal isOpen initialFocusSelector={choice.row.variants.length > 1 ? '[role="tab"][aria-selected="true"]' : '[data-document-reading-anchor]'} title={choice.row.name} allowClose={!busy && !parentBusy} onClose={closeDetails}>
      <CatalogVariantDetails close={closeDetails} row={choice.row} busy={busy || !!parentBusy} install={variant => void preview(choice.row.repo, variant, choice.opener)} />
      {error && <p>{t(error)}</p>}
    </Modal>}
    {!choice && !adding && error && <p>{t(error)}</p>}
    {catalog ? <>
      {entries.length > 0 ? <DataGrid key={needle} virtualizeRows items={entries} onFocusChange={row => setFocusedId(row?.id ?? '')}
        getRowActions={(row, trigger) => [
          {id:'details', label:t('plugins.pluginDetails'), disabled:busy || parentBusy, action: () => showDetails(row, trigger ?? null)},
          {id:'install', label:t('plugins.installFromCatalog'), disabled:busy || parentBusy || row.variants.every(item => !!item.diagnostic), submenu:installOptions(row, trigger ?? null)},
        ]} getItemId={item => item.id} autoFocusOnMount={false} label={t('plugins.catalog')} onActivate={row => openRow(row, document.activeElement instanceof HTMLElement ? document.activeElement : null)}
        columns={[
          { key: 'name', label: t('plugins.name'), activatesRow: row => !busy && !parentBusy && (row.variants.length > 1 || !row.variants[0].diagnostic) },
          { key: 'description', label: t('common.description'), format: (_, row) => variantValues(row.variants, 'description') },
          { key: 'store', label: t('plugins.store'), format: (_, row) => variantValues(row.variants, 'store') },
          { key: 'format', label: t('plugins.format'), format: (_, row) => variantValues(row.variants, 'format') }, { key: 'repo', label: t('plugins.origin'), format: (_, item) => item.repo.origin },
          { key: 'category', label: t('plugins.category'), format: (_, row) => variantValues(row.variants, 'category') }, { key: 'authentication', label: t('plugins.authentication'), format: (_, row) => variantValues(row.variants, 'authentication') },
          { key: 'version', label: t('plugins.version'), format: (_, row) => variantValues(row.variants, 'version') }, { key: 'author', label: t('plugins.author'), format: (_, row) => variantValues(row.variants, 'author') }, { key: 'license', label: t('plugins.license'), format: (_, row) => variantValues(row.variants, 'license') },
          { key: 'diagnostic', label: t('common.status'), format: (_, item) => [...new Set(item.variants.map(variant => t(catalogStatus(variant.diagnostic))))].join(' · ') },
        ]} /> : !busy && !error && <p>{t('plugins.catalogEmpty')}</p>}

    </> : repositories.length === 0 && (busy || error) ? null : <DataGrid
      items={repositories} onFocusChange={row => setFocusedId(row?.id ?? '')} getRowActions={repositoryActions} getItemId={repo => repo.id} label={t('plugins.repositories')} autoFocusOnMount={false}
      onEmptyFocus={() => { addButton.current?.focus(); }}
      onCellAction={(repo, column) => {
        if (column.key === 'refresh' || column.key === 'remove') void change(column.key, repo);
      }}
      columns={[
        { key: 'origin', label: t('plugins.origin') },
        { key: 'updated', label: t('plugins.lastIndexLabel'), format: (_, repo) => new Date(repo.updated).toLocaleString(i18n.language) },
        ...(['refresh', 'remove'] as const).map(action => ({
          key: action, label: t(action === 'refresh' ? 'plugins.refreshLabel' : 'plugins.removeRepo'), keyboardAction: true,
          format: (_: unknown, repo: plugins.Repository) => <Button tabIndex={-1} disabled={busy} onClick={() => void change(action, repo)}>
            {t(action === 'refresh' ? 'plugins.refreshRepo' : 'plugins.removeRepoNamed', { origin: repo.origin })}
          </Button>,
        })),
      ]}
    />}
  </div>;
}
