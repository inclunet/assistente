package mcp

import (
	"fmt"

	"assistente/internal/oauthflow"
)

const (
	cimdClientID     = "https://assistente.inclunet.com.br/json/mcp-client.json"
	cimdCallbackHost = "127.0.0.1"
	cimdCallbackPort = 49173
)

func (rt *oauthProtocol) selectCIMD() error {
	discovery := rt.discovery
	available := discovery != nil && discovery.SupportsCIMD && discovery.Issuer != "" &&
		discovery.AuthorizationEndpoint == rt.cfg.OAuth2AuthURL && discovery.TokenEndpoint == rt.cfg.OAuth2TokenURL
	if rt.clientMethod == "cimd" {
		if !available || rt.cimdIssuer != discovery.Issuer || rt.effectiveClientID() != cimdClientID {
			return fmt.Errorf("%w: CIMD issuer or endpoints changed", oauthflow.ErrClientConfiguration)
		}
	} else if rt.effectiveClientID() != "" || !available || rt.cfg.AuthType != AuthOAuth2PKCE ||
		(rt.cfg.OAuth2CallbackHost != "" && rt.cfg.OAuth2CallbackHost != cimdCallbackHost) ||
		(rt.cfg.OAuth2CallbackPort != 0 && rt.cfg.OAuth2CallbackPort != cimdCallbackPort) {
		return nil
	}
	rt.clientMethod = "cimd"
	rt.cimdIssuer = discovery.Issuer
	rt.resolvedClientID = cimdClientID
	rt.resolvedClientSecret = ""
	rt.clientAuthMethod = "none"
	rt.clientGrantType = "authorization_code"
	rt.cfg.OAuth2CallbackHost = cimdCallbackHost
	rt.cfg.OAuth2CallbackPort = cimdCallbackPort
	return nil
}
