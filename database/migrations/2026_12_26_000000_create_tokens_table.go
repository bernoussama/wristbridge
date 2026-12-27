package migrations

import (
	"context"

	"go.laravel.com/auth"
)

func createTokensTable(ctx context.Context) error {
	return auth.CreateTokensTable(ctx)
}
