// Package health keeps a local copy of one Huawei Health account and answers questions about it.
package health

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/huawei"
)

var (
	ErrBusy      = errors.New("another sync is already running; try again in a minute")
	ErrNotLinked = errors.New("no Huawei account is linked; connect one on the server's web page")
)

type Service struct {
	Zone           *time.Location
	Transport      http.RoundTripper
	LoginTransport http.RoundTripper
	RequestDelay   time.Duration
	// SyncAfter is how old data may be before a question fetches it again. 0 never does.
	SyncAfter time.Duration
}

// SaveTokens stores the account encrypted with the application key.
func SaveTokens(ctx context.Context, tokens huawei.Tokens) error {
	credentials, err := crypt.EncryptString(ctx, huawei.JSON(tokens))
	if err != nil {
		return err
	}

	// Huawei has already replaced the old tokens, so save the new ones even if
	// the caller hung up.
	return upsert(context.WithoutCancel(ctx), "huawei_accounts", "id", []db.Values{{
		"id": 1, "credentials": credentials, "updated_at": timestamp(ctx),
	}})
}

func loadTokens(ctx context.Context) (huawei.Tokens, error) {
	credentials, err := db.SelectOne[string](ctx, "select credentials from huawei_accounts where id = 1")
	if db.IsNotFound(err) {
		return huawei.Tokens{}, ErrNotLinked
	}
	if err != nil {
		return huawei.Tokens{}, err
	}
	plain, err := crypt.DecryptString(ctx, credentials)
	if err != nil {
		return huawei.Tokens{}, err
	}

	return huawei.ParseTokens([]byte(plain))
}

// accountLock guards the tokens across processes.
func accountLock() *cache.AtomicLock { return cache.Lock("huawei-sync", 15*time.Minute) }

// LinkAccount replaces the linked account. A running sync could save the old
// account's tokens over the new ones, so it waits for one to finish.
func LinkAccount(ctx context.Context, tokens huawei.Tokens) error {
	err := accountLock().BlockRun(ctx, 75*time.Second, func(ctx context.Context) error {
		return SaveTokens(ctx, tokens)
	})
	if _, busy := errors.AsType[*cache.LockTimeoutError](err); busy {
		return ErrBusy
	}

	return err
}

// SyncIfDue syncs a linked account that no run has started for within every.
func (s Service) SyncIfDue(ctx context.Context, every time.Duration) error {
	if _, err := loadTokens(ctx); errors.Is(err, ErrNotLinked) {
		return nil
	} else if err != nil {
		return err
	}
	recent, err := db.Select[string](ctx, `select started_at from sync_runs where started_at > ? and finished_at is not null
			and coalesce(error, '') not like '%context canceled%' limit 1`,
		date.Now(ctx).Add(-every).UTC().Format(time.RFC3339))
	if err != nil || len(recent) > 0 {
		return err
	}
	slog.InfoContext(ctx, "syncing from Huawei")
	run, err := s.Sync(ctx, SyncOptions{})
	if errors.Is(err, ErrBusy) {
		slog.InfoContext(ctx, "sync skipped: another one is running, or was killed less than 15 minutes ago")

		return nil
	}
	summary := []any{"status", run.Status}
	for _, domain := range run.Domains {
		summary = append(summary, domain.Domain, domain.Records)
		if len(domain.Warnings) > 0 {
			summary = append(summary, domain.Domain+"_warnings", strings.Join(domain.Warnings, "; "))
		}
	}
	slog.InfoContext(ctx, "synced from Huawei", summary...)

	return err
}

// Freshen syncs before a question when no run is newer than SyncAfter. A sync
// that takes longer than wait carries on after Freshen returns.
func (s Service) Freshen(ctx context.Context, wait time.Duration) {
	if s.SyncAfter <= 0 {
		return
	}
	done := make(chan struct{})
	laravel.Background(ctx, func(ctx context.Context) error {
		defer close(done)

		return s.SyncIfDue(ctx, s.SyncAfter)
	})
	select {
	case <-done:
	case <-time.After(wait):
	case <-ctx.Done():
	}
}

// Sync copies new data from Huawei. Only one sync runs at a time, across
// processes, because two could each refresh the tokens and lock the other out.
func (s Service) Sync(ctx context.Context, options SyncOptions) (Run, error) {
	var run Run
	acquired, err := accountLock().Run(ctx, func(ctx context.Context) error {
		tokens, err := loadTokens(ctx)
		if err != nil {
			return err
		}
		client := huawei.NewClient(tokens, SaveTokens, s.Transport, s.RequestDelay)
		run, err = syncAll(ctx, client, s.Zone, options)

		return err
	})
	if err == nil && !acquired {
		err = ErrBusy
	}

	return run, err
}

func timestamp(ctx context.Context) string {
	return date.Now(ctx).UTC().Format(time.RFC3339)
}

// LastRun is the newest sync, for the web page.
type LastRun struct {
	Running   bool
	StartedAt time.Time
	Status    string
	Problem   string
}

// LastRun returns nil before the first sync.
func (s Service) LastRun(ctx context.Context) (*LastRun, error) {
	rows, err := db.Select[struct {
		StartedAt string  `db:"started_at"`
		Finished  *string `db:"finished_at"`
		Status    string
		Error     *string
	}](ctx, "select started_at, finished_at, status, error from sync_runs order by id desc limit 1")
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	started, err := time.Parse(time.RFC3339, rows[0].StartedAt)
	if err != nil {
		return nil, err
	}
	// A run that was killed never finishes; it counts as running only while it holds the lock.
	run := &LastRun{StartedAt: started, Status: rows[0].Status,
		Running: rows[0].Finished == nil && date.Now(ctx).Sub(started) < 15*time.Minute}
	if rows[0].Error != nil {
		run.Problem = *rows[0].Error
	}

	return run, nil
}
