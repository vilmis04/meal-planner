-- Push notifications (X5): a person turns on notifications on a device, and the scheduled job (H2) then sends that
-- device a push when it makes a plan they are told about (H3), next to the in-app notice.
--   * push_subscriptions holds one row per device: the browser's push endpoint and the two keys that encrypt its
--     messages. An endpoint is one browser profile, so it belongs to whoever turned it on last there.
--   * People save and remove their own devices through save_push_subscription() and delete_push_subscription(), and
--     read only their own rows. There are no direct writes.
--   * plan_created_push_targets() lists the devices of the people told about a plan, with their language, and
--     delete_push_subscription_endpoint() drops a device the push service no longer knows; both for the service role
--     only (the job; no one is signed in).
-- Push is optional: without VAPID keys the app never calls these, and the table stays empty.
-- Additive and re-runnable: the table is created if missing, functions are replaced, the policy is dropped and
-- created. It can run before the app deploy.

create table if not exists public.push_subscriptions (
  id         uuid primary key default gen_random_uuid(),
  user_id    uuid not null references auth.users (id) on delete cascade,
  endpoint   text not null,
  p256dh     text not null,
  auth       text not null,
  user_agent text,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  constraint push_subscriptions_endpoint_key unique (endpoint),
  constraint push_subscriptions_endpoint_https check (endpoint like 'https://%' and length(endpoint) <= 2048),
  constraint push_subscriptions_keys_length check (length(p256dh) between 1 and 200 and length(auth) between 1 and 100),
  constraint push_subscriptions_user_agent_length check (user_agent is null or length(user_agent) <= 500)
);

create index if not exists push_subscriptions_user_id_idx on public.push_subscriptions (user_id);

comment on table public.push_subscriptions is
  'Devices that receive push notifications (X5), one row per browser push endpoint. Written through functions only.';

alter table public.push_subscriptions enable row level security;

drop policy if exists "push subscriptions are readable by their owner" on public.push_subscriptions;
create policy "push subscriptions are readable by their owner"
  on public.push_subscriptions for select to authenticated
  using (user_id = (select auth.uid()));

revoke all on public.push_subscriptions from anon, authenticated;
grant select on public.push_subscriptions to authenticated;

-- Saves the caller's device, or refreshes its keys. A device someone else turned on before (another person signed in
-- on the same browser) moves to the caller: the browser now shows the caller's notifications.
create or replace function public.save_push_subscription(
  subscription_endpoint text,
  subscription_p256dh text,
  subscription_auth text,
  subscription_user_agent text default null
)
returns void
language plpgsql
security definer
set search_path = ''
as $$
begin
  if (select auth.uid()) is null then
    raise exception 'not_authenticated' using errcode = '28000';
  end if;

  insert into public.push_subscriptions (user_id, endpoint, p256dh, auth, user_agent)
  values ((select auth.uid()), subscription_endpoint, subscription_p256dh, subscription_auth, left(subscription_user_agent, 500))
  on conflict (endpoint) do update
  set user_id = excluded.user_id,
      p256dh = excluded.p256dh,
      auth = excluded.auth,
      user_agent = excluded.user_agent,
      updated_at = now();
end;
$$;

revoke execute on function public.save_push_subscription(text, text, text, text) from public, anon;
grant execute on function public.save_push_subscription(text, text, text, text) to authenticated;

-- Removes the caller's device, and returns how many rows went (0 when it was not theirs or not saved).
create or replace function public.delete_push_subscription(subscription_endpoint text)
returns integer
language plpgsql
security definer
set search_path = ''
as $$
declare
  deleted_count integer;
begin
  if (select auth.uid()) is null then
    raise exception 'not_authenticated' using errcode = '28000';
  end if;

  delete from public.push_subscriptions
  where endpoint = subscription_endpoint and user_id = (select auth.uid());

  get diagnostics deleted_count = row_count;
  return deleted_count;
end;
$$;

revoke execute on function public.delete_push_subscription(text) from public, anon;
grant execute on function public.delete_push_subscription(text) to authenticated;

-- The devices of everyone told about a plan (their plan_created notice), with the language they use. Run after
-- create_plan_created_notifications(), so the push reaches the same people as the notice.
create or replace function public.plan_created_push_targets(target_plan_id uuid)
returns table (endpoint text, p256dh text, auth text, locale text)
language sql
stable
security definer
set search_path = ''
as $$
  select subscriptions.endpoint, subscriptions.p256dh, subscriptions.auth, coalesce(profiles.locale, 'en')
  from public.notifications as notices
  join public.push_subscriptions as subscriptions on subscriptions.user_id = notices.user_id
  left join public.profiles as profiles on profiles.id = notices.user_id
  where notices.meal_plan_id = target_plan_id and notices.kind = 'plan_created'
  order by subscriptions.created_at;
$$;

revoke execute on function public.plan_created_push_targets(uuid) from public, anon, authenticated;
grant execute on function public.plan_created_push_targets(uuid) to service_role;

-- Drops a device the push service says is gone (expired, unsubscribed, or made for other VAPID keys).
create or replace function public.delete_push_subscription_endpoint(target_endpoint text)
returns integer
language plpgsql
security definer
set search_path = ''
as $$
declare
  deleted_count integer;
begin
  delete from public.push_subscriptions where endpoint = target_endpoint;

  get diagnostics deleted_count = row_count;
  return deleted_count;
end;
$$;

revoke execute on function public.delete_push_subscription_endpoint(text) from public, anon, authenticated;
grant execute on function public.delete_push_subscription_endpoint(text) to service_role;
