package chat

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

// CanonicalBatch conserva o roteamento interno do journal até a borda de replay.
type CanonicalBatch struct {
	WindowPatches  []CanonicalWindowPatch `json:"windowPatches,omitempty"`
	ConversationID string                 `json:"conversationId"`
	Epoch          string                 `json:"epoch"`
	Sequence       string                 `json:"sequence"`
	Operations     []CanonicalOperation   `json:"operations"`
}

type canonicalPublication struct {
	itemSizes map[string]int
	itemOrder []string
	itemBytes int
	epoch     string
	sequence  uint64
	items     map[string]*CanonicalItem
	batches   []CanonicalBatch
	sizes     []int
	bytes     int
}

const canonicalItemCacheBytes = 8 * 1024 * 1024
const canonicalItemCacheCount = 512
const canonicalReplayBatches = 256
const canonicalReplayBytes = 2 * 1024 * 1024

func canonicalItem(item *TimelineItem) CanonicalItem {
	view := CanonicalItem{ItemID: item.ItemID, ScopeParentID: item.ScopeParentID, State: item.State, Durability: item.Durability, Segments: make([]CanonicalSegment, 0, len(item.Segments))}
	// Ausência significa histórico sem execução conhecida e conteúdo persistido.
	// A projeção interna conserva os valores completos; o DTO tem um único default.
	if view.State == "historical_unknown" {
		view.State = ""
	}
	if view.Durability == "persisted" {
		view.Durability = ""
	}
	view.Metadata.Thinking = item.Thinking
	view.Metadata.TerminalReason = item.TerminalReason
	view.Metadata.CanResumeTools = item.CanResumeTools
	view.Metadata.CanResumeAfterOutputLimit = item.CanResumeAfterOutputLimit
	view.ExecutionID = item.ExecutionID
	if item.RecoveryReference != nil {
		reference := *item.RecoveryReference
		view.RecoveryReference = &reference
	}
	if item.TurnID != "" {
		id := item.TurnID
		view.TurnID = &id
	}
	if item.Representative != nil {
		m := item.Representative
		id := m.ID
		view.RepresentativeMessageID = &id
		view.Metadata.Role = m.Role
		view.Metadata.Pinned = m.Pinned
		view.Metadata.Model = m.Model
		view.Metadata.PromptTokens = m.PromptTokens
		view.Metadata.CompletionTokens = m.CompletionTokens
		view.Metadata.TotalTokens = m.TotalTokens
		view.Metadata.CreatedAt = m.CreatedAt.Format(time.RFC3339Nano)
		view.Metadata.Source = m.Source
		view.Metadata.CacheReadTokens = m.CacheReadTokens
		view.Metadata.CacheWriteTokens = m.CacheWriteTokens
		view.Metadata.CacheMissTokens = m.CacheMissTokens
		if m.Presentation != nil {
			view.Metadata.ChildCount = m.Presentation.ChildCount
		}
	} else if item.Kind == "response" {
		view.Metadata.Role = "assistant"
		// A resposta existe antes do representante; sua data é a âncora persistida.
		for _, layout := range []string{
			time.RFC3339Nano, "2006-01-02 15:04:05.999999999-07:00",
			"2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05.999999999",
			"2006-01-02T15:04", "2006-01-02 15:04", "2006-01-02",
		} {
			if created, err := time.Parse(layout, item.Position.AnchorCreatedAt); err == nil {
				view.Metadata.CreatedAt = created.Format(time.RFC3339Nano)
				break
			}
		}
	}
	conclusionSource := ""
	for _, segment := range item.Segments {
		if segment.Kind == "text" && strings.TrimSpace(segment.Text) != "" {
			conclusionSource = segment.SourceMessageID
		}
	}
	for _, s := range item.Segments {
		view.Segments = append(view.Segments, CanonicalSegment{SegmentID: s.SegmentID, Kind: s.Kind, Text: s.Text, Conclusion: s.Kind == "text" && s.SourceMessageID == conclusionSource, Invocations: append([]TurnSegmentToolCall(nil), s.Invocations...)})
	}
	if item.ScopeParentID != nil {
		parent := *item.ScopeParentID
		view.ScopeParentID = &parent
	}
	for i := range view.Segments {
		for j := range view.Segments[i].Invocations {
			call := &view.Segments[i].Invocations[j]
			call.ExecutionID = ""
			call.ExecutionDepth = 0
			call.AssistantMessageID = ""
			call.ACPTextOffset = nil
		}
	}
	return view
}

func canonicalDiff(previous *CanonicalItem, next CanonicalItem) []CanonicalOperation {
	if previous == nil {
		return []CanonicalOperation{{Kind: "item_upsert", ItemID: next.ItemID, Item: &next}}
	}
	old := *previous
	old.Revision = ""
	next.Revision = ""
	if reflect.DeepEqual(old, next) {
		return nil
	}
	oldSegments, newSegments := old.Segments, next.Segments
	old.Segments = nil
	next.Segments = nil
	structural := !reflect.DeepEqual(old, next) || len(oldSegments) != len(newSegments)
	if !structural {
		for i := range oldSegments {
			if oldSegments[i].SegmentID != newSegments[i].SegmentID || oldSegments[i].Kind != newSegments[i].Kind {
				structural = true
				break
			}
		}
	}
	next.Segments = newSegments
	if structural {
		return []CanonicalOperation{{Kind: "item_upsert", ItemID: next.ItemID, Item: &next}}
	}
	operations := make([]CanonicalOperation, 0)
	for i, segment := range newSegments {
		before := oldSegments[i]
		if reflect.DeepEqual(before, segment) {
			continue
		}
		op := CanonicalOperation{Kind: "segment_replace", ItemID: next.ItemID, SegmentID: segment.SegmentID, Segment: &segment}
		if before.Conclusion == segment.Conclusion && reflect.DeepEqual(before.Invocations, segment.Invocations) && strings.HasPrefix(segment.Text, before.Text) {
			op.Kind = "segment_append"
			op.Text = strings.TrimPrefix(segment.Text, before.Text)
			op.Segment = nil
		}
		operations = append(operations, op)
	}
	return operations
}

// Publica os mesmos valores canônicos que serão devolvidos na leitura, sem
// interpretar comandos do handler. Deve rodar sob a barreira da conversa.
func (c *projectionConversation) publishCanonical(conversationID string, items []*TimelineItem) {
	c.publishCanonicalChanges(conversationID, items, nil)
}

// O primeiro snapshot é o ponto inicial de todos os consumidores. Nenhum
// replay pode pedir o lote anterior a ele: basta formar a mesma base de diff,
// com as mesmas revisões e cotas, sem construir um journal que ninguém lerá.
func (c *projectionConversation) initializeCanonicalSnapshot(items []*TimelineItem) bool {
	if c.publicationStage != nil || len(c.windows) != 0 || c.publication.sequence != 0 || len(c.publication.items) != 0 {
		return false
	}
	c.publication = canonicalPublication{epoch: c.epoch,
		items:     make(map[string]*CanonicalItem, min(len(items), canonicalItemCacheCount)),
		itemSizes: make(map[string]int, min(len(items), canonicalItemCacheCount)),
		itemOrder: make([]string, 0, min(len(items), canonicalItemCacheCount))}
	if len(items) != 0 {
		c.publication.sequence = 1
	}
	for _, item := range items {
		view := canonicalItem(item)
		view.Revision = "1"
		c.publication.cacheItem(view)
	}
	return true
}

func (c *projectionConversation) publishCanonicalChanges(conversationID string, items []*TimelineItem, removed []string) {
	c.publishCanonicalWindowChanges(conversationID, items, removed, nil)
}

func (c *projectionConversation) publishCanonicalWindowChanges(conversationID string, items []*TimelineItem, removed []string, patches []CanonicalWindowPatch) {
	p := &c.publication
	if p.epoch != c.epoch {
		*p = canonicalPublication{epoch: c.epoch, items: make(map[string]*CanonicalItem), itemSizes: make(map[string]int)}
	}
	changed := make([]CanonicalItem, 0)
	operations := make([]CanonicalOperation, 0)
	// Sem base de diff, todos os itens serão upserts. Só nesse caso reservamos
	// a página inteira; snapshots com poucas mudanças mantêm vetores pequenos.
	if len(p.items) == 0 {
		changed = make([]CanonicalItem, 0, len(items))
		operations = make([]CanonicalOperation, 0, len(items)+len(removed))
	}
	for _, id := range removed {
		operations = append(operations, CanonicalOperation{Kind: "item_remove", ItemID: id})
		p.removeItem(id)
	}
	for _, item := range items {
		next := canonicalItem(item)
		var previous *CanonicalItem
		if old, ok := p.items[next.ItemID]; ok {
			previous = old
		}
		if c.publicationStage != nil {
			measured := next
			// Reserva os 20 dígitos possíveis da sequência uint64, inclusive antes
			// da primeira operação deste estágio atribuir sua revisão definitiva.
			measured.Revision = "18446744073709551615"
			c.publicationStage.itemSizes[next.ItemID] = canonicalJSONSize(&measured)
		}
		delta := canonicalDiff(previous, next)
		if c.publicationStage != nil {
			materialized := next
			if previous != nil && len(delta) == 0 {
				materialized.Revision = previous.Revision
			} else {
				sequence := p.sequence
				if !c.publicationStage.started {
					sequence++
				}
				materialized.Revision = strconv.FormatUint(sequence, 10)
			}
			c.publicationStage.materialize(materialized)
		}
		if len(delta) == 0 {
			continue
		}
		changed = append(changed, next)
		operations = append(operations, delta...)
	}
	if len(operations) == 0 && len(patches) == 0 {
		return
	}
	if c.publicationStage == nil || !c.publicationStage.started {
		p.sequence++
		if c.publicationStage != nil {
			c.publicationStage.started = true
		}
	}
	revision := strconv.FormatUint(p.sequence, 10)
	for _, item := range changed {
		item.Revision = revision
		p.cacheItem(item)
	}
	for i := range operations {
		operations[i].Revision = revision
		if operations[i].Item != nil {
			operations[i].Item.Revision = revision
		}
	}
	if c.publicationStage != nil {
		c.publicationStage.append(operations, patches)
		return
	}
	batch := CanonicalBatch{ConversationID: conversationID, Epoch: c.epoch, Sequence: revision, Operations: operations, WindowPatches: c.routeWindowOperations(operations, patches)}
	p.recordBatch(batch)
	c.signalDeliveriesLocked()
}

func (p *canonicalPublication) recordBatch(batch CanonicalBatch) {
	size := canonicalJSONSize(&batch)
	if size > canonicalReplayBytes {
		p.batches = nil
		p.sizes = nil
		p.bytes = 0
		return
	}
	p.batches = append(p.batches, batch)
	p.sizes = append(p.sizes, size)
	p.bytes += size
	for len(p.batches) > canonicalReplayBatches || p.bytes > canonicalReplayBytes {
		p.bytes -= p.sizes[0]
		p.batches[0] = CanonicalBatch{}
		p.batches = p.batches[1:]
		p.sizes = p.sizes[1:]
	}
}

func (p *canonicalPublication) removeItem(id string) {
	p.itemBytes -= p.itemSizes[id]
	delete(p.itemSizes, id)
	delete(p.items, id)
	p.itemOrder = slices.DeleteFunc(p.itemOrder, func(value string) bool { return value == id })
}

// Este cache é apenas a base de diff, não o conteúdo vivo nem a retenção da UI.
// Evicção perde a base: a próxima publicação obrigatoriamente usa upsert.
func (p *canonicalPublication) cacheItem(item CanonicalItem) {
	size := canonicalCacheSize(&item)
	if old, ok := p.itemSizes[item.ItemID]; ok {
		p.itemBytes -= old
	}
	if size > canonicalItemCacheBytes {
		p.itemOrder = slices.DeleteFunc(p.itemOrder, func(id string) bool { return id == item.ItemID })
		delete(p.items, item.ItemID)
		delete(p.itemSizes, item.ItemID)
		return
	}
	if _, ok := p.items[item.ItemID]; !ok {
		p.itemOrder = append(p.itemOrder, item.ItemID)
	}
	p.items[item.ItemID] = &item
	p.itemSizes[item.ItemID] = size
	p.itemBytes += size
	for len(p.items) > canonicalItemCacheCount || p.itemBytes > canonicalItemCacheBytes {
		id := p.itemOrder[0]
		p.itemOrder = p.itemOrder[1:]
		p.itemBytes -= p.itemSizes[id]
		delete(p.itemSizes, id)
		delete(p.items, id)
	}
}

// Apenas lotes já publicados. Não afirma que fontes externas foram atualizadas.
// A borda futura precisa conectar mutações/invalidações antes de oferecer sync.
func (p *canonicalPublication) replay(epoch string, after uint64) ([]CanonicalBatch, bool) {
	if epoch != p.epoch || after > p.sequence {
		return nil, false
	}
	if after == p.sequence {
		return []CanonicalBatch{}, true
	}
	first := p.sequence - uint64(len(p.batches)) + 1
	if after+1 < first {
		return nil, false
	}
	start := int(after + 1 - first)
	data, _ := json.Marshal(p.batches[start:])
	var batches []CanonicalBatch
	if json.Unmarshal(data, &batches) != nil {
		return nil, false
	}
	return batches, true
}

// Valores canônicos publicados são imutáveis. Copia apenas os contêineres que
// cache/evicção/journal alteram, preservando as cotas sem duplicar os textos.
func (p canonicalPublication) fork() canonicalPublication {
	p.items = maps.Clone(p.items)
	p.itemSizes = maps.Clone(p.itemSizes)
	p.itemOrder = slices.Clone(p.itemOrder)
	p.batches = slices.Clone(p.batches)
	p.sizes = slices.Clone(p.sizes)
	return p
}

// A base de diff pode ser expulsa antes do teto. Reutiliza a estimativa
// conservadora de projeção, sem serializar conteúdo apenas para descartá-lo.
// Reservas de recuperação dependem do tamanho wire exato e conservam essa conta.
func canonicalCacheSize(item *CanonicalItem) int {
	if item.RecoveryReference != nil {
		return canonicalJSONSize(item)
	}
	budget := projectionBudget{remaining: canonicalItemCacheBytes, exactStrings: true}
	if !budget.visit(reflect.ValueOf(item).Elem()) {
		return canonicalItemCacheBytes + 1
	}
	return canonicalItemCacheBytes - budget.remaining
}

// As cotas precisam do tamanho exato do encoder, não de uma cópia dos bytes.
// Os DTOs canônicos são acíclicos e contêm apenas tipos serializáveis.
func canonicalJSONSize(value any) int {
	var counter canonicalByteCounter
	_ = json.NewEncoder(&counter).Encode(value)
	// Encoder acrescenta um newline que não pertence ao payload de Marshal.
	return max(0, counter.bytes-1)
}

type canonicalByteCounter struct{ bytes int }

func (c *canonicalByteCounter) Write(data []byte) (int, error) {
	c.bytes += len(data)
	return len(data), nil
}
