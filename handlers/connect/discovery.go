// Package connect serves the OAuth endpoints that apps use to connect to /mcp.
package connect

import (
	"context"
	"errors"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"go.laravel.com/config"
	"go.laravel.com/web"

	"app/oauth"
)

const metadataPath = "/.well-known/oauth-protected-resource/mcp"

func issuer(ctx context.Context) string { return config.From(ctx).App.URL }

func resource(ctx context.Context) string { return issuer(ctx) + "/mcp" }

// Resource describes /mcp and names the server that issues its tokens (RFC 9728).
func Resource(r *web.Request) *web.Response {
	return web.JSON(oauthex.ProtectedResourceMetadata{
		Resource:               resource(r),
		AuthorizationServers:   []string{issuer(r)},
		ScopesSupported:        oauth.Scopes,
		BearerMethodsSupported: []string{"header"},
		ResourceName:           config.From(r).App.Name,
	})
}

type serverMetadata struct {
	Issuer                 string   `json:"issuer"`
	AuthorizationEndpoint  string   `json:"authorization_endpoint"`
	TokenEndpoint          string   `json:"token_endpoint"`
	RegistrationEndpoint   string   `json:"registration_endpoint"`
	RevocationEndpoint     string   `json:"revocation_endpoint"`
	Scopes                 []string `json:"scopes_supported"`
	ResponseTypes          []string `json:"response_types_supported"`
	ResponseModes          []string `json:"response_modes_supported"`
	GrantTypes             []string `json:"grant_types_supported"`
	TokenAuthMethods       []string `json:"token_endpoint_auth_methods_supported"`
	RevocationAuthMethods  []string `json:"revocation_endpoint_auth_methods_supported"`
	ChallengeMethods       []string `json:"code_challenge_methods_supported"`
	ClientMetadataDocument bool     `json:"client_id_metadata_document_supported"`
	ResponseIssuer         bool     `json:"authorization_response_iss_parameter_supported"`
}

var (
	authMethods   = []string{"none", "client_secret_basic", "client_secret_post"}
	grantTypes    = []string{"authorization_code", "refresh_token"}
	responseTypes = []string{"code"}
)

// Server describes the authorization server (RFC 8414).
func Server(r *web.Request) *web.Response {
	base := issuer(r)

	return web.JSON(serverMetadata{
		Issuer:                 base,
		AuthorizationEndpoint:  base + "/oauth/authorize",
		TokenEndpoint:          base + "/oauth/token",
		RegistrationEndpoint:   base + "/oauth/register",
		RevocationEndpoint:     base + "/oauth/revoke",
		Scopes:                 oauth.Scopes,
		ResponseTypes:          responseTypes,
		ResponseModes:          []string{"query"},
		GrantTypes:             grantTypes,
		TokenAuthMethods:       authMethods,
		RevocationAuthMethods:  authMethods,
		ChallengeMethods:       []string{"S256"},
		ClientMetadataDocument: true,
		ResponseIssuer:         true,
	})
}

// Challenge adds the address of the resource metadata to the token errors of
// /mcp, which is how an app learns where to sign in.
func Challenge(r *web.Request, next web.Next) *web.Response {
	res := next(r)
	denied, ok := errors.AsType[interface {
		error
		Header() http.Header
	}](res.Cause())
	if !ok || denied.Header().Get("WWW-Authenticate") == "" {
		return res
	}

	return web.Fail(challenge{res.Cause(), denied.Header().Get("WWW-Authenticate") + `, resource_metadata="` + issuer(r) + metadataPath + `"`})
}

type challenge struct {
	error
	value string
}

func (c challenge) Unwrap() error { return c.error }

func (c challenge) Header() http.Header { return http.Header{"Www-Authenticate": {c.value}} }
