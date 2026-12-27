package health

import (
	"context"
	"errors"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/huawei"
)

type LinkStatus string

const (
	NotLinked   LinkStatus = "none"
	Linked      LinkStatus = "linked"
	LinkExpired LinkStatus = "expired"
)

type Link struct {
	Status    LinkStatus `json:"status"`
	ExpiresAt *time.Time `json:"expiresAt"`
}

// Link says whether the server can still read the Huawei account.
func (s Service) Link(ctx context.Context) (Link, error) {
	tokens, err := loadTokens(ctx)
	if errors.Is(err, ErrNotLinked) {
		return Link{Status: NotLinked}, nil
	}
	if err != nil {
		return Link{}, err
	}
	link := Link{Status: Linked}
	if tokens.RefreshExpiresAt > 0 {
		link.ExpiresAt = new(time.Unix(int64(tokens.RefreshExpiresAt), 0).UTC())
	}

	// Huawei can also end a sign-in early, which shows up as a failed sync.
	rejected, err := db.Select[string](ctx, `
		select coalesce(error, '') from sync_runs
		where finished_at >= (select updated_at from huawei_accounts where id = 1)
		order by id desc limit 1`)
	if err != nil {
		return Link{}, err
	}
	if tokens.RefreshExpired(date.Now(ctx)) || len(rejected) > 0 && strings.Contains(rejected[0], huawei.ErrAuth.Error()) {
		link.Status = LinkExpired
	}

	return link, nil
}
