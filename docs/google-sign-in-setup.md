# Google sign-in setup

"Continue with Google" is the app's own OAuth sign-in (`handlers/sociallogin`). It needs a Google OAuth client and two environment variables, `GOOGLE_CLIENT_ID` and `GOOGLE_CLIENT_SECRET`. Without them the button does not work. Setup takes about 30 minutes and is free.

One Google OAuth client can serve every environment (local, staging, production): list each one's redirect URI.

These steps were written without access to the live Google docs. Check the menu names in the Google Cloud Console.

## 1. Google Cloud Console

1. Open [console.cloud.google.com](https://console.cloud.google.com) and create or pick a project (e.g. "meal-planner").
2. **Google Auth Platform → Branding**: app name "Meal Planner", user support email, developer contact email. Under **Authorized domains** add the app's domain.
3. **Audience**: user type **External**. While the status is **Testing**, only listed test users (up to 100) can sign in. Click **Publish app** to open sign-in to everyone.
4. **Data access**: keep the default non-sensitive scopes `openid`, `.../auth/userinfo.email` and `.../auth/userinfo.profile`. They need no Google review. Adding a logo triggers brand verification, so skip it at first.
5. **Clients → Create client → Web application**:
   - Authorized JavaScript origins: `http://localhost:8000`, `https://<staging-domain>`, `https://<production-domain>`.
   - Authorized redirect URIs: `${APP_URL}/auth/google/callback` for each, e.g. `http://localhost:8000/auth/google/callback` and `https://<production-domain>/auth/google/callback`.
6. Copy the **Client ID** and **Client secret**. Keep the secret in a password manager; never commit it.

Moving from the Supabase version: the old client's redirect URI pointed at Supabase (`.../auth/v1/callback`). Add the new one to the same client; the client ID can stay, and the moved accounts keep their Google link (see the README, "Moving from Supabase").

## 2. The app

- **Coolify:** set `GOOGLE_CLIENT_ID` and `GOOGLE_CLIENT_SECRET` in the application's environment variables and redeploy. `APP_URL` must be the public `https://` address, since the redirect URI is built from it.
- **Locally:** put both in `.env`.

## 3. Check

1. Open `/login`, click **Continue with Google** and pick a test user. You land on `/` (or on the invite link you came from).
2. A returning person is found by their Google account. A new Google account with an email that already has an account is linked to it (Google has verified the email); otherwise a new account is created, named after the Google profile.

If something fails, the app returns to `/login?error=oauth` and shows "Signing in with Google did not work".
