// Package ui sends the server's web pages, which share one style and one small script.
package ui

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"html/template"

	"go.laravel.com/web"
)

//go:embed page.css
var css string

//go:embed page.js
var js string

// JS adds the copy buttons and watches for a new app's first request.
var JS = template.JS(js)

// CSS is the style that every page puts in its <style>.
var CSS = template.CSS(css)

var policy = "default-src 'none'; style-src 'sha256-" + digest(css) + "'; script-src 'sha256-" + digest(js) +
	"'; connect-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"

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
