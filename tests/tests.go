package tests

import (
	"testing"

	"go.laravel.com/laraveltest"

	"app/bootstrap"
)

func New(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
	with = append([]laraveltest.Option{
		laraveltest.Env(map[string]string{
			"APP_ENV":           "testing",
			"CACHE_STORE":       "memory",
			"HUAWEI_TZ":         "UTC",
			"HUAWEI_SYNC_AFTER": "0",
			"UPDATE_CHECK":      "false",
			"OTEL_SDK_DISABLED": "true",
			"SESSION_DRIVER":    "memory",
		}),
		laraveltest.RefreshDatabase,
	}, with...)

	return laraveltest.New(t, bootstrap.Options(), with...)
}
