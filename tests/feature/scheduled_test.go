package feature_test

import (
	"testing"
	"time"

	"go.laravel.com/db"

	"app/tests"
)

func TestScheduledPlansAreMadeOnceOnTheRunDay(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	ada := tests.CreateUser(t, ctx, "ada@example.com")
	grace := tests.CreateUser(t, ctx, "grace@example.com")
	today := int(time.Now().UTC().Weekday())
	if today == 0 {
		today = 7
	}
	tomorrow := today%7 + 1

	if _, err := db.Exec(ctx, `
		insert into public.plan_schedules (kind, user_id, is_enabled, create_weekday, start_weekday, day_count, time_zone)
		values ('individual', ?::uuid, true, ?, 1, 3, 'UTC'), ('individual', ?::uuid, true, ?, 1, 3, 'UTC')`,
		ada, today, grace, tomorrow); err != nil {
		t.Fatal(err)
	}

	client.Command("plans:create-scheduled").AssertSuccessful().AssertErrorOutputContains("2 schedules: 1 plans created, 0 existed")
	client.Command("plans:create-scheduled").AssertSuccessful().AssertErrorOutputContains("0 plans created, 1 existed")

	filled, err := db.SelectOne[int](ctx, `
		select count(*) from public.meal_plan_slots s join public.meal_plans p on p.id = s.plan_id
		where p.user_id = ?::uuid and s.recipe_id is not null`, ada)
	if err != nil || filled == 0 {
		t.Fatalf("filled slots of ada's scheduled plan = %d (%v), want some", filled, err)
	}
	notices, err := db.SelectOne[int](ctx, "select count(*) from public.notifications where user_id = ?::uuid", ada)
	if err != nil || notices != 1 {
		t.Fatalf("ada's notices = %d (%v), want 1", notices, err)
	}
	listed, err := db.SelectOne[int](ctx, `
		select count(*) from public.shopping_items i join public.shopping_lists l on l.id = i.list_id
		join public.meal_plans p on p.id = l.plan_id where p.user_id = ?::uuid`, ada)
	if err != nil || listed == 0 {
		t.Fatalf("items on ada's scheduled list = %d (%v), want some", listed, err)
	}
}

func TestScheduledPlansLeaveDeletedAndCoveredPeriodsAlone(t *testing.T) {
	client := tests.New(t)
	client.PostJSON("/register", map[string]string{"email": "ada@example.com", "password": "correct horse"}).AssertOK()
	ctx := client.Context()
	today := int(time.Now().UTC().Weekday())
	if today == 0 {
		today = 7
	}
	if _, err := db.Exec(ctx, `
		insert into public.plan_schedules (kind, user_id, is_enabled, create_weekday, start_weekday, day_count, time_zone)
		select 'individual', id, true, ?, 1, 3, 'UTC' from auth.users where email = 'ada@example.com'`, today); err != nil {
		t.Fatal(err)
	}

	client.Command("plans:create-scheduled").AssertSuccessful().AssertErrorOutputContains("1 plans created")
	planID, err := db.SelectOne[string](ctx, "select id::text from public.meal_plans")
	if err != nil {
		t.Fatal(err)
	}
	startDate, err := db.SelectOne[string](ctx, "select start_date::text from public.meal_plans")
	if err != nil {
		t.Fatal(err)
	}

	// The message the gateway refuses the call with; empty when it went through.
	call := func(function string, arguments map[string]any) string {
		answer := client.PostJSON("/data/rpc/"+function, arguments).JSON[gatewayAnswer[any]]()
		if answer.Error != nil {
			return answer.Error.Message
		}
		return ""
	}
	deletion := map[string]any{"target_plan_id": planID}
	if message := call("delete_meal_plan", deletion); message != "" {
		t.Fatalf("deleting the plan: %s", message)
	}
	if message := call("delete_meal_plan", deletion); message != "plan_not_found" {
		t.Fatalf("deleting it again: %q, want plan_not_found", message)
	}
	client.Command("plans:create-scheduled").AssertSuccessful().AssertErrorOutputContains("0 plans created, 0 existed, 0 disabled, 1 skipped")

	// The schedule forgets the deleted period, but now a plan made by hand covers its days.
	if _, err := db.Exec(ctx, "update public.plan_schedules set skipped_start_date = null"); err != nil {
		t.Fatal(err)
	}
	plan := map[string]any{"plan_kind": "individual", "plan_start_date": startDate, "plan_day_count": 7}
	if message := call("create_meal_plan", plan); message != "" {
		t.Fatalf("creating a plan by hand: %s", message)
	}
	if message := call("create_meal_plan", plan); message != "plan_overlaps" {
		t.Fatalf("creating a second plan for the days: %q, want plan_overlaps", message)
	}
	client.Command("plans:create-scheduled").AssertSuccessful().AssertErrorOutputContains("0 plans created, 1 existed")
}
