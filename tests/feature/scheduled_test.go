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
