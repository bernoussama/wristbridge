package bootstrap

import (
	"context"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"

	"app/commands"
	"app/database/migrations"
	"app/handlers/pages"
	"app/models"
	"app/routes"
	"app/services"
)

func Options() laravel.Options {
	return laravel.Options{
		Routes: laravel.Routes{
			Web:    routes.Web,
			Bare:   routes.Bare,
			Health: "/up",
		},
		Middleware: func(m *laravel.Middleware, cfg *config.Config) {
			// Tokens take their user type from the web stack's session middleware.
			m.Web.Append(auth.Session[models.User]{})
			m.Tokens = true
			m.TokenPrefix = "hh_"
			// A reverse proxy or tunnel on this host or its Docker containers says
			// who the visitor is. Other addresses can't claim to be someone else.
			m.TrustedProxies = []string{"127.0.0.0/8", "::1", "172.16.0.0/12"}
			m.TrustedHeaders = []string{"X-Forwarded-For", "X-Forwarded-Proto"}
		},

		Drivers:    []db.Driver{sqlite.Driver},
		Migrations: migrations.All,

		Commands: commands.All,
		Schedule: commands.Schedule,

		// A server on its own keeps the data fresh. Where the scheduler runs
		// too, it syncs first and this finds nothing due.
		Ticks: []laravel.Tick{{
			// Without a password the pages open only through this link.
			Name: "setup-link", Every: 24 * time.Hour, Immediately: true,
			When: func(host laravel.Host) bool { return host.IsServer() },
			Run:  pages.AnnounceSetup,
		}, {
			Name: "huawei-sync", Every: 5 * time.Minute, Immediately: true,
			When: func(host laravel.Host) bool { return host.IsServer() },
			Run: func(ctx context.Context) error {
				return services.From(ctx).Health.SyncIfDue(ctx, 35*time.Minute)
			},
		}},

		Services: laravel.BuildServices(services.New),
	}
}
