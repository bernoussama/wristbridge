package routes

import (
	"time"

	"go.laravel.com/config"
	"go.laravel.com/middleware"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/handlers/pages"
)

// Web holds the pages the owner uses in a browser.
func Web(route *routing.Router, _ *config.Config) {
	route.Get("/setup", pages.Setup).Middleware(middleware.ThrottlePerMinute(30).WithBucket("setup"))
	route.Get("/login", pages.Login)
	route.Post("/login", pages.SignIn).Middleware(middleware.ThrottlePerMinute(30).WithBucket("login"))

	// These also open for the holder of the setup link, until there is a password.
	setup := route.Middleware(web.MiddlewareFunc(pages.OwnerOrSetup))
	setup.Get("/", pages.Home)
	setup.Get("/huawei", pages.Huawei)
	setup.Get("/password", pages.Password)
	setup.Post("/password", pages.SetPassword)

	owner := route.Middleware(web.MiddlewareFunc(pages.Owner))
	owner.Get("/agent", pages.Agent)
	owner.Get("/connected", pages.Connected)
	owner.Post("/sync", pages.Sync)
	owner.Post("/tokens", pages.CreateToken)
	owner.Post("/tokens/revoke", pages.RevokeToken)
	owner.Post("/apps/disconnect", pages.DisconnectApp)
	owner.Post("/logout", pages.Logout)

	// Huawei's pages post without our CSRF token, and a login can take longer than a normal page.
	relay := route.Without(middleware.ValidateCSRFToken{}).Timeout(2 * time.Minute)
	relay.Middleware(web.MiddlewareFunc(pages.OwnerOrSetup)).Get("/huawei/sign-in", pages.StartHuawei)
	relay.Middleware(web.MiddlewareFunc(pages.OwnerOrSetup)).Get("/huawei/caught", pages.FinishHuawei)
	relay.Any("/{path...}", pages.RelayHuawei)
}
