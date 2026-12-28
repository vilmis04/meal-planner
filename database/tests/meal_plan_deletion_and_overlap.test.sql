-- One plan per owner and day (plan_overlaps), deleting a plan (delete_meal_plan()), and what the scheduled job does
-- about both.
-- Run with `npm run test:db` (see README, "Testing and CI").
begin;
create extension if not exists pgtap with schema extensions;
set search_path = public, extensions;

select plan(31);

-- Fixtures: Ana (owner) and Monika share a household; Jonas has none; Ola owns another.
insert into auth.users (id, email, raw_user_meta_data) values
  ('00000000-0000-0000-0000-000000000001', 'ana@example.com', '{"full_name": "Ana"}'),
  ('00000000-0000-0000-0000-000000000002', 'monika@example.com', '{"full_name": "Monika"}'),
  ('00000000-0000-0000-0000-000000000004', 'jonas@example.com', '{"full_name": "Jonas"}'),
  ('00000000-0000-0000-0000-000000000007', 'ola@example.com', '{"full_name": "Ola"}');
insert into public.households (id, name) values
  ('00000000-0000-0000-0000-0000000000f1', 'Home'),
  ('00000000-0000-0000-0000-0000000000f3', 'Other');
insert into public.household_members (household_id, user_id, role) values
  ('00000000-0000-0000-0000-0000000000f1', '00000000-0000-0000-0000-000000000001', 'owner'),
  ('00000000-0000-0000-0000-0000000000f1', '00000000-0000-0000-0000-000000000002', 'member'),
  ('00000000-0000-0000-0000-0000000000f3', '00000000-0000-0000-0000-000000000007', 'owner');

create temporary table created (label text primary key, id uuid) on commit drop;
grant all on created to anon, authenticated, service_role;
create function pg_temp.id_of(item_label text) returns uuid language sql stable as $$
  select id from created where label = item_label
$$;

-- Overlaps
set local role authenticated;
set local request.jwt.claims = '{"sub": "00000000-0000-0000-0000-000000000001", "role": "authenticated"}';
insert into created values ('home', public.create_meal_plan('household', '2026-12-28', 7));
select throws_ok(
  $$ select public.create_meal_plan('household', '2026-12-28', 7) $$,
  'P0001', 'plan_overlaps', 'a household has one plan for the same days');
select throws_ok(
  $$ select public.create_meal_plan('household', '2027-01-03', 1) $$,
  'P0001', 'plan_overlaps', 'sharing the last day is an overlap');
select throws_ok(
  $$ select public.create_meal_plan('household', '2026-12-22', 7) $$,
  'P0001', 'plan_overlaps', 'and so is sharing the first');
select throws_ok(
  $$ select public.create_meal_plan('household', '2026-12-30', 1) $$,
  'P0001', 'plan_overlaps', 'and a plan within the other');
select throws_ok(
  $$ select public.create_meal_plan('household', '2026-12-25', 14) $$,
  'P0001', 'plan_overlaps', 'and a plan around it');
select lives_ok(
  $$ select public.create_meal_plan('household', '2027-01-04', 1) $$, 'the day after it is free');
select lives_ok(
  $$ select public.create_meal_plan('household', '2026-12-27', 1) $$, 'and the day before');
set local request.jwt.claims = '{"sub": "00000000-0000-0000-0000-000000000002", "role": "authenticated"}';
select throws_ok(
  $$ select public.create_meal_plan('household', '2026-12-28', 7, true, true,
       array['00000000-0000-0000-0000-000000000002'::uuid]) $$,
  'P0001', 'plan_overlaps', 'whoever makes it and whoever eats from it');
insert into created values ('monika', public.create_meal_plan('individual', '2026-12-28', 7));
select isnt(pg_temp.id_of('monika'), null, 'a member''s own plan may share days with the household''s (E7)');
select throws_ok(
  $$ select public.create_meal_plan('individual', '2026-12-28', 7) $$,
  'P0001', 'plan_overlaps', 'but not with another plan of their own');
set local request.jwt.claims = '{"sub": "00000000-0000-0000-0000-000000000007", "role": "authenticated"}';
select lives_ok(
  $$ select public.create_meal_plan('household', '2026-12-28', 7) $$, 'another household''s plans are not in the way');
select throws_ok(
  $$ select public.find_overlapping_meal_plan(null, '00000000-0000-0000-0000-0000000000f1', '2026-12-28', 7) $$,
  '42501', null, 'nobody can ask which days another household has planned');

-- Deleting: only what the caller can change
select throws_ok(
  format($$ select public.delete_meal_plan(%L) $$, pg_temp.id_of('home')),
  'P0001', 'plan_not_found', 'someone outside the household cannot delete its plan');
set local request.jwt.claims = '{"sub": "00000000-0000-0000-0000-000000000001", "role": "authenticated"}';
select throws_ok(
  format($$ select public.delete_meal_plan(%L) $$, pg_temp.id_of('monika')),
  'P0001', 'plan_not_found', 'nor can a member delete another member''s own plan');
select throws_ok(
  $$ delete from public.meal_plans $$, '42501', null, 'plans are deleted through the function only');
set local role anon;
set local request.jwt.claims = '';
select throws_ok(
  format($$ select public.delete_meal_plan(%L) $$, pg_temp.id_of('home')),
  '42501', null, 'a signed-out visitor cannot delete a plan');
set local role authenticated;
select throws_ok(
  format($$ select public.delete_meal_plan(%L) $$, pg_temp.id_of('home')),
  '28000', 'not_authenticated', 'nor can a session without a user');

-- Plans that already overlapped before the check: one of them can be deleted, and the other stays whole
reset role;
alter table public.meal_plans disable trigger meal_plans_refuse_overlap;
insert into public.meal_plans (id, kind, household_id, start_date, day_count) values
  ('00000000-0000-0000-0000-0000000000d1', 'household', '00000000-0000-0000-0000-0000000000f1', '2026-12-28', 7);
alter table public.meal_plans enable trigger meal_plans_refuse_overlap;
set local role authenticated;
set local request.jwt.claims = '{"sub": "00000000-0000-0000-0000-000000000002", "role": "authenticated"}';
select public.add_shopping_item(
  (select id from public.shopping_lists where plan_id = pg_temp.id_of('home')), gen_random_uuid(), 'Milk', 'other');
select lives_ok(
  format($$ select public.delete_meal_plan(%L) $$, pg_temp.id_of('home')),
  'any member deletes a household plan, duplicates included');
select is(
  (select count(*)::int from public.meal_plans where id = '00000000-0000-0000-0000-0000000000d1'), 1,
  'the other plan for those days stays');
select throws_ok(
  format($$ select public.delete_meal_plan(%L) $$, pg_temp.id_of('home')),
  'P0001', 'plan_not_found', 'a deleted plan cannot be deleted again');
select lives_ok($$ select public.delete_meal_plan('00000000-0000-0000-0000-0000000000d1') $$, 'the other one goes too');
select lives_ok(
  $$ select public.create_meal_plan('household', '2026-12-28', 7) $$, 'and the days are free again');
reset role;
select is(
  (select count(*)::int from public.meal_plan_slots where plan_id = pg_temp.id_of('home'))
  + (select count(*)::int from public.meal_plan_participants where plan_id = pg_temp.id_of('home'))
  + (select count(*)::int from public.shopping_lists where plan_id = pg_temp.id_of('home'))
  + (select count(*)::int from public.shopping_items where name = 'Milk'), 0,
  'the plan''s slots, participants and shopping list went with it');

-- The scheduled job
set local role authenticated;
set local request.jwt.claims = '{"sub": "00000000-0000-0000-0000-000000000004", "role": "authenticated"}';
insert into created values
  ('schedule', public.save_plan_schedule('individual', true, 6, 1, 7, true, 'Europe/Vilnius')),
  ('by-hand', public.create_meal_plan('individual', '2026-12-30', 1));
set local role service_role;
select results_eq(
  format($$ select meal_plan_id, is_created from public.create_scheduled_meal_plan(%L, '2026-12-28') $$, pg_temp.id_of('schedule')),
  format($$ values (%L::uuid, false) $$, pg_temp.id_of('by-hand')),
  'the job leaves a period alone when a plan made by hand covers some of its days');
insert into created
  select 'scheduled', meal_plan_id from public.create_scheduled_meal_plan(pg_temp.id_of('schedule'), '2027-01-04');
insert into created
  select 'later', meal_plan_id from public.create_scheduled_meal_plan(pg_temp.id_of('schedule'), '2027-01-11');
set local role authenticated;
select public.delete_meal_plan(pg_temp.id_of('by-hand'));
reset role;
select is(
  (select skipped_start_date from public.plan_schedules where id = pg_temp.id_of('schedule')), null,
  'deleting a plan made by hand skips no period');
set local role authenticated;
select lives_ok(
  format($$ select public.delete_meal_plan(%L) $$, pg_temp.id_of('later')), 'Jonas deletes a scheduled plan');
set local role service_role;
select throws_ok(
  format($$ select * from public.create_scheduled_meal_plan(%L, '2027-01-11') $$, pg_temp.id_of('schedule')),
  'P0001', 'schedule_period_skipped', 'the job does not make it again');
set local role authenticated;
select lives_ok(
  format($$ select public.delete_meal_plan(%L) $$, pg_temp.id_of('scheduled')), 'he deletes the one before it');
set local role service_role;
select throws_ok(
  format($$ select * from public.create_scheduled_meal_plan(%L, '2027-01-11') $$, pg_temp.id_of('schedule')),
  'P0001', 'schedule_period_skipped', 'which does not bring the later one back');
select results_eq(
  format($$ select is_created from public.create_scheduled_meal_plan(%L, '2027-01-18') $$, pg_temp.id_of('schedule')),
  $$ values (true) $$, 'the next period gets its plan as usual');
set local role authenticated;
select lives_ok(
  $$ select public.create_meal_plan('individual', '2027-01-11', 7) $$,
  'and he can still make a plan for the skipped days himself');

select * from finish();
rollback;
