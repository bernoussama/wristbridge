package feature

import (
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"testing"
	"time"

	"app/handlers/pages"
	"app/services"
	"app/tests"
)

// A fresh server is set up in the browser: the link, a password, a token.
func TestSetUpInTheBrowser(t *testing.T) {
	client := tests.New(t)

	// Until the setup link is used, nobody gets in.
	client.Get("/huawei").AssertForbidden()
	client.Get("/setup?code=guess").AssertForbidden()
	client.Post("/password", url.Values{"password": {password}, "again": {password}}).AssertForbidden()

	link, err := url.Parse(pages.SetupLink(client.Context()))
	if err != nil {
		t.Fatal(err)
	}
	client.Get(link.RequestURI()).AssertRedirect("/huawei")
	client.Get("/huawei").AssertOK().AssertSee("Open Huawei sign-in")
	client.Post("/huawei", url.Values{"region": {"dra"}, "address": {"https://example.com/"}}).
		AssertUnprocessable().AssertSee("no sign-in code")
	// Tokens wait for the password.
	client.Post("/tokens", url.Values{"name": {"early"}}).AssertRedirect("/login")

	client.Post("/password", url.Values{"password": {password}, "again": {password}}).AssertRedirect("/")
	page := client.Post("/tokens", url.Values{"name": {"laptop"}}).AssertOK().Body
	token := regexp.MustCompile(`hh_[A-Za-z0-9_|]+`).FindString(page)
	if token == "" {
		t.Fatal("the new token isn't on the page")
	}
	if again := client.Get("/").AssertOK().AssertSee("laptop").Body; strings.Contains(again, token) {
		t.Error("the token is shown a second time")
	}

	agent := client.WithToken(token)
	rpc(t, agent, "tools/list", map[string]any{})

	id := regexp.MustCompile(`name="id" value="(\d+)"`).FindStringSubmatch(client.Get("/").Body)[1]
	client.Post("/tokens/revoke", url.Values{"id": {id}}).AssertRedirect("/")
	agent.PostJSON("/mcp", map[string]any{}).AssertUnauthorized()

	// Signed out, the setup link no longer opens anything.
	client.Post("/logout", url.Values{}).AssertRedirect("/login")
	client.Get("/").AssertRedirect("/login")
	client.Get(link.RequestURI()).AssertRedirect("/login")
	client.Post("/login", url.Values{"password": {"not the password"}}).AssertUnprocessable()
	client.Post("/login", url.Values{"password": {password}}).AssertRedirect("/")
}

// huaweiSignIn accepts one code and then behaves like a cloud with a little history.
type huaweiSignIn struct{ history }

func (h *huaweiSignIn) RoundTrip(r *http.Request) (*http.Response, error) {
	if path.Base(r.URL.Path) == "obtain" {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(
			`{"resultCode": 0, "accessToken": "a", "refreshToken": "r"}`))}, nil
	}

	return h.history.RoundTrip(r)
}

func TestPastingTheAddressConnectsHuaweiAndSyncs(t *testing.T) {
	client := tests.New(t)
	service := &services.From(client.Context()).Health
	service.Transport, service.RequestDelay = &huaweiSignIn{history{now: time.Now()}}, 0
	link, err := url.Parse(pages.SetupLink(client.Context()))
	if err != nil {
		t.Fatal(err)
	}
	client.Get(link.RequestURI()).AssertRedirect("/huawei")

	client.WithoutRedirects().Post("/huawei", url.Values{"region": {"dra"}, "address": {"hms://redirect_url?code=abc&state=s"}}).
		AssertStatus(http.StatusFound)

	client.Get("/huawei").AssertOK().AssertSee("Connected. Synced").AssertSee("Continue to password")
}
