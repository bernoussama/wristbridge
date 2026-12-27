package oauth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"go.laravel.com/date"
	"go.laravel.com/db"
)

const (
	maxName         = 80
	maxRedirectURIs = 10
	maxURILength    = 2048

	// Anyone can register an app, so ones the owner never allowed are few and short-lived.
	maxUnusedClients = 100
	unusedLifetime   = 24 * time.Hour
	// A disconnected app may come back with the ID it already has.
	formerLifetime = 90 * 24 * time.Hour
)

// Client is an app that can ask the owner for access. Nobody checked its name.
type Client struct {
	ID           string `db:"client_id"`
	Name         string
	RedirectURIs db.JSON[[]string] `db:"redirect_uris"`
	SecretHash   *string
	CreatedAt    time.Time
	UsedAt       *time.Time
}

// Registration is the client metadata of RFC 7591 that matters here.
type Registration struct {
	Name          string   `json:"client_name"`
	RedirectURIs  []string `json:"redirect_uris"`
	AuthMethod    string   `json:"token_endpoint_auth_method"`
	GrantTypes    []string `json:"grant_types"`
	ResponseTypes []string `json:"response_types"`
}

func (r *Registration) validate() error {
	if len(r.RedirectURIs) == 0 || len(r.RedirectURIs) > maxRedirectURIs {
		return &Error{"invalid_redirect_uri", "Send between 1 and 10 redirect_uris."}
	}
	for _, uri := range r.RedirectURIs {
		if _, ok := parseRedirect(uri); !ok {
			return &Error{"invalid_redirect_uri", "Each redirect URI must use https, or http on localhost, and have no fragment."}
		}
	}
	if len(r.GrantTypes) > 0 && !slices.Contains(r.GrantTypes, "authorization_code") ||
		len(r.ResponseTypes) > 0 && !slices.Contains(r.ResponseTypes, "code") {
		return &Error{"invalid_client_metadata", "Only the authorization code flow is supported."}
	}
	r.Name = displayName(r.Name)

	return nil
}

// Register stores a new app and returns its secret, if it asked for one.
func Register(ctx context.Context, r *Registration) (client Client, secret string, err error) {
	if err := r.validate(); err != nil {
		return Client{}, "", err
	}
	client = Client{ID: rand.Text(), Name: r.Name, RedirectURIs: db.NewJSON(r.RedirectURIs), CreatedAt: date.Now(ctx)}
	switch r.AuthMethod {
	case "none":
	case "", "client_secret_basic", "client_secret_post":
		var hashed string
		secret, hashed = newSecret()
		client.SecretHash = &hashed
	default:
		return Client{}, "", &Error{"invalid_client_metadata", "Use none, client_secret_basic or client_secret_post as token_endpoint_auth_method."}
	}

	return client, secret, save(ctx, client)
}

func save(ctx context.Context, client Client) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		if err := db.Table("oauth_clients").Insert(ctx, client.row()); err != nil {
			return err
		}
		_, err := db.Exec(ctx, `delete from oauth_clients where used_at is null and client_id not in
			(select client_id from oauth_clients where used_at is null order by created_at desc, rowid desc limit ?)`, maxUnusedClients)

		return err
	})
}

func (c Client) row() db.Values {
	return db.Values{
		"client_id": c.ID, "name": c.Name, "redirect_uris": c.RedirectURIs,
		"secret_hash": c.SecretHash, "created_at": c.CreatedAt, "used_at": c.UsedAt,
	}
}

// Client returns the app with this ID, or an *Error. An ID that is a URL names a
// document with the app's current details.
func (s Service) Client(ctx context.Context, id string) (Client, error) {
	if strings.HasPrefix(id, "https://") {
		return s.fromDocument(ctx, id)
	}

	return storedClient(ctx, id)
}

func storedClient(ctx context.Context, id string) (Client, error) {
	client, err := db.SelectOne[Client](ctx, "select * from oauth_clients where client_id = ?", id)
	if db.IsNotFound(err) {
		return Client{}, &Error{"invalid_client", "This app is not registered here."}
	}

	return client, err
}

// Authenticate returns the app that calls the token endpoint. An app without a
// secret is only identified; PKCE and rotation protect its codes and tokens.
func Authenticate(ctx context.Context, id, secret string) (Client, error) {
	client, err := storedClient(ctx, id)
	if err != nil {
		return Client{}, err
	}
	if client.SecretHash != nil && subtle.ConstantTimeCompare([]byte(hash(secret)), []byte(*client.SecretHash)) != 1 {
		return Client{}, &Error{"invalid_client", "The client secret is wrong."}
	}

	return client, nil
}

// Allows says whether uri is exactly one the app registered. A local app picks
// its port when it starts, so the port of a loopback address may differ.
func (c Client) Allows(uri string) bool {
	if slices.Contains(c.RedirectURIs.V, uri) {
		return true
	}
	target, ok := parseRedirect(uri)
	if !ok || !isLoopback(target) {
		return false
	}

	return slices.ContainsFunc(c.RedirectURIs.V, func(registered string) bool {
		known, ok := parseRedirect(registered)

		return ok && isLoopback(known) && known.Hostname() == target.Hostname() &&
			known.EscapedPath() == target.EscapedPath() && known.RawQuery == target.RawQuery
	})
}

// Only plain characters, so a browser reads the same host as this server.
var redirectPattern = regexp.MustCompile(`^https?://([A-Za-z0-9.-]+|\[::1\])(:[0-9]{1,5})?([/?][!$-;=?-Z_a-z~]*)?$`)

func parseRedirect(uri string) (*url.URL, bool) {
	if len(uri) > maxURILength || !redirectPattern.MatchString(uri) {
		return nil, false
	}
	parsed, err := url.Parse(uri)

	return parsed, err == nil && (parsed.Scheme == "https" || isLoopback(parsed))
}

func isLoopback(u *url.URL) bool {
	return u.Scheme == "http" && slices.Contains([]string{"localhost", "127.0.0.1", "::1"}, u.Hostname())
}

// displayName drops characters that could hide or reorder text around the name.
func displayName(name string) string {
	name = strings.Map(func(r rune) rune {
		if !unicode.IsGraphic(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}

		return r
	}, name)
	name = strings.Join(strings.Fields(name), " ")
	if runes := []rune(name); len(runes) > maxName {
		name = string(runes[:maxName]) + "…"
	}
	if name == "" {
		return "Unnamed app"
	}

	return name
}
