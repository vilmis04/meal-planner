#!/usr/bin/env bash
# Runs the pgTAP tests (database/tests) on a plain PostgreSQL 18 server with pgTAP: creates a fresh database, applies
# every migration with the app's own `migrate` command (the same path production takes), adds pgTAP
# (database/tests/pgtap-setup.sql) and runs the tests with pg_prove. CI runs it; see README, "Testing and CI".
#
# The server comes from the usual libpq variables (PGHOST, PGPORT, PGUSER, PGPASSWORD); the user must be a superuser.
# TEST_DATABASE names the database, which is dropped and created again (default meal_planner_test).
set -euo pipefail

TEST_DATABASE="${TEST_DATABASE:-meal_planner_test}"
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
export PGOPTIONS="${PGOPTIONS:--c client_min_messages=warning}"

dropdb --if-exists "$TEST_DATABASE"
createdb "$TEST_DATABASE"

(
  cd "$ROOT_DIR"
  DATABASE_URL="postgres://${PGUSER:-postgres}:${PGPASSWORD:-}@${PGHOST:-localhost}:${PGPORT:-5432}/$TEST_DATABASE" \
    APP_KEY="${APP_KEY:-base64:$(head -c 32 /dev/urandom | base64)}" \
    go run . migrate --force
)

psql -X -q -v ON_ERROR_STOP=1 -d "$TEST_DATABASE" -f "$ROOT_DIR/database/tests/pgtap-setup.sql" >/dev/null
pg_prove -d "$TEST_DATABASE" "$ROOT_DIR"/database/tests/*.test.sql
