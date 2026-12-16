-- The accounts as the app's User model reads and writes them (models/user.go). A simple view over auth.users, so
-- PostgreSQL writes through it and the sign-up trigger on auth.users (handle_new_user) still creates the profile.
-- Only the Go code reaches it, with the owner's connection: the API roles never see password hashes.
create or replace view public.users as
select
  id,
  email,
  password,
  remember_token,
  email_verified_at,
  provider,
  provider_id,
  raw_user_meta_data,
  created_at,
  updated_at
from auth.users;

revoke all on public.users from public, anon, authenticated, service_role;
