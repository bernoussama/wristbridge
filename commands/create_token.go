package commands

import (
	"context"
	"flag"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/console"
	"go.laravel.com/db"

	"app/mcpserver"
	"app/models"
)

// CreateToken issues an access token for one agent.
type CreateToken struct {
	days int
	sync bool
}

func (*CreateToken) Name() string        { return "mcp:token" }
func (*CreateToken) Description() string { return "Create an access token for one agent" }

func (*CreateToken) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "NAME", Description: "Who will use the token, such as claude-code", Required: true}}
}

func (t *CreateToken) Flags(flags *flag.FlagSet) {
	flags.IntVar(&t.days, "days", 90, "Expire the token after this many `days`")
	flags.BoolVar(&t.sync, "sync", false, "Let the token fetch new data from Huawei too")
}

func (t *CreateToken) Run(ctx context.Context, c *console.Console) error {
	owner, err := models.FindOrCreateOwner(ctx)
	if err != nil {
		return err
	}
	scopes := []string{mcpserver.ScopeRead}
	if t.sync {
		scopes = append(scopes, mcpserver.ScopeSync)
	}
	token, err := auth.CreateToken(ctx, &owner, c.Args[0],
		auth.WithScopes(scopes...), auth.ExpiresIn(time.Duration(t.days)*24*time.Hour))
	if err != nil {
		return err
	}
	c.Line(token.PlainText())

	return nil
}

// RevokeToken ends every token with one name.
type RevokeToken struct{}

func (*RevokeToken) Name() string        { return "mcp:revoke" }
func (*RevokeToken) Description() string { return "Revoke the access tokens with a name" }

func (*RevokeToken) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "NAME", Description: "The name the token was created with", Required: true}}
}

func (*RevokeToken) Run(ctx context.Context, c *console.Console) error {
	revoked, err := db.Table("personal_access_tokens").WhereEq("name", c.Args[0]).Delete(ctx)
	if err != nil {
		return err
	}
	if revoked == 0 {
		c.Errorf("No token is named %s.", c.Args[0])

		return console.Exit(1)
	}
	c.Successf("Revoked %d.", revoked)

	return nil
}
