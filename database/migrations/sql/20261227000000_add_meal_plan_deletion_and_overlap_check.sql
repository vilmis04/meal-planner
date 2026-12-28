-- One plan per owner and day, and deleting a plan.
--   * A household has at most one plan for a day, and so does a person: a trigger refuses a new plan that shares a day
--     with another one of the same owner (plan_overlaps). A household plan and an individual plan may still share days
--     (E7). It is a trigger rather than an exclusion constraint because plans that already overlap must be able to
--     stay until someone deletes one.
--   * delete_meal_plan() deletes a plan for whoever can change it. Everything that belongs to the plan (slots,
--     participants, shopping list, purchases, notices, skips) goes with it by cascade.
--   * plan_schedules gains skipped_start_date: the job runs every hour of its run day, so without it a scheduled plan
--     deleted that day would be back within the hour.
--   * create_scheduled_meal_plan() returns a plan already covering some of the days instead of adding a second one, and
--     raises schedule_period_skipped for a period whose plan was deleted.
-- No signature changes. Every statement can run again.

-- A plan of the same owner sharing a day with the given ones, or null. It first takes a lock per owner, held until the
-- transaction ends, so two plans made at the same moment cannot both find nothing.
create or replace function public.find_overlapping_meal_plan(
  owner_user_id uuid,
  owner_household_id uuid,
  period_start_date date,
  period_day_count integer
)
returns uuid
language plpgsql
security definer
set search_path = ''
as $$
declare
  overlapping_plan_id uuid;
begin
  perform pg_advisory_xact_lock(
    hashtextextended('meal_plans:' || coalesce(owner_household_id, owner_user_id)::text, 0)
  );

  select plans.id into overlapping_plan_id
  from public.meal_plans as plans
  where (plans.household_id = owner_household_id or plans.user_id = owner_user_id)
    and plans.start_date < period_start_date + period_day_count
    and plans.end_date >= period_start_date
  order by plans.start_date, plans.created_at
  limit 1;

  return overlapping_plan_id;
end;
$$;

-- It answers for any owner, so only the functions below may ask.
revoke execute on function public.find_overlapping_meal_plan(uuid, uuid, date, integer)
  from public, anon, authenticated, service_role;

create or replace function public.refuse_overlapping_meal_plan()
returns trigger
language plpgsql
security definer
set search_path = ''
as $$
begin
  if public.find_overlapping_meal_plan(new.user_id, new.household_id, new.start_date, new.day_count) is not null then
    raise exception 'plan_overlaps' using errcode = 'P0001';
  end if;
  return new;
end;
$$;

revoke execute on function public.refuse_overlapping_meal_plan() from public, anon, authenticated;

-- Inserts only: a plan's owner and days never change.
drop trigger if exists meal_plans_refuse_overlap on public.meal_plans;
create trigger meal_plans_refuse_overlap
  before insert on public.meal_plans
  for each row execute function public.refuse_overlapping_meal_plan();

-- The start date of the last scheduled plan someone deleted, which the job does not make again.
alter table public.plan_schedules add column if not exists skipped_start_date date;

-- Deletes a plan the caller can change: their own, or their household's. Someone else's plan reads as plan_not_found.
create or replace function public.delete_meal_plan(target_plan_id uuid)
returns void
language plpgsql
security definer
set search_path = ''
as $$
declare
  deleted_schedule_id uuid;
  deleted_start_date date;
begin
  if (select auth.uid()) is null then
    raise exception 'not_authenticated' using errcode = '28000';
  end if;

  if not public.can_access_meal_plan(target_plan_id) then
    raise exception 'plan_not_found' using errcode = 'P0001';
  end if;

  delete from public.meal_plans
  where id = target_plan_id
  returning schedule_id, start_date into deleted_schedule_id, deleted_start_date;

  -- Someone else deleted it meanwhile.
  if not found then
    raise exception 'plan_not_found' using errcode = 'P0001';
  end if;

  -- The latest period wins, so deleting an older plan afterwards does not bring the newer one back.
  update public.plan_schedules
  set skipped_start_date = greatest(skipped_start_date, deleted_start_date)
  where id = deleted_schedule_id;
end;
$$;

revoke execute on function public.delete_meal_plan(uuid) from public, anon;
grant execute on function public.delete_meal_plan(uuid) to authenticated;

-- H2's create_scheduled_meal_plan(), unchanged but for the skipped period and the plan already covering its days.
create or replace function public.create_scheduled_meal_plan(target_schedule_id uuid, plan_start_date date)
returns table (meal_plan_id uuid, is_created boolean)
language plpgsql
security definer
set search_path = ''
as $$
declare
  schedule public.plan_schedules%rowtype;
  participant_ids uuid[];
  new_plan_id uuid;
begin
  if plan_start_date is null then
    raise exception 'invalid_start_date' using errcode = '22023';
  end if;

  select * into schedule
  from public.plan_schedules
  where id = target_schedule_id
  for share;

  if not found then
    raise exception 'schedule_not_found' using errcode = 'P0001';
  end if;

  -- Turned off after the job read it.
  if not schedule.is_enabled then
    raise exception 'schedule_disabled' using errcode = 'P0001';
  end if;

  select plans.id into new_plan_id
  from public.meal_plans as plans
  where plans.schedule_id = target_schedule_id and plans.start_date = plan_start_date;

  if new_plan_id is not null then
    return query select new_plan_id, false;
    return;
  end if;

  if schedule.skipped_start_date = plan_start_date then
    raise exception 'schedule_period_skipped' using errcode = 'P0001';
  end if;

  new_plan_id := public.find_overlapping_meal_plan(
    schedule.user_id, schedule.household_id, plan_start_date, schedule.day_count
  );
  if new_plan_id is not null then
    return query select new_plan_id, false;
    return;
  end if;

  if schedule.kind = 'individual' then
    participant_ids := array[schedule.user_id];
  elsif schedule.includes_all_members then
    select array_agg(members.user_id) into participant_ids
    from public.household_members as members
    where members.household_id = schedule.household_id;
  else
    select array_agg(chosen.user_id) into participant_ids
    from public.plan_schedule_participants as chosen
    join public.household_members as members
      on members.household_id = schedule.household_id and members.user_id = chosen.user_id
    where chosen.schedule_id = target_schedule_id;
  end if;

  if participant_ids is null then
    raise exception 'no_participants' using errcode = 'P0001';
  end if;

  insert into public.meal_plans (
    kind, user_id, household_id, created_by, start_date, day_count, snacks_on_list, schedule_id
  )
  values (
    schedule.kind,
    schedule.user_id,
    schedule.household_id,
    null,
    plan_start_date,
    schedule.day_count,
    schedule.snacks_on_list,
    target_schedule_id
  )
  on conflict (schedule_id, start_date) do nothing
  returning id into new_plan_id;

  -- Another run made it between the look above and the insert.
  if new_plan_id is null then
    return query
      select plans.id, false
      from public.meal_plans as plans
      where plans.schedule_id = target_schedule_id and plans.start_date = plan_start_date;
    return;
  end if;

  -- Every meal type of every day, snacks included even when they are skipped, as create_meal_plan() does.
  insert into public.meal_plan_slots (plan_id, day_index, meal_type)
  select new_plan_id, day_index, meal_type
  from generate_series(0, schedule.day_count - 1) as day_index
  cross join unnest(enum_range(null::public.meal_type)) as meal_type;

  insert into public.meal_plan_participants (plan_id, user_id)
  select new_plan_id, participant_id
  from unnest(participant_ids) as participant_id;

  return query select new_plan_id, true;
end;
$$;

revoke execute on function public.create_scheduled_meal_plan(uuid, date) from public, anon, authenticated;
grant execute on function public.create_scheduled_meal_plan(uuid, date) to service_role;
