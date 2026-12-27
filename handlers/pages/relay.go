package pages

import (
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"

	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/web"

	"app/health"
	"app/huawei"
	"app/services"
)

const (
	signInKey  = "huawei_signin"
	stateKey   = "huawei_state"
	regionKey  = "huawei_region"
	hostKey    = "huawei_host"
	hitsKey    = "huawei_hits"
	codeKey    = "huawei_code"
	problemKey = "huawei_problem"
)

// StartHuawei opens Huawei's sign-in through this server.
func StartHuawei(r *web.Request) *web.Response {
	region := huawei.Region(r.URL.Query().Get("region"))
	if region == "" {
		region = huawei.HomeRegion
	}
	if region.Check() != nil {
		return failHuawei(r, "Choose a region from the list.")
	}
	state := huawei.NewState()
	r.Session().Put(signInKey, true)
	r.Session().Put(stateKey, state)
	r.Session().Put(regionKey, string(region))
	r.Session().Put(hostKey, "oauth-login.cloud.huawei.com")
	r.Session().Put(hitsKey, 0)
	r.Session().Forget(codeKey)

	relay := huawei.SignIn{Origin: r.Root()}

	return web.Redirect(relay.Local(huawei.AuthorizeURL(state)))
}

// RelayHuawei shows Huawei's own sign-in pages and keeps the code when it arrives.
func RelayHuawei(r *web.Request) *web.Response {
	if !r.Session().ValueOr(signInKey, false) || refuseOwnerOrSetup(r) != nil {
		return web.Abort(http.StatusNotFound)
	}
	relay := huawei.SignIn{
		Origin:    r.Root(),
		Host:      r.Session().ValueOr(hostKey, "oauth-login.cloud.huawei.com"),
		Hits:      sessionInt(r, hitsKey),
		Secure:    r.IsSecure(),
		Transport: services.From(r).Health.LoginTransport,
	}
	rec := httptest.NewRecorder()
	relay.Serve(rec, r.Request, []string{config.From(r).Session.Cookie, "XSRF-TOKEN"})
	r.Session().Put(hostKey, relay.Host)
	r.Session().Put(hitsKey, relay.Hits)
	if relay.Code != "" {
		r.Session().Put(codeKey, relay.Code)
		if relay.State != "" {
			r.Session().Put("huawei_got_state", relay.State)
		}
	}
	if relay.Left {
		return failHuawei(r, "Huawei opened the account page instead of finishing the Health sign-in. Sign in again.")
	}

	return relayReply(rec)
}

// FinishHuawei exchanges the caught code, links the account and starts a sync.
func FinishHuawei(r *web.Request) *web.Response {
	code, _ := r.Session().Pull[string](codeKey)
	gotState, _ := r.Session().Pull[string]("huawei_got_state")
	wantState := r.Session().ValueOr(stateKey, "")
	region := huawei.Region(r.Session().ValueOr(regionKey, string(huawei.HomeRegion)))
	r.Session().Forget(signInKey, stateKey, hostKey, hitsKey)
	if code == "" {
		return failHuawei(r, "Huawei finished without giving a sign-in code. Sign in again.")
	}
	if gotState != "" && wantState != "" && gotState != wantState {
		return failHuawei(r, "That sign-in didn't match this page. Sign in again.")
	}
	tokens, err := huawei.ExchangeCode(r, code, region, services.From(r).Health.Transport)
	if err != nil {
		slog.WarnContext(r, "huawei sign-in refused", "error", err)

		return failHuawei(r, "Huawei didn't accept that sign-in. A sign-in works once and only for a few minutes. If it keeps failing, try another region.")
	}
	since := date.Now(r).Unix()
	err = health.LinkAccount(r, tokens)
	if errors.Is(err, health.ErrBusy) {
		return failHuawei(r, "A sync is still running. Wait a minute, then sign in again.")
	}
	if err != nil {
		return web.Fail(err)
	}

	return syncAndShow(r, since)
}

func failHuawei(r *web.Request, problem string) *web.Response {
	r.Session().Forget(signInKey, codeKey)
	r.Session().Flash(problemKey, problem)

	return web.Redirect("/huawei")
}

func sessionInt(r *web.Request, key string) int {
	switch n := r.Session().Get(key).(type) {
	case int:
		return n
	case float64:
		return int(n)
	default:
		return 0
	}
}

func relayReply(rec *httptest.ResponseRecorder) *web.Response {
	res := web.Text("")
	res.Status = rec.Code
	if res.Status == 0 {
		res.Status = http.StatusOK
	}
	res.Header = rec.Header().Clone()
	res.Body = rec.Body.Bytes()

	return res
}
