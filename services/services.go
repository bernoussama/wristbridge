package services

import (
	"context"
	"net/http"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"

	"app/health"
	"app/oauth"
	"app/update"
)

type Services struct {
	Health health.Service
	OAuth  oauth.Service
	Update *update.Checker
}

func New(env *config.Env, app *laravel.App) Services {
	return Services{
		Health: health.Service{
			Zone:           env.Value("HUAWEI_TZ", time.UTC, time.LoadLocation),
			Transport:      http.DefaultTransport,
			LoginTransport: http.DefaultTransport,
			RequestDelay:   150 * time.Millisecond,
			SyncAfter:      env.Value("HUAWEI_SYNC_AFTER", 5*time.Minute, time.ParseDuration),
		},
		OAuth: oauth.Service{Documents: oauth.PublicOnly()},
		// The home page says when a newer release exists, unless the owner asked not to be told.
		Update: &update.Checker{On: env.Bool("UPDATE_CHECK", true), Transport: http.DefaultTransport},
	}
}

func From(ctx context.Context) *Services {
	return laravel.ServicesOf[*Services](ctx)
}
