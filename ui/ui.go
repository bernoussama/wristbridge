// Package ui sends the server's web pages, which share one style and one small script.
package ui

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"html/template"
	"net/http"

	"go.laravel.com/web"
)

//go:embed page.css
var css string

//go:embed page.js
var js string

//go:embed logo.svg
var logoSVG string

//go:embed favicon.ico
var faviconICO []byte

// JS adds the copy buttons and watches for a new app's first request.
var JS = template.JS(js)

// CSS is the style that every page puts in its <style>.
var CSS = template.CSS(css)

// Logo is the watch-pulse mark inlined next to every page title. Fill and
// stroke follow the page theme in page.css, so the strap stays visible in
// dark mode and the case has no cream halo on a dark card.
const Logo template.HTML = `<svg class="logo" viewBox="0 0 36 36" aria-hidden="true"><rect class="strap" x="11" y="1" width="14" height="34" rx="3"/><rect class="case" x="5" y="7" width="26" height="22" rx="5"/><path class="pulse" d="M11 19h4l3-5 3 8 2-3h3"/></svg>`

var policy = "default-src 'none'; style-src 'sha256-" + digest(css) + "'; script-src 'sha256-" + digest(js) +
	"'; img-src 'self'; connect-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"

func digest(content string) string {
	sum := sha256.Sum256([]byte(content))

	return base64.StdEncoding.EncodeToString(sum[:])
}

// Render sends one template as a page that nothing may frame or keep.
func Render(status int, pages *template.Template, name string, data any) *web.Response {
	var out bytes.Buffer
	if err := pages.ExecuteTemplate(&out, name, data); err != nil {
		return web.Fail(err)
	}

	return web.HTML(out.String()).WithStatus(status).
		WithHeader("Content-Security-Policy", policy).
		WithHeader("X-Frame-Options", "DENY").
		// Without no-transform, Cloudflare may rewrite the page.
		WithHeader("Cache-Control", "no-store, no-transform").
		WithHeader("Referrer-Policy", "same-origin")
}

// FaviconSVG is the theme-aware watch-pulse mark. Browsers pick its light or
// dark colours from prefers-color-scheme.
func FaviconSVG(*web.Request) *web.Response {
	return asset("image/svg+xml; charset=utf-8", []byte(logoSVG))
}

// FaviconICO is a raster fallback for agents that still request /favicon.ico.
func FaviconICO(*web.Request) *web.Response {
	return asset("image/x-icon", faviconICO)
}

func asset(contentType string, body []byte) *web.Response {
	return (&web.Response{
		Status: http.StatusOK,
		Header: http.Header{
			"Content-Type":  {contentType},
			"Cache-Control": {"public, max-age=86400"},
		},
		Body: body,
	})
}
