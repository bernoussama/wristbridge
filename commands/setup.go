package commands

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/console"

	"app/health"
	"app/mcpserver"
	"app/models"
	"app/services"
)

const tokenDays = 90

// WriteEnv creates the settings file with a new key, and leaves an existing one alone.
func WriteEnv(path string) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	key := make([]byte, 32)
	_, _ = rand.Read(key) // It never fails.
	_, err = fmt.Fprintf(file, `APP_NAME="Wristbridge"
APP_ENV=local
# Encrypts the linked Huawei account. Losing it means signing in again.
APP_KEY=base64:%s
APP_URL=http://localhost:8000
LOG_CHANNEL=stderr
DATABASE_URL=sqlite:storage/database.sqlite
CACHE_STORE=database
SESSION_DRIVER=memory
# The time zone of the watch, which decides where a day starts.
HUAWEI_TZ=%s
# A question fetches new data first when the last sync is older than this. 0 turns that off.
HUAWEI_SYNC_AFTER=5m
`, base64.StdEncoding.EncodeToString(key), localZone())

	return errors.Join(err, file.Close())
}

// localZone names this computer's time zone, or UTC when it can't tell.
func localZone() string {
	name := os.Getenv("TZ")
	if name == "" || name == "UTC" || name == "GMT" {
		// The system's zone says more, where there is one.
		target, _ := filepath.EvalSymlinks("/etc/localtime")
		if _, system, ok := strings.Cut(target, "zoneinfo/"); ok {
			name = system
		}
	}
	if _, err := time.LoadLocation(name); err != nil || name == "" {
		return "UTC"
	}

	return name
}

// Setup takes a new installation to the point where an agent can connect.
type Setup struct{ noLogin bool }

func (*Setup) Name() string { return "setup" }
func (*Setup) Description() string {
	return "Prepare the database, sign in to Huawei and create a token"
}

func (s *Setup) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&s.noLogin, "no-login", false, "Skip the Huawei sign-in")
}

func (s *Setup) Run(ctx context.Context, c *console.Console) error {
	if err := os.MkdirAll("storage", 0o700); err != nil {
		return err
	}
	program, err := os.Executable()
	if err != nil {
		return err
	}
	migrate := exec.CommandContext(ctx, program, "migrate", "--force")
	migrate.Stdout, migrate.Stderr = c.Stderr(), c.Stderr()
	if err := migrate.Run(); err != nil {
		return fmt.Errorf("can't prepare the database: %w", err)
	}
	c.Successf("Time zone: %s. Change HUAWEI_TZ in .env if your watch uses another.", services.From(ctx).Health.Zone)

	link, err := services.From(ctx).Health.Link(ctx)
	if err != nil {
		return err
	}
	if !s.noLogin && link.Status != health.Linked {
		if err := (&Login{}).Run(ctx, c); err != nil {
			c.Warnf("Not signed in to Huawei: %v. Run huawei:login to try again.", err)
		}
	}

	owner, err := models.FindOrCreateOwner(ctx)
	if err != nil {
		return err
	}
	token, err := auth.CreateToken(ctx, &owner, "setup",
		auth.WithScopes(mcpserver.ScopeRead, mcpserver.ScopeSync), auth.ExpiresIn(tokenDays*24*time.Hour))
	if err != nil {
		return err
	}
	address := config.From(ctx).App.URL + "/mcp"
	c.Linef(`
Start the server and leave it running:

  %[1]s serve

Then connect your agent. For Claude Code:

  claude mcp add --transport http wristbridge %[2]s --header "Authorization: Bearer %[3]s"

For other clients, use the address %[2]s with that header.
The token works for %[4]d days; mcp:token makes another.`, os.Args[0], address, token.PlainText(), tokenDays)

	return nil
}
