package connect

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"go.laravel.com/web"

	"app/oauth"
)

type registered struct {
	ClientID        string   `json:"client_id"`
	IssuedAt        int64    `json:"client_id_issued_at"`
	Secret          string   `json:"client_secret,omitempty"`
	SecretExpiresAt *int     `json:"client_secret_expires_at,omitempty"`
	Name            string   `json:"client_name"`
	RedirectURIs    []string `json:"redirect_uris"`
	AuthMethod      string   `json:"token_endpoint_auth_method"`
	GrantTypes      []string `json:"grant_types"`
	ResponseTypes   []string `json:"response_types"`
}

// Register lets an app introduce itself (RFC 7591). It gives no access.
func Register(r *web.Request) *web.Response {
	form, err := r.JSON[oauth.Registration]()
	if err != nil {
		if web.StatusOf(err) == http.StatusBadRequest {
			err = &oauth.Error{Code: "invalid_client_metadata", Description: "Send the client metadata as JSON."}
		}

		return fail(r, err)
	}
	client, secret, err := oauth.Register(r, &form)
	if err != nil {
		return fail(r, err)
	}

	body := registered{
		ClientID: client.ID, IssuedAt: client.CreatedAt.Unix(), Secret: secret, Name: client.Name,
		RedirectURIs: client.RedirectURIs.V, AuthMethod: form.AuthMethod, GrantTypes: grantTypes, ResponseTypes: responseTypes,
	}
	if secret != "" {
		body.SecretExpiresAt = new(0)
		if body.AuthMethod == "" {
			body.AuthMethod = "client_secret_basic"
		}
	}

	return unstored(web.Created(body))
}

// Token exchanges a code or a refresh token for new tokens.
func Token(r *web.Request) *web.Response {
	form, client, err := authenticated(r)
	if err != nil {
		return fail(r, err)
	}
	if !resourceMatches(r, form["resource"]) {
		return fail(r, &oauth.Error{Code: "invalid_target", Description: "Tokens are only for " + resource(r) + "."})
	}

	// A code or refresh token works once, so finish even if the app hangs up.
	ctx := context.WithoutCancel(r)
	var tokens oauth.Tokens
	switch form.Get("grant_type") {
	case "authorization_code":
		tokens, err = oauth.Redeem(ctx, client, form.Get("code"), form.Get("redirect_uri"), form.Get("code_verifier"))
	case "refresh_token":
		tokens, err = oauth.Refresh(ctx, client, form.Get("refresh_token"))
	default:
		err = &oauth.Error{Code: "unsupported_grant_type", Description: "Use authorization_code or refresh_token."}
	}
	if err != nil {
		return fail(r, err)
	}

	return unstored(web.JSON(tokens))
}

// Revoke disconnects the app that owns the token (RFC 7009).
func Revoke(r *web.Request) *web.Response {
	form, client, err := authenticated(r)
	if err == nil {
		err = oauth.Revoke(r, client, form.Get("token"))
	}
	if err != nil {
		return fail(r, err)
	}

	return unstored(web.Text(""))
}

// authenticated reads the form as sent, without the framework's trimming, and the app that sent it.
func authenticated(r *web.Request) (url.Values, oauth.Client, error) {
	if err := r.ParseForm(); err != nil {
		return nil, oauth.Client{}, &oauth.Error{Code: "invalid_request", Description: "The form is malformed."}
	}
	form := r.PostForm
	if name := repeated(form); name != "" {
		return nil, oauth.Client{}, &oauth.Error{Code: "invalid_request", Description: "A parameter was sent twice."}
	}

	id, secret := form.Get("client_id"), form.Get("client_secret")
	if user, password, ok := r.BasicAuth(); ok {
		basicID, idErr := url.QueryUnescape(user)
		basicSecret, secretErr := url.QueryUnescape(password)
		if idErr != nil || secretErr != nil || secret != "" || id != "" && id != basicID {
			return nil, oauth.Client{}, &oauth.Error{Code: "invalid_request", Description: "Send the client credentials once."}
		}
		id, secret = basicID, basicSecret
	}
	client, err := oauth.Authenticate(r, id, secret)

	return form, client, err
}

// repeated returns a parameter that was sent more than once, which OAuth
// forbids. Only resource may repeat.
func repeated(values url.Values) string {
	for name, sent := range values {
		if len(sent) > 1 && name != "resource" {
			return name
		}
	}

	return ""
}

// resourceMatches accepts tokens for /mcp only. Naming no resource means the only one there is.
func resourceMatches(ctx context.Context, wanted []string) bool {
	for _, uri := range wanted {
		parsed, err := url.Parse(uri)
		if err != nil {
			return false
		}
		parsed.Scheme, parsed.Host = strings.ToLower(parsed.Scheme), strings.ToLower(parsed.Host)
		if strings.TrimSuffix(parsed.String(), "/") != resource(ctx) {
			return false
		}
	}

	return true
}

func fail(r *web.Request, err error) *web.Response {
	refused, ok := errors.AsType[*oauth.Error](err)
	if !ok {
		return web.Fail(err)
	}
	res := unstored(web.JSON(refused).WithStatus(http.StatusBadRequest))
	if refused.Code == "invalid_client" {
		res.Status = http.StatusUnauthorized
		if r.Header.Get("Authorization") != "" {
			res.Header.Set("WWW-Authenticate", "Basic")
		}
	}

	return res
}

func unstored(res *web.Response) *web.Response {
	return res.WithHeader("Cache-Control", "no-store")
}
