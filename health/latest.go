package health

import (
	"context"
	"fmt"
	"time"

	"go.laravel.com/db"
)

// Latest says the newest thing worth showing the owner, or "" without data:
// the last night, then the last workout, then the last day of steps.
func (s Service) Latest(ctx context.Context) (string, error) {
	type row struct {
		Date  string
		Sport string
		Value float64
	}
	for _, kind := range []struct {
		query string
		say   func(row, string) string
	}{
		{"select date, '' as sport, sleep_total_min as value from daily_health where sleep_total_min > 0 order by date desc limit 1",
			func(r row, day string) string { return "You slept " + duration(r.Value) + " on " + day }},
		{"select substr(start_iso, 1, 10) as date, sport, duration_min as value from workouts order by start_ms desc limit 1",
			func(r row, day string) string { return r.Sport + " for " + duration(r.Value) + " on " + day }},
		{"select date, '' as sport, steps as value from daily_activity where steps > 0 order by date desc limit 1",
			func(r row, day string) string { return fmt.Sprintf("%.0f steps on %s", r.Value, day) }},
	} {
		rows, err := db.Select[row](ctx, kind.query)
		if err != nil {
			return "", err
		}
		if len(rows) == 0 {
			continue
		}
		date, err := time.Parse(time.DateOnly, rows[0].Date)
		if err != nil {
			return "", err
		}

		return kind.say(rows[0], date.Format("2 January")), nil
	}

	return "", nil
}

func duration(minutes float64) string {
	total := int(minutes + 0.5)
	if total < 60 {
		return fmt.Sprintf("%d min", total)
	}

	return fmt.Sprintf("%d h %02d min", total/60, total%60)
}
