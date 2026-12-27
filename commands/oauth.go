package commands

import (
	"context"
	"flag"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/console"
	"go.laravel.com/hash"

	"app/models"
	"app/oauth"
	"app/services"
)

const minPassword = 12

// SetPassword sets the password that the owner connects apps with.
type SetPassword struct{}

func (*SetPassword) Name() string        { return "oauth:password" }
func (*SetPassword) Description() string { return "Set the password for connecting apps" }

func (*SetPassword) Run(ctx context.Context, c *console.Console) error {
	password, err := c.Secret(ctx, "New password", console.Validate(func(password string) error {
		if utf8.RuneCountInString(password) < minPassword || len(password) > hash.MaxBytes {
			return fmt.Errorf("Use at least %d characters, and at most %d.", minPassword, hash.MaxBytes)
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

// Apps lists the connected apps, or disconnects one or all of them.
type Apps struct{ disconnect string }

func (*Apps) Name() string        { return "oauth:apps" }
func (*Apps) Description() string { return "List or disconnect the connected apps" }

func (a *Apps) Flags(flags *flag.FlagSet) {
	flags.StringVar(&a.disconnect, "disconnect", "", "Disconnect the app with this `ID`, or all")
}

func (a *Apps) Run(ctx context.Context, c *console.Console) error {
	switch a.disconnect {
	case "":
		return list(ctx, c)
	case "all":
		if err := oauth.DisconnectAll(ctx); err != nil {
			return err
		}
		c.Success("All apps are disconnected.")

		return nil
	}

	id, err := strconv.ParseInt(a.disconnect, 10, 64)
	if err != nil {
		return console.Usagef("--disconnect takes an ID from oauth:apps, or all")
	}
	existed, err := oauth.Disconnect(ctx, id)
	if err != nil {
		return err
	}
	if !existed {
		c.Errorf("No connected app has the ID %d.", id)

		return console.Exit(1)
	}
	c.Success("The app is disconnected.")

	return nil
}

func list(ctx context.Context, c *console.Console) error {
	connections, err := oauth.Connections(ctx)
	if err != nil {
		return err
	}
	if len(connections) == 0 {
		c.Info("No apps are connected.")

		return nil
	}
	zone := services.From(ctx).Health.Zone
	rows := make([][]string, len(connections))
	for i, app := range connections {
		host := app.RedirectURI
		if parsed, err := url.Parse(app.RedirectURI); err == nil {
			host = parsed.Host
		}
		rows[i] = []string{
			strconv.FormatInt(app.ID, 10), app.App, host, strings.Join(app.Scopes.V, " "),
			app.CreatedAt.In(zone).Format(time.DateOnly), app.LastUsedAt.In(zone).Format(time.DateOnly),
		}
	}
	c.Table([]string{"ID", "App", "Address", "Access", "Connected", "Last token"}, rows)

	return nil
}

// PruneApps deletes expired codes, idle connections and unused registrations.
type PruneApps struct{}

func (*PruneApps) Name() string        { return "oauth:prune" }
func (*PruneApps) Description() string { return "Delete expired connections and unused apps" }

func (*PruneApps) Run(ctx context.Context, _ *console.Console) error { return oauth.Prune(ctx) }
