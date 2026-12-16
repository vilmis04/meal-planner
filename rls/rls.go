// Package rls runs queries the way Supabase's API did, so the database's row level security policies and its
// security definer functions decide what a person may read and change, exactly as before the move to Go.
//
// AsUser opens a transaction, switches it to the `authenticated` role and puts the user in `request.jwt.claims`,
// where auth.uid() reads them (database/migrations/sql/20261001000000_supabase_compat.sql). AsService does the same
// with the `service_role` role, which bypasses row level security, for scheduled work that acts for no one.
//
// Both settings are local to the transaction: they end with it, so a pooled connection never carries one person's
// identity to the next request. Before the transaction ends, the changes it made to shopping lists are handed to
// shoppinglive, which sends them once it commits.
package rls

import (
	"context"
	"encoding/json"

	"go.laravel.com/db"

	"app/shoppinglive"
)

const (
	roleAuthenticated = "authenticated"
	roleService       = "service_role"
)

// AsUser runs fn in a transaction as the given user.
func AsUser(ctx context.Context, userID string, fn func(context.Context) error) error {
	return run(ctx, roleAuthenticated, map[string]string{"sub": userID, "role": roleAuthenticated}, fn)
}

// AsService runs fn in a transaction as the service role, which row level security does not limit.
func AsService(ctx context.Context, fn func(context.Context) error) error {
	return run(ctx, roleService, map[string]string{"role": roleService}, fn)
}

// UserValue runs fn as the given user and returns its value.
func UserValue[T any](ctx context.Context, userID string, fn func(context.Context) (T, error)) (T, error) {
	var value T
	err := AsUser(ctx, userID, func(ctx context.Context) error {
		var err error
		value, err = fn(ctx)
		return err
	})

	return value, err
}

// ServiceValue runs fn as the service role and returns its value.
func ServiceValue[T any](ctx context.Context, fn func(context.Context) (T, error)) (T, error) {
	var value T
	err := AsService(ctx, func(ctx context.Context) error {
		var err error
		value, err = fn(ctx)
		return err
	})

	return value, err
}

func run(ctx context.Context, role string, claims map[string]string, fn func(context.Context) error) error {
	encoded, err := json.Marshal(claims)
	if err != nil {
		return err
	}

	return db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx,
			"select set_config('request.jwt.claims', ?, true), set_config('role', ?, true)",
			string(encoded), role,
		); err != nil {
			return err
		}

		if err := fn(ctx); err != nil {
			return err
		}

		if err := shoppinglive.SendRecorded(ctx); err != nil {
			return err
		}

		// Inside an outer transaction (a test's, or a caller's) the settings would outlive this one, so they are put
		// back before it ends.
		_, err := db.Exec(ctx, "select set_config('request.jwt.claims', '', true), set_config('role', 'none', true)")

		return err
	})
}
