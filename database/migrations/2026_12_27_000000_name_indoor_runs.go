package migrations

import (
	"context"

	"go.laravel.com/db"
)

// nameIndoorRuns corrects the workouts saved before type 101 had a name.
func nameIndoorRuns(ctx context.Context) error {
	_, err := db.Exec(ctx, "update workouts set sport = 'indoor_running' where sport_type = 101")

	return err
}
