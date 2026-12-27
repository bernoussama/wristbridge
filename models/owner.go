package models

import (
	"context"
	"fmt"
	"unicode/utf8"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/hash"
)

const ownerEmail = "owner@localhost"

// noPassword is not a valid hash, so nobody can sign in with it.
const noPassword = "!"

// FindOrCreateOwner returns the single user that tokens belong to.
func FindOrCreateOwner(ctx context.Context) (User, error) {
	now := date.Now(ctx)
	_, err := db.Table("users").Upsert(ctx, []db.Values{{
		"name": "Owner", "email": ownerEmail, "password": noPassword, "created_at": now, "updated_at": now,
	}}, []string{"email"}, []string{"email"})
	if err != nil {
		return User{}, err
	}

	return db.SelectOne[User](ctx, "select * from users where email = ?", ownerEmail)
}

// OwnerWithPassword returns the owner, or nil while no password is set.
func OwnerWithPassword(ctx context.Context) (*User, error) {
	owners, err := db.Select[User](ctx, "select * from users where email = ? and password <> ?", ownerEmail, noPassword)
	if err != nil || len(owners) == 0 {
		return nil, err
	}

	return &owners[0], nil
}

// MinPassword is the shortest password the owner may choose.
const MinPassword = 12

// PasswordProblem says why a password can't be used, or nothing if it can.
func PasswordProblem(password string) string {
	if utf8.RuneCountInString(password) < MinPassword || len(password) > hash.MaxBytes {
		return fmt.Sprintf("Use at least %d characters, and at most %d.", MinPassword, hash.MaxBytes)
	}

	return ""
}

// SetOwnerPassword replaces the password that connects apps.
func SetOwnerPassword(ctx context.Context, password string) error {
	owner, err := FindOrCreateOwner(ctx)
	if err != nil {
		return err
	}
	hashed, err := hash.Make(ctx, password)
	if err != nil {
		return err
	}
	_, err = db.Table("users").WhereEq("id", owner.ID).Update(ctx, db.Values{"password": hashed, "updated_at": date.Now(ctx)})

	return err
}
