# Password reset setup

"Forgot password?" is the app's own reset flow (`handlers/passwords`). It sends the email itself, through [Resend](https://resend.com) in production. Without a mailer, reset emails only go to the log (`MAIL_MAILER=log`, the default), which is fine locally.

These steps were written without access to Resend's live docs. Check the menu names in its dashboard.

## How the flow works

1. `/forgot-password` posts the email. The answer is the same whether or not it has an account, so the form reveals nothing. An account gets one email per minute at most.
2. The email links to `${APP_URL}/reset-password/<token>?email=…`. The token is single-use and valid for 60 minutes; it is kept in the database cache (`CACHE_STORE=database`), so a restart does not lose it.
3. `/reset-password/<token>` shows **Set a new password** for a live link; an expired or used one goes back to `/forgot-password?error=link` with an explanation.
4. Saving the new password signs the person in on this device and out everywhere else.

The link works in any browser: nothing is kept in the browser that asked for it.

The email is the framework's built-in "Reset your password" message, in English only. The Supabase version sent one email in English and Lithuanian.

## 1. Resend account and sending domain

1. Sign up at [resend.com](https://resend.com) (check the current free tier).
2. **Domains → Add domain**: use a subdomain such as `mail.<your-domain>`, so its DNS records don't clash with the main domain's email. Pick the region closest to the users (EU for Lithuania).
3. Add the DNS records Resend shows at your DNS provider (SPF and DKIM; MX for bounces) and wait for the domain to be **Verified**; usually minutes, up to 48 hours.
4. **API Keys → Create API key** with **Sending access**, limited to that domain. Copy it into a password manager; never commit it.

## 2. The app

Set these in the Coolify application's environment variables (locally, in `.env`) and redeploy:

| Variable | Value |
| --- | --- |
| `MAIL_MAILER` | `resend` |
| `MAIL_FROM_ADDRESS` | a sender on the verified domain, e.g. `no-reply@mail.<your-domain>` |
| `RESEND_API_KEY` | the key from step 1 (secret) |

`APP_URL` must be the public `https://` address, since the link in the email is built from it.

## 3. Check it

1. On `/login`, type the email of an existing account and click **Forgot password?**; the email is prefilled. Click **Send reset link**.
2. Open the email and click the link. You land on **Set a new password**.
3. Save a new password; you land on the home page. Sign out and sign in with the new password.
4. In Resend, **Emails** shows the message as delivered. Locally, with `MAIL_MAILER=log`, the email (and its link) is in the app's log.
