package feed

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"assistente/internal/credentials"
	"assistente/internal/tools"
	httpclient "assistente/internal/tools/http"
)

// FeedRead busca um feed (RSS/Atom/JSON Feed/podcast) e o converte para um JSON
// canônico. Usa o cliente HTTP centralizado, então a autenticação por domínio
// (bearer/basic/custom/oauth2) é aplicada automaticamente via credmanager — o
// modelo nunca precisa lidar com tokens.
type FeedRead struct {
	client            *httpclient.Client
	allowPrivateHosts bool // habilitado apenas em testes
}

// NewFeedRead cria a tool com o cliente HTTP centralizado.
func NewFeedRead(credMgr *credentials.Manager) *FeedRead {
	if credMgr == nil {
		credMgr = credentials.NewManager(nil)
	}
	client := httpclient.New(&httpclient.Config{
		CredentialManager: credMgr,
	}, map[string]string{})
	t := &FeedRead{client: client}

	// O net/http segue redirects automaticamente, então só validar a URL inicial
	// não basta: uma URL pública poderia redirecionar para http://127.0.0.1/... e
	// burlar o bloqueio. Usa o guard anti-SSRF compartilhado. O cliente é exclusivo
	// desta tool, então é seguro configurar o CheckRedirect do baseClient aqui.
	if bc := client.GetBaseClient(); bc != nil {
		bc.CheckRedirect = httpclient.RedirectGuard(httpclient.DefaultMaxRedirects, func() bool { return t.allowPrivateHosts })
		// Barreira anti-SSRF definitiva: valida o IP REAL pós-resolução de DNS no
		// DialContext, cobrindo DNS rebinding, formas numéricas não-padrão e os
		// redirects (que reusam este transport).
		httpclient.SetTransportGuard(bc, func() bool { return t.allowPrivateHosts })
	}

	return t
}

// SetNetworkAuthorizer instala o authorizer anti-SSRF (consentimento + allowlist)
// no cliente HTTP desta tool.
func (t *FeedRead) SetNetworkAuthorizer(a httpclient.NetworkAuthorizer) {
	t.client.SetNetworkAuthorizer(a)
}

func (t *FeedRead) Name() string { return "feed_read" }

// CatalogMetadata declara os metadados de catálogo da tool (AEP-0077, Fase 1).
func (t *FeedRead) CatalogMetadata() tools.CatalogMetadata {
	return tools.CatalogMetadata{Category: "web", Class: "web_lookup", Package: "web", Risk: "network"}
}

func (t *FeedRead) Description() string {
	return `Fetches a known RSS, Atom, JSON Feed, or podcast URL and returns canonical JSON with feed metadata and normalized items. Use when you need structured entries, dates, summaries, enclosures, or podcast metadata; for example {"url":"https://example.com/feed.xml","max_items":10}. Do not use to discover a feed URL (use web_search), read an ordinary webpage (use web_fetch), or make an arbitrary API request (use http_request). Use since to filter dated items and include_content sparingly to limit output; credentials registered for the domain are applied automatically. Risk: makes an external network request; local/private destinations and redirects are guarded by the network policy. If unavailable, discover and load it with tool_catalog when the profile permits on-demand tools.`
}

func (t *FeedRead) Parameters() json.RawMessage {
	return json.RawMessage(`{
		"type": "object",
		"properties": {
			"url": {
				"type": "string",
				"description": "Feed URL (must start with http:// or https://). Accepts RSS, Atom, JSON Feed and podcast feeds."
			},
			"max_items": {
				"type": "integer",
				"description": "Maximum number of items to return (default 20). Use a small number to keep the payload focused."
			},
			"include_content": {
				"type": "boolean",
				"description": "If true, includes the full item body (content) besides the summary. Default false."
			},
			"strip_html": {
				"type": "boolean",
				"description": "If true (default), converts HTML in summary/content to plain text."
			},
			"since": {
				"type": "string",
				"description": "RFC3339 timestamp; only items published at or after this instant are returned (inclusive; items without a parseable date are kept)."
			}
		},
		"required": ["url"],
		"additionalProperties": false
	}`)
}

type feedReadArgs struct {
	URL            string `json:"url"`
	MaxItems       *int   `json:"max_items,omitempty"`
	IncludeContent *bool  `json:"include_content,omitempty"`
	StripHTML      *bool  `json:"strip_html,omitempty"`
	Since          string `json:"since,omitempty"`
}

const (
	feedDefaultMaxItems  = 20
	feedMaxResponseBody  = 10 * 1024 * 1024 // 10MB
	feedDefaultUserAgent = "Assistente/1.0 (Tool FeedRead; +https://github.com)"
)

func (t *FeedRead) Execute(ctx context.Context, args json.RawMessage) (tools.ToolResult, error) {
	var a feedReadArgs
	if err := json.Unmarshal(args, &a); err != nil {
		return tools.ToolResult{Content: "Erro ao parsear argumentos: " + err.Error(), IsError: true}, nil
	}

	a.URL = strings.TrimSpace(a.URL)
	if a.URL == "" {
		return tools.ToolResult{Content: "Parâmetro 'url' é obrigatório", IsError: true}, nil
	}

	parsedURL, err := url.Parse(a.URL)
	if err != nil {
		return tools.ToolResult{Content: fmt.Sprintf("URL inválida: %v", err), IsError: true}, nil
	}
	if parsedURL.Scheme != "http" && parsedURL.Scheme != "https" {
		return tools.ToolResult{Content: "URL deve usar http:// ou https://", IsError: true}, nil
	}
	// Hosts locais/privados/CGNAT/etc. são barrados pela política anti-SSRF na
	// barreira pós-DNS do cliente centralizado (client.Do). Com authorizer
	// configurado, abre o fluxo de consentimento/allowlist e reexecuta; sem
	// authorizer, devolve um erro acionável. Não barramos aqui de forma seca.

	opts := parseOptions{
		MaxItems:       feedDefaultMaxItems,
		IncludeContent: false,
		StripHTML:      true,
	}
	if a.MaxItems != nil && *a.MaxItems > 0 {
		opts.MaxItems = *a.MaxItems
	}
	if a.IncludeContent != nil {
		opts.IncludeContent = *a.IncludeContent
	}
	if a.StripHTML != nil {
		opts.StripHTML = *a.StripHTML
	}
	if s := strings.TrimSpace(a.Since); s != "" {
		ts, perr := time.Parse(time.RFC3339, s)
		if perr != nil {
			return tools.ToolResult{Content: fmt.Sprintf("'since' deve ser RFC3339: %v", perr), IsError: true}, nil
		}
		opts.Since = &ts
	}

	req, err := http.NewRequestWithContext(ctx, "GET", a.URL, nil)
	if err != nil {
		return tools.ToolResult{Content: fmt.Sprintf("Erro ao criar requisição: %v", err), IsError: true}, nil
	}
	req.Header.Set("User-Agent", feedDefaultUserAgent)
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/feed+json, application/json, application/xml;q=0.9, text/xml;q=0.8, */*;q=0.5")

	resp, err := t.client.Do(ctx, req)
	if err != nil {
		return tools.ToolResult{Content: fmt.Sprintf("Erro ao acessar feed: %v", err), IsError: true}, nil
	}
	defer func() { _ = resp.Body.Close() }()

	// Só 2xx é tratado como sucesso. Redirects bloqueados pelo CheckRedirect chegam
	// como erro de t.client.Do (caminho "Erro ao acessar feed" acima), não aqui —
	// pois o wrapper httpclient.Client não preserva a resposta quando Do retorna
	// erro. Este bloco cobre o caso de uma resposta 3xx que o net/http não seguiu
	// por conta própria (tipicamente um redirect sem header Location): o body seria
	// a página de redirect, não o feed, então devolvemos um erro explícito.
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		dest := strings.TrimSpace(resp.Header.Get("Location"))
		msg := fmt.Sprintf("Redirect HTTP %s não seguido para %s", resp.Status, a.URL)
		if dest != "" {
			msg += fmt.Sprintf(" (destino: %s)", dest)
		}
		return tools.ToolResult{Content: msg, IsError: true}, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return tools.ToolResult{
			Content: fmt.Sprintf("HTTP %s para %s", resp.Status, a.URL),
			IsError: true,
		}, nil
	}

	limited := io.LimitReader(resp.Body, feedMaxResponseBody)
	canonical, err := parseFeed(limited, opts)
	if err != nil {
		return tools.ToolResult{Content: fmt.Sprintf("Erro ao parsear feed: %v", err), IsError: true}, nil
	}

	// Marshal compacto (sem indentação): o contrato da tool é JSON canônico
	// consumível por json.Unmarshal, não por leitura humana, e reduz bytes.
	encoded, err := json.Marshal(canonical)
	if err != nil {
		return tools.ToolResult{Content: fmt.Sprintf("Erro ao serializar feed: %v", err), IsError: true}, nil
	}

	// Structured=true: o executor não trunca este JSON canônico (truncar o
	// corromperia); se exceder o limite efetivo, falha de forma explícita. A
	// política é centralizada no executor (cobre chat e jobs).
	return tools.ToolResult{
		Content:    string(encoded),
		Structured: true, SizeGuidance: "Use max_items e since.",
		Metadata: map[string]any{
			"url":        a.URL,
			"feed_type":  canonical.FeedType,
			"item_count": canonical.ItemCount,
			"is_podcast": canonical.IsPodcast,
			"status":     resp.StatusCode,
		},
	}, nil
}
