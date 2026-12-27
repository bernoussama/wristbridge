package health

import (
	"context"
	"time"

	"go.laravel.com/db"
)

// Status says how much an agent can trust an empty answer.
type Status struct {
	Link     LinkStatus
	SyncedAt *time.Time // When data last arrived from Huawei.
	// Ranges holds the dates that each daily function has data for.
	Ranges map[string]Range
}

type Range struct{ From, To string }

type rangeRow struct {
	Function string  `db:"fn"`
	From     *string `db:"first"`
	To       *string `db:"last"`
}

func (s Service) Status(ctx context.Context) (Status, error) {
	link, err := s.Link(ctx)
	if err != nil {
		return Status{}, err
	}
	status := Status{Link: link.Status, Ranges: map[string]Range{}}

	synced, err := db.Select[string](ctx,
		"select finished_at from sync_runs where status in ('ok', 'partial') and finished_at is not null order by id desc limit 1")
	if err != nil {
		return Status{}, err
	}
	if len(synced) > 0 {
		at, err := time.Parse(time.RFC3339, synced[0])
		if err != nil {
			return Status{}, err
		}
		status.SyncedAt = &at
	}

	ranges, err := db.Select[rangeRow](ctx, `
		select 'healthStat' as fn, min(date) as first, max(date) as last from daily_health
		union all select 'sportsStat', min(date), max(date) from daily_activity
		union all select case source when 'recorded' then 'motionPath' else 'sportsDetail' end,
			substr(min(start_iso), 1, 10), substr(max(start_iso), 1, 10) from workouts group by source
		union all select 'healthData', substr(min(measured_at_iso), 1, 10), substr(max(measured_at_iso), 1, 10) from body_measurements`)
	if err != nil {
		return Status{}, err
	}
	for _, row := range ranges {
		if row.From != nil && row.To != nil {
			status.Ranges[row.Function] = Range{*row.From, *row.To}
		}
	}

	return status, nil
}
