import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { useLocation, useSearchParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { database } from '@wailsjs/go/models';
import {
  DeleteContextRule,
  ListContextRules,
  SaveContextRule,
  SetContextRuleActive,
} from '@wailsjs/go/wailsapi/Settings';
import { DataGrid, type DataGridColumn } from '../components/ui/DataGrid';
import { Button } from '../components/ui/Button';
import { Toolbar } from '../components/ui/Toolbar';
import { DialogActions } from '../components/ui/DialogActions';
import { Modal } from '../components/ui/Modal';
import { useEditableList } from '../hooks/useEditableList';
import { useGridPageLandmarks } from '../hooks/useGridPageLandmarks';
import { useGridFocus } from '../hooks/useGridFocus';
import { readingMarkdownToHtml } from '../lib/markdownToHtml';
import { useConfirm } from '../hooks/useConfirm';
import { useAnnouncer } from '../hooks/useAnnouncer';
import { useWorkspaceStore } from '../store/workspaceStore';
import { useAuthStore } from '../store/authStore';
import { useUIStore } from '../store/uiStore';
import { usePagePresentationCommands, FILE_RULE_COMMAND_IDS } from '../lib/commandPagePresentation';
import { useCommandShortcutHint } from '../lib/commandShortcutHints';

type Row = Omit<database.ContextRule, 'convertValues'> & {
  patternText: string;
  project: string;
  [key: string]: unknown;
};
const native = (r: Row) => r.origin === 'personal' || r.origin === 'project';
const ruleLabel = (r: Row) => r.origin === 'plugin' && r.displayName ? r.displayName : r.name;
const rowId = (r: Row) => r.id;

export default function ContextRulesPage() {
  const session = useAuthStore((s) => s.user?.sessionId);
  const workspace = useWorkspaceStore((s) => s.workspace?.id);
  return session ? (
    <RuleManager key={JSON.stringify([session, workspace])} session={session} workspace={workspace} />
  ) : null;
}

function RuleManager({ session, workspace }: { session: string; workspace?: string }) {
  const { t } = useTranslation();
  const formatScope = (row: Row) => row.origin === 'repository' && !row.patterns?.length
    ? t('contextRules.allProjectTurns') : (row.patterns ?? []).join(', ');

  const { pathname } = useLocation();
  const [query, setQuery] = useSearchParams();
  const filter = query.get('plugin');
  const root = useRef<HTMLDivElement>(null);
  const project = useRef('');
  const lifetime = useRef<AbortController | null>(null);
  useLayoutEffect(() => {
    const controller = new AbortController();
    lifetime.current = controller;
    return () => controller.abort();
  }, []);
  const ownsView = () =>
    !!root.current?.isConnected &&
    useAuthStore.getState().user?.sessionId === session &&
    useWorkspaceStore.getState().workspace?.id === workspace;
  const { handleGridReady } = useGridFocus();
  useGridPageLandmarks({ pageClass: 'context-rules-page' });
  const [focused, setFocused] = useState<Row | null>(null);
  const [view, setView] = useState<Row | null>(null);
  const [search, setSearch] = useState('');
  const [busy, setBusy] = useState(false);
  const [partial, setPartial] = useState(false);
  const confirm = useConfirm();
  const { announce } = useAnnouncer();
  const toast = useUIStore((s) => s.addToast);
  const shortcut = useCommandShortcutHint(FILE_RULE_COMMAND_IDS[0], 'context-rules', 'settings');
  const save = (row: Row) =>
    SaveContextRule(
      row.project,
      database.ContextRule.createFrom({
        ...row,
        source: row.origin === 'project' ? row.project : '',
        patterns: row.patternText
          .split('\n')
          .map((s) => s.trim())
          .filter(Boolean),
      })
    );
  const crud = useEditableList<Row>(
    {
      loadItems: async () => {
        if (!ownsView()) return [];
        const list = await ListContextRules();
        if (!ownsView()) return [];
        project.current = list.project;
        setPartial(list.partial);
        if (list.partial) announce(t('contextRules.partial'));
        const names = new Set<string>();
        const homonyms = new Set<string>();
        const labelKey = (r: database.ContextRule) => JSON.stringify([r.source, r.displayName || r.name]);
        for (const rule of list.rules ?? []) {
          if (rule.origin !== 'plugin') continue;
          const key = labelKey(rule);
          if (names.has(key)) homonyms.add(key);
          names.add(key);
        }
        return (list.rules ?? []).map((r) => ({
          ...r,
          displayName: r.displayName && homonyms.has(labelKey(r)) ? r.displayName + ' (' + r.name + ')' : r.displayName,
          patternText: (r.patterns ?? []).join('\n'),
          project: list.project,
        }));
      },
      createItem: async (row) => {
        await save(row);
        return row.name;
      },
      updateItem: (_, row) => save(row),
      deleteItem: (id) => {
        if (!ownsView()) throw new Error(t('common.cancel'));
        return DeleteContextRule(project.current, String(id));
      },
    },
    {
      getOperationSignal: () => lifetime.current!.signal,
      entityName: t('contextRules.rule'),
      createDefault: () => ({
        ...database.ContextRule.createFrom({
          id: '',
          name: '',
          origin: 'personal',
          instructions: '',
          patterns: [],
          disabled: false,
        }),
        project: project.current,
        patternText: '',
      }),
      validate: (row) =>
        row.name.trim() && row.patternText.trim() && row.instructions.trim()
          ? null
          : t('contextRules.required'),
    }
  );
  const reload = useRef(crud.loadItems);
  reload.current = crud.loadItems;
  useEffect(() => {
    void reload.current();
  }, []);
  const rows = crud.items.filter(
    (r) =>
      (!filter || (r.origin === 'plugin' && r.source === filter)) &&
      [ruleLabel(r), r.name, r.patternText, r.instructions].some((s) =>
        s.toLocaleLowerCase().includes(search.toLocaleLowerCase())
      )
  );
  const selected = rows.find((r) => r.id === focused?.id);
  const activeLabel = (row: Row) => t(row.disabled ? 'contextRules.enable' : 'contextRules.disable');
  const toggle = async (row: Row) => {
    if (
      !(await confirm({
        signal: lifetime.current?.signal,
        title: activeLabel(row),
        message: t('contextRules.changeState', {
          name: [ruleLabel(row), row.sourceLabel].filter(Boolean).join(' · '),
        }),
        confirmText: activeLabel(row),
        cancelText: t('contextRules.cancel'),
      }))
    )
      return;
    if (!ownsView()) return;
    setBusy(true);
    try {
      await SetContextRuleActive(row.project, row.id, row.digest ?? '', row.disabled);
      if (!ownsView()) return;
      await reload.current();
      if (ownsView()) announce(t('contextRules.changed'));
    } catch (error) {
      if (ownsView()) toast(String(error), 'error');
    } finally {
      setBusy(false);
    }
  };
  const show = (row: Row) => {
    if (native(row)) void crud.openEdit(row);
    else setView(row);
  };
  const { request } = usePagePresentationCommands({
    root,
    pathname,
    allowedCommands: FILE_RULE_COMMAND_IDS,
    readTarget: () => selected ?? null,
    isCurrent: () => pathname === '/settings/context-rules',
    canOpen: (id) =>
      !busy &&
      !crud.loading &&
      !crud.editingItem &&
      !view &&
      (id === FILE_RULE_COMMAND_IDS[0] ||
        (!!selected && (id !== FILE_RULE_COMMAND_IDS[3] || native(selected)))),
    open: (id) => {
      if (id === FILE_RULE_COMMAND_IDS[0]) {
        crud.openNew();
        return true;
      }
      if (!selected) return false;
      if (id === FILE_RULE_COMMAND_IDS[1]) show(selected);
      else if (id === FILE_RULE_COMMAND_IDS[2]) void toggle(selected);
      else if (id === FILE_RULE_COMMAND_IDS[3] && native(selected)) void crud.deleteItem(selected);
      else return false;
      return true;
    },
  });
  const columns: DataGridColumn<Row>[] = [
    { key: 'name', label: t('contextRules.name'), format: (_, r) => ruleLabel(r) },
    {
      key: 'origin',
      label: t('contextRules.origin'),
      format: (_, r) => [t('contextRules.' + r.origin), r.sourceLabel].filter(Boolean).join(' · '),
    },
    { key: 'patterns', label: t('contextRules.patterns'), format: (_, r) => formatScope(r) },
    {
      key: 'disabled',
      label: t('contextRules.state'),
      format: (_, r) => t(r.disabled ? 'contextRules.inactive' : 'contextRules.active'),
    },
  ];
  const onFocus = useCallback((r: Row | null) => setFocused(r), []);
  const form = crud.editingItem;
  return (
    <div ref={root} className="context-rules-page skills-page">
      <Toolbar
        left={<h1 className="page-toolbar__title">{t('contextRules.title')}</h1>}
        searchPlaceholder={t('contextRules.search')}
        searchValue={search}
        onSearchChange={setSearch}
        actions={[
          {
            key: 'create',
            label: t('contextRules.create'),
            onClick: () => request(FILE_RULE_COMMAND_IDS[0]),
            shortcut,
            variant: 'primary',
            disabled: busy || crud.loading,
          },
          {
            key: 'open',
            label: t('contextRules.open'),
            onClick: () => request(FILE_RULE_COMMAND_IDS[1]),
            disabled: busy || !selected,
          },
          {
            key: 'toggle',
            label: selected ? activeLabel(selected) : t('contextRules.change'),
            onClick: () => request(FILE_RULE_COMMAND_IDS[2]),
            disabled: busy || !selected,
          },
          {
            key: 'delete',
            label: t('contextRules.remove'),
            onClick: () => request(FILE_RULE_COMMAND_IDS[3]),
            disabled: busy || !selected || !native(selected),
          },
        ]}
      />
      {partial && <p>{t('contextRules.partial')}</p>}
      {filter && <Button onClick={() => setQuery({})}>{t('contextRules.showAll')}</Button>}
      <DataGrid
        items={rows}
        columns={columns}
        getItemId={rowId}
        label={t('contextRules.title')}
        onGridReady={handleGridReady}
        onFocusChange={onFocus}
        onActivate={show}
        getRowActions={(r) => [
          { id: 'open', label: t('contextRules.open'), action: () => show(r) },
          { id: 'toggle', label: activeLabel(r), disabled: busy, action: () => void toggle(r) },
          {
            id: 'delete',
            label: t('contextRules.remove'),
            disabled: busy || !native(r),
            action: () => void crud.deleteItem(r),
          },
        ]}
      />
      {form && (
        <Modal
          isOpen
          onClose={crud.closeEditor}
          title={t(crud.isNew ? 'contextRules.create' : 'contextRules.edit')}
          initialFocusSelector="#context-rule-name"
        >
          <form
            onSubmit={(e) => {
              e.preventDefault();
              void crud.save();
            }}
          >
            <label htmlFor="context-rule-name">{t('contextRules.name')}</label>
            <input
              id="context-rule-name"
              required
              value={form.name}
              onChange={(e) => crud.updateField('name', e.target.value)}
            />
            <label htmlFor="context-rule-scope">{t('contextRules.scope')}</label>
            <select
              id="context-rule-scope"
              value={form.origin}
              onChange={(e) => crud.updateField('origin', e.target.value)}
            >
              <option value="personal">{t('contextRules.personal')}</option>
              {form.project && <option value="project">{t('contextRules.project')}</option>}
            </select>
            <label htmlFor="context-rule-patterns">{t('contextRules.patternInput')}</label>
            <textarea
              required
              id="context-rule-patterns"
              value={form.patternText}
              onChange={(e) => crud.updateField('patternText', e.target.value)}
            />
            <label htmlFor="context-rule-body">{t('contextRules.instructions')}</label>
            <textarea
              required
              id="context-rule-body"
              value={form.instructions}
              onChange={(e) => crud.updateField('instructions', e.target.value)}
            />
            <DialogActions
              primary={
                <Button type="submit" loading={crud.saving}>
                  {t('contextRules.save')}
                </Button>
              }
              secondary={
                <Button type="button" variant="ghost" onClick={crud.closeEditor}>
                  {t('contextRules.cancel')}
                </Button>
              }
            />
          </form>
        </Modal>
      )}
      {view && (
        <Modal isOpen readingMode title={ruleLabel(view)} onClose={() => setView(null)}>
          <p>
            {[t('contextRules.' + view.origin), view.sourceLabel].filter(Boolean).join(' · ')} ·{' '}
            {formatScope(view)}
          </p>
          <div dangerouslySetInnerHTML={{ __html: readingMarkdownToHtml(view.instructions) }} />
        </Modal>
      )}
    </div>
  );
}
