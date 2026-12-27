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
	"app/models"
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
	client.Get("/huawei").AssertOK().AssertSee("Sign in with Huawei").AssertDontSee("Address of that page").AssertDontSee("Region of your")
	client.Get("/oauth2/v3/authorize").AssertNotFound()
	// Tokens wait for the password.
	client.Post("/tokens", url.Values{"app": {"claude"}}).AssertRedirect("/login")

	client.Post("/password", url.Values{"password": {password}, "again": {password}}).AssertRedirect("/agent")
	page := client.Post("/tokens", url.Values{"app": {"other"}, "name": {"laptop"}}).AssertOK().Body
	token := regexp.MustCompile(`hh_[A-Za-z0-9_|]+`).FindString(page)
	wait := regexp.MustCompile(`data-wait="([^"]+)"`).FindStringSubmatch(page)
	if token == "" || wait == nil {
		t.Fatal("the new token or the wait for it isn't on the page")
	}
	home := client.Get("/").AssertOK().AssertSee("laptop").AssertSee("asked anything yet").Body
	if strings.Contains(home, token) {
		t.Error("the token is shown a second time")
	}

	client.Get(wait[1]).AssertOK().AssertSee(`"app":""`)
	agent := client.WithToken(token)
	rpc(t, agent, "tools/list", map[string]any{})
	client.Get(wait[1]).AssertOK().AssertSee(`"app":"laptop"`)
	client.Get("/").AssertSee("Asked just now")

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

// huaweiLogin is Huawei's sign-in pages, ending on the hms:// redirect.
type huaweiLogin struct{ state string }

func (h *huaweiLogin) RoundTrip(r *http.Request) (*http.Response, error) {
	if state := r.URL.Query().Get("state"); state != "" {
		h.state = state
	}
	body, kind := "HUAWEI ID login", "text/html; charset=utf-8"
	if strings.Contains(r.URL.Path, "/ajax/login") {
		body, kind = `{"callbackURL":"hms://redirect_url?code=abc&state=`+h.state+`"}`, "application/json"
	}

	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {kind}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestSigningInThroughTheRelayConnectsHuaweiAndSyncs(t *testing.T) {
	client := tests.New(t)
	service := &services.From(client.Context()).Health
	service.Transport, service.LoginTransport, service.RequestDelay = &huaweiSignIn{history{now: time.Now()}}, &huaweiLogin{}, 0
	link, err := url.Parse(pages.SetupLink(client.Context()))
	if err != nil {
		t.Fatal(err)
	}
	client.Get(link.RequestURI()).AssertRedirect("/huawei")

	client.Get("/huawei/sign-in").AssertOK().AssertSee("HUAWEI ID login")
	client.PostBody("/oauth2/ajax/login", "application/json", []byte(`{}`)).AssertOK().AssertSee("/huawei/caught").AssertDontSee("code=abc")
	client.WithoutRedirects().Get("/huawei/caught").AssertStatus(http.StatusFound)

	client.Get("/huawei").AssertOK().AssertSee("Huawei is connected").AssertSee(" on ").AssertSee("Continue")
}

func TestTheHomePageWarnsBeforeTheHuaweiSignInEnds(t *testing.T) {
	client := syncedBefore(t, &history{now: time.Now()}) // Its sign-in has a day left.
	if err := models.SetOwnerPassword(client.Context(), password); err != nil {
		t.Fatal(err)
	}
	client.Post("/login", url.Values{"password": {password}}).AssertRedirect("/")

	client.Get("/").AssertOK().AssertSee("The Huawei sign-in ends on")
}

func TestTheFaviconIsServedAndLinkedOnEveryPage(t *testing.T) {
	client := tests.New(t)

	svg := client.Get("/favicon.svg").AssertOK()
	svg.AssertHeaderContains("Content-Type", "image/svg+xml")
	svg.AssertSee("#f97316")
	svg.AssertSee(`d="M11 19h4l3-5 3 8 2-3h3"`)
	svg.AssertSee("prefers-color-scheme: dark")

	ico := client.Get("/favicon.ico").AssertOK()
	ico.AssertHeaderContains("Content-Type", "image/x-icon")
	if !strings.HasPrefix(ico.Body, "\x00\x00\x01\x00") {
		t.Fatal("favicon.ico is not an ICO file")
	}

	login := client.Get("/login").AssertOK()
	login.AssertSee(`href="/favicon.svg"`)
	login.AssertSee(`href="/favicon.ico"`)
	login.AssertSee(`class="logo"`)
	login.AssertSee(`d="M11 19h4l3-5 3 8 2-3h3"`)
	if !strings.Contains(login.Header.Get("Content-Security-Policy"), "img-src 'self'") {
		t.Fatal("the page CSP would block the favicon")
	}

	oauth := client.Get("/oauth/authorize").AssertStatus(http.StatusBadRequest)
	oauth.AssertSee(`href="/favicon.svg"`)
	oauth.AssertSee(`class="logo"`)
}
