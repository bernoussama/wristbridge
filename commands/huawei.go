package commands

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/console"

	"app/health"
	"app/huawei"
	"app/services"
)

// ImportAccount links an account that was signed in to elsewhere.
type ImportAccount struct{}

func (*ImportAccount) Name() string { return "huawei:import" }
func (*ImportAccount) Description() string {
	return "Link a Huawei account from the output of huawei:login --print"
}

func (*ImportAccount) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "FILE", Description: "The path to the tokens, or - to read them from standard input", Required: true}}
}

func (*ImportAccount) Run(ctx context.Context, c *console.Console) error {
	content, err := read(c.Args[0])
	if err != nil {
		return err
	}
	tokens, err := huawei.ParseTokens(content)
	if err != nil {
		return err
	}
	if err := health.LinkAccount(ctx, tokens); err != nil {
		return err
	}
	c.Successf("Linked the Huawei account. The server syncs it while it runs.")

	return nil
}

func read(path string) ([]byte, error) {
	if path == "-" {
		return io.ReadAll(os.Stdin)
	}

	return os.ReadFile(path)
}

// Login signs in to Huawei in a browser window.
type Login struct {
	print  bool
	region string
}

func (*Login) Name() string        { return "huawei:login" }
func (*Login) Description() string { return "Sign in to Huawei in a browser window on this computer" }

func (l *Login) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&l.print, "print", false, "Print the account for huawei:import on another server instead of saving it")
	flags.StringVar(&l.region, "region", string(huawei.HomeRegion), "Sign in through this Huawei `region` (dra, dre, drru, cn) if the default refuses the account")
}

func (l *Login) Run(ctx context.Context, c *console.Console) error {
	region := cmp.Or(huawei.Region(l.region), huawei.HomeRegion)
	if err := region.Check(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	// Standard output carries the account when printing, so messages go to standard error.
	fmt.Fprintln(c.Stderr(), "A browser window is opening. Sign in with the HUAWEI ID of your Health app.")
	code, err := huawei.SignInWithBrowser(ctx)
	if err != nil {
		return err
	}
	tokens, err := huawei.ExchangeCode(ctx, code, region, services.From(ctx).Health.Transport)
	if err != nil {
		return err
	}
	if l.print {
		c.Line(huawei.JSON(tokens))

		return nil
	}
	if err := health.LinkAccount(ctx, tokens); err != nil {
		return err
	}
	c.Success("Linked the Huawei account. The server syncs it while it runs.")

	return nil
}

// Sync copies new data from Huawei.
type Sync struct{ options health.SyncOptions }

func (*Sync) Name() string        { return "huawei:sync" }
func (*Sync) Description() string { return "Copy new health data from Huawei" }

func (s *Sync) Flags(flags *flag.FlagSet) {
	flags.IntVar(&s.options.Days, "days", 0, "Fetch the summaries of this many `days`; 0 covers the time since the last sync")
	flags.BoolVar(&s.options.Full, "full", false, "Fetch the raw samples of those days again too")
}

func (s *Sync) Run(ctx context.Context, c *console.Console) error {
	run, err := services.From(ctx).Health.Sync(ctx, s.options)
	for _, domain := range run.Domains {
		c.Infof("%s: %s, %d records %s", domain.Domain, domain.Status, domain.Records, strings.Join(domain.Warnings, "; "))
	}
	if err != nil {
		return err
	}
	if run.Status == "failed" {
		return console.Exit(1)
	}

	return nil
}
