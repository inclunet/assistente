import { describe, expect, it, onTestFinished, vi } from 'vitest';
import { act, fireEvent, render, screen, within, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { capturePagePresentationTarget } from '../lib/commandPagePresentation';
import { useAuthStore } from '../store/authStore';
import { useWorkspaceStore } from '../store/workspaceStore';
import PluginRepositories from './PluginRepositories';

const mocks = vi.hoisted(() => ({ add: vi.fn(), addRemote: vi.fn(), addGit: vi.fn(), list: vi.fn(), preview: vi.fn(), refresh: vi.fn(), remove: vi.fn(), confirm: vi.fn(), announce: vi.fn() }));
vi.mock('@wailsjs/go/wailsapi/Plugins', () => ({ AddLocalRepository: mocks.add, AddGitRepository: mocks.addGit, AddRemoteRepository: mocks.addRemote, ListRepositories: mocks.list, RefreshRepository: mocks.refresh, PreviewRepositoryEntry: mocks.preview, RemoveRepository: mocks.remove }));
vi.mock('../hooks/useAnnouncer', () => ({ announce: mocks.announce, useAnnouncer: () => ({ announce: mocks.announce }) }));
vi.mock('../hooks/useConfirm', () => ({ useConfirm: () => mocks.confirm }));
vi.mock('react-i18next', () => ({ useTranslation: () => ({ t: (key: string, options?: { platform?: string }) => options?.platform ? key + ' · ' + options.platform : key, i18n: { language: 'en' } }) }));

vi.mock('../lib/commandPagePresentation', async importOriginal => {
  const actual = await importOriginal<typeof import('../lib/commandPagePresentation')>();
  return {...actual, usePagePresentationCommands: (options: Parameters<typeof actual.usePagePresentationCommands>[0]) => ({
    ...actual.usePagePresentationCommands(options),
    request: (id: Parameters<typeof options.open>[0]) => options.canOpen(id) && options.open(id),
  })};
});

const repo = { id: 'one', origin: 'folder', revision: 'reviewed', updated: new Date().toISOString(), indices: [{ format: 'cursor', name: 'sample-store', entries: [
  { name: 'first', version: '1', author: 'alice' }, { name: 'second', diagnostic: 'source' },
] }] };

describe('PluginRepositories', () => {
  it('searches the cached catalog and previews the selected source and revision from the keyboard', async () => {
    mocks.list.mockResolvedValue([repo]);
    mocks.preview.mockResolvedValue({ token: 'once' });
    const onPreview = vi.fn();
    const user = userEvent.setup();
    render(<PluginRepositories session="test" catalog onPreview={onPreview} />);
    expect(await screen.findByText('second')).toBeInTheDocument();
    await user.type(screen.getByLabelText('plugins.searchCatalog'), 'alice');
    expect(screen.queryByText('second')).toBeNull();
    const cell = screen.getByRole('gridcell', { name: /first/ });
    cell.focus();
    await user.keyboard('{Enter}');
    expect(mocks.preview).toHaveBeenCalledWith('one','reviewed','cursor','first');
    expect(onPreview).toHaveBeenCalledWith({ token: 'once' }, cell);
  });

  it('abre a variante única diretamente na leitura e devolve o foco ao fechar', async () => {
    const layout = vi.spyOn(HTMLElement.prototype, 'offsetParent', 'get').mockImplementation(function (this: HTMLElement) {
      return this.closest('[hidden], [aria-hidden="true"]') ? null : this.parentElement;
    });
    onTestFinished(() => layout.mockRestore());
    mocks.list.mockResolvedValue([repo]);
    const user = userEvent.setup();
    render(<PluginRepositories session="single-details" catalog onPreview={vi.fn()} />);
    const cell = await screen.findByRole('gridcell', { name: /first/ });
    act(() => cell.focus());
    const opener = within(screen.getByRole('toolbar')).getByRole('button', { name: 'plugins.pluginDetails' });
    await user.click(opener);
    const dialog = within(screen.getByRole('dialog'));
    expect(dialog.queryByRole('tablist')).toBeNull();
    expect(dialog.queryByText('common.status')).toBeNull();
    expect(dialog.queryByText('plugins.catalogAvailable')).toBeNull();
    await waitFor(() => expect(dialog.getByRole('document', { name: 'Cursor' })).toHaveFocus());
    await user.tab();
    expect(dialog.getByRole('button', { name: 'plugins.reviewPlatform · Cursor' })).toHaveFocus();
    await user.keyboard('{Escape}');
    await waitFor(() => expect(opener).toHaveFocus());
  });
  it('groups equivalent commit pins and keeps distinct Git selections visible', async () => {
    const sha = 'a'.repeat(40);
    const index = (format: string, gitRef: string, gitSha?: string) => ({
      format, name: 'catalog', entries: [{ name: 'kit', path: 'https://example.org/kit.git', gitRef, gitSha }],
    });
    mocks.list.mockResolvedValue([{ ...repo, indices: [
      index('claude-code', 'old', sha), index('copilot-cli', 'next', sha),
      index('cursor', sha), index('codex', 'next'),
    ] }]);
    render(<PluginRepositories session="pinned" catalog onFormOpenChange={vi.fn()} onPreview={vi.fn()} />);
    await waitFor(() => expect(screen.getAllByRole('gridcell', { name: 'kit' })).toHaveLength(3));
    expect(screen.getByRole('gridcell', { name: 'claude-code, copilot-cli' })).toBeInTheDocument();
  });
  it('groups declarations of one package and previews only the chosen index', async () => {
    const auth = useAuthStore.getState();
    const workspace = useWorkspaceStore.getState().workspace;
    const focus = vi.spyOn(document, 'hasFocus').mockReturnValue(true);
    onTestFinished(() => { focus.mockRestore(); useAuthStore.setState(auth, true); useWorkspaceStore.setState({workspace}); });
    useAuthStore.setState({isAuthenticated:true,user:{userId:'owner',sessionId:'session',role:'admin'}});
    useWorkspaceStore.setState({workspace:{id:'ws',name:'Workspace',activeTabId:'t',tabs:[]}});
    const target = (id: string) => capturePagePresentationTarget(() => '/plugins', id);
    const run = (id: string) => act(() => { expect(target(id)?.open(id)).toBe(true); });
    // jsdom has no layout. The modal verifies visibility before assigning initial focus.
    const visibleGrid = vi.spyOn(HTMLElement.prototype, 'offsetParent', 'get').mockImplementation(function (this: HTMLElement) {
      return !this.closest('[hidden], [aria-hidden="true"]') && this.closest('[role="grid"], [role="dialog"]') ? this.parentElement : null;
    });
    onTestFinished(() => visibleGrid.mockRestore());
    const entry = { name: 'shared', path: 'plugins/shared' };
    const index = (format: string, overrides = {}) => ({
      format, name: format + '-store', entries: [{ ...entry, ...overrides }],
    });
    mocks.list.mockResolvedValue([
      { ...repo, indices: [index('claude'), index('cursor', { author: 'ana', description: '## Manual do Cursor\n\n- **Configurar** [conta](https://example.test) ![diagrama](https://example.test/imagem)' }), index('codex', { diagnostic: 'policy' })] },
      { ...repo, id: 'two', indices: [index('claude'), index('cursor', { path: 'other/shared' })] },
    ]);
    mocks.preview.mockClear().mockResolvedValue({ token: 'chosen' });
    const onPreview = vi.fn();
    const user = userEvent.setup();
    const formChanged = vi.fn();
    render(<PluginRepositories session="multi-index" catalog onFormOpenChange={formChanged} onPreview={onPreview} />);
    await waitFor(() => expect(screen.getAllByRole('gridcell', { name: 'shared' })).toHaveLength(3));
    await user.type(screen.getByLabelText('plugins.searchCatalog'), 'ana');
    const cell = screen.getByRole('gridcell', { name: 'shared' });
    cell.focus();
    await user.keyboard('{Control>}c{/Control}');
    expect(await navigator.clipboard.readText()).toBe('shared');
    await user.keyboard('{Shift>}{F10}{/Shift}');
    await user.click(await screen.findByRole('menuitem',{name: 'plugins.pluginDetails'}));
    expect(formChanged).toHaveBeenLastCalledWith(true);
    const details = within(screen.getByRole('dialog'));
    expect(details.queryByRole('grid')).toBeNull();
    await waitFor(() => expect(details.getByRole('tab', { name: 'claude', selected: true })).toHaveFocus());
    await user.tab();
    await waitFor(() => expect(details.getByRole('document', { name: 'claude' })).toHaveFocus());
    await user.tab({ shift: true });
    expect(details.getByRole('tab', { name: 'claude' })).toHaveFocus();
    await user.keyboard('{ArrowRight}');
    expect(details.getByRole('tab', { name: 'Cursor', selected: true })).toHaveFocus();
    expect(details.getAllByRole('tabpanel')).toHaveLength(1);
    expect(details.getByRole('heading', { name: 'Manual do Cursor' })).toBeVisible();
    expect(details.getByRole('listitem')).toHaveTextContent('Configurar conta diagrama');
    expect(details.queryByRole('link')).toBeNull();
    expect(details.queryByRole('img')).toBeNull();
    await user.keyboard('{Enter}');
    await waitFor(() => expect(details.getByRole('document', { name: 'Cursor' })).toHaveFocus());
    await user.tab();
    expect(details.getByRole('button', { name: 'plugins.reviewPlatform · Cursor' })).toHaveFocus();
    expect(details.queryByRole('button', { name: / · Codex$/ })).toBeNull();
    expect(mocks.preview).not.toHaveBeenCalled();
    run('plugins.details.cancel');
    await waitFor(() => expect(cell).toHaveFocus());
    await user.keyboard('{Enter}');
    const variants = within(screen.getByRole('dialog'));
    await waitFor(() => expect(variants.getByRole('tab', {name:'claude', selected:true})).toHaveFocus());
    run('plugins.tab.previous');
    await waitFor(() => expect(variants.getByRole('document', {name:'Codex'})).toHaveFocus());
    expect(target('plugins.details.preview')).toBeUndefined();
    expect(variants.getByText('plugins.catalogPolicy')).toBeVisible();
    expect(variants.getByRole('button', {name: /Codex/})).toBeDisabled();
    run('plugins.tab.previous');
    let completePreview!: (value: {token: string}) => void;
    mocks.preview.mockImplementationOnce(() => new Promise(resolve => { completePreview = resolve; }));
    run('plugins.details.preview');
    expect(target('plugins.details.preview')).toBeUndefined();
    expect(variants.getByRole('tab', { name: 'Codex' })).toBeDisabled();
    expect(variants.getByRole('tab', { name: 'Cursor', selected: true })).toBeVisible();
    await act(async () => completePreview({ token: 'chosen' }));
    expect(mocks.preview).toHaveBeenCalledTimes(1);
    expect(mocks.preview).toHaveBeenCalledWith('one', 'reviewed', 'cursor', 'shared');
    expect(onPreview).toHaveBeenCalledWith({ token: 'chosen' }, cell);
    await user.clear(screen.getByLabelText('plugins.searchCatalog'));
    const rows = screen.getAllByRole('gridcell', { name: 'shared' });
    rows[0].focus();
    await user.keyboard('{ArrowDown}');
    await waitFor(() => expect(rows[1]).toHaveFocus());
    await user.click(within(rows[0]).getByRole('button', { name: 'shared' }));
    await user.keyboard('{Escape}');
    await waitFor(() => expect(rows[0]).toHaveFocus());
    await user.keyboard('{Enter}');
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: / · claude$/ }));
    expect(mocks.preview).toHaveBeenLastCalledWith('one', 'reviewed', 'claude', 'shared');
    visibleGrid.mockRestore();
  });

  it.each(['toolbar','context'])('instala a variante escolhida pelo menu %s após a prévia', async entrance => {
    const entry = {name:'shared', path:'shared', description:'Ferramentas da equipe'};
    mocks.list.mockResolvedValue([{...repo, indices:['claude-code','cursor','codex'].map(format => ({
      format, name:format, entries:[{...entry, version:'1.2', diagnostic:format === 'codex' ? 'policy' : ''}],
    }))}]);
    mocks.preview.mockClear().mockResolvedValue({token:'cursor-preview'});
    const user = userEvent.setup();
    const onPreview = vi.fn();
    render(<PluginRepositories session="multi" catalog onPreview={onPreview} />);
    const cell = await screen.findByRole('gridcell',{name:'shared'});
    act(() => cell.focus());
    const toolbar = within(screen.getByRole('toolbar'));
    await user.click(toolbar.getByRole('button',{name:'plugins.pluginDetails'}));
    expect(within(screen.getByRole('dialog')).getAllByText(entry.description).length).toBeGreaterThan(0);
    expect(mocks.preview).not.toHaveBeenCalled();
    await user.keyboard('{Escape}');
    if (entrance === 'toolbar') {
      await user.click(toolbar.getByRole('button',{name:'plugins.installFromCatalog'}));
    } else {
      fireEvent.contextMenu(cell);
      await user.click(await screen.findByRole('menuitem',{name:'plugins.installFromCatalog'}));
    }
    expect(await screen.findByRole('menuitem',{name:'Codex · 1.2'})).toBeDisabled();
    const label = entrance === 'toolbar' ? 'Claude Code' : 'Cursor';
    await user.click(screen.getByRole('menuitem',{name:label + ' · 1.2'}));
    expect(mocks.preview).toHaveBeenCalledWith('one','reviewed',entrance === 'toolbar' ? 'claude-code' : 'cursor','shared');
    expect(onPreview).toHaveBeenCalledTimes(1);
  });

  it('keeps the saved index visible after refresh failure and honors declined removal', async () => {
    mocks.list.mockResolvedValue([repo]);
    mocks.refresh.mockRejectedValue(new Error('offline'));
    mocks.confirm.mockResolvedValue(false);
    const user = userEvent.setup();
    render(<PluginRepositories session="test" catalog={false} onPreview={vi.fn()} />);
    await user.click(await screen.findByRole('button', { name: 'plugins.refreshRepo' }));
    expect(await screen.findByText('plugins.repositoryReadError')).toBeInTheDocument();
    expect(screen.getByText('folder')).toBeInTheDocument();
    await user.click(within(screen.getByRole('toolbar')).getByRole('button', { name: 'plugins.removeRepoNamed' }));
    await waitFor(() => expect(mocks.confirm).toHaveBeenCalled());
    expect(mocks.remove).not.toHaveBeenCalled();
  });
  it('keeps the cached catalog searchable when an automatic refresh fails', async () => {
    const stale = {...repo,updated:'2000-01-01T00:00:00Z'};
    mocks.list.mockResolvedValue([stale]);
    mocks.refresh.mockRejectedValueOnce(new Error('offline'));
    render(<PluginRepositories session="offline" catalog onPreview={vi.fn()} />);
    expect(await screen.findByText('plugins.catalogOffline')).toBeVisible();
    expect(screen.getByText('first')).toBeVisible();
    expect(mocks.refresh).toHaveBeenCalledWith(stale.id,stale.revision);
  });

  it('discovers new entries after checking a stale store while the catalog is open', async () => {
    const stale = {...repo,updated:'2000-01-01T00:00:00Z'};
    const fresh = {...repo,updated:new Date().toISOString(),indices:[{...repo.indices[0],entries:[{name:'new arrival'}]}]};
    mocks.list.mockResolvedValueOnce([stale]).mockResolvedValue([fresh]);
    mocks.refresh.mockResolvedValueOnce(undefined);
    render(<PluginRepositories session="new entries" catalog onPreview={vi.fn()} />);
    expect(await screen.findByText('new arrival')).toBeVisible();
    expect(screen.queryByText('first')).toBeNull();
  });

  it('publishes a completed refresh after the store form closes', async () => {
    let finish!: () => void;
    mocks.refresh.mockImplementationOnce(() => new Promise<void>(resolve => {finish=resolve;}));
    const stale={...repo,updated:'2000-01-01T00:00:00Z'};
    mocks.list.mockResolvedValueOnce([stale]).mockResolvedValue([{...repo,origin:'updated-folder'}]);
    const user=userEvent.setup();
    render(<PluginRepositories session="modal-refresh" catalog={false} onPreview={vi.fn()} />);
    await waitFor(()=>expect(finish).toBeDefined());
    await user.click(screen.getByRole('button',{name:'plugins.addRepo'}));
    await act(async()=>finish());
    await user.keyboard('{Escape}');
    expect(await screen.findByText('updated-folder')).toBeVisible();
  });

  it('retries the listing after the store was refreshed successfully', async () => {
    const stale={...repo,updated:'2000-01-01T00:00:00Z'};
    mocks.list.mockResolvedValueOnce([stale]).mockRejectedValueOnce(new Error('unavailable')).mockResolvedValue([{...repo,origin:'retry-result'}]);
    mocks.refresh.mockClear().mockResolvedValueOnce(undefined);
    render(<PluginRepositories session="retry-list" catalog={false} onPreview={vi.fn()} />);
    expect(await screen.findByText('plugins.catalogOffline')).toBeVisible();
    await act(async()=>{window.dispatchEvent(new Event('focus'));});
    expect(await screen.findByText('retry-result')).toBeVisible();
    expect(mocks.refresh).toHaveBeenCalledTimes(1);
  });

  it('scopes the vault choice to the address in the form', async () => {
    mocks.list.mockResolvedValue([]);
    const user = userEvent.setup();
    render(<PluginRepositories session="test" catalog={false} onPreview={vi.fn()} />);
    mocks.addRemote.mockResolvedValue(undefined);
    const opener = await screen.findByRole('button',{name:'plugins.addRepo'});
    await waitFor(() => expect(opener).toBeEnabled());
    await user.click(opener);
    await user.selectOptions(screen.getByRole('combobox'), 'remote');
    const address = screen.getByRole('textbox', {name:'plugins.archiveURL'});
    await waitFor(() => expect(address).toBeEnabled());
    await user.type(address, 'https://first.example/store.zip');
    const credential = screen.getByLabelText('plugins.archiveCredential');
    await user.click(credential);
    await user.clear(address);
    await user.type(address, 'https://second.example/store.zip');
    expect(credential).not.toBeChecked();
    await user.click(credential);
    await user.click(screen.getByRole('button', {name: 'plugins.addRemoteRepo'}));
    expect(mocks.addRemote).toHaveBeenCalledWith('https://second.example/store.zip', true);
    await waitFor(() => expect(mocks.announce).toHaveBeenCalledWith('plugins.repoUpdated'));
    expect(address).not.toBeInTheDocument();
  });

  it('sends a Git clone URL to the Git reader', async () => {
    mocks.list.mockResolvedValue([]);
    mocks.addGit.mockResolvedValue(undefined);
    const user=userEvent.setup();
    render(<PluginRepositories session="git" catalog={false} onPreview={vi.fn()} />);
    const add=screen.getByRole('button',{name:'plugins.addRepo'});
    await waitFor(()=>expect(add).toBeEnabled());
    await user.click(add);
    await user.selectOptions(screen.getByRole('combobox'),'git');
    await user.type(screen.getByRole('textbox',{name:'plugins.gitURL'}),'https://git.example.com/team/store.git');
    await user.click(screen.getByRole('button',{name:'plugins.addGit'}));
    expect(mocks.addGit).toHaveBeenCalledWith('https://git.example.com/team/store.git',false);
  });

  it('does not announce a publication after the folder picker is cancelled', async () => {
    mocks.announce.mockClear();
    mocks.list.mockResolvedValue([]);
    mocks.add.mockResolvedValue(false);
    render(<PluginRepositories session="cancel" catalog={false} onPreview={vi.fn()} />);
    const add = screen.getByRole('button', { name: 'plugins.addRepo' });
    await waitFor(() => expect(add).toBeEnabled());
    await userEvent.click(add);
    await userEvent.click(screen.getByRole('button',{name:'plugins.folderSource'}));
    expect(mocks.add).toHaveBeenCalled();
    expect(mocks.announce).not.toHaveBeenCalled();
  });

  it('restores focus when the store form closes with Escape', async () => {
    mocks.list.mockResolvedValue([]);
    const user = userEvent.setup();
    render(<PluginRepositories session="escape" catalog={false} onPreview={vi.fn()} />);
    const add = screen.getByRole('button', {name:'plugins.addRepo'});
    await waitFor(() => expect(add).toBeEnabled());
    await user.click(add);
    await user.keyboard('{Escape}');
    await waitFor(() => expect(add).toHaveFocus());
  });

  it('waits for a repository update when reopening the catalog', async () => {
    let finish!: () => void;
    mocks.refresh.mockImplementationOnce(() => new Promise<void>(resolve => { finish = resolve; }));
    mocks.list.mockReset().mockResolvedValueOnce([repo]).mockResolvedValue([]);
    const page = render(<PluginRepositories session="navigation" catalog={false} onPreview={vi.fn()} />);
    await userEvent.click(await screen.findByRole('button', { name: 'plugins.refreshRepo' }));
    page.unmount();
    render(<PluginRepositories session="navigation" catalog onPreview={vi.fn()} />);
    expect(mocks.list).toHaveBeenCalledTimes(1);
    await act(async () => finish());
    expect(await screen.findByText('plugins.catalogEmpty')).toBeVisible();
    expect(mocks.list).toHaveBeenCalledTimes(2);
  });

  it('navigates between repository rows and confirms removal for the focused row', async () => {
    mocks.list.mockResolvedValue([repo, { ...repo, id: 'two', origin: 'second folder' }]);
    mocks.confirm.mockResolvedValueOnce(true);
    mocks.remove.mockResolvedValue(undefined);
    const user = userEvent.setup();
    render(<PluginRepositories session="keyboard" catalog={false} onPreview={vi.fn()} />);
    const first = await screen.findByRole('gridcell', { name: 'folder' });
    expect(screen.getByRole('toolbar', { name: 'plugins.repositories' })).toBeVisible();
    first.focus();
    await user.keyboard('{ArrowDown}{ArrowRight}{ArrowRight}{ArrowRight}{Enter}');
    expect(mocks.remove).toHaveBeenCalledWith('two', 'reviewed');
  });

  it.each([true, false])('restores focus after removing the last repository (reload succeeds: %s)', async success => {
    let removed!: () => void;
    let finishRead!: () => void;
    mocks.list.mockReset().mockResolvedValueOnce([repo]).mockImplementationOnce(() => new Promise((resolve, reject) => {
      finishRead = () => success ? resolve([]) : reject(new Error('offline'));
    }));
    mocks.remove.mockImplementationOnce(() => new Promise<void>(resolve => { removed = resolve; }));
    mocks.confirm.mockResolvedValueOnce(true);
    const user = userEvent.setup();
    render(<PluginRepositories session="last" catalog={false} onPreview={vi.fn()} />);
    (await screen.findByRole('gridcell', { name: 'folder' })).focus();
    await user.keyboard('{ArrowRight}{ArrowRight}{ArrowRight}{Enter}');
    await act(async () => removed());
    expect(screen.queryByRole('gridcell', { name: 'folder' })).toBeNull();
    await act(async () => finishRead());
    expect(screen.getByRole('button', { name: 'plugins.addRepo' })).toHaveFocus();
  });

  it('navigates the whole catalog while rendering only nearby rows and the focused plugin', async () => {
    const height = vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockImplementation(function (this: HTMLElement) {
      return this.classList.contains('datagrid-body') ? 240 : 48;
    });
    try {
      const entries = Array.from({ length: 240 }, (_, index) => ({ name: 'sample-' + index }));
      mocks.list.mockResolvedValue([{ ...repo, indices: [{ ...repo.indices[0], entries }] }]);
      render(<PluginRepositories session="scroll" catalog onPreview={vi.fn()} />);
      const user = userEvent.setup();
      const grid = await screen.findByRole('grid', { name: 'plugins.catalog' });
      expect(grid).toHaveAttribute('aria-rowcount', '241');
      expect(screen.queryByText('sample-239')).toBeNull();
      act(() => grid.focus());
      const first = await screen.findByRole('gridcell', { name: 'sample-0' });
      await waitFor(() => expect(first).toHaveFocus());
      const scroller = first.closest('.datagrid-body')!;
      fireEvent.scroll(scroller, { target: { scrollTop: 4800 } });
      expect(await screen.findByText('sample-100')).toBeVisible();
      expect(first).toHaveFocus();
      await user.keyboard('{Control>}{End}{/Control}');
      const last = await screen.findByText('sample-239');
      await waitFor(() => expect(document.activeElement?.closest('[role="row"]')).toBe(last.closest('[role="row"]')));
      await user.keyboard('{Enter}');
      expect(mocks.preview).toHaveBeenCalledWith('one', 'reviewed', 'cursor', 'sample-239');
      await user.keyboard('{Control>}{Home}{/Control}');
      await waitFor(() => expect(screen.getByRole('gridcell', { name: 'sample-0' })).toHaveFocus());
      await user.keyboard('{PageDown}');
      await waitFor(() => expect(screen.getByRole('gridcell', { name: 'sample-10' })).toHaveFocus());
      await user.keyboard('{PageUp}');
      await waitFor(() => expect(screen.getByRole('gridcell', { name: 'sample-0' })).toHaveFocus());
      await user.keyboard('{ArrowDown}');
      await waitFor(() => expect(screen.getByRole('gridcell', { name: 'sample-1' })).toHaveFocus());
      await user.type(screen.getByLabelText('plugins.searchCatalog'), 'sample-231');
      expect(screen.getByText('sample-231')).toBeVisible();
      expect(screen.getByRole('grid')).toHaveAttribute('aria-rowcount', '2');
    } finally {
      height.mockRestore();
    }
  });
});