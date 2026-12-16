#!/usr/bin/env bash
# Moves the data of the Supabase project into the app's own PostgreSQL, once, at the switch (README, "Moving from
# Supabase"). Everyone keeps their account: the password hashes are bcrypt, which the app checks as they are, and a
# Google account stays linked by its Google ID.
#
#   SUPABASE_DB_URL  the Supabase database (Project Settings > Database > Connection string, session pooler), as postgres
#   DATABASE_URL     the new database, migrated with `./app migrate --force` and with no accounts in it yet; its user
#                    must be a superuser (Coolify's postgres user is), as triggers are paused while the rows go in
#
# Every table of the app (public schema) is emptied and filled with Supabase's rows in one transaction, the recipes
# and other content included, so the new database ends exactly as Supabase was; the framework's own tables
# (sessions, cache, jobs, migrations) are left alone. Only the columns both databases have are copied. Run it while
# the old app is stopped, so no change is missed.
set -euo pipefail

: "${SUPABASE_DB_URL:?Set SUPABASE_DB_URL to the Supabase database connection string}"
: "${DATABASE_URL:?Set DATABASE_URL to the new database connection string}"

FRAMEWORK_TABLES_REGEX='^(cache|cache_locks|failed_jobs|job_batch_jobs|job_batches|jobs|migrations|sessions)$'

query_source() { psql "$SUPABASE_DB_URL" -X -q -A -t -v ON_ERROR_STOP=1 -c "$1"; }
query_target() { psql "$DATABASE_URL" -X -q -A -t -v ON_ERROR_STOP=1 -c "$1"; }

# The columns of a table that the target can be written to (no generated columns), as a quoted, comma-separated list.
writable_columns() {
  local connection="$1" schema="$2" table="$3"
  psql "$connection" -X -q -A -t -v ON_ERROR_STOP=1 -c "
    select string_agg(quote_ident(attname), ',' order by attnum) from pg_attribute
    where attrelid = to_regclass('$schema.' || quote_ident('$table')) and attnum > 0 and not attisdropped
      and attgenerated = ''"
}

common_columns() {
  local table="$1" source target
  source="$(writable_columns "$SUPABASE_DB_URL" public "$table" | tr ',' '\n')"
  target="$(writable_columns "$DATABASE_URL" public "$table" | tr ',' '\n')"
  grep -Fxf <(printf '%s\n' "$source") <(printf '%s\n' "$target") | paste -sd, - || true
}

if [ "$(query_target "select count(*) from auth.users")" != "0" ]; then
  echo "The new database already has accounts; run this only once, on a freshly migrated database." >&2
  exit 1
fi

mapfile -t TABLES < <(query_target "
  select tablename from pg_tables where schemaname = 'public' and tablename !~ '$FRAMEWORK_TABLES_REGEX'
  order by tablename")

truncated="auth.users"
for table in "${TABLES[@]}"; do
  truncated+=", public.$(query_target "select quote_ident('$table')")"
done

# Supabase Auth's users, in the shape models/user.go reads: a Google sign-in keeps its Google ID as provider_id. Every
# account is copied, a soft-deleted one too, as the rows that reference it are copied as well.
USERS_QUERY="
  select users.id, users.email, coalesce(users.raw_user_meta_data, '{}'), coalesce(users.raw_app_meta_data, '{}'),
    users.created_at, nullif(users.encrypted_password, ''), users.email_confirmed_at, google.provider,
    google.provider_id, coalesce(users.updated_at, users.created_at)
  from auth.users users
  left join lateral (
    select identities.provider, identities.provider_id from auth.identities identities
    where identities.user_id = users.id and identities.provider = 'google'
    order by identities.created_at limit 1
  ) google on true"

{
  echo "begin;"
  # Pauses triggers (a copied account must not get a second profile) and foreign keys until the rows are all in.
  echo "set local session_replication_role = replica;"
  echo "truncate table $truncated;"

  echo "copy auth.users (id, email, raw_user_meta_data, raw_app_meta_data, created_at, password, email_verified_at, provider, provider_id, updated_at) from stdin;"
  query_source "copy ($USERS_QUERY) to stdout"
  echo '\.'

  for table in "${TABLES[@]}"; do
    columns="$(common_columns "$table")"
    if [ -z "$columns" ]; then
      echo "Skipping $table: Supabase has no such table." >&2
      continue
    fi
    quoted="$(query_target "select quote_ident('$table')")"
    echo "copy public.$quoted ($columns) from stdin;"
    psql "$SUPABASE_DB_URL" -X -q -v ON_ERROR_STOP=1 -c "copy (select $columns from public.$quoted) to stdout"
    echo '\.'
  done

  # Sequences continue after the copied rows.
  cat <<'SQL'
do $$
declare
  owned record;
begin
  for owned in
    select columns.table_schema, columns.table_name, columns.column_name,
      pg_get_serial_sequence(format('%I.%I', columns.table_schema, columns.table_name), columns.column_name) as sequence_name
    from information_schema.columns columns
    where columns.table_schema in ('public', 'auth')
  loop
    if owned.sequence_name is not null then
      execute format('select setval(%L, coalesce((select max(%I) from %I.%I), 0) + 1, false)',
        owned.sequence_name, owned.column_name, owned.table_schema, owned.table_name);
    end if;
  end loop;
end;
$$;
SQL
  echo "commit;"
} | psql "$DATABASE_URL" -X -q -v ON_ERROR_STOP=1

echo "Moved $(query_target "select count(*) from auth.users") accounts and ${#TABLES[@]} tables."
