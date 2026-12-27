// Package pages is what the owner sees in a browser: the setup, then the Huawei
// account, access tokens and connected apps.
package pages

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/web"

	"app/handlers/connect"
	"app/health"
	"app/huawei"
	"app/mcpserver"
	"app/models"
	"app/oauth"
	"app/services"
	"app/ui"
)

const tokenDays = 90

var regions = []option{
	{"dra", "Africa and Middle East (try this first)"},
	{"dre", "Europe"},
	{"drru", "Russia"},
	{"cn", "China"},
}

type option struct{ Value, Label string }

//go:embed pages.html
var source string

var templates = template.Must(template.New("pages").Parse(source))

// view is everything a page can show. Each page reads the fields it needs.
type view struct {
	CSS      template.CSS
	CSRF     string
	Title    string
	Problem  string
	Message  string
	SetupNow bool // No password yet, so the pages lead from one step to the next.

	Link      health.LinkStatus
	SignInURL string
	Regions   []option
	Region    string // The chosen one, kept when a sign-in fails.
	Syncing   bool
	SyncedAt  string
	SyncError string
	Days      []string // What has data.

	Address string
	Token   string
	Tokens  []row
	Apps    []row
}

// row is one token or connected app.
type row struct {
	ID            int64
	Name, Details string
}

func render(r *web.Request, status int, name string, v view) *web.Response {
	v.CSS, v.CSRF = ui.CSS, r.Session().Token()

	return ui.Render(status, templates, name, v)
}

// setupCode opens the pages before there is a password. It comes from the app's
// key, so it survives restarts and only someone who can see the server knows it.
func setupCode(ctx context.Context) string {
	mac := hmac.New(sha256.New, []byte(config.From(ctx).App.Key))
	mac.Write([]byte("setup"))

	return hex.EncodeToString(mac.Sum(nil))[:32]
}

// SetupLink is the address that starts the setup.
func SetupLink(ctx context.Context) string {
	return config.From(ctx).App.URL + "/setup?code=" + setupCode(ctx)
}

// AnnounceSetup prints the setup link while nobody has set a password.
func AnnounceSetup(ctx context.Context) error {
	owner, err := models.OwnerWithPassword(ctx)
	if err == nil && owner == nil {
		slog.InfoContext(ctx, "to set up Wristbridge, open this link in your browser", "link", SetupLink(ctx))
	}

	return err
}

// OwnerOrSetup lets in the signed-in owner, or the holder of the setup link
// while there is no password.
func OwnerOrSetup(r *web.Request, next web.Next) *web.Response {
	if auth.Check(r) {
		return next(r)
	}
	owner, err := models.OwnerWithPassword(r)
	if err != nil {
		return web.Fail(err)
	}
	if owner != nil {
		return web.Redirect("/login")
	}
	if !r.Session().ValueOr("setup", false) {
		return render(r, http.StatusForbidden, "message", view{Title: "Set up Wristbridge",
			Message: "Open the setup link that the server printed when it started."})
	}

	return next(r)
}

// Owner lets in only the signed-in owner.
func Owner(r *web.Request, next web.Next) *web.Response {
	if !auth.Check(r) {
		return web.Redirect("/login")
	}

	return next(r)
}

// Setup trades the setup link for a session, which keeps the code out of later addresses.
func Setup(r *web.Request) *web.Response {
	owner, err := models.OwnerWithPassword(r)
	if err != nil {
		return web.Fail(err)
	}
	if owner != nil {
		return web.Redirect("/login")
	}
	if !hmac.Equal([]byte(r.URL.Query().Get("code")), []byte(setupCode(r))) {
		return render(r, http.StatusForbidden, "message", view{Title: "Set up Wristbridge",
			Message: "This setup link is wrong. Use the one the server printed when it last started."})
	}
	r.Session().Regenerate()
	r.Session().Put("setup", true)

	return web.Redirect("/huawei")
}

func Login(r *web.Request) *web.Response {
	if auth.Check(r) {
		return web.Redirect("/")
	}

	return loginPage(r, http.StatusOK, "")
}

func loginPage(r *web.Request, status int, problem string) *web.Response {
	return render(r, status, "login", view{Title: "Sign in to Wristbridge", Problem: problem})
}

func SignIn(r *web.Request) *web.Response {
	owner, err := models.OwnerWithPassword(r)
	if err != nil {
		return web.Fail(err)
	}
	if owner == nil {
		return web.Redirect("/")
	}
	problem, status, err := connect.CheckPassword(r, *owner, r.FormValue("password"))
	if err != nil {
		return web.Fail(err)
	}
	if problem != "" {
		return loginPage(r, status, problem)
	}
	if err := auth.Login(r, owner, false); err != nil {
		return web.Fail(err)
	}

	return web.Redirect("/")
}

func Logout(r *web.Request) *web.Response {
	if err := auth.Logout(r); err != nil {
		return web.Fail(err)
	}

	return web.Redirect("/login")
}

// Huawei shows whether the account is connected and synced, and connects it.
func Huawei(r *web.Request) *web.Response { return huaweiPage(r, http.StatusOK, "") }

func huaweiPage(r *web.Request, status int, problem string) *web.Response {
	v := view{Title: "Connect Huawei", Problem: problem, SetupNow: !auth.Check(r),
		SignInURL: huawei.AuthorizeURL(huawei.NewState()), Regions: regions, Region: r.FormValue("region")}
	if err := fillHuawei(r, &v); err != nil {
		return web.Fail(err)
	}
	// After connecting, the page reloads until the sync it started has finished.
	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	if since > 0 && !v.Syncing && v.Link == health.Linked {
		run, err := services.From(r).Health.LastRun(r)
		if err != nil {
			return web.Fail(err)
		}
		// A sync that never appears, such as behind another one, isn't waited for long.
		v.Syncing = (run == nil || run.StartedAt.Unix() < since) && date.Now(r).Unix()-since < 30
	}
	res := render(r, status, "huawei", v)
	if v.Syncing && r.Method == http.MethodGet {
		res = res.WithHeader("Refresh", "3")
	}

	return res
}

func fillHuawei(r *web.Request, v *view) error {
	data := services.From(r).Health
	status, err := data.Status(r)
	if err != nil {
		return err
	}
	run, err := data.LastRun(r)
	if err != nil {
		return err
	}
	v.Link = status.Link
	if status.SyncedAt != nil {
		v.SyncedAt = status.SyncedAt.In(data.Zone).Format("2 January 15:04")
	}
	if run != nil {
		v.Syncing = run.Running
		if !run.Running && run.Status == "failed" {
			v.SyncError = run.Problem
			if v.SyncError == "" {
				v.SyncError = "Huawei refused the requests."
			}
		}
	}
	for _, kind := range []struct{ label, function string }{
		{"Sleep and heart", "healthStat"}, {"Activity", "sportsStat"}, {"Workouts", "motionPath"}, {"Weight", "healthData"},
	} {
		if dates, ok := status.Ranges[kind.function]; ok {
			v.Days = append(v.Days, kind.label+" from "+dates.From+" to "+dates.To)
		}
	}

	return nil
}

// Connect takes what was pasted after signing in, links the account and starts a sync.
func Connect(r *web.Request) *web.Response {
	refused := func(problem string) *web.Response { return huaweiPage(r, http.StatusUnprocessableEntity, problem) }
	region := huawei.Region(r.FormValue("region"))
	if region.Check() != nil {
		return refused("Choose a region from the list.")
	}
	code, err := huawei.CodeFrom(r.FormValue("address"))
	if err != nil {
		return refused("There is no sign-in code in that. Copy the whole address the sign-in ended on.")
	}
	tokens, err := huawei.ExchangeCode(r, code, region, services.From(r).Health.Transport)
	if err != nil {
		slog.WarnContext(r, "huawei sign-in refused", "error", err)

		return refused("Huawei didn't accept that. A sign-in works once and only for a few minutes, so open Huawei's page and sign in again. If it keeps failing, try another region.")
	}
	since := date.Now(r).Unix()
	err = health.LinkAccount(r, tokens)
	if errors.Is(err, health.ErrBusy) {
		return refused("A sync is still running. Wait a minute, then sign in again.")
	}
	if err != nil {
		return web.Fail(err)
	}

	return syncAndShow(r, since)
}

// Sync fetches new data now.
func Sync(r *web.Request) *web.Response { return syncAndShow(r, date.Now(r).Unix()) }

func syncAndShow(r *web.Request, since int64) *web.Response {
	data := services.From(r).Health
	r.Background(func(ctx context.Context) error {
		_, err := data.Sync(ctx, health.SyncOptions{})
		if errors.Is(err, health.ErrBusy) {
			return nil
		}

		return err
	})

	return web.Redirect("/huawei?since=" + strconv.FormatInt(since, 10))
}

func Password(r *web.Request) *web.Response { return passwordPage(r, http.StatusOK, "") }

func passwordPage(r *web.Request, status int, problem string) *web.Response {
	v := view{Title: "Change your password", Problem: problem, SetupNow: !auth.Check(r)}
	if v.SetupNow {
		v.Title = "Create a password"
	}

	return render(r, status, "password", v)
}

func SetPassword(r *web.Request) *web.Response {
	password := strings.TrimSpace(r.FormValue("password"))
	problem := models.PasswordProblem(password)
	if problem == "" && password != strings.TrimSpace(r.FormValue("again")) {
		problem = "The two passwords differ."
	}
	if problem != "" {
		return passwordPage(r, http.StatusUnprocessableEntity, problem)
	}
	if err := models.SetOwnerPassword(r, password); err != nil {
		return web.Fail(err)
	}
	owner, err := models.OwnerWithPassword(r)
	if err != nil {
		return web.Fail(err)
	}
	r.Session().Forget("setup")
	if err := auth.Login(r, owner, false); err != nil {
		return web.Fail(err)
	}

	return web.Redirect("/")
}

// Home lists what can reach the data.
func Home(r *web.Request) *web.Response {
	if !auth.Check(r) {
		return web.Redirect("/huawei")
	}

	return home(r, http.StatusOK, "", "")
}

func home(r *web.Request, status int, token, problem string) *web.Response {
	v := view{Title: "Wristbridge", Token: token, Problem: problem, Address: config.From(r).App.URL + "/mcp"}
	if err := fillHuawei(r, &v); err != nil {
		return web.Fail(err)
	}
	owner, err := models.FindOrCreateOwner(r)
	if err != nil {
		return web.Fail(err)
	}
	tokens, err := auth.Tokens(r, &owner)
	if err != nil {
		return web.Fail(err)
	}
	zone := services.From(r).Health.Zone
	day := func(at time.Time) string { return at.In(zone).Format("2 January 2006") }
	for _, t := range tokens {
		// Tokens of connected apps renew by themselves and are listed as apps.
		if slices.Contains(t.Scopes, oauth.Marker) {
			continue
		}
		details := "Reads your data"
		if t.Can(mcpserver.ScopeSync) {
			details = "Reads and fetches new data"
		}
		if t.ExpiresAt != nil && t.ExpiresAt.Before(date.Now(r)) {
			details += ". Expired"
		} else if t.ExpiresAt != nil {
			details += ". Works until " + day(*t.ExpiresAt)
		}
		v.Tokens = append(v.Tokens, row{t.ID, t.Name, details})
	}
	apps, err := oauth.Connections(r)
	if err != nil {
		return web.Fail(err)
	}
	for _, app := range apps {
		v.Apps = append(v.Apps, row{app.ID, app.App, "Connected " + day(app.CreatedAt)})
	}

	return render(r, status, "home", v)
}

// CreateToken makes a token and shows it on this answer only.
func CreateToken(r *web.Request) *web.Response {
	name := strings.TrimSpace(r.FormValue("name"))
	if name == "" || utf8.RuneCountInString(name) > 50 {
		return home(r, http.StatusUnprocessableEntity, "", "Give the token a name of up to 50 characters.")
	}
	scopes := []string{mcpserver.ScopeRead}
	if r.FormValue("sync") == "yes" {
		scopes = append(scopes, mcpserver.ScopeSync)
	}
	owner, err := models.FindOrCreateOwner(r)
	if err != nil {
		return web.Fail(err)
	}
	token, err := auth.CreateToken(r, &owner, name, auth.WithScopes(scopes...), auth.ExpiresIn(tokenDays*24*time.Hour))
	if err != nil {
		return web.Fail(err)
	}

	return home(r, http.StatusOK, token.PlainText(), "")
}

func RevokeToken(r *web.Request) *web.Response {
	id, err := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if err != nil {
		return web.Redirect("/")
	}
	owner, err := models.FindOrCreateOwner(r)
	if err != nil {
		return web.Fail(err)
	}
	token, err := auth.FindToken(r, &owner, id)
	if err != nil {
		return web.Fail(err)
	}
	if token != nil {
		if err := token.Revoke(r); err != nil {
			return web.Fail(err)
		}
	}

	return web.Redirect("/")
}

func DisconnectApp(r *web.Request) *web.Response {
	id, err := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if err != nil {
		return web.Redirect("/")
	}
	if _, err := oauth.Disconnect(r, id); err != nil {
		return web.Fail(err)
	}

	return web.Redirect("/")
}
