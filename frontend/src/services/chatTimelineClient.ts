import { TimelineRecoveryReader, type TimelineRecoveryHandle, type TimelineRecoveryTransport } from './timelineRecoveryReader';
import type { ChatTimelineEvent, ChatTimelineClosedEvent, TimelineItem, TimelineRecoveryReference } from '../types/chatTimelineEvents';
import { TimelineCacheBudget } from './timelineCacheBudget';
import { revision } from './timelineBatch';
import { TimelineConversationState, type TimelineSnapshot } from './timelineConversationState';
import { recoveryItemIdentity, recoveryItemKey, recoveryReferenceKey, sameRecoveryItem, type RecoveryItemIdentity, type RecoveryItemTransport, type RecoveredTimelineItem } from './timelineRecoveryItem';

function timelineVersionKey(epoch: string, item: TimelineItem): string {
  return JSON.stringify([epoch, item.itemId, item.executionId, item.revision,
    item.recoveryReference ? recoveryReferenceKey(item.recoveryReference) : null]);
}

export interface TimelinePosition {
  cursor: string;
  anchor: string;
  anchorItemId: string;
  direction: string;
  limit: number;
}
export interface TimelineTransport extends TimelineRecoveryTransport, RecoveryItemTransport {
  listen(receive: (event: ChatTimelineEvent) => void, closed: (event: ChatTimelineClosedEvent) => void): () => void;
  open(conversationId: string, surfaceId: string, scope: string | null, position: TimelinePosition, resume?: TimelineWindowResume): Promise<TimelineSnapshot>;
  refresh(windowId: string, revision: string, position?: TimelinePosition): Promise<TimelineSnapshot>;
  navigate(windowId: string, epoch: string, revision: string, mode: string, position: TimelinePosition): Promise<TimelineSnapshot>;
  retain(windowId: string, epoch: string, revision: string, itemIds: string[]): Promise<{ windowId: string; epoch: string; windowRevision: string }>;
  close(windowId: string): Promise<void>;
}
export interface TimelineWindowResume {
  storageIncarnation: string;
  mode: string;
  beforeCursor: string;
  afterCursor: string;
  retainedItemIds: string[];
}
interface Slot {
  retentionIntent?: string[];
  position: TimelinePosition;
  disconnected?: boolean;
  recoveryItems?: Map<string, { identity: RecoveryItemIdentity; verified: boolean; transferred: boolean }>;
  recoveryReader?: TimelineRecoveryReader;
  registrationId: string;
  scope: string | null;
  windowId?: string;
  baseline?: string;
  epoch?: string;
  pending?: Promise<unknown>;
  closed: boolean;
  closing?: Promise<void>;
  closeTask?: Promise<void>;
}
interface Conversation {
  state: TimelineConversationState;
  slots: Map<string, Slot>;
  invalidated?: boolean;
  candidate?: TimelineConversationState;
  recovery?: Promise<void>;
  recoveryError?: Error;
  automaticRecovery?: Promise<boolean>;
  automaticAttempted?: boolean;
}

/** Transporte por sessão. Conteúdo, ordem e revisão aplicada pertencem ao coordenador. */
export class ChatTimelineClient {
  private readonly budget = new TimelineCacheBudget();
  private readonly conversations = new Map<string, Conversation>();
  private readonly waiting = new Map<string, Map<string, { cancelled: boolean }>>();
  private readonly listeners = new Set<() => void>();
  private readonly unsubscribe: () => void;
  private disposed = false;
  private disposal?: Promise<void>;

  constructor(private readonly transport: TimelineTransport, private readonly registrationId = (_surface: string): string => crypto.randomUUID()) {
    this.unsubscribe = transport.listen(event => {
      const conversation = this.conversations.get(event.conversationId);
      if (this.disposed || !conversation || (conversation.recoveryError && !conversation.candidate)) return;
      const slot = [...conversation.slots.values()].find(value => !value.closed && value.registrationId === event.surfaceId);
      if (!slot || slot.disconnected || (slot.windowId && slot.windowId !== event.windowId)) return;
      const result = (conversation.candidate ?? conversation.state).receive(event);
      if (!conversation.candidate && result.kind === 'applied') conversation.automaticAttempted = false;
      this.notify();
    }, event => {
      const conversation = this.conversations.get(event.conversationId);
      if (this.disposed || !conversation) return;
      const slot = [...conversation.slots.values()].find(value => !value.closed && value.registrationId === event.surfaceId);
      if (!slot || (slot.windowId && slot.windowId !== event.windowId)) return;
      slot.disconnected = true;
      slot.recoveryReader?.invalidate();
      conversation.recoveryError = new Error('Timeline subscription ended');
      this.notify();
    });
  }

  subscribe(listener: () => void): () => void {
    this.listeners.add(listener);
    return () => { this.listeners.delete(listener); };
  }
  hasSurface(conversationId: string, surfaceId: string): boolean {
    return this.conversations.get(conversationId)?.slots.has(surfaceId) ?? false;
  }
  getWindow(conversationId: string, surfaceId: string) {
    return this.conversations.get(conversationId)?.state.getWindow(surfaceId);
  }
  getItem(conversationId: string, surfaceId: string, itemId: string) {
    return this.conversations.get(conversationId)?.state.getItem(surfaceId, itemId);
  }
  getRetentionIntent(conversationId: string, surfaceId: string): readonly string[] {
    const conversation = this.conversations.get(conversationId);
    return [...(conversation?.slots.get(surfaceId)?.retentionIntent ??
      conversation?.state.getWindow(surfaceId)?.metadata.retainedItemIds ?? [])];
  }
  getError(conversationId: string): Error | undefined {
    const conversation = this.conversations.get(conversationId);
    if (!conversation) return;
    const reason = (conversation.candidate ?? conversation.state).recoveryReason;
    return conversation.recoveryError ?? (reason ? new Error(`Timeline recovery required: ${reason}`) : undefined);
  }
  hasProtectedItems(conversationId: string): boolean {
    return this.conversations.get(conversationId)?.state.hasProtectedItems ?? false;
  }

  isReplacingSnapshot(conversationId: string): boolean {
    return !!this.conversations.get(conversationId)?.candidate;
  }

  isRecoveringAutomatically(conversationId: string): boolean {
    return !!this.conversations.get(conversationId)?.automaticRecovery;
  }

  /** Uma tentativa por interrupção; nova entrega válida reabilita a recuperação automática. */
  recoverAutomatically(conversationId: string): Promise<boolean> | undefined {
    const conversation = this.conversations.get(conversationId);
    if (!conversation || this.disposed || conversation.invalidated) return;
    if (conversation.automaticRecovery) return conversation.automaticRecovery;
    if (!this.getError(conversationId) || conversation.automaticAttempted ||
        ![...conversation.slots.values()].some(slot => !slot.closed)) return;
    conversation.automaticAttempted = true;
    const recovery = Promise.resolve().then(async () => {
      await Promise.allSettled([...conversation.slots.values()].flatMap(slot => slot.pending ? [slot.pending] : []));
      if (conversation.recovery) await conversation.recovery.catch(() => {});
      if (this.disposed || conversation.invalidated || ![...conversation.slots.values()].some(slot => !slot.closed)) return false;
      if (this.getError(conversationId)) await this.refreshConversation(conversationId, new Map());
      return !this.getError(conversationId);
    }).catch(() => false).finally(() => {
      conversation.automaticRecovery = undefined;
      this.notify();
    });
    conversation.automaticRecovery = recovery;
    return recovery;
  }

  async open(conversationId: string, surfaceId: string, scope: string | null, position: TimelinePosition): Promise<void> {
    this.assertActive();
    // Uma nova montagem pode chegar enquanto a última janela ainda fecha.
    // Conclua sua limpeza antes de escolher a época da nova inscrição.
    const previous = this.conversations.get(conversationId);
    if (previous?.invalidated) throw new Error('Timeline conversation invalidated');
    if (this.waiting.get(conversationId)?.has(surfaceId)) throw new Error('Timeline surface unavailable');
    if (previous && previous.slots.size && !previous.slots.has(surfaceId) &&
        ![...previous.slots.values()].some(slot => !slot.closed)) {
      // Falhas de cleanup exigem retry explícito; não reexecutar uma operação
      // remota cujo resultado ou capability ainda é desconhecido.
      const closing = [...previous.slots.values()].map(slot => slot.closeTask);
      if (closing.some(task => !task)) throw new Error('Timeline surface unavailable');
      const waiting = this.waiting.get(conversationId) ?? new Map();
      const request = { cancelled: false };
      waiting.set(surfaceId, request);
      this.waiting.set(conversationId, waiting);
      try {
        await Promise.all(closing);
        this.assertActive();
        if (request.cancelled || previous.invalidated) throw new Error('Timeline conversation invalidated');
      } finally {
        if (waiting.get(surfaceId) === request) waiting.delete(surfaceId);
        if (!waiting.size && this.waiting.get(conversationId) === waiting) this.waiting.delete(conversationId);
      }
    }
    this.collectIdle();
    let conversation = this.conversations.get(conversationId);
    if (!conversation) {
      conversation = { state: new TimelineConversationState(conversationId, this.budget), slots: new Map() };
      this.conversations.set(conversationId, conversation);
    }
    if (conversation.recovery || this.getError(conversationId) || conversation.slots.has(surfaceId)) throw new Error('Timeline surface unavailable');
    const owner = conversation;
    const token = owner.state.beginSnapshot(surfaceId, scope);
    const slot: Slot = { scope, position, closed: false, registrationId: this.registrationId(surfaceId) };
    owner.slots.set(surfaceId, slot);
    return this.run(slot, async () => {
      try {
        const snapshot = await this.transport.open(conversationId, slot.registrationId, scope, position);
        slot.windowId = snapshot.windowId;
        slot.baseline = snapshot.windowRevision;
        slot.epoch = snapshot.epoch;
        if (slot.closed || this.disposed) {
          owner.state.acceptSnapshot(token, snapshot);
          await this.closeRemote(slot);
          return;
        }
        owner.state.acceptSnapshot(token, snapshot);
        if (!owner.state.getWindow(surfaceId)) throw new Error('Timeline snapshot rejected');
      } catch (error) {
        if (slot.closed || this.disposed) throw error;
        owner.state.close(surfaceId);
        slot.closed = true;
        await this.closeRemote(slot);
        if (owner.slots.get(surfaceId) === slot) owner.slots.delete(surfaceId);
        this.collectIdle();
        throw error;
      } finally { this.notify(); }
    });
  }

  async navigate(conversationId: string, surfaceId: string, mode: string, position: TimelinePosition): Promise<void> {
    const { conversation, slot, window } = this.ready(conversationId, surfaceId);
    const token = conversation.state.beginSnapshot(surfaceId, slot.scope);
    return this.run(slot, async () => {
      try {
        const checkpoint = slot.epoch === window.epoch && slot.baseline && revision(slot.baseline) > revision(window.revision) ? slot.baseline : window.revision;
        const snapshot = await this.transport.navigate(window.windowId, window.epoch, checkpoint, mode, position);
        slot.baseline = snapshot.windowRevision;
        slot.epoch = snapshot.epoch;
        if (slot.closed || this.disposed) return;
        if (slot.disconnected) throw new Error('Timeline subscription ended');
        slot.position = position;
        conversation.state.acceptSnapshot(token, snapshot);
      } catch (error) {
        if (!slot.closed && !this.disposed) conversation.state.failSnapshot(token);
        throw error;
      } finally { this.notify(); }
    });
  }

  async setRetention(conversationId: string, surfaceId: string, itemIds: string[]): Promise<void> {
    this.assertActive();
    const disconnected = this.conversations.get(conversationId)?.slots.get(surfaceId);
    if (disconnected?.disconnected && !disconnected.closed) {
      const window = this.getWindow(conversationId, surfaceId);
      if (!window || itemIds.some(id => !window.orderedItemIds.includes(id))) throw new Error('Timeline retention unavailable');
      // Intenção de foco/leitura, não metadados canônicos. O próximo Open
      // autoriza e reconcilia esses IDs; liberar interação não usa handle morto.
      disconnected.retentionIntent = [...itemIds];
      return;
    }
    const { slot, window } = this.ready(conversationId, surfaceId, itemIds.length === 0);
    // Liberação não recupera o visual. Usa somente checkpoints comprovados;
    // revisão desconhecida continua sujeita ao CAS do backend, sem retry implícito.
    const useSnapshot = slot.epoch && slot.baseline &&
      (slot.epoch !== window.epoch || revision(slot.baseline) > revision(window.revision));
    const epoch = useSnapshot ? slot.epoch! : window.epoch;
    const currentRevision = useSnapshot ? slot.baseline! : window.revision;
    return this.run(slot, async () => {
      const receipt = await this.transport.retain(window.windowId, epoch, currentRevision, itemIds);
      if (receipt.windowId !== window.windowId || receipt.epoch !== epoch || revision(receipt.windowRevision) < revision(currentRevision)) {
        throw new Error('Timeline retention receipt mismatch');
      }
      // Checkpoint de RPC não altera o visual: os dados continuam chegando pelo
      // lote atômico. A próxima operação pode usá-lo mesmo se o evento atrasar.
      slot.baseline = receipt.windowRevision;
      slot.epoch = receipt.epoch;
      slot.retentionIntent = [...itemIds];
    });
  }

  /** Refresh é a única recuperação de época. Falha parcial conserva a apresentação congelada. */
  refresh(conversationId: string, positions: ReadonlyMap<string, TimelinePosition> = new Map()): Promise<void> {
    return this.refreshConversation(conversationId, positions);
  }

  private refreshConversation(conversationId: string, positions: ReadonlyMap<string, TimelinePosition>, discarded: ReadonlySet<string> = new Set()): Promise<void> {
    this.assertActive();
    const conversation = this.conversations.get(conversationId);
    if (!conversation) return Promise.reject(new Error('Unknown timeline conversation'));
    if (conversation.recovery) return conversation.recovery;
    if (![...conversation.slots.values()].some(slot => !slot.closed)) return Promise.reject(new Error('Timeline recovery requires an active surface'));
    if ([...conversation.slots.values()].some(slot => slot.pending)) return Promise.reject(new Error('Timeline surface busy'));
    const reconnecting = [...conversation.slots.values()].some(slot => !slot.closed && slot.disconnected);
    if (reconnecting && [...conversation.slots.values()].some(slot => slot.recoveryReader || slot.recoveryItems?.size)) {
      return Promise.reject(new Error('Timeline disconnected recovery ownership requires explicit release'));
    }
    if ([...conversation.slots.values()].some(slot => [...slot.recoveryItems?.values() ?? []].some(held => !held.transferred))) {
      return Promise.reject(new Error('Timeline recovery cleanup pending'));
    }
    const candidate = new TimelineConversationState(conversationId, this.budget, conversation.state);
    conversation.candidate = candidate;
    const requests = [...conversation.slots].filter(([, slot]) => !slot.closed).map(([surface, previous]) => {
      const slot: Slot = previous.disconnected
        ? { scope: previous.scope, position: positions.get(surface) ?? previous.position, retentionIntent: previous.retentionIntent, closed: false, registrationId: this.registrationId(surface) }
        : previous;
      return { surface, slot, previous, token: candidate.beginSnapshot(surface, slot.scope) };
    });
    conversation.recoveryError = undefined;
    const recovery = Promise.resolve().then(async () => {
      // Reserve antes de Refresh: o snapshot pode retirar a revisão antiga do cache.
      for (const { epoch, item } of reconnecting ? [] : conversation.state.protectedItems()) {
        if (discarded.has(timelineVersionKey(epoch, item))) continue;
        const identity = recoveryItemIdentity(epoch, item);
        if (!identity) continue;
        const key = recoveryItemKey(identity);
        if (requests.some(({ slot }) => !slot.closed && slot.recoveryItems?.get(key)?.verified)) continue;
        for (const { slot } of requests) {
          if (slot.closed || this.disposed || slot.scope !== item.scopeParentId) continue;
          slot.recoveryItems ??= new Map();
          // O backend reserva por referência, e não permite substituí-la por
          // outra época/revisão. Outra janela pode possuir a nova identidade.
          if ([...slot.recoveryItems.values()].filter(held => held.verified).length >= 8 || [...slot.recoveryItems.values()].some(held =>
            recoveryReferenceKey(held.identity.reference) === recoveryReferenceKey(identity.reference))) continue;
          const held = { identity, verified: false, transferred: false };
          slot.recoveryItems.set(key, held); // resposta perdida também exige cleanup.
          try {
            const receipt = await this.transport.reserveItem(slot.windowId!, identity);
            if (slot.closed || this.disposed) continue;
            if (receipt.conversationId !== conversationId || recoveryItemKey(receipt.identity) !== key) throw new Error('Timeline recovery receipt mismatch');
            const reserved = await this.transport.readItem(slot.windowId!, identity);
            if (!slot.closed && !this.disposed && sameRecoveryItem(item, reserved)) held.verified = true;
          } catch {
            // Inclui cotas compartilhadas com buffers. Tentar outra capability;
            // qualquer aquisição ambígua permanece registrada para cleanup.
          }
          if (held.verified) break;
        }
      }
      const outcomes = await Promise.allSettled(requests.map(({ surface, slot, previous, token }) => {
        const read = async () => {
          if (slot.closed || this.disposed) return;
          let snapshot: TimelineSnapshot;
          if (previous !== slot) {
            await this.closeRemote(previous);
            if (previous.closed || this.disposed) { slot.closed = true; return; }
            const oldWindow = conversation.state.getWindow(surface);
            const retained = this.getRetentionIntent(conversationId, surface);
            const resume = retained.length && oldWindow ? { mode: oldWindow.mode,
              storageIncarnation: oldWindow.storageIncarnation ?? '',
              beforeCursor: oldWindow.metadata.beforeCursor, afterCursor: oldWindow.metadata.afterCursor, retainedItemIds: [...retained] } : undefined;
            conversation.slots.set(surface, slot);
            snapshot = resume
              ? await this.transport.open(conversationId, slot.registrationId, slot.scope, slot.position, resume)
              : await this.transport.open(conversationId, slot.registrationId, slot.scope, slot.position);
            slot.windowId = snapshot.windowId;
            if (slot.closed || this.disposed) { await this.closeRemote(slot); return; }
            if (slot.disconnected) throw new Error('Timeline subscription ended');
            if (!resume) {
              const mode = oldWindow?.mode ?? snapshot.mode;
              if (candidate.acceptSnapshot(token, snapshot).kind !== 'applied') throw new Error('Timeline recovery snapshot rejected');
              token = candidate.beginSnapshot(surface, slot.scope);
              snapshot = await this.transport.navigate(snapshot.windowId, snapshot.epoch, snapshot.windowRevision, mode, slot.position);
            }
          } else {
            snapshot = await this.transport.refresh(slot.windowId!, slot.baseline!, positions.get(surface));
          }
          slot.baseline = snapshot.windowRevision;
          slot.epoch = snapshot.epoch;
          if (slot.closed || this.disposed) return;
          if (slot.disconnected) throw new Error('Timeline subscription ended');
          if (snapshot.windowId !== slot.windowId) throw new Error('Timeline capability mismatch');
          const result = candidate.acceptSnapshot(token, snapshot);
          if (result.kind !== 'applied') throw new Error('Timeline recovery snapshot rejected');
          slot.position = positions.get(surface) ?? slot.position;
        };
        // Só Open pode devolver uma capability nova após Close. Sua drenagem
        // precisa aguardar essa identidade e o respectivo fechamento remoto.
        return previous !== slot ? this.run(slot, read) : read();
      }));
      if (this.disposed) return;
      const failed = outcomes.find((outcome, index) => outcome.status === 'rejected' && !requests[index].slot.closed);
      if (failed?.status === 'rejected' || candidate.recoveryReason) {
        throw failed?.status === 'rejected' ? failed.reason : new Error(`Timeline recovery rejected: ${candidate.recoveryReason}`);
      }
      const needed = () => conversation.state.protectedItemsLostBy(candidate).filter(({ epoch, item }) => !discarded.has(timelineVersionKey(epoch, item))).map(({ epoch, item }) => {
        const identity = recoveryItemIdentity(epoch, item);
        const key = identity && recoveryItemKey(identity);
        const owner = requests.find(({ slot }) => !slot.closed && key && slot.recoveryItems?.get(key)?.verified);
        if (!owner || !key) throw new Error('Timeline protected content requires ownership transfer');
        return { slot: owner.slot, key };
      });
      // Cada liberação permite novos eventos. Recalcular até não haver await
      // pendente entre a última prova de necessidade e a promoção síncrona.
      let transfer = needed();
      for (;;) {
        const unused = requests.flatMap(({ slot }) => [...slot.recoveryItems ?? []]
          .filter(([key, held]) => !held.transferred && !transfer.some(value => value.slot === slot && value.key === key))
          .map(([key]) => ({ slot, key })));
        if (!unused.length) break;
        const { slot, key } = unused[0];
        await this.releaseItem(slot, key);
        if (this.disposed) return;
        transfer = needed();
      }
      if (this.disposed) return;
      // Eventos e Close podem ter chegado durante cleanup. Revalidar sem await
      // antes de transferir propriedade e promover a apresentação conjuntamente.
      if (requests.some(({ slot }) => !slot.closed && slot.disconnected)) throw new Error('Timeline subscription ended');
      if (candidate.recoveryReason) throw new Error(`Timeline recovery rejected: ${candidate.recoveryReason}`);
      candidate.finishReplacement();
      if (candidate.recoveryReason) throw new Error(`Timeline recovery rejected: ${candidate.recoveryReason}`);
      for (const { slot, key } of transfer) slot.recoveryItems!.get(key)!.transferred = true;
      conversation.recoveryError = undefined;
      const previous = conversation.state;
      conversation.state = candidate;
      previous.dispose();
    }).catch(async error => {
      const cleanup: unknown[] = [];
      for (const { slot, previous } of requests) {
        if (slot !== previous) {
          slot.disconnected = true;
          try { await this.closeRemote(slot); } catch (failure) { cleanup.push(failure); }
        }
        for (const [key, held] of slot.recoveryItems ?? []) {
          if (!held.transferred) {
            try { await this.releaseItem(slot, key); } catch (failure) { cleanup.push(failure); }
          }
        }
      }
      if (cleanup.length) error = Object.assign(new Error('Timeline recovery cleanup failed'), { errors: [error, ...cleanup] });
      if (!this.disposed) conversation.recoveryError = error instanceof Error ? error : Object.assign(new Error('Timeline recovery failed'), { cause: error });
      throw error;
    }).finally(() => {
      if (conversation.state !== candidate) candidate.dispose();
      conversation.candidate = undefined;
      conversation.recovery = undefined;
      this.notify();
    });
    conversation.recovery = recovery;
    return recovery;
  }

  /** Leitura explícita durante recuperação; não promove snapshots nem libera itens. */
  async openRecovery(conversationId: string, surfaceId: string, reference: TimelineRecoveryReference): Promise<TimelineRecoveryHandle> {
    this.assertActive();
    const conversation = this.conversations.get(conversationId);
    const slot = conversation?.slots.get(surfaceId);
    if (!conversation || !slot?.windowId || slot.closed || slot.disconnected || slot.pending || conversation.recovery || slot.recoveryReader) {
      throw new Error('Timeline recovery surface unavailable');
    }
    const windowId = slot.windowId;
    const reader = new TimelineRecoveryReader(this.transport, conversationId, windowId, reference,
      () => !this.disposed && !slot.closed && !slot.disconnected && conversation.slots.get(surfaceId) === slot && slot.windowId === windowId,
      () => this.closeRemote(slot),
      () => { if (slot.recoveryReader === reader) slot.recoveryReader = undefined; });
    slot.recoveryReader = reader;
    await this.run(slot, () => reader.open());
    if (slot.closed || slot.disconnected || this.disposed) throw new Error('Timeline recovery capability closed');
    return reader;
  }

  /** Também permite repetir cleanup que falhou durante uma aquisição ambígua. */
  async closeRecovery(conversationId: string, surfaceId: string): Promise<void> {
    await this.conversations.get(conversationId)?.slots.get(surfaceId)?.recoveryReader?.close();
  }

  /** Conteúdo de outra época/execução não participa da ordem da timeline atual. */
  getRecoveredItems(conversationId: string): RecoveredTimelineItem[] {
    const conversation = this.conversations.get(conversationId);
    return [...conversation?.slots ?? []].flatMap(([surfaceId, slot]) => [...slot.recoveryItems?.values() ?? []]
      .filter(held => held.transferred).map(held => ({ surfaceId, windowId: slot.windowId!, identity: structuredClone(held.identity) })));
  }

  async readRecoveredItem(conversationId: string, descriptor: RecoveredTimelineItem) {
    this.assertActive();
    const conversation = this.conversations.get(conversationId);
    const slot = conversation?.slots.get(descriptor.surfaceId);
    const key = recoveryItemKey(descriptor.identity);
    const held = slot?.recoveryItems?.get(key);
    if (!conversation || conversation.recovery || !slot || slot.closed || slot.disconnected || slot.windowId !== descriptor.windowId || !held?.transferred) throw new Error('Timeline recovery item unavailable');
    const item = await this.transport.readItem(slot.windowId!, held.identity);
    this.assertActive();
    if (slot.closed || slot.disconnected || slot.recoveryItems?.get(key) !== held || !held.transferred) throw new Error('Timeline recovery item unavailable');
    const identity = recoveryItemIdentity(held.identity.epoch, item);
    if (!identity || recoveryItemKey(identity) !== key) throw new Error('Timeline recovery item mismatch');
    return item;
  }

  /** Liberação explícita da cópia de recuperação; não apaga execução persistida. */
  async releaseRecoveredItem(conversationId: string, descriptor: RecoveredTimelineItem): Promise<void> {
    this.assertActive();
    const conversation = this.conversations.get(conversationId);
    const slot = conversation?.slots.get(descriptor.surfaceId);
    if (!conversation || conversation.recovery || !slot || slot.closed || slot.pending || slot.windowId !== descriptor.windowId) throw new Error('Timeline recovery surface unavailable');
    await this.run(slot, () => this.releaseItem(slot, recoveryItemKey(descriptor.identity)));
    this.notify();
  }

  async cleanupRecoveryItems(conversationId: string): Promise<void> {
    this.assertActive();
    const conversation = this.conversations.get(conversationId);
    if (conversation?.recovery || [...conversation?.slots.values() ?? []].some(slot => slot.pending)) throw new Error('Timeline recovery busy');
    for (const slot of conversation?.slots.values() ?? []) {
      this.assertActive();
      if (conversation?.recovery) throw new Error('Timeline recovery busy');
      await this.run(slot, async () => {
        for (const [key, held] of slot.recoveryItems ?? []) if (!held.transferred) await this.releaseItem(slot, key);
      });
    }
  }

  close(conversationId: string, surfaceId: string): Promise<void> {
    const waiting = this.waiting.get(conversationId)?.get(surfaceId);
    if (waiting) waiting.cancelled = true;
    const conversation = this.conversations.get(conversationId);
    const slot = conversation?.slots.get(surfaceId);
    if (!conversation || !slot) return Promise.resolve();
    if (slot.closeTask) return slot.closeTask;
    if (!this.disposed && [...slot.recoveryItems?.values() ?? []].some(held => held.transferred)) {
      return Promise.reject(new Error('Timeline recovered content requires explicit release'));
    }
    let resolve!: () => void;
    let reject!: (error: unknown) => void;
    const closing = new Promise<void>((done, fail) => { resolve = done; reject = fail; });
    // Publicar antes de notificar: um listener pode abrir outra superfície
    // sincronicamente durante o fechamento.
    slot.closeTask = closing;
    void this.closeSlot(surfaceId, conversation, slot).then(resolve, error => {
      slot.closeTask = undefined;
      reject(error);
    });
    return closing;
  }

  private async closeSlot(surfaceId: string, conversation: Conversation, slot: Slot): Promise<void> {
    slot.closed = true;
    slot.recoveryReader?.invalidate();
    conversation.state.close(surfaceId);
    conversation.candidate?.close(surfaceId, slot.windowId);
    this.notify();
    // Close precisa cancelar a consulta remota antes de aguardar a Promise dela.
    const closing = this.closeRemote(slot);
    const outcomes = await Promise.allSettled([closing, slot.pending]);
    if (outcomes[0].status === 'rejected') throw outcomes[0].reason;
    // Open pode ter descoberto a capability enquanto aguardávamos seu retorno.
    if (slot.windowId && !slot.closing) throw outcomes[1].status === 'rejected' ? outcomes[1].reason : new Error('Timeline cleanup incomplete');
    if (slot.closing) await slot.closing;
    if (conversation.slots.get(surfaceId) === slot) conversation.slots.delete(surfaceId);
    this.collectIdle();
  }

  /** Limpeza confirmada relê as raízes e retorna à cauda pelo protocolo canônico. */
  async conversationCleared(conversationId: string): Promise<void> {
    const conversation = this.conversations.get(conversationId);
    if (!conversation || this.disposed) return;
    // Autoriza somente o descarte das versões presentes na confirmação.
    // Uma publicação nova durante os awaits mantém a proteção normal.
    const protectedAtClear = conversation.state.protectedItems();
    const discarded = new Set(protectedAtClear.map(({ epoch, item }) => timelineVersionKey(epoch, item)));
    const discardedReservations = new Set(this.getRecoveredItems(conversationId).map(item => recoveryItemKey(item.identity)));
    for (const { epoch, item } of protectedAtClear) {
      const identity = recoveryItemIdentity(epoch, item);
      if (identity) discardedReservations.add(recoveryItemKey(identity));
    }
    // A limpeza confirmada exige uma nova leitura, mesmo se uma fronteira
    // histórica tiver congelado a janela. Nunca fabricar uma janela vazia.
    for (;;) {
      const pending = [...conversation.slots.values()].flatMap(slot => slot.pending ? [slot.pending] : []);
      if (conversation.recovery) pending.push(conversation.recovery);
      if (!pending.length) break;
      await Promise.allSettled(pending);
      if (this.disposed || this.conversations.get(conversationId) !== conversation) return;
    }
    // A limpeza foi confirmada pelo usuário e persistida pelo backend. Liberar
    // pela RPC antes de fechar comprova o descarte, sem apagar reservas locais.
    for (const item of this.getRecoveredItems(conversationId)) {
      if (discardedReservations.has(recoveryItemKey(item.identity))) await this.releaseRecoveredItem(conversationId, item);
    }
    for (const [surface, slot] of conversation.slots) {
      if (slot.scope !== null) await this.close(conversationId, surface);
    }
    if (this.disposed || this.conversations.get(conversationId) !== conversation) return;
    const roots = [...conversation.slots].filter(([, slot]) => !slot.closed);
    if (!roots.length) return;
    await this.cleanupRecoveryItems(conversationId);
    const position = { cursor: '', anchor: 'end', anchorItemId: '', direction: 'before', limit: 80 };
    await this.refreshConversation(conversationId, new Map(roots.map(([surface]) => [surface, position])), discarded);
    if (this.disposed || this.conversations.get(conversationId) !== conversation) return;
    for (const [surface, slot] of roots) {
      if (!slot.closed) await this.navigate(conversationId, surface, 'followTail', position);
    }
  }

  /** Exclusão confirmada pelo backend revoga também as fontes de recuperação. */
  async conversationDeleted(conversationId: string): Promise<void> {
    for (const request of this.waiting.get(conversationId)?.values() ?? []) request.cancelled = true;
    const conversation = this.conversations.get(conversationId);
    if (!conversation) return;
    conversation.invalidated = true;
    for (const slot of conversation.slots.values()) slot.recoveryItems?.clear();
    const closing = [...conversation.slots.keys()].map(surface => this.close(conversationId, surface));
    conversation.state.dispose();
    conversation.candidate?.dispose();
    this.conversations.delete(conversationId);
    this.notify();
    const results = await Promise.allSettled(closing);
    const failure = results.find(result => result.status === 'rejected');
    if (failure?.status === 'rejected') throw failure.reason;
  }

  async databaseReset(): Promise<void> {
    for (const requests of this.waiting.values()) for (const request of requests.values()) request.cancelled = true;
    const results = await Promise.allSettled([...this.conversations.keys()].map(id => this.conversationDeleted(id)));
    const failure = results.find(result => result.status === 'rejected');
    if (failure?.status === 'rejected') throw failure.reason;
  }

  dispose(): Promise<void> {
    if (this.disposal) return this.disposal;
    this.disposed = true;
    this.unsubscribe();
    this.listeners.clear();
    const closing = [...this.conversations].flatMap(([id, conversation]) =>
      [...conversation.slots.keys()].map(surface => this.close(id, surface)));
    for (const conversation of this.conversations.values()) {
      conversation.state.dispose();
      conversation.candidate?.dispose();
    }
    this.conversations.clear();
    this.disposal = Promise.allSettled(closing).then(results => {
      const failure = results.find(result => result.status === 'rejected');
      if (failure?.status === 'rejected') throw failure.reason;
    });
    return this.disposal;
  }

  private closeRemote(slot: Slot): Promise<void> {
    if (!slot.windowId) return Promise.resolve();
    return slot.closing ??= this.transport.close(slot.windowId).then(() => {
      slot.recoveryItems?.clear();
      slot.recoveryReader?.windowClosed();
    }).catch(error => {
      slot.closing = undefined;
      throw error;
    });
  }
  private async releaseItem(slot: Slot, key: string): Promise<void> {
    const held = slot.recoveryItems?.get(key);
    if (!held) return;
    try {
      if (slot.closed || slot.disconnected || this.disposed) await this.closeRemote(slot);
      else await this.transport.releaseItem(slot.windowId!, held.identity);
    } catch (error) {
      if (slot.recoveryItems?.get(key) === held) throw error;
    }
    if (slot.recoveryItems?.get(key) === held) slot.recoveryItems.delete(key);
  }
  private collectIdle() {
    for (const [id, conversation] of this.conversations) {
      if (conversation.slots.size || conversation.recovery || conversation.candidate) continue;
      // Sem janelas o backend pode descartar o projetor e gerar outra época.
      // Um snapshot de reabertura não pode ser comparado à época anterior;
      // apenas conteúdo não confirmado precisa sobreviver a esse fechamento.
      if (conversation.state.hasProtectedItems) continue;
      conversation.state.dispose();
      this.conversations.delete(id);
    }
  }
  private ready(conversationId: string, surfaceId: string, allowRelease = false) {
    this.assertActive();
    const conversation = this.conversations.get(conversationId);
    const slot = conversation?.slots.get(surfaceId);
    const window = conversation?.state.getWindow(surfaceId);
    if (!conversation || !slot || !window || slot.closed || slot.pending || conversation.recovery || (this.getError(conversationId) && !allowRelease)) {
      throw new Error('Timeline surface unavailable');
    }
    return { conversation, slot, window };
  }
  private run(slot: Slot, action: () => Promise<void>): Promise<void> {
    if (slot.pending) return Promise.reject(new Error('Timeline surface busy'));
    const pending = Promise.resolve().then(() => {
      if (slot.closed || this.disposed) return;
      return action();
    }).finally(() => { if (slot.pending === pending) slot.pending = undefined; });
    slot.pending = pending;
    return pending;
  }
  private assertActive() { if (this.disposed) throw new Error('Timeline session disposed'); }
  private notify() { if (!this.disposed) for (const listener of this.listeners) listener(); }
}
