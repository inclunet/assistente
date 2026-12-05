package messaging

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"assistente/internal/logging"
)

var ErrConversationCallbackActive = errors.New("conversa possui callback de resposta ativo")

// callbackTTL é o tempo máximo que um callback pode ficar pendente antes
// de ser descartado pela goroutine de housekeeping. Mensagens de canal
// que não recebem resposta nesse intervalo geralmente travaram em algum
// lugar do pipeline (LLM cancelado, app crash, agent worker preso).
//
// 5 minutos é generoso para o pipeline de chat normal (resposta típica
// chega em <30s) e curto o bastante para que callbacks órfãos não se
// acumulem em conversas de canal de alta vazão.
const callbackTTL = 5 * time.Minute

// durableChannelMemoryCeiling é o teto absoluto em memória para callbacks
// de canal persistíveis (telegram/signal/slack). Eles não expiram no
// callbackTTL (M14: Notify tardio ainda precisa achar o callback enquanto
// o store existe), mas sem um ceiling um path que esqueça Cancel/Notify
// vaza memória para sempre. O store segue a política própria (Send OK /
// Cancel / reconcile sem assistant).
const durableChannelMemoryCeiling = 24 * time.Hour

// callbackCleanupInterval é a frequência de varredura do housekeeping.
// Ficar abaixo do TTL garante que callbacks vencidos não fiquem mais que
// um intervalo extra na fila.
const callbackCleanupInterval = time.Minute

// ResponseCallback é um callback registrado pelo Gateway para receber a resposta
// do assistente e reenviá-la ao mensageiro de origem.
type ResponseCallback struct {
	// Channel identifica a plataforma ("telegram", "signal", etc.).
	Channel string

	// TraceID permite correlacionar logs entre gateway/notifier/envio.
	TraceID string

	// ChatID é o identificador do chat de destino para a resposta.
	ChatID string

	// OwnerUserID é o dono do canal (AEP-0052); usado na persistência M14.
	OwnerUserID string

	// AudioOnly indica que a mensagem original era apenas áudio.
	// A resposta deve ser sintetizada em áudio (TTS) e enviada como attachment.
	AudioOnly bool

	// ReplyToMsgID é o ID da mensagem entrante (thread/reply no Slack etc.).
	ReplyToMsgID string

	// Callback é chamado com a resposta completa do assistente e o ID da mensagem salva.
	Callback func(response string, assistantMessageID string)
	// OnFailure recebe o motivo terminal somente para a execução que registrou o callback.
	OnFailure func(reason, partialResponse, assistantMessageID string)

	// TTL define por quanto tempo este callback pode ficar pendente antes de ser
	// descartado pelo housekeeping. Zero usa o padrão (callbackTTL, 5min).
	TTL time.Duration

	// SkipPersist evita gravar no ChannelPendingStore (ex.: re-registro no
	// reconcile de startup — a linha já existe no DB).
	SkipPersist bool
}

// pendingCallback é o registro interno do Notifier — guarda o callback, o
// instante de registro e o instante de expiração já calculado (registro + TTL
// efetivo) para a checagem do housekeeping.
type pendingCallback struct {
	cb         ResponseCallback
	registered time.Time
	expiresAt  time.Time
}

// ResponseNotifier permite ao Gateway registrar callbacks para capturar respostas
// do assistente e reenviá-las ao mensageiro de origem.
//
// Fluxo:
//  1. Gateway recebe mensagem do Telegram
//  2. Gateway registra callback via Register(conversationID, cb)
//  3. Gateway chama App.SendMessage(conversationID, ...)
//  4. Agentic loop roda normalmente (streaming para Wails)
//  5. saveAndFinish chama Notify(conversationID, resposta, messageID)
//  6. Callback dispara → Gateway reenvia ao Telegram
//
// Em qualquer falha do pipeline (sendMessage retorna erro, LLM cancelado,
// conversa deletada, channel removido), o caller deve chamar Cancel para
// não vazar callbacks. O Notifier também roda housekeeping em background
// que descarta callbacks com mais de callbackTTL — defesa em camadas
// contra paths de erro esquecidos pelos callers (B7 do review da Fatia 2).
//
// Thread-safe para uso concorrente.
//
// Persistência (M14): quando um ChannelPendingStore está configurado via
// SetPendingStore, callbacks de canal (telegram/signal/slack + OwnerUserID)
// são gravados no DB no Register. Remoção do store: após messenger.Send OK
// (DeleteIfTrace), Cancel explícito, ou reconcile sem assistant após idade.
// Notify e TTL in-memory NÃO apagam o store (LLM longo / crash antes do Send).
// No startup, ReconcilePending reenvia respostas já salvas ou re-registra
// callbacks ainda válidos.
type ResponseNotifier struct {
	mu         sync.Mutex
	callbacks  map[string][]pendingCallback // conversationID -> callbacks pendentes
	active     map[string]int               // conversationID -> callbacks em execução
	operations map[string]int               // persistências/reconcile em execução
	deleted    map[string]time.Time         // tombstones temporários após commit
	now        func() time.Time             // injetável para testes
	stopCh     chan struct{}
	stopOnce   sync.Once
	store      ChannelPendingStore
}

// NewResponseNotifier cria um novo ResponseNotifier e inicia a goroutine
// de housekeeping que descarta callbacks vencidos (TTL).
func NewResponseNotifier() *ResponseNotifier {
	return newResponseNotifierWithClock(time.Now)
}

func newResponseNotifierWithClock(now func() time.Time) *ResponseNotifier {
	n := &ResponseNotifier{
		callbacks:  make(map[string][]pendingCallback),
		active:     make(map[string]int),
		operations: make(map[string]int),
		deleted:    make(map[string]time.Time),
		now:        now,
		stopCh:     make(chan struct{}),
	}
	go n.runCleanup(callbackCleanupInterval)
	return n
}

// SetPendingStore habilita persistência de callbacks de canal (M14).
func (n *ResponseNotifier) SetPendingStore(store ChannelPendingStore) {
	if n == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.store = store
}

// Stop encerra a goroutine de housekeeping. Idempotente. Use em tear-down
// (testes, shutdown) — em produção o Notifier vive enquanto o app vive.
func (n *ResponseNotifier) Stop() {
	n.stopOnce.Do(func() {
		close(n.stopCh)
	})
}

func (n *ResponseNotifier) runCleanup(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-n.stopCh:
			return
		case <-ticker.C:
			n.expireOldCallbacks()
		}
	}
}

func (n *ResponseNotifier) expireOldCallbacks() {
	now := n.now()

	var toLog []expiredLogEntry
	n.mu.Lock()
	for convID, pendings := range n.callbacks {
		// Slice novo: pendings[:0] reteria closures expirados no backing array.
		fresh := make([]pendingCallback, 0, len(pendings))
		var expired []pendingCallback
		for _, p := range pendings {
			// M14: callbacks de canal externos (telegram/signal/slack com
			// ChatID+OwnerUserID) não expiram no callbackTTL — Notify tardio
			// ainda precisa deles enquanto o store existe. Ceiling de 24h
			// evita vazamento permanente se Cancel/Notify nunca chegar.
			if shouldPersistChannelCallback(p.cb) {
				if p.registered.Add(durableChannelMemoryCeiling).Before(now) {
					expired = append(expired, p)
					continue
				}
				fresh = append(fresh, p)
				continue
			}
			if p.expiresAt.Before(now) {
				expired = append(expired, p)
				continue
			}
			fresh = append(fresh, p)
		}
		if len(fresh) == 0 {
			delete(n.callbacks, convID)
		} else {
			n.callbacks[convID] = fresh
		}
		for _, p := range expired {
			age := p.expiresAt.Sub(p.registered)
			if shouldPersistChannelCallback(p.cb) {
				age = now.Sub(p.registered)
			}
			toLog = append(toLog, expiredLogEntry{
				traceID: p.cb.TraceID,
				convID:  convID,
				channel: p.cb.Channel,
				minutes: age.Minutes(),
			})
		}
	}
	n.mu.Unlock()

	for _, e := range toLog {
		logging.Debugf(context.Background(), "messaging.notifier", "[Notifier] Callback expirado por TTL trace=%s conv=%s channel=%s (>%.0fmin sem resposta)",
			e.traceID, e.convID, e.channel, e.minutes)
	}
	// Store channel_response_pending também só sai em DeleteIfTrace (Send OK),
	// Cancel/CancelTrace, ou reconcile sem assistant após idade.
}

// expiredLogEntry carrega os dados (já copiados sob o lock) para logar a
// expiração de um callback FORA do lock — evita segurar n.mu durante o I/O.
type expiredLogEntry struct {
	traceID string
	convID  string
	channel string
	minutes float64
}

// Register registra um callback para ser chamado quando a resposta de uma
// conversa ficar pronta. O callback é removido automaticamente após ser chamado,
// cancelado, ou expirado por TTL. O TTL efetivo é cb.TTL quando > 0 (registros de
// vida longa, ex.: sub-agente em background) ou o padrão callbackTTL (5min) caso
// contrário (canais/UI).
//
// Para callbacks de canal externo persistidos pelo gateway (!SkipPersist),
// um novo Register substitui os callbacks de canal anteriores da mesma
// conversa — alinhado ao store (1 pending/conversa). Bridge Wails
// (SkipPersist) apenas acrescenta, sem remover o callback do gateway.
func (n *ResponseNotifier) Register(conversationID string, cb ResponseCallback) {
	conversationID = strings.TrimSpace(conversationID)
	ttl := callbackTTL
	if cb.TTL > 0 {
		ttl = cb.TTL
	}
	n.mu.Lock()
	if n.isDeletedLocked(conversationID) {
		n.mu.Unlock()
		return
	}
	now := n.now()
	entry := pendingCallback{
		cb:         cb,
		registered: now,
		expiresAt:  now.Add(ttl),
	}
	if shouldPersistChannelCallback(cb) && !cb.SkipPersist {
		prev := n.callbacks[conversationID]
		kept := make([]pendingCallback, 0, len(prev)+1)
		for _, p := range prev {
			if shouldPersistChannelCallback(p.cb) {
				continue
			}
			kept = append(kept, p)
		}
		n.callbacks[conversationID] = append(kept, entry)
	} else if shouldPersistChannelCallback(cb) && cb.SkipPersist {
		// Bridge / reconcile: substitui só outros SkipPersist de canal;
		// preserva o callback do gateway (!SkipPersist).
		prev := n.callbacks[conversationID]
		kept := make([]pendingCallback, 0, len(prev)+1)
		for _, p := range prev {
			if shouldPersistChannelCallback(p.cb) && p.cb.SkipPersist {
				continue
			}
			kept = append(kept, p)
		}
		n.callbacks[conversationID] = append(kept, entry)
	} else {
		n.callbacks[conversationID] = append(n.callbacks[conversationID], entry)
	}
	store := n.store
	persist := store != nil && shouldPersistChannelCallback(cb) && !cb.SkipPersist
	if persist {
		n.operations[conversationID]++
	}
	n.mu.Unlock()

	if persist {
		defer n.finishConversationOperation(conversationID)
		if err := store.Upsert(context.Background(), ChannelPendingRecord{
			ConversationID: conversationID,
			Channel:        cb.Channel,
			ChatID:         cb.ChatID,
			AudioOnly:      cb.AudioOnly,
			TraceID:        cb.TraceID,
			OwnerUserID:    cb.OwnerUserID,
			ReplyToMsgID:   cb.ReplyToMsgID,
			CreatedAt:      now.UTC(),
		}); err != nil {
			logging.Errorf(context.Background(), "messaging.notifier", "[Notifier] falha ao persistir pending conv=%s channel=%s: %v",
				conversationID, cb.Channel, err)
		}
		// Não compensar com Delete se memória ficou vazia após Upsert:
		// Notify/Cancel concorrente pode ter drenado o mapa enquanto o
		// deliver do turno ainda precisa do store (M14). Fantasmas raros
		// (Cancel+Upsert) saem no reconcile/DeleteIfTrace.
	}
}

// PrepareConversationDeletion falha sem remover callbacks pendentes. Em
// sucesso, mantém o gate fechado até release para impedir Register/Notify
// durante a transação de exclusão.
func (n *ResponseNotifier) PrepareConversationDeletion(conversationIDs []string) (func(committed bool), error) {
	normalized := make([]string, 0, len(conversationIDs))
	seen := make(map[string]struct{}, len(conversationIDs))
	for _, rawID := range conversationIDs {
		id := strings.TrimSpace(rawID)
		if id == "" {
			continue
		}
		if _, duplicate := seen[id]; duplicate {
			continue
		}
		seen[id] = struct{}{}
		normalized = append(normalized, id)
	}
	n.mu.Lock()
	n.isDeletedLocked("")
	for _, conversationID := range normalized {
		if len(n.callbacks[conversationID]) > 0 || n.active[conversationID] > 0 || n.operations[conversationID] > 0 {
			n.mu.Unlock()
			return func(bool) {}, ErrConversationCallbackActive
		}
	}

	var once sync.Once
	return func(committed bool) {
		once.Do(func() {
			if committed {
				expiresAt := n.now().Add(callbackTTL)
				for _, conversationID := range normalized {
					n.deleted[conversationID] = expiresAt
				}
			}
			n.mu.Unlock()
		})
	}, nil
}

// PrepareConversationRestoration fecha o gate até o caller informar os IDs
// cujo commit de importação foi concluído.
func (n *ResponseNotifier) PrepareConversationRestoration() func([]string) {
	n.mu.Lock()
	var once sync.Once
	return func(conversationIDs []string) {
		once.Do(func() {
			for _, rawID := range conversationIDs {
				delete(n.deleted, strings.TrimSpace(rawID))
			}
			n.mu.Unlock()
		})
	}
}

// ReserveConversationOperation coordena envios de reconcile/retry e outras
// operações externas que não vivem em callbacks do notifier. A exclusão falha
// enquanto a reserva existir; após commit, o tombstone recusa reservas tardias.
func (n *ResponseNotifier) ReserveConversationOperation(conversationID string) (func(), bool) {
	conversationID = strings.TrimSpace(conversationID)
	if conversationID == "" {
		return func() {}, false
	}
	n.mu.Lock()
	if n.isDeletedLocked(conversationID) {
		n.mu.Unlock()
		return func() {}, false
	}
	n.operations[conversationID]++
	n.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() { n.finishConversationOperation(conversationID) })
	}, true
}

func (n *ResponseNotifier) finishConversationOperation(conversationID string) {
	n.mu.Lock()
	if n.operations[conversationID] <= 1 {
		delete(n.operations, conversationID)
	} else {
		n.operations[conversationID]--
	}
	n.mu.Unlock()
}

// Notify chama todos os callbacks registrados para uma conversa e os remove.
// Se não há callbacks, não faz nada (zero overhead no fluxo normal do Wails).
// assistantMessageID é o ID da mensagem do assistente salva no DB ("" se não disponível).
//
// M11: cada callback roda em goroutine isolada com defer/recover —
// adapter de canal mal escrito que panique não derruba o app.
// Notify chama callbacks registrados para uma conversa (sem filtro de TraceID).
// Preferir NotifyContext no pipeline de agent quando o ctx carrega TraceID de canal.
func (n *ResponseNotifier) Notify(conversationID string, response string, assistantMessageID string) {
	n.notifyFiltered(conversationID, response, assistantMessageID, "", nil, "", false)
}

// NotifyContext como Notify, mas se o ctx tiver ChannelTraceID só dispara
// callbacks de canal cujo TraceID coincide (demais callbacks da conversa
// permanecem para o turno correto).
func (n *ResponseNotifier) NotifyContext(ctx context.Context, conversationID string, response string, assistantMessageID string) {
	n.NotifySavedContext(ctx, conversationID, response, assistantMessageID, "")
}

// NotifySavedContext entrega a mensagem salva aos canais e o desfecho real ao run.
func (n *ResponseNotifier) NotifySavedContext(ctx context.Context, conversationID, response, assistantMessageID, interruption string) {
	runID := responseRunFrom(ctx)
	n.notifyFiltered(conversationID, response, assistantMessageID, ChannelTraceIDFromContext(ctx), &runID, interruption, false)
}

type responseRunKey struct{}

func responseRunFrom(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	runID, _ := ctx.Value(responseRunKey{}).(string)
	return runID
}

// WithResponseRun vincula o envio ao callback daquela execução da sub-conversa.
func WithResponseRun(ctx context.Context, runID string) context.Context {
	return context.WithValue(ctx, responseRunKey{}, runID)
}

// NotifyFailureContext não consome callbacks de canais nem de outra execução.
func (n *ResponseNotifier) NotifyFailureContext(ctx context.Context, conversationID, reason string) {
	runID := responseRunFrom(ctx)
	if runID != "" && reason != "" {
		n.notifyFiltered(conversationID, "", "", "", &runID, reason, true)
	}
}

func (n *ResponseNotifier) notifyFiltered(conversationID, response, assistantMessageID, traceID string, runID *string, failure string, failureOnly bool) {
	conversationID = strings.TrimSpace(conversationID)
	n.mu.Lock()
	if n.isDeletedLocked(conversationID) {
		n.mu.Unlock()
		return
	}
	pendings := n.callbacks[conversationID]
	if len(pendings) == 0 {
		n.mu.Unlock()
		return
	}
	var fire, keep []pendingCallback
	for _, p := range pendings {
		durable := shouldPersistChannelCallback(p.cb)
		switch {
		case failureOnly && p.cb.OnFailure == nil, runID != nil && p.cb.OnFailure != nil && p.cb.TraceID != *runID:
			keep = append(keep, p)
			continue
		case durable && !p.cb.SkipPersist:
			// Gateway: só com TraceID coincidente.
			if traceID == "" || p.cb.TraceID == "" || p.cb.TraceID != traceID {
				keep = append(keep, p)
				continue
			}
		case durable && p.cb.SkipPersist && traceID != "":
			// Notify de canal: dispara reconcile SkipPersist com TraceID igual;
			// bridge Wails (TraceID vazio) permanece.
			if p.cb.TraceID == "" || p.cb.TraceID != traceID {
				keep = append(keep, p)
				continue
			}
		}
		fire = append(fire, p)
	}
	if len(keep) == 0 {
		delete(n.callbacks, conversationID)
	} else {
		n.callbacks[conversationID] = keep
	}
	if len(fire) > 0 {
		n.active[conversationID] += len(fire)
	}
	n.mu.Unlock()

	// Não remove channel_response_pending aqui: o Delete só ocorre após
	// messenger.Send bem-sucedido (deliverChannelResponse), Cancel ou TTL.

	for _, p := range fire {
		go func(cb ResponseCallback) {
			defer func() {
				n.mu.Lock()
				if n.active[conversationID] <= 1 {
					delete(n.active, conversationID)
				} else {
					n.active[conversationID]--
				}
				n.mu.Unlock()
				if r := recover(); r != nil {
					logging.Errorf(context.Background(), "messaging.notifier", "[Notifier] panic em callback trace=%s channel=%s conv=%s: %v",
						cb.TraceID, cb.Channel, conversationID, r)
				}
			}()
			if failure != "" && cb.OnFailure != nil {
				cb.OnFailure(failure, response, assistantMessageID)
			} else {
				cb.Callback(response, assistantMessageID)
			}
		}(p.cb)
	}
}

// Cancel remove todos os callbacks pendentes de uma conversa sem chamá-los.
// Usado quando o streaming LLM é cancelado (ex: barge-in SIP) ou a
// conversa/run é encerrada — evita callbacks órfãos que nunca disparariam.
// Para falha de um turno específico no gateway, preferir CancelTrace.
func (n *ResponseNotifier) Cancel(conversationID string) {
	conversationID = strings.TrimSpace(conversationID)
	n.mu.Lock()
	pendings, ok := n.callbacks[conversationID]
	if ok {
		delete(n.callbacks, conversationID)
	}
	store := n.store
	if store != nil && conversationID != "" {
		n.operations[conversationID]++
	}
	n.mu.Unlock()
	if store != nil {
		defer n.finishConversationOperation(conversationID)
		if err := store.Delete(context.Background(), conversationID); err != nil {
			logging.Warnf(context.Background(), "messaging.notifier", "[Notifier] falha ao remover pending no Cancel conv=%s: %v", conversationID, err)
		}
	}
	if ok && len(pendings) > 0 {
		for _, p := range pendings {
			logging.Debugf(context.Background(), "messaging.notifier", "[Messaging] Callback cancelado trace=%s conv=%s channel=%s (count=%d)",
				p.cb.TraceID, conversationID, p.cb.Channel, len(pendings))
		}
	}
}

// CancelTrace remove só os callbacks do TraceID informado e apaga o pending
// persistido apenas se ainda corresponder a esse turno (DeleteIfTrace).
// Evita que falha de sendMessage de um turno antigo apague a intenção M14
// de um turno mais novo na mesma conversa.
func (n *ResponseNotifier) CancelTrace(conversationID, traceID string) {
	conversationID = strings.TrimSpace(conversationID)
	if conversationID == "" {
		return
	}
	n.mu.Lock()
	pendings := n.callbacks[conversationID]
	fresh := make([]pendingCallback, 0, len(pendings))
	var removed []pendingCallback
	for _, p := range pendings {
		if p.cb.TraceID == traceID {
			removed = append(removed, p)
			continue
		}
		fresh = append(fresh, p)
	}
	if len(fresh) == 0 {
		delete(n.callbacks, conversationID)
	} else {
		n.callbacks[conversationID] = fresh
	}
	store := n.store
	if store != nil {
		n.operations[conversationID]++
	}
	n.mu.Unlock()

	if store != nil {
		defer n.finishConversationOperation(conversationID)
		if err := store.DeleteIfTrace(context.Background(), conversationID, traceID); err != nil {
			logging.Warnf(context.Background(), "messaging.notifier", "[Notifier] falha ao remover pending no CancelTrace conv=%s trace=%s: %v",
				conversationID, traceID, err)
		}
	}
	for _, p := range removed {
		logging.Debugf(context.Background(), "messaging.notifier", "[Messaging] Callback cancelado por trace=%s conv=%s channel=%s",
			p.cb.TraceID, conversationID, p.cb.Channel)
	}
}

func (n *ResponseNotifier) isDeletedLocked(conversationID string) bool {
	now := n.now()
	for id, expiresAt := range n.deleted {
		if !expiresAt.After(now) {
			delete(n.deleted, id)
		}
	}
	expiresAt, deleted := n.deleted[conversationID]
	return deleted && expiresAt.After(now)
}

// CancelByChannel cancela todos os callbacks pendentes pertencentes a um
// determinado canal. Usado em Unregister/Shutdown do Gateway para que o
// desligamento de um adapter (ex.: usuário desabilitou Telegram) não deixe
// callbacks órfãos que nunca dispariam (B7 do review da Fatia 2).
//
// Retorna a quantidade de callbacks cancelados (útil para logs/testes).
func (n *ResponseNotifier) CancelByChannel(channel string) int {
	if channel == "" {
		return 0
	}
	var toLog []expiredLogEntry
	var deleteIDs []string
	n.mu.Lock()
	cancelled := 0
	for convID, pendings := range n.callbacks {
		fresh := make([]pendingCallback, 0, len(pendings))
		removedPersisted := false
		for _, p := range pendings {
			if p.cb.Channel == channel {
				toLog = append(toLog, expiredLogEntry{
					traceID: p.cb.TraceID,
					convID:  convID,
					channel: p.cb.Channel,
				})
				cancelled++
				if shouldPersistChannelCallback(p.cb) {
					removedPersisted = true
				}
				continue
			}
			fresh = append(fresh, p)
		}
		if len(fresh) == 0 {
			delete(n.callbacks, convID)
			deleteIDs = append(deleteIDs, convID)
		} else {
			n.callbacks[convID] = fresh
			// Mesmo com callbacks internos restantes, remove pending de canal
			// externo para não reenviar indevidamente no reconcile.
			if removedPersisted {
				deleteIDs = append(deleteIDs, convID)
			}
		}
	}
	store := n.store
	if store != nil {
		for _, id := range deleteIDs {
			n.operations[id]++
		}
	}
	n.mu.Unlock()

	for _, e := range toLog {
		logging.Debugf(context.Background(), "messaging.notifier", "[Notifier] Callback cancelado por canal removido trace=%s conv=%s channel=%s",
			e.traceID, e.convID, e.channel)
	}
	if store != nil {
		for _, id := range deleteIDs {
			if err := store.Delete(context.Background(), id); err != nil {
				logging.Warnf(context.Background(), "messaging.notifier", "[Notifier] falha ao remover pending no CancelByChannel conv=%s: %v", id, err)
			}
			n.finishConversationOperation(id)
		}
	}
	return cancelled
}

// PendingExpiry retorna o instante de expiração (registro + TTL efetivo) do
// primeiro callback pendente de uma conversa. Útil para debug/testes (ex.:
// verificar que um registro de vida longa — sub-agente — tem TTL bem além do
// padrão). ok=false quando não há callback pendente para a conversa.
func (n *ResponseNotifier) PendingExpiry(conversationID string) (time.Time, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	pendings := n.callbacks[conversationID]
	if len(pendings) == 0 {
		return time.Time{}, false
	}
	return pendings[0].expiresAt, true
}

// PendingCount retorna quantos callbacks estão pendentes (útil para debug/testes).
func (n *ResponseNotifier) PendingCount() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	count := 0
	for _, pendings := range n.callbacks {
		count += len(pendings)
	}
	return count
}
