package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createOAuthTables(ctx context.Context) error {
	if err := schema.Create(ctx, "oauth_clients", func(table *schema.Blueprint) {
		table.String("client_id").Primary()
		table.String("name")
		table.Text("redirect_uris")
		table.String("secret_hash").Nullable()
		table.Timestamp("created_at")
		table.Timestamp("used_at").Nullable()
	}); err != nil {
		return err
	}
	if err := schema.Create(ctx, "oauth_grants", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("user_id").Constrained().CascadeOnDelete()
		table.String("client_id").Index()
		table.Foreign("client_id").References("oauth_clients", "client_id")
		table.Text("scopes")
		table.Text("redirect_uri")
		table.String("code_hash").Unique()
		table.String("code_challenge")
		table.Timestamp("code_expires_at")
		table.Timestamp("redeemed_at").Nullable()
		table.Timestamp("last_used_at")
		table.Timestamp("created_at")
	}); err != nil {
		return err
	}

	return schema.Create(ctx, "oauth_tokens", func(table *schema.Blueprint) {
		table.ID()
		table.BigInteger("grant_id").Index()
		table.Foreign("grant_id").References("oauth_grants", "id").CascadeOnDelete()
		table.String("refresh_hash").Unique()
		table.String("access_hash").Unique()
		table.BigInteger("access_token_id")
		table.Timestamp("spent_at").Nullable()
		table.Timestamp("created_at")
	})
}
