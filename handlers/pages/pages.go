// Package pages is what the owner sees in a browser: the setup, then the Huawei
// account, access tokens and connected apps.
package pages

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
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
	{"dra", "Africa and Middle East"},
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

	JS template.JS

	Link      health.LinkStatus
	Latest    string // The newest night, workout or day of steps.
	EndsOn    string // Set when the Huawei sign-in ends soon.
	Again     bool   // Show the sign-in although an account is connected.
	AskRegion bool   // Only after a sign-in failed.

	App       string // The app being added: claude, cursor or other.
	CanOAuth  bool   // Whether apps can sign in themselves at this address.
	Command   string
	Cursor    template.URL
	Wait      string // Where the script asks whether the app has made a request.
	SignInURL string
	Regions   []option
	Region    string // The chosen one, kept when a sign-in fails.
	Syncing   bool
	SyncedAt  string
	SyncError bool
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
	v.CSS, v.JS, v.CSRF = ui.CSS, ui.JS, r.Session().Token()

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
		openBrowser(ctx, SetupLink(ctx))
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

// Huawei connects the account, then shows the data arriving.
func Huawei(r *web.Request) *web.Response { return huaweiPage(r, http.StatusOK, "") }

func huaweiPage(r *web.Request, status int, problem string) *web.Response {
	v := view{Title: "Connect Huawei", Problem: problem, SetupNow: !auth.Check(r),
		Again:     problem != "" || r.URL.Query().Has("again"),
		AskRegion: problem != "",
		SignInURL: huawei.AuthorizeURL(huawei.NewState()), Regions: regions, Region: r.FormValue("region")}
	if err := fillHuawei(r, &v); err != nil {
		return web.Fail(err)
	}
	if v.Region == "" {
		v.Region = string(huawei.HomeRegion)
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
	if v.Link == health.Linked && !v.Again {
		v.Title = "Huawei is connected"
		if v.Syncing {
			v.Title = "Getting your data"
		}
	}
	res := render(r, status, "huawei", v)
	if v.Syncing && !v.Again && r.Method == http.MethodGet {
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
	if status.EndsSoon(date.Now(r)) {
		v.EndsOn = status.ExpiresAt.In(data.Zone).Format("2 January")
	}
	if v.Latest, err = data.Latest(r); err != nil {
		return err
	}
	if status.SyncedAt != nil {
		v.SyncedAt = status.SyncedAt.In(data.Zone).Format("2 January 15:04")
	}
	if run != nil {
		v.Syncing = run.Running
		// What went wrong is in the server's log. The page says what to do.
		v.SyncError = !run.Running && run.Status == "failed"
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
	first := !auth.Check(r)
	r.Session().Forget("setup")
	if err := auth.Login(r, owner, false); err != nil {
		return web.Fail(err)
	}

	if first {
		return web.Redirect("/agent")
	}

	return web.Redirect("/")
}

// Home shows the latest data and which apps can read it.
func Home(r *web.Request) *web.Response {
	if !auth.Check(r) {
		return web.Redirect("/huawei")
	}
	v := view{Title: "Wristbridge"}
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
	now := date.Now(r)
	for _, t := range tokens {
		// Tokens of connected apps renew by themselves and are listed as apps.
		if slices.Contains(t.Scopes, oauth.Marker) {
			continue
		}
		details := asked(t.LastUsedAt, now)
		if t.ExpiresAt != nil && t.ExpiresAt.Before(now) {
			details = "Expired. Add it again"
		}
		v.Tokens = append(v.Tokens, row{t.ID, t.Name, details})
	}
	apps, err := oauth.Connections(r)
	if err != nil {
		return web.Fail(err)
	}
	for _, app := range apps {
		v.Apps = append(v.Apps, row{app.ID, app.App, asked(app.AskedAt, now)})
	}

	return render(r, http.StatusOK, "home", v)
}

// asked says how long ago an app last made a request.
func asked(at *time.Time, now time.Time) string {
	if at == nil {
		return "Hasn't asked anything yet"
	}
	ago := now.Sub(*at)
	count := func(n int, unit string) string {
		if n != 1 {
			unit += "s"
		}

		return "Last asked " + strconv.Itoa(n) + " " + unit + " ago"
	}
	switch {
	case ago < 2*time.Minute:
		return "Asked just now"
	case ago < time.Hour:
		return count(int(ago.Minutes()), "minute")
	case ago < 24*time.Hour:
		return count(int(ago.Hours()), "hour")
	}

	return count(int(ago.Hours()/24), "day")
}

var appNames = map[string]string{"claude": "Claude Code", "cursor": "Cursor", "other": "Another app"}

// Agent adds one app: first which, then only that app's button or command.
func Agent(r *web.Request) *web.Response {
	return agentPage(r, http.StatusOK, r.URL.Query().Get("app"), "")
}

func agentView(r *web.Request, app string) view {
	address := config.From(r).App.URL + "/mcp"
	v := view{Title: "Add an app", Address: address, CanOAuth: canOAuth(address)}
	if name, known := appNames[app]; known {
		v.App = app
		if app != "other" {
			v.Title = "Add " + name
		}
	}

	return v
}

func agentPage(r *web.Request, status int, app, problem string) *web.Response {
	v := agentView(r, app)
	v.Problem = problem
	if v.CanOAuth && v.App == "claude" {
		v.Command = "claude mcp add --transport http wristbridge " + v.Address
	}
	if v.CanOAuth && (v.App == "claude" || v.App == "other") {
		v.Wait = "/connected?since=" + strconv.FormatInt(date.Now(r).Unix(), 10)
	}

	return render(r, status, "agent", v)
}

// canOAuth says whether apps accept a sign-in at this address: HTTPS, or this computer.
func canOAuth(address string) bool {
	u, err := url.Parse(address)

	return err == nil && (u.Scheme == "https" || isLocal(u.Hostname()))
}

func isLocal(host string) bool { return host == "localhost" || host == "127.0.0.1" || host == "::1" }

// CreateToken makes a token for an app and shows it on this answer only.
func CreateToken(r *web.Request) *web.Response {
	app := r.FormValue("app")
	name, known := appNames[app]
	if !known {
		return web.Redirect("/agent")
	}
	if custom := strings.TrimSpace(r.FormValue("name")); app == "other" {
		if custom == "" || utf8.RuneCountInString(custom) > 50 {
			return agentPage(r, http.StatusUnprocessableEntity, app, "Give the app a name of up to 50 characters.")
		}
		name = custom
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

	v := agentView(r, app)
	v.Token = token.PlainText()
	v.Wait = "/connected?token=" + strconv.FormatInt(token.Token.ID, 10)
	header := "Bearer " + v.Token
	switch app {
	case "claude":
		v.Command = "claude mcp add --transport http wristbridge " + v.Address + ` --header "Authorization: ` + header + `"`
	case "cursor":
		config, err := json.Marshal(map[string]any{"url": v.Address, "headers": map[string]string{"Authorization": header}})
		if err != nil {
			return web.Fail(err)
		}
		// The template would refuse the cursor: scheme. Every part of this is escaped.
		v.Cursor = template.URL("cursor://anysphere.cursor-deeplink/mcp/install?name=wristbridge&config=" +
			url.QueryEscape(base64.StdEncoding.EncodeToString(config)))
	}

	return render(r, http.StatusOK, "token", v)
}

// Connected tells the waiting page the name of the app once it has made a request.
func Connected(r *web.Request) *web.Response {
	name := ""
	if id, err := strconv.ParseInt(r.URL.Query().Get("token"), 10, 64); err == nil {
		owner, err := models.FindOrCreateOwner(r)
		if err != nil {
			return web.Fail(err)
		}
		token, err := auth.FindToken(r, &owner, id)
		if err != nil {
			return web.Fail(err)
		}
		if token != nil && token.LastUsedAt != nil {
			name = token.Name
		}
	} else if since, err := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64); err == nil {
		apps, err := oauth.Connections(r)
		if err != nil {
			return web.Fail(err)
		}
		for _, app := range apps {
			if app.CreatedAt.Unix() >= since && app.AskedAt != nil {
				name = app.App
			}
		}
	}

	return web.JSON(map[string]string{"app": name})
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
