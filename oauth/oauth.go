// Package oauth lets the owner connect apps to /mcp by signing in, as the MCP
// authorization specification describes. An app's access tokens are the
// framework's own tokens, so /mcp checks them like any other.
package oauth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"slices"
	"strings"
	"time"
)

const (
	ScopeRead = "health:read"
	ScopeSync = "health:sync"

	// Marker is a scope that every token issued here carries, so other routes can refuse it.
	Marker = "oauth"

	// AccessLifetime is how long one access token works.
	AccessLifetime = time.Hour
	codeLifetime   = 2 * time.Minute
	// maxIdle ends a connection that has not asked for a new token for this long.
	maxIdle = 30 * 24 * time.Hour
)

// Scopes are the ones an app can ask for. Replacing the linked Huawei account is
// left to the phone app.
var Scopes = []string{ScopeRead, ScopeSync}

// Error is an OAuth error response.
type Error struct {
	Code        string `json:"error"`
	Description string `json:"error_description,omitempty"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Description }

// Service connects apps. Documents fetches client metadata documents.
type Service struct {
	Documents http.RoundTripper
}

// WantsSync says whether an authorization request's scope asks to fetch new data.
// Other scopes are ignored, and the token response names what was granted.
func WantsSync(scope string) bool {
	return slices.Contains(strings.Fields(scope), ScopeSync)
}

// ValidChallenge says whether challenge can be a PKCE S256 one.
func ValidChallenge(challenge string) bool {
	digest, err := base64.RawURLEncoding.Strict().DecodeString(challenge)

	return err == nil && len(digest) == sha256.Size
}

func challengeOf(verifier string) string {
	digest := sha256.Sum256([]byte(verifier))

	return base64.RawURLEncoding.EncodeToString(digest[:])
}

// newSecret returns a random value with its hash, the only part to store.
func newSecret() (secret, hashed string) {
	secret = rand.Text() + rand.Text()

	return secret, hash(secret)
}

// hash needs no salt or slowness, since it is only used on long random values.
func hash(secret string) string {
	digest := sha256.Sum256([]byte(secret))

	return hex.EncodeToString(digest[:])
}
