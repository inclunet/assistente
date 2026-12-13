import { test, expect } from '../fixtures';
import { pauseRAF, resumeRAF } from '../helpers/pauseRaf';

test.use({ trace: 'retain-on-failure' });

const now = new Date().toISOString();

const makeWorkspace = (tabs: Array<{ id: string; title: string; conversation_id: string; position: number }>, activeTab?: string, sequence = '1') => ({
  id: 'ws-1',
  name: 'Workspace',
  snapshot_epoch: 'e2e-workspace-epoch',
  snapshot_sequence: sequence,
  profile: '',
  created_at: now,
  last_used: now,
  tabs: {
    active: activeTab || tabs[0]?.id || 'tab-1',
    items: tabs.map(t => ({
      id: t.id,
      type: 'chat',
      conversation_id: t.conversation_id,
      title: t.title,
      position: t.position,
    })),
  },
});

const threeTabWorkspace = makeWorkspace([
  { id: 'tab-1', title: 'Conversa 1', conversation_id: '01970a9e-0001-7000-8000-000000000001', position: 0 },
  { id: 'tab-2', title: 'Conversa 2', conversation_id: '01970a9e-0002-7000-8000-000000000002', position: 1 },
  { id: 'tab-3', title: 'Conversa 3', conversation_id: '01970a9e-0003-7000-8000-000000000003', position: 2 },
]);

const threeTabWorkspaceTab2 = makeWorkspace(threeTabWorkspace.tabs.items.map((tab, position) => ({
  id: tab.id,
  title: tab.id === 'tab-2' ? 'Conversa 2 confirmada' : tab.title,
  conversation_id: tab.conversation_id,
  position,
})), 'tab-2', '2');

const fullTokenStats = {
  conversationId: '01970a9e-0001-7000-8000-000000000001',
  promptTokens: 500,
  completionTokens: 300,
  totalTokens: 800,
  contextTokens: 12800,
  messageCount: 5,
  mostUsedModel: 'gpt-4',
  contextUsage: 10,
  contextLimit: 128000,
  isNearLimit: false,
  isCritical: false,
  systemPromptEstimatedTokens: 100,
  summaryTokens: 0,
  messagesInContextTokens: 400,
  messagesOutOfContextTokens: 0,
  messagesInContextCount: 5,
  messagesOutOfContextCount: 0,
  toolsUsedCount: 0,
  toolBreakdown: [],
};

test.describe('Abas — fechar aba', () => {
  test('fechar aba via botão X remove do tablist', async ({ page, wails }) => {
    await wails.setResponse('GetActiveWorkspace', threeTabWorkspace);
    await wails.setResponse('RemoveWorkspaceTab', makeWorkspace([
      { id: 'tab-2', title: 'Conversa 2', conversation_id: '01970a9e-0002-7000-8000-000000000002', position: 0 },
      { id: 'tab-3', title: 'Conversa 3', conversation_id: '01970a9e-0003-7000-8000-000000000003', position: 1 },
    ], 'tab-2', '2'));

    await wails.waitForApp();

    // Verifica que as 3 abas existem
    const tabs = page.locator('button[role="tab"]');
    await expect(tabs).toHaveCount(3);

    // Hover na primeira aba para mostrar o botão de fechar
    const firstTabWrapper = page.locator('.ws-tabs__tab-wrapper').first();
    await firstTabWrapper.hover();

    const closeBtn = firstTabWrapper.locator('.ws-tabs__tab-close');
    await expect(closeBtn).toBeVisible();
    await closeBtn.click();

    // Verifica que RemoveWorkspaceTab foi chamado
    const log = await wails.getCallLog();
    const removeCalls = log.filter(c => c.fn === 'RemoveWorkspaceTab');
    expect(removeCalls.length).toBe(1);
  });

  test('aba única não pode ser fechada (botão X não aparece)', async ({ page, wails }) => {
    const singleTabWorkspace = makeWorkspace([
      { id: 'tab-1', title: 'Conversa única', conversation_id: '01970a9e-0001-7000-8000-000000000001', position: 0 },
    ]);
    await wails.setResponse('GetActiveWorkspace', singleTabWorkspace);

    await wails.waitForApp();

    const tabWrapper = page.locator('.ws-tabs__tab-wrapper');
    await tabWrapper.hover();

    // O botão de fechar não deve aparecer se é a única aba
    const closeBtn = tabWrapper.locator('.ws-tabs__tab-close');
    const isVisible = await closeBtn.isVisible().catch(() => false);
    expect(isVisible).toBe(false);
  });

  test('fechar via context menu', async ({ page, wails }) => {
    await wails.setResponse('GetActiveWorkspace', threeTabWorkspace);
    await wails.setResponse('RemoveWorkspaceTab', makeWorkspace([
      { id: 'tab-1', title: 'Conversa 1', conversation_id: '01970a9e-0001-7000-8000-000000000001', position: 0 },
      { id: 'tab-3', title: 'Conversa 3', conversation_id: '01970a9e-0003-7000-8000-000000000003', position: 1 },
    ], 'tab-1', '2'));

    await wails.waitForApp();

    const secondTab = page.locator('button[role="tab"]').nth(1);
    await secondTab.dispatchEvent('mousedown', { button: 2, buttons: 2, clientX: 16, clientY: 16 });
    await secondTab.dispatchEvent('contextmenu', { button: 2, buttons: 2, clientX: 16, clientY: 16 });

    // Menu de contexto aparece
    const menu = page.locator('[role="menu"]').first();
    if (!(await menu.isVisible().catch(() => false))) {
      await secondTab.click({ button: 'right' });
    }
    await expect(menu).toBeVisible({ timeout: 3_000 });

    const closeItem = menu.locator('[role="menuitem"]', { hasText: /fechar$/i });
    if (await closeItem.count() > 0) {
      await menu.locator('#close').evaluate((element: HTMLButtonElement) => element.click());

      const log = await wails.getCallLog();
      const removeCalls = log.filter(c => c.fn === 'RemoveWorkspaceTab');
      expect(removeCalls.length).toBe(1);
    }
  });
});

test.describe('Abas — trocar aba', () => {
  test('clicar em outra aba persiste seleção pelo RPC escopado', async ({ page, wails }) => {
    await wails.setResponse('GetActiveWorkspace', threeTabWorkspace);
    await wails.setResponse('SetActiveWorkspaceTabForWorkspace', threeTabWorkspaceTab2);
    await wails.setResponse('EnsureConversation', {
      id: '01970a9e-0002-7000-8000-000000000002',
      title: 'Conversa 2',
      created_at: now,
      updated_at: now,
      messages: [],
      message_count: 0,
    });

    await wails.waitForApp();

    // Aba 1 deve estar ativa
    const firstTab = page.locator('button[role="tab"]').first();
    await expect(firstTab).toHaveAttribute('aria-selected', 'true');

    // Clica na segunda aba
    const secondTab = page.locator('button[role="tab"]').nth(1);
    await secondTab.click();

    const log = await wails.getCallLog();
    const setCalls = log.filter(c => c.fn === 'SetActiveWorkspaceTabForWorkspace');
    expect(setCalls).toHaveLength(1);
    expect(setCalls[0].args).toEqual(['ws-1', 'tab-2']);
    await expect(secondTab).toHaveAttribute('aria-selected', 'true');
    // O snapshot confirmado, não a troca otimista, fornece este título.
    await expect(secondTab).toContainText('Conversa 2 confirmada');
  });

  test('atalhos de troca de aba são bloqueados quando há modal genérico aberto', async ({ page, wails }) => {
    await wails.setResponse('GetActiveWorkspace', threeTabWorkspace);
    await wails.setResponse('GetConversationTokenStats', fullTokenStats);
    await wails.setResponse('SetActiveWorkspaceTabForWorkspace', threeTabWorkspaceTab2);

    await wails.waitForApp();

    const firstTab = page.locator('button[role="tab"]').first();
    await expect(firstTab).toHaveAttribute('aria-selected', 'true');

    const tokenStatsButton = page.locator('.token-stats-button');
    await expect(tokenStatsButton).toBeVisible({ timeout: 5_000 });
    await expect(tokenStatsButton).toBeEnabled({ timeout: 5_000 });
    await tokenStatsButton.click();

    const dialog = page.locator('.modal-overlay[role="dialog"]');
    await expect(dialog).toBeVisible({ timeout: 7_000 });

    await page.keyboard.press('Control+PageDown');
    await page.keyboard.press('Control+2');

    await expect(dialog).toBeVisible();
    await expect(firstTab).toHaveAttribute('aria-selected', 'true');

    const log = await wails.getCallLog();
    const setCalls = log.filter(c => c.fn === 'SetActiveWorkspaceTabForWorkspace');
    expect(setCalls.length).toBe(0);
  });

  test('navegação por teclado (ArrowRight/Left) entre abas', async ({ page, wails }) => {
    await wails.setResponse('GetActiveWorkspace', threeTabWorkspace);
    await wails.setResponse('SetActiveWorkspaceTabForWorkspace', threeTabWorkspaceTab2);

    await wails.waitForApp();
    await pauseRAF(page);

    // Foca na aba ativa
    const firstTab = page.locator('button[role="tab"]').first();
    await firstTab.click();
    await firstTab.focus();
    await expect(firstTab).toBeFocused({ timeout: 2_000 });

    // ArrowRight deve mover foco para a próxima aba
    await page.keyboard.press('ArrowRight');

    const secondTab = page.locator('button[role="tab"]').nth(1);
    await expect(secondTab).toBeFocused({ timeout: 3_000 });
    await resumeRAF(page);
  });
});

test.describe('Abas — renomear', () => {
  test('F2 ativa modo de edição da aba', async ({ page, wails }) => {
    await wails.setResponse('GetActiveWorkspace', threeTabWorkspace);

    await wails.waitForApp();

    // Foca na primeira aba
    const firstTab = page.locator('button[role="tab"]').first();
    await firstTab.click();
    await firstTab.focus();

    // F2 para renomear
    await firstTab.press('F2');

    // Input de edição deve aparecer
    const editInput = page.locator('.ws-tabs__tab-edit');
    await expect(editInput).toBeVisible({ timeout: 3_000 });
  });

  test('Enter confirma renomeação e chama UpdateWorkspaceTab', async ({ page, wails }) => {
    await wails.setResponse('GetActiveWorkspace', threeTabWorkspace);
    await wails.setResponse('UpdateWorkspaceTab', undefined);

    await wails.waitForApp();

    const firstTab = page.locator('button[role="tab"]').first();
    await firstTab.click();
    await firstTab.focus();
    await expect(firstTab).toBeFocused();
    await firstTab.press('F2');

    const editInput = page.locator('.ws-tabs__tab-edit');
    await expect(editInput).toBeVisible({ timeout: 3_000 });
    await expect(editInput).toBeFocused({ timeout: 1_000 });

    // Limpa e digita novo título
    await editInput.fill('Conversa Renomeada');
    await page.waitForTimeout(50);
    await editInput.press('Enter');

    // Verifica que UpdateWorkspaceTab foi chamado
    await page.waitForFunction(() => {
      return window.__wailsMock.getCallLog().some(
        (c: { fn: string }) => c.fn === 'UpdateWorkspaceTab'
      );
    }, { timeout: 5_000 });

    const log = await wails.getCallLog();
    const updateCalls = log.filter(c => c.fn === 'UpdateWorkspaceTab');
    expect(updateCalls.length).toBeGreaterThanOrEqual(1);
    expect(updateCalls[0].args).toEqual(['tab-1', { title: 'Conversa Renomeada', expected_workspace_id: 'ws-1' }]);
    await expect(page.locator('button[role="tab"]').first()).toContainText('Conversa Renomeada');
  });

  test('blur confirma renomeação ao clicar fora do campo', async ({ page, wails }) => {
    await wails.setResponse('GetActiveWorkspace', threeTabWorkspace);
    await wails.setResponse('UpdateWorkspaceTab', undefined);

    await wails.waitForApp();

    const firstTab = page.locator('button[role="tab"]').first();
    await firstTab.click();
    await firstTab.focus();
    await firstTab.press('F2');

    const editInput = page.locator('.ws-tabs__tab-edit');
    await expect(editInput).toBeVisible({ timeout: 3_000 });
    await expect(editInput).toBeFocused({ timeout: 1_000 });

    await editInput.fill('Conversa via blur');
    await page.getByRole('button', { name: /workspace options/i }).click();

    await page.waitForFunction(() => {
      return window.__wailsMock.getCallLog().some(
        (c: { fn: string }) => c.fn === 'UpdateWorkspaceTab'
      );
    }, { timeout: 5_000 });

    await expect(editInput).not.toBeVisible({ timeout: 3_000 });

    const log = await wails.getCallLog();
    const updateCalls = log.filter(c => c.fn === 'UpdateWorkspaceTab');
    expect(updateCalls.length).toBeGreaterThanOrEqual(1);
  });

  test('Escape cancela renomeação sem salvar', async ({ page, wails }) => {
    await wails.setResponse('GetActiveWorkspace', threeTabWorkspace);

    await wails.waitForApp();

    const firstTab = page.locator('button[role="tab"]').first();
    await firstTab.click();
    await firstTab.focus();
    await firstTab.press('F2');

    const editInput = page.locator('.ws-tabs__tab-edit');
    await expect(editInput).toBeVisible({ timeout: 3_000 });
    await expect(editInput).toBeFocused({ timeout: 1_000 });

    await editInput.fill('Título que será cancelado');
    await page.waitForTimeout(50);
    await editInput.press('Escape');

    await expect(editInput).not.toBeVisible({ timeout: 3_000 });

    // Verifica que NÃO houve chamada de update
    const log = await wails.getCallLog();
    const updateCalls = log.filter(c => c.fn === 'UpdateWorkspaceTab');
    expect(updateCalls.length).toBe(0);
  });

  test('renomear via context menu', async ({ page, wails }) => {
    await wails.setResponse('GetActiveWorkspace', threeTabWorkspace);
    await wails.setResponse('UpdateWorkspaceTab', undefined);

    await wails.waitForApp();

    // Right-click na primeira aba
    const firstTab = page.locator('button[role="tab"]').first();
    await firstTab.dispatchEvent('mousedown', { button: 2, buttons: 2, clientX: 16, clientY: 16 });
    await firstTab.dispatchEvent('contextmenu', { button: 2, buttons: 2, clientX: 16, clientY: 16 });

    const menu = page.locator('[role="menu"]').first();
    await expect(menu).toBeVisible({ timeout: 3_000 });
    const renameItem = menu.locator('[role="menuitem"]', { hasText: /renomear|rename/i });
    await expect(renameItem).toHaveCount(1);
    await renameItem.click();

    const editInput = page.locator('.ws-tabs__tab-edit');
    await expect(editInput).toBeVisible({ timeout: 3_000 });
    await editInput.fill('Renomeada pelo menu');
    await editInput.press('Enter');
    await expect(page.locator('button[role="tab"]').first()).toContainText('Renomeada pelo menu');

    const log = await wails.getCallLog();
    const updateCalls = log.filter(c => c.fn === 'UpdateWorkspaceTab');
    expect(updateCalls).toHaveLength(1);
    expect(updateCalls[0].args).toEqual(['tab-1', { title: 'Renomeada pelo menu', expected_workspace_id: 'ws-1' }]);
  });
});

test.describe('Abas — reordenar com teclado', () => {
  test('Alt+Right move aba para a direita', async ({ page, wails }) => {
    await wails.setResponse('GetActiveWorkspace', threeTabWorkspace);
    await wails.setResponse('ReorderWorkspaceTabs', undefined);

    await wails.waitForApp();

    const firstTab = page.locator('button[role="tab"]').first();
    await firstTab.click();
    await firstTab.focus();
    await expect(firstTab).toBeFocused({ timeout: 2_000 });

    // Alt+Right move para direita
    await page.keyboard.press('Alt+ArrowRight');

    await page.waitForFunction(() => {
      return window.__wailsMock.getCallLog().some(
        (c: { fn: string }) => c.fn === 'ReorderWorkspaceTabs'
      );
    }, { timeout: 5_000 });

    const log = await wails.getCallLog();
    const reorderCalls = log.filter(c => c.fn === 'ReorderWorkspaceTabs');
    expect(reorderCalls.length).toBeGreaterThanOrEqual(1);
    expect(reorderCalls[0].args).toEqual([['tab-2', 'tab-1', 'tab-3']]);
    const tabs = page.locator('button[role="tab"]');
    await expect(tabs.nth(0)).toContainText('Conversa 2');
    await expect(tabs.nth(1)).toContainText('Conversa 1');
  });

  test('Alt+Left no início toca bump (não reordena)', async ({ page, wails }) => {
    await wails.setResponse('GetActiveWorkspace', threeTabWorkspace);

    await wails.waitForApp();

    const firstTab = page.locator('button[role="tab"]').first();
    await firstTab.focus();

    // Alt+Left no início — não deve reordenar
    await page.keyboard.press('Alt+ArrowLeft');

    const log = await wails.getCallLog();
    const reorderCalls = log.filter(c => c.fn === 'ReorderWorkspaceTabs');
    expect(reorderCalls.length).toBe(0);
  });
});

test.describe('Abas — close others via context menu', () => {
  test('fechar outras abas mantém apenas a selecionada', async ({ page, wails }) => {
    await wails.setResponse('GetActiveWorkspace', threeTabWorkspace);
    await wails.waitForApp();
    await page.evaluate((initial) => {
      let current = initial;
      window.__wailsMock.setResponse('RemoveWorkspaceTab', (tabId: string) => {
        if (tabId === 'tab-1' || !current.tabs.items.some((tab) => tab.id === tabId)) {
          throw new Error('Unexpected tab removal');
        }
        current = {
          ...current,
          snapshot_sequence: String(Number(current.snapshot_sequence) + 1),
          tabs: {
            active: 'tab-1',
            items: current.tabs.items.filter((tab) => tab.id !== tabId)
              .map((tab, position) => ({ ...tab, position })),
          },
        };
        return structuredClone(current);
      });
    }, threeTabWorkspace);

    // Right-click na primeira aba
    const firstTab = page.locator('button[role="tab"]').first();
    await firstTab.click({ button: 'right' });

    const menu = page.locator('[role="menu"]').first();
    await expect(menu).toBeVisible({ timeout: 3_000 });

    // Clica em "Fechar outras"
    const closeOthersItem = menu.locator('[role="menuitem"]', { hasText: /fechar outras|close other/i });
    await expect(closeOthersItem).toHaveCount(1);
    await closeOthersItem.click();
    await expect(page.locator('.ws-tabs button[role="tab"]')).toHaveCount(1);
    await expect(page.locator('.ws-tabs button[role="tab"]')).toHaveAttribute('data-tab-value', 'tab-1');
    await expect(page.locator('.ws-tabs button[role="tab"]')).toHaveAttribute('aria-selected', 'true');
    const log = await wails.getCallLog();
    const removeCalls = log.filter(c => c.fn === 'RemoveWorkspaceTab');
    expect(removeCalls.map(call => call.args)).toEqual([['tab-2'], ['tab-3']]);
  });
});
