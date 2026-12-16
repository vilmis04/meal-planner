package feature_test

import (
	"context"
	"testing"

	"go.laravel.com/db"

	"app/rls"
	"app/tests"
)

func TestAUserReadsOnlyTheirOwnProfile(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	ada := tests.CreateUser(t, ctx, "ada@example.com")
	tests.CreateUser(t, ctx, "grace@example.com")

	ids, err := rls.UserValue(ctx, ada, func(ctx context.Context) ([]string, error) {
		return db.Select[string](ctx, "select id::text from public.profiles")
	})
	if err != nil {
		t.Fatal(err)
	}

	if len(ids) != 1 || ids[0] != ada {
		t.Fatalf("profiles visible to ada = %v, want only %s", ids, ada)
	}
}

func TestTheUserIdentityEndsWithItsTransaction(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	ada := tests.CreateUser(t, ctx, "ada@example.com")

	err := rls.AsUser(ctx, ada, func(ctx context.Context) error {
		uid, err := db.SelectOne[string](ctx, "select coalesce(auth.uid()::text, '')")
		if err != nil {
			return err
		}
		if uid != ada {
			t.Errorf("auth.uid() inside = %q, want %q", uid, ada)
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	role, err := db.SelectOne[string](ctx, "select current_user::text")
	if err != nil {
		t.Fatal(err)
	}
	uid, err := db.SelectOne[string](ctx, "select coalesce(auth.uid()::text, '')")
	if err != nil {
		t.Fatal(err)
	}

	if role == "authenticated" || uid != "" {
		t.Fatalf("after the transaction role = %q and auth.uid() = %q, want the owner and no user", role, uid)
	}
}

func TestTheServiceRoleSeesEveryProfile(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	tests.CreateUser(t, ctx, "ada@example.com")
	tests.CreateUser(t, ctx, "grace@example.com")

	count, err := rls.ServiceValue(ctx, func(ctx context.Context) (int, error) {
		return db.SelectOne[int](ctx, "select count(*) from public.profiles")
	})
	if err != nil {
		t.Fatal(err)
	}

	if count != 2 {
		t.Fatalf("profiles visible to the service role = %d, want 2", count)
	}
}
