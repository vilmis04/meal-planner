-- What a Supabase database provided and the later migrations rely on, for a plain PostgreSQL server (Coolify). It runs
-- first, as the database owner (a superuser on Coolify's PostgreSQL), and is safe to run on a database that has these
-- parts already (a copy of the Supabase database, see scripts/migrate-from-supabase.sh).
--
-- The app keeps Supabase's model: each request's queries run as the `authenticated` role with the signed-in user in
-- `request.jwt.claims` (app/rls, AsUser), so auth.uid(), the row level security policies and the security definer
-- functions work unchanged. Scheduled work runs as `service_role` (AsService). The app's own tables (sessions, cache,
-- jobs, users) are read by the Go code with the owner's connection only.

-- Roles are shared by every database of the server, so a second run on the same server keeps them.
do $$
begin
  if not exists (select 1 from pg_roles where rolname = 'anon') then
    create role anon nologin;
  end if;
  if not exists (select 1 from pg_roles where rolname = 'authenticated') then
    create role authenticated nologin;
  end if;
  if not exists (select 1 from pg_roles where rolname = 'service_role') then
    create role service_role nologin bypassrls;
  end if;
end
$$;

create schema if not exists extensions;
create extension if not exists pgcrypto with schema extensions;

-- The user accounts. Supabase Auth kept them in auth.users, which the profiles, households and plans reference, so the
-- table stays there with the columns Laravel's authentication needs added (models.User reads it through the
-- public.users view, see 20261201000000_users_view.sql).
create schema if not exists auth;
grant usage on schema auth to anon, authenticated, service_role;
create table if not exists auth.users (
  id uuid primary key default gen_random_uuid(),
  email text,
  raw_user_meta_data jsonb default '{}'::jsonb,
  raw_app_meta_data jsonb default '{}'::jsonb,
  created_at timestamptz default now()
);
alter table auth.users
  add column if not exists password text,
  add column if not exists remember_token text,
  add column if not exists email_verified_at timestamptz,
  add column if not exists provider text,
  add column if not exists provider_id text,
  add column if not exists updated_at timestamptz default now();
create unique index if not exists users_provider_account_key on auth.users (provider, provider_id);
-- Sign-in looks people up by their lowercased address.
create unique index if not exists users_email_key on auth.users (lower(email));

-- The signed-in user and role of the current transaction, set by the app (AsUser, AsService) as PostgREST did.
create or replace function auth.uid() returns uuid language sql stable as $$
  select nullif(nullif(current_setting('request.jwt.claims', true), '')::jsonb ->> 'sub', '')::uuid
$$;
create or replace function auth.role() returns text language sql stable as $$
  select nullif(current_setting('request.jwt.claims', true), '')::jsonb ->> 'role'
$$;

-- Supabase's default grants: the API roles reach public objects, and row level security decides the rest.
grant usage on schema public, extensions to anon, authenticated, service_role;
alter default privileges in schema public grant all on tables to anon, authenticated, service_role;
alter default privileges in schema public grant all on functions to anon, authenticated, service_role;
alter default privileges in schema public grant all on sequences to anon, authenticated, service_role;

-- The publication the live shopping list (G6) added its tables to. Nothing reads it any more (the app broadcasts
-- changes itself, see broadcasts/), but 20261116000000_add_shopping_list_realtime.sql adds to it.
do $$
begin
  if not exists (select 1 from pg_publication where pubname = 'supabase_realtime') then
    create publication supabase_realtime;
  end if;
end
$$;
