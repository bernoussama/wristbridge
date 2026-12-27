package huawei

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// AuthorizeURL is the HUAWEI ID page that ends at RedirectURI with a code and
// the given state. It leaves out prompt=consent, because the Allow button of
// Huawei's web page is broken and existing Huawei Health accounts don't need it.
func AuthorizeURL(state string) string {
	return authorizeURL + "?" + url.Values{
		"access_type":            {"offline"},
		"response_type":          {"code"},
		"client_id":              {hmsAppID},
		"redirect_uri":           {RedirectURI},
		"state":                  {state},
		"nonce":                  {NewState()},
		"uuid":                   {NewState()},
		"display":                {"touch"},
		"include_granted_scopes": {"true"},
		"cVersion":               {hmsVersion},
		"lang":                   {"en"},
		"scope":                  {strings.Join(signInScopes, " ")},
	}.Encode()
}

// NewState returns a value that nobody can guess.
func NewState() string {
	id := make([]byte, 16)
	_, _ = rand.Read(id) // It never fails.

	return hex.EncodeToString(id)
}

// Check says whether there is a Huawei region by this name.
func (r Region) Check() error {
	if _, ok := regions[r]; !ok {
		return fmt.Errorf("unknown region %q; use dra, dre, drru or cn", r)
	}

	return nil
}

// ExchangeCode turns a one-time authorization code into a signed-in account.
// region is where to sign in, normally HomeRegion.
func ExchangeCode(ctx context.Context, code string, region Region, transport http.RoundTripper) (Tokens, error) {
	if err := region.Check(); err != nil {
		return Tokens{}, err
	}
	c := NewClient(Tokens{Region: region}, nil, transport, 0)
	host := regions[region].session

	answer, err := c.send(ctx, host, obtainPath, Record{"authorizationCode": code, "appId": hmsAppID}, http.Header{})
	if err != nil {
		return Tokens{}, err
	}
	if err := check(obtainPath, answer); err != nil {
		return Tokens{}, err
	}
	if err := c.tokens.apply(answer); err != nil {
		return Tokens{}, err
	}
	if c.tokens.RefreshToken == "" {
		return Tokens{}, fmt.Errorf("%w: the sign-in response has no refresh token", ErrAuth)
	}

	// The tokens already work, so a failed lookup only loses the account's site
	// and leaves the data in the home region.
	header := http.Header{}
	if c.tokens.UID != "" {
		header.Set("x-huid", c.tokens.UID)
	}
	answer, err = c.send(ctx, host, queryPath, Record{"accessToken": c.tokens.AccessToken, "appId": hmsAppID}, header)
	if err == nil && check(queryPath, answer) == nil {
		c.tokens.applyAccount(answer)
	}
	c.tokens.DataRegion = c.tokens.dataRegion()

	return c.tokens, nil
}

// apply stores the tokens of a sign-in or refresh response.
func (t *Tokens) apply(answer Record) error {
	access, _ := answer["accessToken"].(string)
	if access == "" {
		return fmt.Errorf("%w: the response has no access token", ErrAuth)
	}
	t.AccessToken = access
	t.ExpiresAt = float64(time.Now().Add(30 * time.Minute).Unix())
	if ms, _ := toFloat(answer["accessTokenExpireTime"]); ms > 0 {
		t.ExpiresAt = ms / 1000
	}
	// Huawei often returns the same refresh token, whose 180 days keep running.
	if fresh, _ := answer["refreshToken"].(string); fresh != "" && fresh != t.RefreshToken {
		t.RefreshToken = fresh
		t.RefreshExpiresAt = float64(time.Now().Add(refreshTokenTTL).Unix())
	}
	t.applyAccount(answer)

	return nil
}

func (t *Tokens) applyAccount(answer Record) {
	if uid := textPtr(answer["uid"]); uid != nil && *uid != "" {
		t.UID = *uid
	}
	if answer["siteId"] != nil {
		t.SiteID = answer["siteId"]
	}
	if code := textPtr(answer["nationalCode"]); code != nil && *code != "" {
		t.NationalCode = *code
	}
	if code := textPtr(answer["srvNationalCode"]); code != nil && *code != "" {
		t.SrvNationalCode = *code
	}
}

// RefreshExpired says whether the account has to be signed in to again.
func (t Tokens) RefreshExpired(now time.Time) bool {
	return t.RefreshExpiresAt > 0 && now.After(epoch(t.RefreshExpiresAt))
}
