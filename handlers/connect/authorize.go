package connect

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"

	"go.laravel.com/hash"
	"go.laravel.com/rate"
	"go.laravel.com/web"

	"app/models"
	"app/oauth"
	"app/services"
)

const maxQuery = 8 << 10

// Wrong passwords are counted per visitor, so nobody can shut the owner out from
// one place. The limit for everyone together only slows down a whole botnet.
var (
	perVisitor = rate.Per(5, 15*time.Minute)
	together   = rate.PerHour(300)
)

// request is an authorization request whose app and redirect URI are known to match.
type request struct {
	client      oauth.Client
	redirectURI *url.URL
	challenge   string
	wantsSync   bool
	state       url.Values
}

// parse checks the whole request on both the page and its form, so nothing is
// kept in between. A bad request never redirects: anyone can register an app, so
// that would let them bounce people from this address to theirs.
func parse(r *web.Request) (request, error) {
	bad := func(message string) (request, error) { return request{}, errors.New(message) }

	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(r.URL.RawQuery) > maxQuery || repeated(query) != "" {
		return bad("The app sent a request that can't be read.")
	}
	client, err := services.From(r).OAuth.Client(r, query.Get("client_id"))
	if refused, ok := errors.AsType[*oauth.Error](err); ok {
		return bad(refused.Description + " Remove the app and add it again.")
	}
	if err != nil {
		r.Report(err)
		return bad("Something went wrong here. Try again.")
	}
	if !client.Allows(query.Get("redirect_uri")) {
		return bad("The app asked to send you to an address it didn't register.")
	}
	redirectURI, err := url.Parse(query.Get("redirect_uri"))
	if err != nil {
		return bad("The app sent a request that can't be read.")
	}
	if query.Get("response_type") != "code" || query.Get("code_challenge_method") != "S256" || !oauth.ValidChallenge(query.Get("code_challenge")) {
		return bad("The app doesn't use the secure sign-in this server needs (a code with PKCE S256).")
	}
	if !resourceMatches(r, query["resource"]) {
		return bad("The app asked for access to a different server.")
	}

	state := url.Values{}
	if query.Has("state") {
		state.Set("state", query.Get("state"))
	}

	return request{client, redirectURI, query.Get("code_challenge"), oauth.WantsSync(query.Get("scope")), state}, nil
}

// Show asks the owner to sign in and allow the app.
func Show(r *web.Request) *web.Response {
	asked, err := parse(r)
	if err != nil {
		return refuse(http.StatusBadRequest, err.Error())
	}
	owner, err := models.OwnerWithPassword(r)
	if err != nil {
		return web.Fail(err)
	}
	if owner == nil {
		return closed()
	}

	return asked.form(http.StatusOK, "", false)
}

// Store takes the owner's answer.
func Store(r *web.Request) *web.Response {
	if !fromThisPage(r) {
		return refuse(http.StatusForbidden, "This answer didn't come from the sign-in page. Start again from the app.")
	}
	asked, err := parse(r)
	if err != nil {
		return refuse(http.StatusBadRequest, err.Error())
	}
	if err := r.ParseForm(); err != nil {
		return refuse(http.StatusBadRequest, "The form can't be read. Start again from the app.")
	}
	switch r.PostForm.Get("decision") {
	case "deny":
		return asked.sendBack(r, url.Values{"error": {"access_denied"}})
	case "allow":
	default:
		return refuse(http.StatusBadRequest, "Choose to allow or deny the app.")
	}

	owner, err := models.OwnerWithPassword(r)
	if err != nil {
		return web.Fail(err)
	}
	if owner == nil {
		return closed()
	}
	sync := asked.wantsSync && r.PostForm.Get("sync") == "yes"
	visitor := "oauth-password:" + r.IPNetwork()
	_, err = rate.Attempt(r, visitor, perVisitor)
	if err == nil {
		_, err = rate.Attempt(r, "oauth-password", together)
	}
	if blocked, ok := errors.AsType[*rate.TooManyAttemptsError](err); ok {
		minutes := int(blocked.RetryAfter/time.Minute) + 1

		return asked.form(http.StatusTooManyRequests, fmt.Sprintf("Too many tries. Wait %d min, then try again.", minutes), sync)
	}
	if err != nil {
		return web.Fail(err)
	}
	// The console trims the password when it is set.
	if !hash.Check(strings.TrimSpace(r.PostForm.Get("password")), owner.Password) {
		return asked.form(http.StatusUnprocessableEntity, "Wrong password.", sync)
	}
	if err := rate.Clear(r, visitor); err != nil {
		return web.Fail(err)
	}

	code, err := oauth.Approve(r, *owner, oauth.Approval{
		Client: asked.client, RedirectURI: asked.redirectURI.String(), Challenge: asked.challenge, Sync: sync,
	})
	if err != nil {
		return web.Fail(err)
	}

	return asked.sendBack(r, url.Values{"code": {code}})
}

// fromThisPage rejects forms that other sites send. The page keeps no session, so
// there is no token to compare; browsers say where a form comes from.
func fromThisPage(r *web.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" {
		return site == "same-origin"
	}

	return r.Header.Get("Origin") == issuer(r)
}

//go:embed page.html
var pageHTML string

//go:embed page.css
var pageCSS string

var (
	page = template.Must(template.New("page").Parse(pageHTML))
	csp  = "default-src 'none'; style-src 'sha256-" + digest(pageCSS) + "'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"
)

func digest(content string) string {
	sum := sha256.Sum256([]byte(content))

	return base64.StdEncoding.EncodeToString(sum[:])
}

type view struct {
	CSS     template.CSS
	Title   string
	Message string
	// Form is set to ask, and Return to go back to the app.
	Form   *form
	Return string
	Host   string
}

type form struct {
	App       string
	Publisher string
	Local     bool
	WantsSync bool
	Sync      bool
	Error     string
}

func (q request) form(status int, problem string, sync bool) *web.Response {
	f := &form{App: q.client.Name, Local: q.redirectURI.Scheme == "http", WantsSync: q.wantsSync, Sync: sync, Error: problem}
	if document, err := url.Parse(q.client.ID); err == nil {
		f.Publisher = document.Host
	}

	return render(status, view{Title: "Allow access to your health data?", Form: f, Host: q.redirectURI.Host})
}

// sendBack returns to the app with a Refresh header instead of a redirect.
// Browsers apply form-action to every redirect after a form, and the app may
// redirect on to hosts that can't be known here.
func (q request) sendBack(r *web.Request, answer url.Values) *web.Response {
	for name, values := range q.state {
		answer[name] = values
	}
	answer.Set("iss", issuer(r))
	target := q.redirectURI.String()
	if strings.Contains(target, "?") {
		target += "&" + answer.Encode()
	} else {
		target += "?" + answer.Encode()
	}

	return render(http.StatusOK, view{Title: "Returning to the app", Return: target, Host: q.redirectURI.Host}).
		WithHeader("Refresh", "0;url="+target)
}

func closed() *web.Response {
	return refuse(http.StatusServiceUnavailable, "No password is set yet. Run oauth:password on the server, then start again from the app.")
}

func refuse(status int, message string) *web.Response {
	return render(status, view{Title: "Can't connect this app", Message: message})
}

func render(status int, v view) *web.Response {
	v.CSS = template.CSS(pageCSS)
	var out bytes.Buffer
	if err := page.Execute(&out, v); err != nil {
		return web.Fail(err)
	}

	return web.HTML(out.String()).WithStatus(status).
		WithHeader("Content-Security-Policy", csp).
		WithHeader("X-Frame-Options", "DENY").
		// Without no-transform, Cloudflare may rewrite the page.
		WithHeader("Cache-Control", "no-store, no-transform").
		WithHeader("Referrer-Policy", "same-origin")
}
