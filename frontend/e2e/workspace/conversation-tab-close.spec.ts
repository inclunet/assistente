import { expect, test } from '../fixtures';

const tab = (id: string, position: number) => ({ id, type: 'chat', title: id, position, conversation_id: '' });
const first = tab('first-chat', 0);
const second = tab('second-chat', 1);
function snapshot(sequence: number, active: string, items: typeof first[]) {
  return { id: 'ws-1', name: 'Workspace', snapshot_epoch: 'e2e-close', snapshot_sequence: String(sequence), tabs: { active, items } };
}
const closed = (workspace: ReturnType<typeof snapshot>, tabId: string) => ({
  workspace, tabId, userId: 'user-e2e', sessionId: 'session-e2e',
});

test('fechamento por ferramenta leva o foco ao compositor da sucessora já visitada', async ({ page, wails }) => {
  await wails.setResponse('GetActiveWorkspace', snapshot(1, second.id, [first, second]));
  await wails.waitForApp();
  const input = (id: string) => page.locator(`.ws-content__panel[data-tab-id="${id}"] textarea`);
  await input(second.id).focus();
  await wails.emit('workspace:switched', snapshot(2, first.id, [first, second]));
  await input(first.id).focus();
  const event = closed(snapshot(3, second.id, [second]), first.id);
  await wails.emit('workspace:tool_tab_closed', { ...event, sessionId: 'previous-session' });
  await expect(input(first.id)).toBeFocused();
  await wails.emit('workspace:tool_tab_closed', event);
  await expect(input(second.id)).toBeFocused();
  await expect(input(first.id)).toHaveCount(0);
});

test('última aba entrega o foco ao novo chat vazio', async ({ page, wails }) => {
  await wails.setResponse('GetActiveWorkspace', snapshot(1, first.id, [first]));
  await wails.waitForApp();
  await page.locator('.chat-input textarea').focus();
  await wails.emit('workspace:tool_tab_closed', closed(snapshot(2, second.id, [second]), first.id));
  await expect(page.locator(`.ws-content__panel[data-tab-id="${second.id}"] textarea`)).toBeFocused();
});

test('fechar a aba sob um diálogo mantém o foco na decisão', async ({ page, wails }) => {
  await wails.setResponse('GetActiveWorkspace', snapshot(1, first.id, [first, second]));
  await wails.waitForApp();
  await page.locator('.chat-input textarea').focus();
  await wails.emit('tool:questionnaire', {
    id: 'confirm', title: 'Decisão', kind: 'decision', description: 'Confirme a ação.', questions: [],
    allowCancel: true, actions: [{ id: 'apply', label: 'Confirmar', primary: true }],
  });
  const action = page.getByRole('alertdialog').getByRole('button', { name: 'Confirmar', exact: true });
  await action.focus();
  await wails.emit('workspace:tool_tab_closed', closed(snapshot(2, second.id, [second]), first.id));
  await expect(page.locator(`.ws-content__panel[data-tab-id="${first.id}"]`)).toHaveCount(0);
  await expect(action).toBeFocused();
});

test('fechar aba inativa preserva a seleção e o foco do usuário', async ({ page, wails }) => {
  await wails.setResponse('GetActiveWorkspace', snapshot(1, first.id, [first, second]));
  await wails.waitForApp();
  const button = page.getByRole('tab', { selected: true });
  await button.focus();
  await wails.emit('workspace:tool_tab_closed', closed(snapshot(2, first.id, [first]), second.id));
  await expect(page.getByRole('tab')).toHaveCount(1);
  await expect(button).toBeFocused();
});

test('ao fechar editor preparado o foco chega ao compositor da sucessora', async ({ page, wails }) => {
  const editor = { ...first, type: 'editor', state: { displayMode: 'view' } };
  await wails.setResponse('GetActiveWorkspace', snapshot(1, second.id, [editor, second]));
  await wails.waitForApp();
  await page.locator('.chat-input textarea').focus();
  await wails.emit('workspace:switched', snapshot(2, first.id, [editor, second]));
  const panel = page.locator('.ws-content__panel[data-tab-type="editor"]');
  await panel.focus();
  await wails.emit('workspace:prepare_editor_close', {
    requestId: 'test-close', sessionId: 'session-e2e', workspaceId: 'ws-1', tabId: first.id,
  });
  await expect(panel).toHaveAttribute('inert', '');
  await wails.emit('workspace:tool_tab_closed', closed(snapshot(3, second.id, [second]), first.id));
  await wails.emit('workspace:editor_close_finished:test-close', null);
  await expect(page.locator('.chat-input textarea')).toBeFocused();
});
