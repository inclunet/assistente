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
	registered := rt.clientMethod == "cimd"
	if registered {
		if !available || rt.cimdIssuer != discovery.Issuer || rt.effectiveClientID() != cimdClientID {
			return fmt.Errorf("%w: CIMD issuer or endpoints changed", oauthflow.ErrClientConfiguration)
		}
	} else if rt.effectiveClientID() != "" || !available || rt.cfg.AuthType != AuthOAuth2PKCE ||
		(rt.cfg.OAuth2CallbackHost != "" && rt.cfg.OAuth2CallbackHost != cimdCallbackHost) ||
		(rt.cfg.OAuth2CallbackPort != 0 && rt.cfg.OAuth2CallbackPort != cimdCallbackPort) {
		return nil
	}
	if rt.callback == nil {
		callback, err := oauthflow.ReserveCallback(oauthflow.CallbackConfig{
			Host: cimdCallbackHost, Port: cimdCallbackPort, Path: "/callback", PortPolicy: "fixed",
		})
		if err != nil {
			// Só uma conexão nova pode trocar a identidade CIMD por DCR.
			if !registered && isAddressInUse(err) && rt.cfg.OAuth2RegistrationURL != "" {
				return nil
			}
			return err
		}
		rt.callback = callback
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
