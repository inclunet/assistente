import { test, expect } from '../fixtures';

test('fixture limpa uma conversa explícita sem alterar outra, antes e depois da navegação', async ({ page, wails }) => {
  const rows = (conversationId: string) => [{ message: { id: conversationId + '-message', conversationId, role: 'user', content: 'conteúdo', createdAt: '2026-01-01T00:00:00Z' }, children: [] }];
  await wails.setTimelineRows(rows('other-a'));
  await wails.setTimelineRows(rows('other-b'));
  await wails.setTimelineRows([], undefined, 'other-a');
  await wails.waitForApp();
  const read = (conversationId: string) => page.evaluate(id => window.go.wailsapi.ChatTimeline.Open({ conversationId: id, surfaceId: id + '-fixture', scopeParentId: null, anchor: 'start', direction: 'after', limit: 20 }), conversationId);
  expect(await read('other-a')).toMatchObject({ items: [] });
  expect(await read('other-b')).toMatchObject({ items: [{ representativeMessageId: 'other-b-message' }] });
  await wails.setTimelineRows(rows('other-a'));
  await wails.setTimelineRows([], undefined, 'other-b');
  expect(await read('other-b')).toMatchObject({ items: [] });
  expect(await read('other-a')).toMatchObject({ items: [{ representativeMessageId: 'other-a-message' }] });
});

test('retenção preserva a janela até liberar a mensagem focada', async ({ page, wails }) => {
  const conversationId = 'historico-com-retencao';
  const rows = ['a', 'b', 'c'].map(id => ({ message: { id, conversationId, role: 'user', content: id } }));
  await wails.setTimelineRows(rows.slice(0, 2));
  await wails.waitForApp();
  const result = await page.evaluate(async ({ conversationId, rows }) => {
    const api = window.go.wailsapi.ChatTimeline;
    const surfaceId = 'surface-retencao';
    const position = { anchor: 'end', direction: 'before', limit: 2 };
    type Snapshot = { epoch: string; windowRevision: string; orderedItemIds: string[]; retentionBlocked: boolean };
    const opened = await api.Open({ conversationId, surfaceId, ...position }) as Snapshot;
    const tail = await api.Navigate(surfaceId, { ...opened, ...position, mode: 'followTail' }) as Snapshot;
    await api.SetRetention(surfaceId, { ...tail, itemIds: ['a'] });
    window.__wailsMock.setTimelineRows(rows);
    const blocked = await api.Refresh(surfaceId, { windowRevision: tail.windowRevision }) as Snapshot;
    type Patch = { windowId: string; items: Array<{ itemId: string }>; metadata: Snapshot };
    let releasePatch: Patch | undefined;
    const unsubscribe = window.runtime.EventsOn('chat:timeline', (event: {
      surfaceId: string; updates: Array<{ windowPatches: Patch[] }>;
    }) => {
      if (event.surfaceId === surfaceId) releasePatch = event.updates.flatMap(update => update.windowPatches)
        .find(patch => patch.windowId === surfaceId);
    }) as () => void;
    await api.SetRetention(surfaceId, { ...blocked, itemIds: [] });
    unsubscribe();
    return { blocked, releasePatch };
  }, { conversationId, rows });
  expect(result.blocked).toMatchObject({ orderedItemIds: ['a', 'b'], retentionBlocked: true, hasAfter: true });
  expect(result.releasePatch).toMatchObject({
    splices: [{ index: 0, deleteCount: 2, insertIds: ['b', 'c'] }],
    items: [{ itemId: 'b' }, { itemId: 'c' }],
    metadata: { orderedItemIds: ['b', 'c'], retentionBlocked: false, hasAfter: false },
  });
});
