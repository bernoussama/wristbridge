package commands

import (
	"context"
	"errors"

	"go.laravel.com/console"

	"app/models"
	"app/oauth"
)

// SetPassword sets the owner's password. It is the way back in for a forgotten one.
type SetPassword struct{}

func (*SetPassword) Name() string        { return "oauth:password" }
func (*SetPassword) Description() string { return "Set a new password, if you forgot yours" }

func (*SetPassword) Run(ctx context.Context, c *console.Console) error {
	password, err := c.Secret(ctx, "New password", console.Validate(func(password string) error {
		if problem := models.PasswordProblem(password); problem != "" {
			return errors.New(problem)
		}

		return nil
	}))
	if err != nil {
		return err
	}
	again, err := c.Secret(ctx, "Repeat the password")
	if err != nil {
		return err
	}
	if again != password {
		c.Error("The passwords differ. Nothing changed.")

		return console.Exit(1)
	}
	if err := models.SetOwnerPassword(ctx, password); err != nil {
		return err
	}
	c.Success("The password is set.")

	connections, err := oauth.Connections(ctx)
	if err != nil || len(connections) == 0 {
		return err
	}
	disconnect, err := c.Confirm(ctx, "Disconnect the apps that are connected now?", false)
	if err != nil || !disconnect {
		return err
	}
	if err := oauth.DisconnectAll(ctx); err != nil {
		return err
	}
	c.Success("All apps are disconnected.")

	return nil
}

// PruneApps deletes expired codes, idle connections and unused registrations.
type PruneApps struct{}

func (*PruneApps) Name() string        { return "oauth:prune" }
func (*PruneApps) Description() string { return "Delete expired connections and unused apps" }

func (*PruneApps) Run(ctx context.Context, _ *console.Console) error { return oauth.Prune(ctx) }
