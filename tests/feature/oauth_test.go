package feature

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"app/bootstrap"
	"app/models"
	"app/oauth"
	"app/services"
	"app/tests"
)

const (
	password = "a long test password"
	callback = "https://app.example/callback"
	verifier = "a-verifier-that-is-at-least-43-characters-long-123"
)

type tokens struct {
	Error        string
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	Scope        string
	ExpiresIn    int `json:"expires_in"`
}

func setPassword(t *testing.T, client *laraveltest.Client) {
	t.Helper()
	if err := models.SetOwnerPassword(client.Context(), password); err != nil {
		t.Fatal(err)
	}
}

func register(client *laraveltest.Client, fields map[string]any) (id, secret string) {
	body := map[string]any{"client_name": "Test app", "redirect_uris": []string{callback}, "token_endpoint_auth_method": "none"}
	for name, value := range fields {
		body[name] = value
	}
	out := client.PostJSON("/oauth/register", body).AssertCreated().JSON[struct {
		ID     string `json:"client_id"`
		Secret string `json:"client_secret"`
	}]()

	return out.ID, out.Secret
}

// question is a valid authorization request, with changes. An empty value removes a parameter.
func question(id string, changes map[string]string) string {
	digest := sha256.Sum256([]byte(verifier))
	query := url.Values{
		"response_type": {"code"}, "client_id": {id}, "redirect_uri": {callback}, "state": {"a state&more"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(digest[:])}, "code_challenge_method": {"S256"},
		"scope": {"health:read"}, "resource": {"http://localhost:8000/mcp"},
	}
	for name, value := range changes {
		query.Set(name, value)
		if value == "" {
			query.Del(name)
		}
	}

	return "/oauth/authorize?" + query.Encode()
}

func allow(client *laraveltest.Client, path string, more url.Values) (code string) {
	form := url.Values{"decision": {"allow"}, "password": {password}}
	for name, values := range more {
		form[name] = values
	}
	returned := returnURL(client.Post(path, form).AssertOK().Header.Get("Refresh"))

	return returned.Query().Get("code")
}

func returnURL(refresh string) *url.URL {
	target, _ := strings.CutPrefix(refresh, "0;url=")
	parsed, err := url.Parse(target)
	if err != nil {
		panic(err)
	}

	return parsed
}

func redeem(client *laraveltest.Client, id, code string, changes map[string]string) (int, tokens) {
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {id}, "code": {code}, "redirect_uri": {callback}, "code_verifier": {verifier}}
	for name, value := range changes {
		form.Set(name, value)
	}

	return exchange(client, form)
}

func refresh(client *laraveltest.Client, id, token string) (int, tokens) {
	return exchange(client, url.Values{"grant_type": {"refresh_token"}, "client_id": {id}, "refresh_token": {token}})
}

func exchange(client *laraveltest.Client, form url.Values) (int, tokens) {
	response := client.Post("/oauth/token", form)
	var out tokens
	if err := json.Unmarshal([]byte(response.Body), &out); err != nil {
		panic(err)
	}

	return response.Status, out
}

func connected(t *testing.T, client *laraveltest.Client) (id string, first tokens) {
	t.Helper()
	setPassword(t, client)
	id, _ = register(client, nil)
	status, first := redeem(client, id, allow(client, question(id, nil), nil), nil)
	if status != http.StatusOK {
		t.Fatalf("the code was refused: %d %s", status, first.Error)
	}

	return id, first
}

func wantRefused(t *testing.T, what string, status int, got tokens, code string) {
	t.Helper()
	if status < 400 || got.Error != code || got.AccessToken != "" {
		t.Errorf("%s: got %d %q, want the error %q", what, status, got.Error, code)
	}
}

func works(client *laraveltest.Client, token string) bool {
	return client.WithToken(token).PostJSON("/mcp", map[string]any{}).Status != http.StatusUnauthorized
}

func TestOAuthConnectsAnAppToMCPOnly(t *testing.T) {
	client := tests.New(t)
	setPassword(t, client)

	client.PostJSON("/mcp", map[string]any{}).AssertUnauthorized().
		AssertHeader("WWW-Authenticate", `Bearer scope="health:read", resource_metadata="http://localhost:8000/.well-known/oauth-protected-resource/mcp"`)
	client.Get("/.well-known/oauth-protected-resource/mcp").AssertOK().
		AssertJSON(map[string]any{"resource": "http://localhost:8000/mcp", "authorization_servers": []string{"http://localhost:8000"}})
	client.Get("/.well-known/oauth-authorization-server").AssertOK().
		AssertJSON(map[string]any{"issuer": "http://localhost:8000", "code_challenge_methods_supported": []string{"S256"}})

	id, _ := register(client, nil)
	client.Get(question(id, nil)).AssertOK().AssertSee("Test app").AssertSee("app.example").AssertDontSeeHTML(`name="sync"`).
		AssertHeader("X-Frame-Options", "DENY").AssertHeaderContains("Cache-Control", "no-store").AssertHeaderContains("Content-Security-Policy", "frame-ancestors 'none'").AssertHeaderMissing("Set-Cookie")

	answer := client.Post(question(id, nil), url.Values{"decision": {"allow"}, "password": {password}}).AssertOK()
	returned := returnURL(answer.Header.Get("Refresh"))
	if returned.Host != "app.example" || returned.Path != "/callback" || returned.Query().Get("state") != "a state&more" || returned.Query().Get("iss") != "http://localhost:8000" {
		t.Errorf("returned to %s", returned)
	}
	status, got := redeem(client, id, returned.Query().Get("code"), nil)
	if status != http.StatusOK || got.Scope != "health:read" || got.ExpiresIn != 3600 {
		t.Fatalf("got %d with scope %q for %d s", status, got.Scope, got.ExpiresIn)
	}

	app := client.WithToken(got.AccessToken)
	if names := rpc(t, app, "tools/list", map[string]any{}).Result.Tools; len(names) != 2 {
		t.Errorf("the app sees %v", names)
	}

	client.Travel(oauth.AccessLifetime + time.Second)
	if works(client, got.AccessToken) {
		t.Error("the access token outlives its hour")
	}
}

func TestOAuthGrantsSyncOnlyWhenAskedAndTicked(t *testing.T) {
	client := tests.New(t)
	setPassword(t, client)
	id, _ := register(client, nil)
	everything := map[string]string{"scope": "health:read health:sync health:link oauth *"}
	ticked := url.Values{"sync": {"yes"}}

	client.Get(question(id, everything)).AssertSeeHTML(`name="sync"`).AssertDontSeeHTML("checked")
	for _, test := range []struct {
		changes map[string]string
		form    url.Values
		want    string
	}{
		{nil, ticked, "health:read"},
		{everything, nil, "health:read"},
		{everything, ticked, "health:read health:sync"},
	} {
		if _, got := redeem(client, id, allow(client, question(id, test.changes), test.form), nil); got.Scope != test.want {
			t.Errorf("%v with %v grants %q, want %q", test.changes, test.form, got.Scope, test.want)
		}
	}
	client.AssertDatabaseCount("personal_access_tokens", 3)
	if granted, err := db.Select[string](client.Context(), "select scopes from personal_access_tokens where scopes like '%link%' or scopes like '%*%'"); err != nil || len(granted) > 0 {
		t.Errorf("granted %v, %v", granted, err)
	}
}

func TestOAuthNeverRedirectsForABadRequest(t *testing.T) {
	client := tests.New(t)
	setPassword(t, client)
	id, _ := register(client, nil)

	for name, changes := range map[string]map[string]string{
		"unknown app":            {"client_id": "nobody"},
		"other redirect URI":     {"redirect_uri": "https://evil.test/callback"},
		"no redirect URI":        {"redirect_uri": ""},
		"no PKCE":                {"code_challenge": ""},
		"plain PKCE":             {"code_challenge_method": "plain"},
		"short challenge":        {"code_challenge": "abc"},
		"token in the response":  {"response_type": "token"},
		"access to other server": {"resource": "https://other.example/mcp"},
	} {
		path := question(id, changes)
		t.Run(name, func(t *testing.T) {
			client.Get(path).AssertBadRequest().AssertHeaderMissing("Refresh").AssertHeaderMissing("Location")
			client.Post(path, url.Values{"decision": {"allow"}, "password": {password}}).
				AssertBadRequest().AssertHeaderMissing("Refresh").AssertHeaderMissing("Location")
		})
	}
	client.AssertDatabaseEmpty("oauth_grants")
}

func TestOAuthPageRefusesOtherSitesAndEscapesNames(t *testing.T) {
	client := tests.New(t)
	setPassword(t, client)
	id, _ := register(client, map[string]any{"client_name": `<script>alert(1)</script>`})

	client.Get(question(id, nil)).AssertDontSeeHTML("<script>").AssertSeeHTML("&lt;script&gt;")
	answer := url.Values{"decision": {"allow"}, "password": {password}}
	client.WithHeader("Sec-Fetch-Site", "cross-site").Post(question(id, nil), answer).AssertForbidden()
	client.WithHeader("Sec-Fetch-Site", "same-site").Post(question(id, nil), answer).AssertForbidden()
	older := client.WithHeader("Sec-Fetch-Site", "")
	older.Post(question(id, nil), answer).AssertForbidden()
	older.WithHeader("Origin", "https://evil.test").Post(question(id, nil), answer).AssertForbidden()
	older.WithHeader("Origin", "http://localhost:8000").Post(question(id, nil), answer).AssertOK()

	denied := returnURL(client.Post(question(id, nil), url.Values{"decision": {"deny"}}).AssertOK().Header.Get("Refresh")).Query()
	if denied.Get("error") != "access_denied" || denied.Has("code") || denied.Get("state") != "a state&more" {
		t.Errorf("a denial returns %v", denied)
	}
}

func TestOAuthStaysClosedWithoutAPassword(t *testing.T) {
	client := tests.New(t)
	if _, err := models.FindOrCreateOwner(client.Context()); err != nil {
		t.Fatal(err)
	}
	id, _ := register(client, nil)

	client.Get(question(id, nil)).AssertServiceUnavailable().AssertSee("set up yet")
	for _, guess := range []string{"", "!"} {
		client.Post(question(id, nil), url.Values{"decision": {"allow"}, "password": {guess}}).AssertServiceUnavailable()
	}
	client.AssertDatabaseEmpty("oauth_grants")
}

func TestOAuthLimitsPasswordGuessesPerVisitor(t *testing.T) {
	client := tests.New(t)
	setPassword(t, client)
	id, _ := register(client, nil)
	guesser := client.WithIP("203.0.113.7")
	guess := url.Values{"decision": {"allow"}, "password": {"wrong"}}

	right := url.Values{"decision": {"allow"}, "password": {password}}
	guesser.Post(question(id, nil), guess).AssertUnprocessable()
	guesser.Post(question(id, nil), right).AssertOK()

	for range 5 {
		guesser.Post(question(id, nil), guess).AssertUnprocessable().AssertSee("Wrong password.")
	}
	guesser.Post(question(id, nil), right).AssertTooManyRequests().AssertHeaderMissing("Refresh")
	client.WithIP("198.51.100.9").Post(question(id, nil), right).AssertOK()

	client.Travel(16 * time.Minute)
	guesser.Post(question(id, nil), right).AssertOK()
}

func TestOAuthCodesNeedTheirAppVerifierAndTime(t *testing.T) {
	client := tests.New(t)
	setPassword(t, client)
	id, _ := register(client, nil)
	other, _ := register(client, nil)
	code := allow(client, question(id, nil), nil)

	for name, changes := range map[string]map[string]string{
		"other app":          {"client_id": other},
		"other verifier":     {"code_verifier": verifier + "x"},
		"no verifier":        {"code_verifier": ""},
		"other redirect URI": {"redirect_uri": callback + "/x"},
	} {
		status, got := redeem(client, id, code, changes)
		wantRefused(t, name, status, got, "invalid_grant")
	}
	status, got := redeem(client, id, code, map[string]string{"resource": "https://other.example/mcp"})
	wantRefused(t, "other resource", status, got, "invalid_target")

	client.Travel(2 * time.Minute)
	status, got = redeem(client, id, code, nil)
	wantRefused(t, "expired code", status, got, "invalid_grant")
}

func TestOAuthReusedCodeEndsTheConnection(t *testing.T) {
	client := tests.New(t)
	setPassword(t, client)
	id, _ := register(client, nil)
	code := allow(client, question(id, nil), nil)
	_, first := redeem(client, id, code, nil)

	status, got := redeem(client, id, code, nil)
	wantRefused(t, "second use", status, got, "invalid_grant")
	if works(client, first.AccessToken) {
		t.Error("the first token still works")
	}
}

// The database is a file here, so the requests run on separate connections.
func TestOAuthRedeemsACodeOnceUnderConcurrency(t *testing.T) {
	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV": "testing", "CACHE_STORE": "memory", "HUAWEI_TZ": "UTC", "HUAWEI_SYNC_AFTER": "0", "OTEL_SDK_DISABLED": "true", "SESSION_DRIVER": "memory",
		"DATABASE_URL": "sqlite://" + filepath.Join(t.TempDir(), "test.sqlite"),
	}))
	client.Command("migrate").AssertSuccessful()
	setPassword(t, client)
	id, _ := register(client, nil)
	code := allow(client, question(id, nil), nil)

	var wait sync.WaitGroup
	statuses := make([]int, 12)
	for i := range statuses {
		wait.Go(func() { statuses[i], _ = redeem(client.NewBrowser(), id, code, nil) })
	}
	wait.Wait()
	redeemed := 0
	for _, status := range statuses {
		if status == http.StatusOK {
			redeemed++
		} else if status != http.StatusBadRequest {
			t.Errorf("a request got %d", status)
		}
	}
	if redeemed != 1 {
		t.Errorf("the code worked %d times", redeemed)
	}
}

func TestOAuthRefreshRotatesAndReuseEndsTheConnection(t *testing.T) {
	client := tests.New(t)
	id, first := connected(t, client)
	other, _ := register(client, nil)

	status, got := refresh(client, other, first.RefreshToken)
	wantRefused(t, "another app", status, got, "invalid_grant")

	status, second := refresh(client, id, first.RefreshToken)
	if status != http.StatusOK || second.RefreshToken == first.RefreshToken || second.Scope != first.Scope || !works(client, second.AccessToken) {
		t.Fatalf("the refresh gave %d with scope %q", status, second.Scope)
	}
	status, got = refresh(client, id, first.RefreshToken)
	wantRefused(t, "reuse", status, got, "invalid_grant")
	status, got = refresh(client, id, second.RefreshToken)
	wantRefused(t, "the newest token after reuse", status, got, "invalid_grant")
	if works(client, second.AccessToken) {
		t.Error("the access token survives reuse")
	}
}

func TestOAuthConnectionEndsAfterThirtyIdleDays(t *testing.T) {
	client := tests.New(t)
	id, last := connected(t, client)

	for range 2 {
		client.Travel(29 * 24 * time.Hour)
		client.Command("oauth:prune").AssertSuccessful()
		status, next := refresh(client, id, last.RefreshToken)
		if status != http.StatusOK {
			t.Fatalf("a connection in use ended: %d", status)
		}
		last = next
	}
	client.Travel(30 * 24 * time.Hour)
	status, got := refresh(client, id, last.RefreshToken)
	wantRefused(t, "idle", status, got, "invalid_grant")

	client.Command("oauth:prune").AssertSuccessful()
	client.AssertDatabaseEmpty("oauth_grants").AssertDatabaseEmpty("oauth_tokens").AssertDatabaseCount("oauth_clients", 1)
	client.Travel(61 * 24 * time.Hour)
	client.Command("oauth:prune").AssertSuccessful()
	client.AssertDatabaseEmpty("oauth_clients")
}

func TestOAuthRevocationEndsTheConnection(t *testing.T) {
	client := tests.New(t)
	id, first := connected(t, client)
	other, _ := register(client, nil)

	client.Post("/oauth/revoke", url.Values{"client_id": {other}, "token": {first.RefreshToken}}).AssertOK()
	if !works(client, first.AccessToken) {
		t.Fatal("another app revoked it")
	}
	client.Post("/oauth/revoke", url.Values{"client_id": {id}, "token": {first.AccessToken}}).AssertOK()
	status, got := refresh(client, id, first.RefreshToken)
	wantRefused(t, "revoked", status, got, "invalid_grant")
	if works(client, first.AccessToken) {
		t.Error("the access token survives revocation")
	}
}

func TestOAuthSecretClientsNeedTheirSecret(t *testing.T) {
	client := tests.New(t)
	setPassword(t, client)
	id, secret := register(client, map[string]any{"token_endpoint_auth_method": "client_secret_basic"})
	client.AssertDatabaseMissing("oauth_clients", db.Values{"secret_hash": secret})
	code := allow(client, question(id, nil), nil)

	status, got := redeem(client, id, code, nil)
	wantRefused(t, "no secret", status, got, "invalid_client")
	status, got = redeem(client, id, code, map[string]string{"client_secret": "wrong"})
	wantRefused(t, "wrong secret", status, got, "invalid_client")

	request := httptest.NewRequest(http.MethodPost, "/", nil)
	request.SetBasicAuth(id, secret)
	if status, _ := redeem(client.WithHeader("Authorization", request.Header.Get("Authorization")), id, code, nil); status != http.StatusOK {
		t.Errorf("the right secret got %d", status)
	}
}

func TestOAuthBoundsRegistrations(t *testing.T) {
	client := tests.New(t)
	_, _ = connected(t, client)

	client.PostJSON("/oauth/register", map[string]any{"redirect_uris": []string{"http://app.example/cb"}}).AssertBadRequest().AssertJSONPath("error", "invalid_redirect_uri")
	client.PostJSON("/oauth/register", map[string]any{"redirect_uris": []string{callback}, "client_name": strings.Repeat("a", 40<<10)}).AssertStatus(http.StatusRequestEntityTooLarge)

	for i := range 110 {
		visitor := client.WithIP(fmt.Sprintf("203.0.113.%d", i/10+1))
		register(visitor, nil)
	}
	client.AssertDatabaseCount("oauth_clients", 101)
	client.Travel(24 * time.Hour)
	client.Command("oauth:prune").AssertSuccessful()
	client.AssertDatabaseCount("oauth_clients", 1)

	spammer := client.WithIP("198.51.100.1")
	for range 20 {
		register(spammer, nil)
	}
	spammer.PostJSON("/oauth/register", map[string]any{"redirect_uris": []string{callback}}).AssertTooManyRequests()
}

// documents stands in for the web and serves one body for every address.
type documents string

func (d documents) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(d)))}, nil
}

func TestOAuthReadsClientMetadataDocuments(t *testing.T) {
	client := tests.New(t)
	setPassword(t, client)
	const id = "https://apps.example/client.json"
	service := &services.From(client.Context()).OAuth

	service.Documents = documents(`{"client_id":"https://other.example/client.json","client_name":"App","redirect_uris":["` + callback + `"]}`)
	client.Get(question(id, nil)).AssertBadRequest()

	service.Documents = documents(`{"client_id":"` + id + `","client_name":"App","redirect_uris":["` + callback + `"]}`)
	client.Get(question(id, nil)).AssertOK().AssertSee("apps.example")
	client.AssertDatabaseEmpty("oauth_clients")
	client.Get(question(id, map[string]string{"redirect_uri": "https://evil.test/cb"})).AssertBadRequest()
	if status, _ := redeem(client, id, allow(client, question(id, nil), nil), nil); status != http.StatusOK {
		t.Errorf("the code got %d", status)
	}
}

func TestAForgottenPasswordIsResetAndAppsAreDisconnected(t *testing.T) {
	client := tests.New(t)
	client.Command("oauth:password", laraveltest.Answer("New password", "short")).AssertExitCode(1)
	client.Command("oauth:password", laraveltest.Answer("New password", password), laraveltest.Answer("Repeat the password", "something else")).AssertExitCode(1)
	if owner, err := models.OwnerWithPassword(client.Context()); owner != nil || err != nil {
		t.Fatalf("a password was set: %v", err)
	}
	client.Command("oauth:password", laraveltest.Answer("New password", password), laraveltest.Answer("Repeat the password", password)).AssertSuccessful()

	connect := func() tokens {
		id, _ := register(client, nil)
		_, got := redeem(client, id, allow(client, question(id, nil), nil), nil)

		return got
	}
	first, second := connect(), connect()
	agent := withToken(t, client, "health:read")
	client.Post("/login", url.Values{"password": {password}}).AssertRedirect("/")
	page := client.Get("/").AssertSee("Connected apps").Body
	listed := regexp.MustCompile(`action="/apps/disconnect">.*?name="id" value="(\d+)"`).FindStringSubmatch(page)
	client.Post("/apps/disconnect", url.Values{"id": {listed[1]}}).AssertRedirect("/")
	if works(client, first.AccessToken) || !works(client, second.AccessToken) {
		t.Error("the wrong app was disconnected")
	}

	client.Command("oauth:password", laraveltest.Answer("New password", password+"!"), laraveltest.Answer("Repeat the password", password+"!"),
		laraveltest.Answer("Disconnect the apps that are connected now?", "yes")).AssertSuccessful()
	if works(client, second.AccessToken) {
		t.Error("the app is still connected")
	}
	rpc(t, agent, "tools/list", map[string]any{}) // A token the owner made by hand still works.
}
