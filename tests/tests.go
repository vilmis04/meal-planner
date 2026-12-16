package tests

import (
	"context"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"app/bootstrap"
)

func New(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
	with = append([]laraveltest.Option{
		laraveltest.Env(map[string]string{
			"APP_ENV":              "testing",
			"APP_DEBUG":            "true",
			"BCRYPT_ROUNDS":        "4",
			"BROADCAST_CONNECTION": "discard",
			"CACHE_STORE":          "memory",
			"FEATURE_STORE":        "memory",
			"INERTIA_SSR":          "false",
			"MAIL_MAILER":          "log",
			"OTEL_SDK_DISABLED":    "true",
			"QUEUE_CONNECTION":     "sync",
			"SESSION_DRIVER":       "memory",
			"GEMINI_API_KEY":       "",
		}),
		laraveltest.RefreshDatabase,
	}, with...)

	return laraveltest.New(t, bootstrap.Options(), with...)
}

// CreateUser adds an account the way sign-up does, so the database's trigger gives it a profile, and returns its ID.
func CreateUser(t testing.TB, ctx context.Context, email string) string {
	t.Helper()

	id, err := db.SelectOne[string](ctx, "insert into auth.users (email) values (?) returning id::text", email)
	if err != nil {
		t.Fatalf("create user %s: %v", email, err)
	}

	return id
}
