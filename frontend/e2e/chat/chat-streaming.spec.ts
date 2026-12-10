import { test, expect } from '../fixtures';
import {
  chatClearCommand,
  chatClearHandoff,
  chatClearMapGeneration,
  chatClearShortcut,
  chatClearTicket,
  configureChatClearCommand,
  installChatClearCommitCallback,
  waitForChatClearCommit,
} from '../helpers/chatClearCommand';

const now = new Date().toISOString();
const conversationId = '01926b90-0000-7000-8000-000000000001';
const initialUserMessageId = '01968740-1234-7000-8000-000000000002';
const initialAssistantMessageId = '01968740-1234-7000-8000-000000000003';
const firstFailedUserMessageId = '01968740-1234-7000-8000-000000000004';
const firstFailedAssistantMessageId = '01968740-1234-7000-8000-000000000005';
const secondAttemptUserMessageId = '01968740-1234-7000-8000-000000000006';
const secondAttemptAssistantMessageId = '01968740-1234-7000-8000-000000000007';
const retryAssistantMessageId = '01968740-1234-7000-8000-000000000008';

const baseConversation = {
  id: conversationId,
  title: 'Test Conversation',
  created_at: now,
  updated_at: now,
  messages: [],
  message_count: 1,
};

const userMessage = {
  message: {
    id: initialUserMessageId,
    conversationId,
    role: 'user',
    content: 'Olá!',
    createdAt: now,
  },
  children: [],
};

test.describe('Chat — streaming multi-segmento', () => {
  test('retoma texto e estado de execução após visitar configurações durante streaming', async ({ page, wails }) => {
    await wails.setTimelineRows([userMessage]);
    await wails.setResponse('SendMessage', initialAssistantMessageId);
    await wails.setResponse('EnsureConversation', baseConversation);
    await wails.waitForApp();
    const textarea = page.locator('.chat-input__textarea');
    await textarea.fill('Continue enquanto consulto configurações');
    await textarea.press('Enter');
    await page.waitForFunction(() => window.__wailsMock.getCallLog().some(call => call.fn === 'SendMessage'));
    const identity = { conversationId, executionId: '01968740-1234-7000-8000-000000000009', turnId: initialUserMessageId, assistantMessageId: initialAssistantMessageId, messageId: initialAssistantMessageId };
    await wails.emit('chat:stream', { ...identity, delta: 'Primeiro trecho.', reset: true, sequence: 0 });
    await expect(page.getByText('Primeiro trecho.', { exact: true })).toBeVisible();
    await page.evaluate(() => {
      window.location.hash = '/settings';
    });
    await expect(textarea).toHaveCount(0);
    await wails.emit('chat:stream', { ...identity, delta: ' Recebido em configurações.', sequence: 1 });
    await page.goBack();
    await expect(page.getByText('Primeiro trecho. Recebido em configurações.', { exact: true })).toBeVisible();
    await wails.emit('chat:stream', { ...identity, delta: ' Recebido após voltar.', sequence: 2 });
    await expect(page.getByText('Primeiro trecho. Recebido em configurações. Recebido após voltar.', { exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: /Cancel generation|Cancelar geração/ })).toBeVisible();
    const calls = await wails.getCallLog();
    const request = calls.filter(call => call.fn === 'Open').at(-1)!.args[0] as { surfaceId: string };
    await wails.emit('chat:timeline_closed', { conversationId, surfaceId: request.surfaceId, windowId: request.surfaceId });
    await expect.poll(async () => (await wails.getCallLog()).filter(call => call.fn === 'Open').length)
      .toBe(calls.filter(call => call.fn === 'Open').length + 1);
    await wails.emit('chat:stream', { ...identity, delta: ' Retomado após reconectar.', sequence: 3 });
    await expect(page.getByText('Primeiro trecho. Recebido em configurações. Recebido após voltar. Retomado após reconectar.', { exact: true })).toBeVisible();
    await expect(page.getByRole('alertdialog')).toHaveCount(0);
  });

  test('mantém progresso visível antes do término de duas rodadas', async ({ page, wails }) => {
    await wails.setTimelineRows([userMessage]);
    await wails.setResponse('SendMessage', initialAssistantMessageId);
    await wails.setResponse('EnsureConversation', baseConversation);
    await wails.waitForApp();
    const textarea = page.locator('.chat-input__textarea');
    await expect(textarea).toBeEditable();
    await textarea.fill('Consulte duas fontes');
    await textarea.press('Enter');
    await page.waitForFunction(() => window.__wailsMock.getCallLog().some((call: { fn: string }) => call.fn === 'SendMessage'));
    const identity = { conversationId, turnId: initialUserMessageId, assistantMessageId: initialAssistantMessageId };
    await wails.emit('chat:stream', { ...identity, messageId: initialAssistantMessageId, delta: 'Vou consultar a primeira fonte.', reset: true, sequence: 0 });
    await wails.emit('chat:tool_start', { ...identity, name: 'fonte_um', callId: 'progress-1' });
    await expect(page.locator('.tool-calls-section__item--running')).toBeVisible();
    await expect(page.getByText('Vou consultar a primeira fonte.', { exact: true })).toBeVisible();
    await expect(page.getByText(/Turno sem resposta do assistente|Turn without an assistant response/)).toHaveCount(0);

    await wails.emit('chat:tool_end', { ...identity, name: 'fonte_um', callId: 'progress-1', status: 'ok' });
    await wails.emit('chat:segment_done', { ...identity, content: 'Vou consultar a primeira fonte.', hasMore: true });
    await expect(page.getByText(/Aguardando a próxima etapa do assistente|Waiting for the assistant’s next step/)).toBeVisible();
    await wails.emit('chat:stream', { ...identity, messageId: initialAssistantMessageId, delta: 'Agora consulto a segunda fonte.', reset: true, sequence: 0 });
    await wails.emit('chat:tool_start', { ...identity, name: 'fonte_dois', callId: 'progress-2' });
    await expect(page.locator('.tool-calls-section__item--running')).toBeVisible();
    await expect(page.getByText('Vou consultar a primeira fonte.', { exact: true })).toBeVisible();
    await expect(page.getByText('Agora consulto a segunda fonte.', { exact: true })).toBeVisible();
    // A ferramenta permanece pendente: nenhuma conclusão é necessária para exibir progresso.
    await expect(page.getByText(/Turno sem resposta do assistente|Turn without an assistant response/)).toHaveCount(0);
  });

  test('exibe segmentos text → tool → text em sequência', async ({ page, wails }) => {
    await wails.setTimelineRows([userMessage]);
    await wails.setResponse('SendMessage', initialAssistantMessageId);
    await wails.setResponse('EnsureConversation', baseConversation);

    await wails.waitForApp();
    await page.waitForSelector('.chat-message', { timeout: 5_000 });

    const textarea = page.locator('.chat-input__textarea');
    await textarea.fill('Pesquise sobre IA');
    await textarea.press('Enter');

    // Inicia streaming (conteúdo vazio para criar o container do assistente)
    await wails.emit('chat:stream', {
      conversationId,
      messageId: initialAssistantMessageId,
      content: '',
      done: false,
    });

    // Tool call dentro do stream (conversationId obrigatório para filtro backend-driven)
    await wails.emit('chat:tool_start', {
      conversationId,
      assistantMessageId: initialAssistantMessageId,
      name: 'search_web',
      callId: 'tc-seg-1',
      args: '{"query":"inteligência artificial"}',
    });

    const toolSection = page.locator('.tool-calls-section');
    await expect(toolSection).toBeVisible({ timeout: 5_000 });

    await wails.emit('chat:tool_end', {
      conversationId,
      assistantMessageId: initialAssistantMessageId,
      callId: 'tc-seg-1',
      name: 'search_web',
      status: 'success',
      summary: 'Encontrados 5 resultados',
    });

    // Após tool_end, a seção deve continuar visível (streaming ainda ativo)
    await expect(toolSection).toBeVisible({ timeout: 3_000 });

    // Texto final pós-tool
    await wails.emit('chat:stream', {
      conversationId,
      messageId: initialAssistantMessageId,
      content: 'Baseado na pesquisa, a IA é uma tecnologia que...',
      done: true,
    });

    await wails.emit('chat:done', {
      conversationId,
      assistantMessageId: initialAssistantMessageId,
      hadToolCalls: true,
    });

    // Após chat:done, o input deve estar habilitado
    await page.waitForFunction(() => {
      const ta = document.querySelector('.chat-input__textarea') as HTMLTextAreaElement;
      return ta && !ta.disabled;
    }, { timeout: 5_000 });
  });

  test('chat:done reabilita o input para nova mensagem', async ({ page, wails }) => {
    await wails.setTimelineRows([userMessage]);
    await wails.setResponse('SendMessage', initialAssistantMessageId);
    await wails.setResponse('EnsureConversation', baseConversation);

    await wails.waitForApp();
    await page.waitForSelector('.message-node', { timeout: 5_000 });

    const textarea = page.locator('.chat-input__textarea');
    await textarea.fill('Teste');
    await textarea.press('Enter');

    // Simula stream do backend: resposta do assistente
    await wails.emit('chat:stream', {
      conversationId,
      messageId: initialAssistantMessageId,
      content: 'Resposta completa.',
      done: true,
    });
    await wails.emit('chat:done', {
      conversationId,
      assistantMessageId: initialAssistantMessageId,
      hadToolCalls: false,
    });

    // Aguarda o React processar (isLoading → false)
    await page.waitForFunction(() => {
      const ta = document.querySelector('.chat-input__textarea') as HTMLTextAreaElement;
      return ta && !ta.disabled;
    }, { timeout: 5_000 });

    // Agora deve poder digitar de novo
    await textarea.fill('Segunda mensagem');
    await expect(textarea).toHaveValue('Segunda mensagem');
  });
});

test.describe('Chat — erro no envio', () => {
  test('exibe mensagem de erro quando SendMessage falha', async ({ page, wails }) => {
    await wails.setResponse('EnsureConversation', baseConversation);
    await wails.waitForApp();

    // Configura SendMessage para rejeitar
    await wails.setError('SendMessage', 'Network error');

    const textarea = page.locator('.chat-input__textarea');
    await expect(textarea).toBeEditable({ timeout: 5_000 });
    await textarea.click();
    await textarea.fill('Mensagem que vai falhar');
    await expect.poll(async () => textarea.inputValue()).toBe('Mensagem que vai falhar');
    await textarea.press('Enter');
    await page.waitForFunction(() => {
      return window.__wailsMock.getCallLog().some(
        (c: { fn: string }) => c.fn === 'SendMessage',
      );
    }, { timeout: 5_000 });

    const errorMessage = page.locator('.ant-alert, .chat-message').filter({ hasText: /Network error/ });
    await expect(errorMessage).toBeVisible({ timeout: 5_000 });
  });

  test('input é reabilitado após erro de envio', async ({ page, wails }) => {
    await wails.setResponse('EnsureConversation', baseConversation);
    await wails.waitForApp();

    await wails.setError('SendMessage', 'Timeout');

    const textarea = page.locator('.chat-input__textarea');
    await expect(textarea).toBeEditable({ timeout: 5_000 });
    await textarea.click();
    await textarea.fill('Mensagem com erro');
    await expect.poll(async () => textarea.inputValue()).toBe('Mensagem com erro');
    await textarea.press('Enter');
    await page.waitForFunction(() => {
      return window.__wailsMock.getCallLog().some(
        (c: { fn: string }) => c.fn === 'SendMessage',
      );
    }, { timeout: 5_000 });

    // Aguarda o erro aparecer
    await page.locator('.ant-alert, .chat-message').filter({ hasText: /Timeout/ }).waitFor({ timeout: 5_000 });

    // Input deve ser reabilitado (isLoading → false)
    await page.waitForFunction(() => {
      const ta = document.querySelector('.chat-input__textarea') as HTMLTextAreaElement;
      return ta && !ta.disabled;
    }, { timeout: 5_000 });

    // Pode digitar uma nova mensagem
    await textarea.fill('Nova tentativa');
    await expect(textarea).toHaveValue('Nova tentativa');
  });

  test('mensagem de erro contém detalhes do erro original', async ({ page, wails }) => {
    await wails.setResponse('EnsureConversation', baseConversation);
    await wails.waitForApp();

    await wails.setError('SendMessage', 'Connection refused: server unavailable');

    const textarea = page.locator('.chat-input__textarea');
    await expect(textarea).toBeEditable({ timeout: 5_000 });
    await textarea.click();
    await textarea.fill('Teste');
    await expect.poll(async () => textarea.inputValue()).toBe('Teste');
    await textarea.press('Enter');
    await page.waitForFunction(() => {
      return window.__wailsMock.getCallLog().some(
        (c: { fn: string }) => c.fn === 'SendMessage',
      );
    }, { timeout: 5_000 });

    // A mensagem de erro deve conter o texto do erro
    const errorMessage = page.locator('.ant-alert, .chat-message').filter({ hasText: 'Connection refused' });
    await expect(errorMessage).toBeVisible({ timeout: 5_000 });
  });

  test('erro no stream seguido de novo envio não gera duplicate key no histórico', async ({ page, wails }) => {
    const consoleWarnings: string[] = [];
    page.on('console', (msg) => {
      const text = msg.text();
      if (text.includes('Encountered two children with the same key')) {
        consoleWarnings.push(text);
      }
    });

    await wails.setResponse('EnsureConversation', baseConversation);
    await wails.setResponse('SendMessage', initialAssistantMessageId);
    await wails.waitForApp();

    const textarea = page.locator('.chat-input__textarea');
    await expect(textarea).toBeEditable({ timeout: 5_000 });

    await textarea.click();
    await textarea.fill('primeira falha');
    await textarea.press('Enter');
    await page.waitForFunction(
      () => window.__wailsMock.getCallLog().filter((c) => c.fn === 'SendMessage').length >= 1,
      undefined,
      { timeout: 5_000 },
    );

    await wails.emit('chat:messages_ready', {
      conversationId,
      userMessageId: firstFailedUserMessageId,
      userContent: 'primeira falha',
    });
    await wails.emit('chat:stream', {
      conversationId,
      messageId: firstFailedAssistantMessageId,
      content: 'resposta parcial',
      done: false,
    });
    await wails.emit('chat:stream', {
      conversationId,
      messageId: firstFailedAssistantMessageId,
      error: '500 Internal Server Error',
    });
    await expect(page.locator('.chat-message').filter({ hasText: /resposta parcial/ })).toBeVisible({ timeout: 5_000 });

    await textarea.fill('segunda tentativa');
    await textarea.press('Enter');
    await page.waitForFunction(
      () => window.__wailsMock.getCallLog().filter((c) => c.fn === 'SendMessage').length >= 2,
      undefined,
      { timeout: 5_000 },
    );

    // Um terminal atrasado do envio anterior não pode encerrar o novo controller.
    const sends = (await wails.getCallLog()).filter((call) => call.fn === 'SendMessage');
    const previousParams = sends[0].args[3] as { surfaceExecutionId: string };
    const currentParams = sends[1].args[3] as { surfaceExecutionId: string };
    expect(previousParams.surfaceExecutionId).toBeTruthy();
    expect(currentParams.surfaceExecutionId).not.toBe(previousParams.surfaceExecutionId);
    await wails.emit('chat:done', {
      conversationId,
      assistantMessageId: firstFailedAssistantMessageId,
      surfaceOrigin: { executionId: previousParams.surfaceExecutionId },
    });

    await wails.emit('chat:messages_ready', {
      conversationId,
      userMessageId: secondAttemptUserMessageId,
      userContent: 'segunda tentativa',
    });
    await wails.emit('chat:stream', {
      conversationId,
      messageId: secondAttemptAssistantMessageId,
      content: 'resposta final',
      done: true,
    });
    await wails.emit('chat:done', {
      conversationId,
      assistantMessageId: secondAttemptAssistantMessageId,
      hadToolCalls: false,
    });

    await expect(page.locator('.chat-message').filter({ hasText: 'resposta final' })).toBeVisible({ timeout: 5_000 });
    expect(consoleWarnings).toEqual([]);
  });

  test('reenviar mensagem existente após erro usa RetryMessage sem duplicar mensagem do usuário', async ({ page, wails }) => {
    await wails.setResponse('EnsureConversation', baseConversation);
    await wails.setResponse('SendMessage', initialAssistantMessageId);
    await wails.setResponse('RetryMessage', retryAssistantMessageId);
    await wails.waitForApp();

    const textarea = page.locator('.chat-input__textarea');
    await expect(textarea).toBeEditable({ timeout: 5_000 });
    await textarea.click();
    await textarea.fill('mensagem original');
    await textarea.press('Enter');

    await page.waitForFunction(
      () => window.__wailsMock.getCallLog().filter((c) => c.fn === 'SendMessage').length === 1,
      undefined,
      { timeout: 5_000 },
    );

    await wails.emit('chat:messages_ready', {
      conversationId,
      userMessageId: firstFailedUserMessageId,
      userContent: 'mensagem original',
    });
    await wails.emit('chat:stream', {
      conversationId,
      messageId: firstFailedAssistantMessageId,
      content: 'resposta parcial',
      done: false,
    });
    await wails.emit('chat:stream', {
      conversationId,
      error: '500 Internal Server Error',
    });

    const firstUserMessage = page.locator('.message-node[data-level="0"]').filter({ hasText: 'mensagem original' }).first();
    await expect(firstUserMessage).toBeVisible({ timeout: 5_000 });
    await firstUserMessage.focus();
    await firstUserMessage.press('Shift+F10');

    const contextMenu = page.locator('[role="menu"]');
    await expect(contextMenu).toBeVisible({ timeout: 7_000 });
    await contextMenu.locator('[role="menuitem"]', { hasText: /Reenviar mensagem/i }).click();

    await page.waitForFunction(
      () => window.__wailsMock.getCallLog().filter((c) => c.fn === 'RetryMessage').length === 1,
      undefined,
      { timeout: 5_000 },
    );

    await wails.emit('chat:stream', {
      conversationId,
      messageId: retryAssistantMessageId,
      content: 'resposta após retry',
      done: true,
    });
    await wails.emit('chat:done', {
      conversationId,
      assistantMessageId: retryAssistantMessageId,
      hadToolCalls: false,
    });

    await expect(page.locator('.chat-message').filter({ hasText: 'resposta após retry' })).toBeVisible({ timeout: 5_000 });

    const callLog = await wails.getCallLog();
    expect(callLog.filter((c) => c.fn === 'SendMessage')).toHaveLength(1);
    expect(callLog.filter((c) => c.fn === 'RetryMessage')).toHaveLength(1);
    await expect(page.locator('.message-node[data-level="0"]').filter({ hasText: 'mensagem original' })).toHaveCount(1);
  });
});

test.describe('Chat — thinking/reasoning', () => {
  test('exibe seção de raciocínio durante streaming', async ({ page, wails }) => {
    await wails.setTimelineRows([userMessage]);
    await wails.setResponse('SendMessage', initialAssistantMessageId);
    await wails.setResponse('EnsureConversation', baseConversation);

    await wails.waitForApp();
    await page.waitForSelector('.message-node', { timeout: 5_000 });

    const textarea = page.locator('.chat-input__textarea');
    await expect(textarea).toBeEditable({ timeout: 5_000 });
    await textarea.click();
    await textarea.fill('Pense sobre isso');
    await expect.poll(async () => textarea.inputValue(), { timeout: 5_000 }).toBe('Pense sobre isso');
    await textarea.press('Enter');

    await page.waitForFunction(
      () => window.__wailsMock.getCallLog().some((c) => c.fn === 'SendMessage'),
      undefined,
      { timeout: 5_000 },
    );

    // Simula início de thinking (conversationId obrigatório)
    await wails.emit('chat:thinking', {
      conversationId,
      assistantMessageId: initialAssistantMessageId,
      started: true,
      content: 'Analisando a pergunta...',
    });

    // A seção de raciocínio deve aparecer
    const reasoning = page.locator('.reasoning-section');
    await expect(reasoning).toBeVisible({ timeout: 5_000 });

    // Finaliza thinking e inicia resposta
    await wails.emit('chat:thinking', {
      conversationId,
      assistantMessageId: initialAssistantMessageId,
      done: true,
      content: 'Analisando a pergunta... Considerando diferentes perspectivas.',
    });

    await wails.emit('chat:stream', {
      conversationId,
      messageId: initialAssistantMessageId,
      content: 'Após analisar, a resposta é...',
      done: true,
    });

    await wails.emit('chat:done', {
      conversationId,
      assistantMessageId: initialAssistantMessageId,
      hadToolCalls: false,
    });

    const chain = page.locator('.chat-message__chain-toggle');
    await expect(chain).toHaveAttribute('aria-expanded', 'false');
    await expect(reasoning).toHaveCount(0);
    await chain.click();
    await expect(reasoning).toBeVisible();
  });

  test('seção de raciocínio é togglável via clique no header', async ({ page, wails }) => {
    // Configura mensagem com reasoning já existente
    await wails.setTimelineRows([
      userMessage,
      {
        message: {
          id: initialAssistantMessageId,
          conversationId,
          role: 'assistant',
          content: 'Resposta final',
          createdAt: now,
          reasoning: 'Pensei sobre X e Y e Z',
        },
        children: [],
      },
    ]);

    await wails.waitForApp();
    const chain = page.locator('.chat-message__chain-toggle');
    await expect(chain).toHaveAttribute('aria-expanded', 'false');
    await expect(page.locator('.reasoning-section')).toHaveCount(0);
    await chain.click();

    const header = page.locator('.reasoning-section__header');
    await expect(header).toBeVisible();

    // Clica para expandir/colapsar
    const initialExpanded = await header.getAttribute('aria-expanded');
    await header.click();

    const newExpanded = await header.getAttribute('aria-expanded');
    expect(newExpanded).not.toBe(initialExpanded);
  });
});

test.describe('Chat — Ctrl+L limpar conversa', () => {
  test('Ctrl+L executa o protocolo e remove a conversa', async ({ page, wails }) => {
    await wails.setTimelineRows([userMessage]);
    await wails.setResponse('EnsureConversation', baseConversation);
    await configureChatClearCommand(wails);

    await wails.waitForApp();
    await installChatClearCommitCallback(page, conversationId);
    await page.waitForSelector('.message-node', { timeout: 5_000 });
    const messages = page.locator('.message-node');
    await expect(messages).toHaveCount(1);

    // Pressiona Ctrl+L
    await page.keyboard.press('Control+l');
    await waitForChatClearCommit(page);
    await expect(messages).toHaveCount(0, { timeout: 5_000 });

    const log = await wails.getCallLog();
    const beginIndex = log.findIndex(c => c.fn === 'BeginLocalCommandUIKey' && c.args[0] === chatClearMapGeneration);
    const takeIndex = log.findIndex(c => c.fn === 'TakeUICommand' && c.args[0] === chatClearTicket);
    const commitIndex = log.findIndex(c => c.fn === 'CommitWorkspaceTabCommand' && c.args[0] === chatClearTicket);
    const resultIndex = log.findIndex(c => c.fn === 'GetUICommandResult' && c.args[0] === chatClearTicket);
    expect(beginIndex).toBeGreaterThanOrEqual(0);
    expect(log[beginIndex].args[1]).toEqual(chatClearShortcut);
    expect(log[beginIndex].args[2]).toBe(false);
    expect(beginIndex).toBeLessThan(takeIndex);
    expect(takeIndex).toBeLessThan(commitIndex);
    expect(commitIndex).toBeLessThan(resultIndex);
    expect(log.some(c => c.fn === 'ClearConversation' || c.fn === 'ClearMessages')).toBe(false);
  });
});
