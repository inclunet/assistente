package providers

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"assistente/internal/credentials"
	"assistente/internal/llm"
	"assistente/internal/llmcatalog"
	"assistente/internal/oauthflow"
)

// Keep only the last account's reasoning metadata, never its credentials.
// Every reuse checks the current authenticated vault revision and registry lifetime.
type chatGPTDirectoryScope struct {
	user, authorization, provider string
	revision, generation          uint64
}

type directoryRead struct {
	order uint64
	at    time.Time
}

type chatGPTDirectoryCache struct {
	next    atomic.Uint64
	mu      sync.Mutex
	scope   chatGPTDirectoryScope
	started directoryRead
	models  map[string]llmcatalog.Parameter
}

func (s *Service) directoryScope(ctx context.Context, p *llm.ProviderConfig) chatGPTDirectoryScope {
	id := credentials.OAuthCredentialID(p.CredentialPattern)
	if id == "" || s.registry == nil {
		return chatGPTDirectoryScope{}
	}
	vault, err := s.oauthStore(ctx)
	if err != nil {
		return chatGPTDirectoryScope{}
	}
	record, err := vault.Load(ctx, id)
	if err != nil || record.Integration != "chatgpt" || record.Summary().State != "connected" {
		return chatGPTDirectoryScope{}
	}
	return chatGPTDirectoryScope{user: record.UserID, authorization: id, provider: p.ID, revision: record.Revision, generation: s.registry.Generation()}
}

func (c *chatGPTDirectoryCache) begin() directoryRead {
	return directoryRead{order: c.next.Add(1), at: time.Now()}
}

func (c *chatGPTDirectoryCache) read(scope chatGPTDirectoryScope, now time.Time) (map[string]llmcatalog.Parameter, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if scope.authorization == "" || scope != c.scope || c.models == nil || now.Sub(c.started.at) >= time.Minute {
		return nil, false
	}
	return c.models, true
}

func (c *chatGPTDirectoryCache) publish(scope chatGPTDirectoryScope, started directoryRead, models map[string]llmcatalog.Parameter) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if scope.authorization != "" && started.order > c.started.order {
		c.scope = scope
		c.started = started
		c.models = models
	}
}

func accountReasoning(options []llm.ModelOption) map[string]llmcatalog.Parameter {
	models := make(map[string]llmcatalog.Parameter, len(options))
	for _, option := range options {
		var field llmcatalog.Parameter
		if option.Catalog != nil {
			field = option.Catalog.Parameters["reasoning_effort"]
			field.Choices = slices.Clone(field.Choices)
		}
		models[option.Value] = field
	}
	return models
}

func (s *Service) chatGPTParameter(ctx context.Context, client llm.ChatProvider, p *llm.ProviderConfig, model string) (llmcatalog.Parameter, bool) {
	scope := s.directoryScope(ctx, p)
	started := s.chatGPTDirectory.begin()
	models, ok := s.chatGPTDirectory.read(scope, started.at)
	if !ok {
		lookup, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		options, err := llm.ModelOptions(oauthflow.WithExistingAccessToken(lookup), client)
		if err != nil {
			return llmcatalog.Parameter{}, false
		}
		models = accountReasoning(options)
		s.chatGPTDirectory.publish(scope, started, models)
	}
	field, listed := models[model]
	if !listed {
		return llmcatalog.Parameter{}, false
	}
	if field.Support != "" {
		field.Choices = slices.Clone(field.Choices)
		return field, true
	}
	if s.catalogSnapshot == nil {
		return llmcatalog.Parameter{}, false
	}
	field, ok = s.catalogSnapshot().Document.ChatGPTReasoning[model]
	return field, ok
}
