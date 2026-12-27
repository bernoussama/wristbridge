package health

import (
	"context"
	"errors"
	"slices"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/huawei"
)

const (
	firstSyncDays = 30
	overlapDays   = 3
)

type SyncOptions struct {
	Days int  // How many days of summaries to fetch. 0 picks enough to cover the time since the last sync.
	Full bool // Fetch the series of those days again instead of only what is new.
}

type DomainResult struct {
	Domain   string   `json:"domain"`
	Status   string   `json:"status"`
	Records  int      `json:"records"`
	Warnings []string `json:"warnings,omitempty"`
}

type Run struct {
	Status  string         `json:"status"`
	Days    int            `json:"days"`
	Domains []DomainResult `json:"domains"`
}

type domain struct {
	name string
	sync func(ctx context.Context) (int, []string, error)
}

type syncer struct {
	client   *huawei.Client
	zone     *time.Location
	from, to time.Time
	full     bool
}

const (
	pastWorkouts = "past_workouts"
	pastWeighIns = "past_weigh_ins"
	pastDays     = "past_days"
)

func syncAll(ctx context.Context, client *huawei.Client, zone *time.Location, options SyncOptions) (Run, error) {
	now := date.Now(ctx).In(zone)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, zone)

	last, err := db.Select[string](ctx, "select started_at from sync_runs where status in ('ok', 'partial') order by id desc limit 1")
	if err != nil {
		return Run{}, err
	}
	days, full := options.Days, options.Full || len(last) == 0
	if days == 0 {
		days = firstSyncDays
		if !full {
			lastAt, err := time.Parse(time.RFC3339, last[0])
			if err != nil {
				return Run{}, err
			}
			days = overlapDays + int(now.Sub(lastAt).Hours()/24)
		}
	}
	s := syncer{client: client, zone: zone, from: today.AddDate(0, 0, 1-days), to: today, full: full}
	run := Run{Days: days, Domains: []DomainResult{}}
	history, err := s.unfinishedHistory(ctx)
	if err != nil {
		return run, err
	}

	inserted, err := db.Exec(ctx, "insert into sync_runs (started_at, status, days, full_sync) values (?, 'running', ?, ?)",
		timestamp(ctx), days, full)
	if err != nil {
		return run, err
	}
	id, err := inserted.LastInsertId()
	if err != nil {
		return run, err
	}

	domains := []domain{
		{"devices", s.devices},
		{"daily_activity", s.dailyActivity},
		{"daily_health", s.dailyHealth},
		{"workouts", s.workouts},
		{"body_measurements", s.body},
		{"series", s.series},
	}
	for _, domain := range append(domains, history...) {
		var result DomainResult
		result, err = runDomain(ctx, domain.name, domain.sync)
		run.Domains = append(run.Domains, result)
		if err != nil {
			break
		}
	}

	run.Status = overall(run.Domains)
	var failure *string
	if err != nil {
		run.Status, failure = "failed", new(err.Error())
	}
	// Record the outcome even when the caller gave up.
	_, saveErr := db.Exec(context.WithoutCancel(ctx), "update sync_runs set finished_at = ?, status = ?, summary_json = ?, error = ? where id = ?",
		timestamp(ctx), run.Status, huawei.JSON(run.Domains), failure, id)

	return run, errors.Join(err, saveErr)
}

// runDomain turns a failed Huawei request into a result, so one broken endpoint
// doesn't stop the rest. Any other error ends the sync.
func runDomain(ctx context.Context, name string, sync func(ctx context.Context) (int, []string, error)) (DomainResult, error) {
	records, warnings, err := sync(ctx)
	result := DomainResult{Domain: name, Status: "ok", Records: records, Warnings: warnings}
	if err != nil {
		result.Status = "error"
		result.Warnings = append(result.Warnings, err.Error())
	}
	if len(result.Warnings) > 0 && (err == nil || records > 0) {
		result.Status = "partial"
	}
	if isCloudError(err) {
		err = nil
	}

	return result, err
}

func isCloudError(err error) bool {
	_, ok := errors.AsType[*huawei.CloudError](err)

	return ok
}

func overall(domains []DomainResult) string {
	is := func(status string) func(DomainResult) bool {
		return func(d DomainResult) bool { return d.Status == status }
	}
	switch {
	case !slices.ContainsFunc(domains, func(d DomainResult) bool { return d.Status != "ok" }):
		return "ok"
	case !slices.ContainsFunc(domains, func(d DomainResult) bool { return d.Status != "error" }):
		return "failed"
	case slices.ContainsFunc(domains, is("error")), slices.ContainsFunc(domains, is("partial")):
		return "partial"
	}

	return "ok"
}

// firstVersion is the cursor for a series that was never synced. Versions are
// epoch milliseconds, and a day of slack catches data that was uploaded late.
func (s syncer) firstVersion() int64 {
	return s.from.UnixMilli() - (24 * time.Hour).Milliseconds()
}

func (s syncer) devices(ctx context.Context) (int, []string, error) {
	payload, err := s.client.BindDevices(ctx)
	if err != nil {
		return 0, nil, err
	}
	devices := huawei.ParseDevices(payload)

	return len(devices), nil, saveDevices(ctx, devices)
}

func (s syncer) dailyActivity(ctx context.Context) (total int, _ []string, err error) {
	err = s.client.SportsStat(ctx, s.from, s.to, func(payload huawei.Record) error {
		days := huawei.ParseDailyActivity(payload, s.zone)
		total += len(days)

		return saveDailyActivity(ctx, days)
	})

	return total, nil, err
}

func (s syncer) dailyHealth(ctx context.Context) (total int, _ []string, err error) {
	err = s.client.HealthStat(ctx, s.from, s.to, func(payload huawei.Record) error {
		days := huawei.ParseDailyHealth(payload, s.zone)
		total += len(days)

		return saveDailyHealth(ctx, days)
	})

	return total, nil, err
}

func (s syncer) workouts(ctx context.Context) (int, []string, error) {
	recorded, recordedErr := s.recordedWorkouts(ctx)
	if recordedErr != nil && !isCloudError(recordedErr) {
		return 0, nil, recordedErr
	}
	detected, detectedErr := s.detectedWorkouts(ctx)
	if detectedErr != nil && !isCloudError(detectedErr) {
		return recorded, nil, detectedErr
	}
	if recordedErr != nil && detectedErr != nil {
		return 0, nil, errors.Join(recordedErr, detectedErr)
	}

	var warnings []string
	if err := errors.Join(recordedErr, detectedErr); err != nil {
		warnings = append(warnings, err.Error())
	}

	return recorded + detected, warnings, nil
}

func (s syncer) recordedWorkouts(ctx context.Context) (int, error) {
	saved, known, err := cursor(ctx, "motion_path")
	if err != nil {
		return 0, err
	}
	start := saved
	if s.full || !known {
		start = s.firstVersion()
	}
	paths, final, err := s.client.MotionPaths(ctx, start)
	if err != nil {
		return 0, err
	}
	workouts := huawei.ParseRecorded(paths, s.zone)

	return len(workouts), db.Transaction(ctx, func(ctx context.Context) error {
		if err := savePaths(ctx, paths); err != nil {
			return err
		}
		if err := saveWorkouts(ctx, workouts); err != nil {
			return err
		}

		return setCursor(ctx, "motion_path", max(final, saved), nil)
	})
}

// detectedWorkouts replaces the detected workouts in range, because a workout
// that was detected before may since have grown or arrived as a recorded one.
func (s syncer) detectedWorkouts(ctx context.Context) (int, error) {
	records, err := s.client.SportsDetail(ctx, s.from, s.to)
	if err != nil {
		return 0, err
	}
	start, end := s.from.UnixMilli(), s.to.AddDate(0, 0, 1).UnixMilli()
	recorded, err := db.Select[huawei.Window](ctx,
		"select start_ms, end_ms from workouts where source = 'recorded' and end_ms >= ? and start_ms < ?", start, end)
	if err != nil {
		return 0, err
	}
	workouts := huawei.WithoutOverlap(huawei.ParseDetected(records, s.zone, 5), recorded)

	return len(workouts), db.Transaction(ctx, func(ctx context.Context) error {
		_, err := db.Exec(ctx, "delete from workouts where source = 'detected' and end_ms >= ? and start_ms < ?", start, end)
		if err != nil {
			return err
		}

		return saveWorkouts(ctx, workouts)
	})
}

func (s syncer) body(ctx context.Context) (int, []string, error) {
	records, err := s.client.HealthData(ctx, s.from, s.to)
	if err != nil {
		return 0, nil, err
	}
	measurements := huawei.ParseBody(records, s.zone)

	return len(measurements), nil, saveBody(ctx, measurements)
}

func (s syncer) series(ctx context.Context) (total int, warnings []string, err error) {
	all := append(slices.Clone(huawei.AllSeries), huawei.Series{ID: huawei.SportSegments, Name: huawei.SportSegmentsName})
	ids := make([]int64, len(all))
	for i, series := range all {
		ids[i] = series.ID
	}
	targets, err := s.client.SyncVersions(ctx, ids)
	if err != nil {
		return 0, nil, err
	}

	for _, series := range all {
		target, ok := targets[series.ID]
		if !ok {
			continue
		}
		count, err := s.oneSeries(ctx, series, target)
		total += count
		if isCloudError(err) {
			warnings = append(warnings, series.Name+": "+err.Error())
		} else if err != nil {
			return total, warnings, err
		}
	}

	return total, warnings, nil
}

func (s syncer) oneSeries(ctx context.Context, series huawei.Series, target int64) (int, error) {
	key := seriesCursor(series.ID)
	saved, known, err := cursor(ctx, key)
	if err != nil {
		return 0, err
	}
	start := saved
	if s.full || !known {
		start = s.firstVersion()
	} else if saved >= target {
		return 0, nil
	}

	records, final, err := s.client.Series(ctx, series, start, target)
	if err != nil {
		return 0, err
	}
	points := huawei.ParsePoints(records, series, s.zone)

	return len(points), db.Transaction(ctx, func(ctx context.Context) error {
		if err := savePoints(ctx, points); err != nil {
			return err
		}

		return setCursor(ctx, key, max(final, saved), &target)
	})
}

// unfinishedHistory lists the one-time fetches of the last 12 months that have
// not succeeded yet. A cursor with the name of the fetch marks it as done.
func (s syncer) unfinishedHistory(ctx context.Context) ([]domain, error) {
	var unfinished []domain
	for _, fetch := range []domain{{pastWorkouts, s.pastWorkouts}, {pastWeighIns, s.pastWeighIns}, {pastDays, s.pastDays}} {
		_, done, err := cursor(ctx, fetch.name)
		if err != nil {
			return nil, err
		}
		if !done {
			unfinished = append(unfinished, fetch)
		}
	}

	return unfinished, nil
}

func (s syncer) historyStart() time.Time { return s.to.AddDate(-1, 0, 0) }

// pastWorkouts keeps its own version, so the next sync goes on where this one
// ran out of pages. It is done once it meets the normal sync.
func (s syncer) pastWorkouts(ctx context.Context) (int, []string, error) {
	const progress = pastWorkouts + ":version"
	start, started, err := cursor(ctx, progress)
	if err != nil {
		return 0, nil, err
	}
	if !started {
		start = s.historyStart().UnixMilli()
	}
	current, known, err := cursor(ctx, "motion_path")
	if err != nil {
		return 0, nil, err
	}
	paths, final, err := s.client.MotionPaths(ctx, start)
	if err != nil {
		return 0, nil, err
	}
	workouts := huawei.ParseRecorded(paths, s.zone)

	return len(workouts), nil, db.Transaction(ctx, func(ctx context.Context) error {
		if err := savePaths(ctx, paths); err != nil {
			return err
		}
		if err := saveWorkouts(ctx, workouts); err != nil {
			return err
		}
		if final == start || known && final >= current {
			return setCursor(ctx, pastWorkouts, final, nil)
		}

		return setCursor(ctx, progress, final, nil)
	})
}

func (s syncer) pastWeighIns(ctx context.Context) (int, []string, error) {
	records, err := s.client.HealthData(ctx, s.historyStart(), s.to)
	if err != nil {
		return 0, nil, err
	}
	measurements := huawei.ParseBody(records, s.zone)

	return len(measurements), nil, db.Transaction(ctx, func(ctx context.Context) error {
		if err := saveBody(ctx, measurements); err != nil {
			return err
		}

		return setCursor(ctx, pastWeighIns, s.to.UnixMilli(), nil)
	})
}

// pastDays fetches the daily summaries of the last 12 months. It only adds days
// that are missing, because a stored day is as new as this answer or newer.
func (s syncer) pastDays(ctx context.Context) (total int, _ []string, err error) {
	err = s.client.SportsStat(ctx, s.historyStart(), s.to, func(payload huawei.Record) error {
		days := huawei.ParseDailyActivity(payload, s.zone)
		total += len(days)

		return addDailyActivity(ctx, days)
	})
	if err != nil {
		return total, nil, err
	}
	err = s.client.HealthStat(ctx, s.historyStart(), s.to, func(payload huawei.Record) error {
		days := huawei.ParseDailyHealth(payload, s.zone)
		total += len(days)

		return addDailyHealth(ctx, days)
	})
	if err != nil {
		return total, nil, err
	}

	return total, nil, setCursor(ctx, pastDays, s.to.UnixMilli(), nil)
}
