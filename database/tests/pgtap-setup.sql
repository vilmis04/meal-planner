-- pgTAP for the database tests (scripts/test-db.sh), on a database the migrations already built. The tests set
-- `request.jwt.claims` and the role themselves, as the app does (app/rls).
create extension if not exists pgtap with schema extensions;
