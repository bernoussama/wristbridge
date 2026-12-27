package routes

import (
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/middleware"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/handlers/connect"
	"app/mcpserver"
	"app/ui"
)

func Bare(route *routing.Router, cfg *config.Config) {
	route.Get("/favicon.svg", ui.FaviconSVG)
	route.Get("/favicon.ico", ui.FaviconICO)

	// The throttle runs first, so guesses at a token count too.
	route.Handle("/mcp", mcpserver.Handler()).
		Middleware(middleware.ThrottlePerMinute(120), web.MiddlewareFunc(connect.Challenge), auth.Authenticate{}, auth.RequireScopes(mcpserver.ScopeRead)).
		Timeout(5 * time.Minute)

	discovery := route.Middleware(middleware.ThrottlePerMinute(120).WithBucket("discovery"))
	discovery.Get("/.well-known/oauth-protected-resource", connect.Resource)
	discovery.Get("/.well-known/oauth-protected-resource/mcp", connect.Resource)
	discovery.Get("/.well-known/oauth-authorization-server", connect.Server)

	small := route.Limits(web.Limits{Body: 32 << 10, Uploads: 32 << 10, Fields: 50}).Timeout(30 * time.Second)
	small.Post("/oauth/register", connect.Register).Middleware(middleware.ThrottlePerHour(20).WithBucket("oauth-register"))
	small.Get("/oauth/authorize", connect.Show).Middleware(middleware.ThrottlePerMinute(30).WithBucket("oauth-page"))
	small.Post("/oauth/authorize", connect.Store).Middleware(middleware.ThrottlePerMinute(30).WithBucket("oauth-answer"))
	small.Post("/oauth/token", connect.Token).Middleware(middleware.ThrottlePerMinute(60).WithBucket("oauth-token"))
	small.Post("/oauth/revoke", connect.Revoke).Middleware(middleware.ThrottlePerMinute(60).WithBucket("oauth-token"))
}
