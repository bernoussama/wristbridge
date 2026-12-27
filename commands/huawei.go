package commands

import (
	"context"
	"flag"
	"strings"

	"go.laravel.com/console"

	"app/health"
	"app/services"
)

// Sync copies new data from Huawei.
type Sync struct{ options health.SyncOptions }

func (*Sync) Name() string        { return "huawei:sync" }
func (*Sync) Description() string { return "Copy new health data from Huawei" }

func (s *Sync) Flags(flags *flag.FlagSet) {
	flags.IntVar(&s.options.Days, "days", 0, "Fetch the summaries of this many `days`; 0 continues from the last sync of each kind")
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
