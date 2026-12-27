package oauth

import (
	"context"
	"crypto/subtle"
	"log/slog"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/models"
)

// grant is one connection the owner allowed. It starts with a code that the app
// redeems once, and lives on through its refresh tokens.
type grant struct {
	ID            int64
	UserID        int64
	ClientID      string
	Scopes        db.JSON[[]string]
	RedirectURI   string `db:"redirect_uri"`
	CodeHash      string
	CodeChallenge string
	CodeExpiresAt time.Time
	RedeemedAt    *time.Time
	LastUsedAt    time.Time
	CreatedAt     time.Time
}

// Approval is what the owner allowed on the consent page.
type Approval struct {
	Client      Client
	RedirectURI string
	Challenge   string
	Sync        bool
}

// Approve records the owner's consent and returns the code for the app.
func Approve(ctx context.Context, owner models.User, a Approval) (string, error) {
	scopes := []string{ScopeRead}
	if a.Sync {
		scopes = append(scopes, ScopeSync)
	}
	code, hashed := newSecret()
	now := date.Now(ctx)
	a.Client.UsedAt = &now

	return code, db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Table("oauth_clients").Upsert(ctx, []db.Values{a.Client.row()},
			[]string{"client_id"}, []string{"name", "redirect_uris", "used_at"}); err != nil {
			return err
		}

		return db.Table("oauth_grants").Insert(ctx, db.Values{
			"user_id": owner.ID, "client_id": a.Client.ID, "scopes": db.NewJSON(scopes), "redirect_uri": a.RedirectURI,
			"code_hash": hashed, "code_challenge": a.Challenge, "code_expires_at": now.Add(codeLifetime),
			"last_used_at": now, "created_at": now,
		})
	})
}

// Tokens is a successful token response.
type Tokens struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
}

var errInvalidGrant = &Error{"invalid_grant", "The code or token is invalid, expired or already used."}

// Redeem exchanges a code for the first tokens.
func Redeem(ctx context.Context, client Client, code, redirectURI, verifier string) (Tokens, error) {
	var replayed int64
	tokens, err := db.TransactionValue(ctx, func(ctx context.Context) (Tokens, error) {
		g, err := db.SelectOne[grant](ctx, "select * from oauth_grants where code_hash = ? and client_id = ?", hash(code), client.ID)
		if db.IsNotFound(err) {
			return Tokens{}, errInvalidGrant
		}
		if err != nil {
			return Tokens{}, err
		}
		now := date.Now(ctx)
		if g.RedeemedAt != nil {
			replayed = g.ID
			return Tokens{}, errInvalidGrant
		}
		if !now.Before(g.CodeExpiresAt) || redirectURI != g.RedirectURI ||
			subtle.ConstantTimeCompare([]byte(challengeOf(verifier)), []byte(g.CodeChallenge)) != 1 {
			return Tokens{}, errInvalidGrant
		}
		if claimed, err := db.Table("oauth_grants").WhereEq("id", g.ID).WhereNull("redeemed_at").
			Update(ctx, db.Values{"redeemed_at": now}); err != nil || claimed != 1 {
			return Tokens{}, orInvalid(err)
		}

		return issue(ctx, g, client, now)
	})

	return tokens, endReplayed(ctx, replayed, client, err)
}

// Refresh swaps a refresh token for new tokens. Each works once: a second use
// means that someone copied it, so the whole connection ends.
func Refresh(ctx context.Context, client Client, refreshToken string) (Tokens, error) {
	var replayed int64
	tokens, err := db.TransactionValue(ctx, func(ctx context.Context) (Tokens, error) {
		row, err := db.SelectOne[struct {
			ID      int64
			GrantID int64
			SpentAt *time.Time
		}](ctx, `select t.id, t.grant_id, t.spent_at from oauth_tokens t join oauth_grants g on g.id = t.grant_id
			where t.refresh_hash = ? and g.client_id = ?`, hash(refreshToken), client.ID)
		if db.IsNotFound(err) {
			return Tokens{}, errInvalidGrant
		}
		if err != nil {
			return Tokens{}, err
		}
		if row.SpentAt != nil {
			replayed = row.GrantID
			return Tokens{}, errInvalidGrant
		}
		g, err := db.Table("oauth_grants").Find[grant](ctx, row.GrantID)
		if err != nil {
			return Tokens{}, err
		}
		now := date.Now(ctx)
		if now.Sub(g.LastUsedAt) >= maxIdle {
			return Tokens{}, errInvalidGrant
		}
		if claimed, err := db.Table("oauth_tokens").WhereEq("id", row.ID).WhereNull("spent_at").
			Update(ctx, db.Values{"spent_at": now}); err != nil || claimed != 1 {
			return Tokens{}, orInvalid(err)
		}

		return issue(ctx, g, client, now)
	})

	return tokens, endReplayed(ctx, replayed, client, err)
}

func orInvalid(err error) error {
	if err != nil {
		return err
	}

	return errInvalidGrant
}

// endReplayed ends a grant after the failed transaction has rolled back.
func endReplayed(ctx context.Context, grantID int64, client Client, err error) error {
	if grantID == 0 {
		return err
	}
	slog.WarnContext(ctx, "oauth: a used code or token came back, so its connection ended", "app", client.Name)
	if _, failed := Disconnect(ctx, grantID); failed != nil {
		return failed
	}

	return err
}

func issue(ctx context.Context, g grant, client Client, now time.Time) (Tokens, error) {
	owner, err := db.Table("users").Find[models.User](ctx, g.UserID)
	if err != nil {
		return Tokens{}, err
	}
	access, err := auth.CreateToken(ctx, &owner, client.Name, auth.WithScopes(append([]string{Marker}, g.Scopes.V...)...), auth.ExpiresIn(AccessLifetime))
	if err != nil {
		return Tokens{}, err
	}
	refresh, hashed := newSecret()
	if err := db.Table("oauth_tokens").Insert(ctx, db.Values{
		"grant_id": g.ID, "refresh_hash": hashed, "access_hash": hash(access.PlainText()), "access_token_id": access.Token.ID, "created_at": now,
	}); err != nil {
		return Tokens{}, err
	}
	if _, err := db.Table("oauth_grants").WhereEq("id", g.ID).Update(ctx, db.Values{"last_used_at": now}); err != nil {
		return Tokens{}, err
	}

	if _, err := db.Table("oauth_clients").WhereEq("client_id", client.ID).Update(ctx, db.Values{"used_at": now}); err != nil {
		return Tokens{}, err
	}

	return Tokens{
		AccessToken: access.PlainText(), TokenType: "Bearer", ExpiresIn: int(AccessLifetime.Seconds()),
		RefreshToken: refresh, Scope: strings.Join(g.Scopes.V, " "),
	}, nil
}

// Revoke ends the connection that an access or refresh token of the app belongs
// to. An unknown token is not an error, as RFC 7009 requires.
func Revoke(ctx context.Context, client Client, token string) error {
	ids, err := db.Select[int64](ctx, `select g.id from oauth_grants g join oauth_tokens t on t.grant_id = g.id
		where g.client_id = ? and (t.refresh_hash = ? or t.access_hash = ?)`, client.ID, hash(token), hash(token))
	if err != nil || len(ids) == 0 {
		return err
	}
	_, err = Disconnect(ctx, ids[0])

	return err
}

// Connection is a connected app, as the owner sees it.
type Connection struct {
	ID          int64
	App         string
	RedirectURI string `db:"redirect_uri"`
	Scopes      db.JSON[[]string]
	CreatedAt   time.Time
	AskedAt     *time.Time `db:"-"` // The newest request, if any.
}

// Connections lists the apps that still have access.
func Connections(ctx context.Context) ([]Connection, error) {
	connections, err := db.Select[Connection](ctx, `select g.id, c.name as app, g.redirect_uri, g.scopes, g.created_at, g.last_used_at
		from oauth_grants g join oauth_clients c on c.client_id = g.client_id
		where g.redeemed_at is not null and g.last_used_at > ? order by g.id`, date.Now(ctx).Add(-maxIdle))
	if err != nil {
		return nil, err
	}
	// Requests are recorded on the access tokens, not on the connection.
	uses, err := db.Select[struct {
		GrantID    int64
		LastUsedAt time.Time
	}](ctx, `select t.grant_id, p.last_used_at from oauth_tokens t
		join personal_access_tokens p on p.id = t.access_token_id where p.last_used_at is not null`)
	for i := range connections {
		for _, use := range uses {
			asked := connections[i].AskedAt
			if use.GrantID == connections[i].ID && (asked == nil || use.LastUsedAt.After(*asked)) {
				connections[i].AskedAt = &use.LastUsedAt
			}
		}
	}

	return connections, err
}

// Disconnect ends one connection at once, and says whether it existed.
func Disconnect(ctx context.Context, id int64) (bool, error) {
	ended, err := disconnect(ctx, "id = ?", id)

	return ended > 0, err
}

// DisconnectAll ends every connection, including ones the app has yet to finish.
func DisconnectAll(ctx context.Context) error {
	_, err := disconnect(ctx, "1 = 1")

	return err
}

func disconnect(ctx context.Context, where string, args ...any) (int64, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) (int64, error) {
		if _, err := db.Exec(ctx, `delete from personal_access_tokens where id in (select access_token_id from oauth_tokens
			where grant_id in (select id from oauth_grants where `+where+`))`, args...); err != nil {
			return 0, err
		}

		return db.Table("oauth_grants").WhereRaw(where, args...).Delete(ctx)
	})
}

// Prune deletes what can no longer be used. Expiry never depends on it.
func Prune(ctx context.Context) error {
	now := date.Now(ctx)
	if _, err := disconnect(ctx, "redeemed_at is null and code_expires_at <= ? or last_used_at <= ?", now, now.Add(-maxIdle)); err != nil {
		return err
	}
	if _, err := db.Table("oauth_tokens").Where("spent_at", "<=", now.Add(-maxIdle)).Delete(ctx); err != nil {
		return err
	}
	_, err := db.Exec(ctx, `delete from oauth_clients where coalesce(used_at <= ?, created_at <= ?)
		and client_id not in (select client_id from oauth_grants)`, now.Add(-formerLifetime), now.Add(-unusedLifetime))

	return err
}
