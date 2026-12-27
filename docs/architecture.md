# Architecture Plan

How the Meal Planner is built and run. Product scope is in [product-description.md](product-description.md), tasks in [user-stories.md](user-stories.md), sequencing in [roadmap.md](roadmap.md).

## 1. Principles

- **Small and boring.** One deployable app, one database. No extra services until a story needs them.
- **The database is the source of truth for access.** Household and ownership rules are enforced by Postgres row level security (RLS), not only by app code.
- **Pure core logic.** Plan generation, quantity scaling and list merging are plain modules with no framework or database imports (Go in `planning/` on the server, TypeScript in `shared/` for the pages), so they are easy to test.
- **AI stays at the edge.** AI is called only from the server side, only for protein swaps (D2, generated and translated once by a command, X1c) and optional plan polish (I3), and results are cached in the database.
- **Everything is reproducible.** Schema changes are SQL migrations in the repo; deploys are automatic from Git.

## 2. System overview

```
 Browser (phone-first PWA-ready)
    |  HTTPS
    v
 Coolify (self-hosted): reverse proxy + TLS
    |
    v
 Laravel Go app (one image, three processes)
    |-- web: Inertia + Vue pages, sign-in, /data gateway, /api/plans/*
    |-- reverb: websockets (shared shopping list)
    |-- scheduler: scheduled plan creation (H2)
    |            |                         \
    |            v                          v
    |     PostgreSQL 18 (RLS, functions,    Gemini API
    |     triggers; a Coolify database)     (server-side only)
    v
 Browser <-- Reverb (private channel per shopping list)
```

Components:

| Component | Role | Notes |
|---|---|---|
| Laravel Go app | Pages (Inertia), sign-in and sessions, the data gateway, plan endpoints, console commands | One Go binary built by the repo `Dockerfile` (Node stage for the pages, Go stage, Alpine runtime, non-root). |
| Vue + Vuetify + CSS Modules | UI components and layout | Mobile-first breakpoints (Vuetify's display thresholds, `shared/utils/layoutBreakpoints.ts`) and shared layout components (X4); themes light/dark via tokens. |
| PostgreSQL 18 | All data, RLS, functions, migrations | A Coolify database resource. The first migration adds the Supabase roles and `auth` schema the policies were written for. |
| Reverb | Live updates of shared shopping lists | `./app reverb:start`, its own service and domain (G6). |
| Coolify | Build, deploy, TLS, env vars, database backups, logs | Self-hosted. Docker Compose build pack (`docker-compose.yml`). |
| Gemini API (Google) | Protein swaps, plan polish | Server-side only. |

## 3. Hosting on self-hosted Coolify

- **Application:** one Coolify Docker Compose application from the Git repo with three services from one image: `app` (port 8000, the app's domain), `reverb` (port 8080, its own domain for websockets) and `scheduler`. Git webhook for deploy on push to `main`. Steps in the README, "Deploying on an empty Coolify".
- **Database:** a Coolify PostgreSQL 18 resource, internal only, reached through `DATABASE_URL`. The app connects as the owner and switches each request's transaction to `authenticated` (with the user's id) or `service_role`, so RLS decides access (`rls/`).
- **Configuration:** runtime env vars only (never baked into the image): `APP_KEY`, `APP_URL`, `DATABASE_URL`, the Reverb key, secret and public host, and optionally Google, mail (Resend) and `GEMINI_API_KEY`. The browser receives only the Reverb key and host.
- **Health:** `/up`, the image's health check; Coolify does not switch in a container that fails it.
- **Scaling:** one `app` container is enough for the expected load (households, not the public internet). Sessions and the cache are in the database, so more replicas would work; the AI rate limiter is per process.
- **Logs and alerts:** each service's logs in Coolify (JSON lines); deploy and health-check failure notifications through Coolify's notification channels.
- **Backups:** Coolify's scheduled database backups to external storage (S3-compatible); test restores.
- **Region/latency:** the app and the database are on the same server.

## 4. Application structure

```
bootstrap/, routes/   app setup, web routes, API routes, broadcast channels
handlers/             HTTP handlers: sign-in (sessions, registrations, passwords, sociallogin), pages, planapi
dataapi/              the data gateway the pages read and write through (/data/query, /data/rpc/{name}), run as the user
rls/                  run a transaction as `authenticated` or `service_role`; sends the live list's changes after commit
planning/             plan generator, shopping list build, adjustment rules (pure Go)
generation/, shopping/, adjustment/, swaps/, scheduled/, ai/   services around them (database, Gemini)
shoppinglive/         turns recorded list changes into broadcasts (G6)
commands/             console commands and the schedule (plans:create-scheduled, swaps:generate)
database/
  migrations/sql/     schema, RLS, functions, seeds, translations
  tests/              pgTAP tests
resources/js/
  pages/              Inertia pages (plans, lists, recipes, household, settings)
  components/         UI, grouped by feature; components/layout/ page container, two-pane split, action bar (X4)
  composables/        client state and data access (useRecipes, usePlan, useShoppingList...)
  layouts/            responsive shell (top bar and bottom nav on phones, navigation rail from 960px)
  compat/             the data client and i18n the pages were written against
i18n/locales/         lt.json, en.json (all UI strings by key)
shared/utils/         pure TypeScript rules the pages use (units, diets, nutrition, list view...)
tests/feature/        Go feature tests against a real database
```

Rules:
- Pages read and write through the data gateway, which runs every query as the signed-in user, so RLS protects them as before. Plan endpoints are used only when logic must not run in the browser: plan generation, anything using the service role or an AI key; scheduled jobs are console commands.
- The pure modules are the main target of unit tests; the Go ports are checked against golden results recorded from the TypeScript versions.
- Server code checks access by reading as the user first, and uses the service role only after that.

## 5. Data and security

- **Migrations:** SQL files in `database/migrations/sql`, applied by `./app migrate --force` when the `app` service starts. Never edit the database by hand in production.
- **RLS by area:**
  - Content tables (recipes, ingredients, tips, translations, swaps): readable by any signed-in user, writable only by the service role (as today).
  - `profiles`: owner can read/update their row; household members can read names.
  - Households and members: members can read their household; only the owner can change membership.
  - Plans, slots, participants, lists, items: household plans accessible to household members; individual plans only to their owner. Policies use a `is_household_member(household_id)` helper function (security definer) to avoid recursive policies.
  - Schedules (H1): readable like the owner's plans (the person, or the household's members); saved through a function, by the household's owner for a household.
  - Notifications (H3): each person reads their own, only while they can open the plan; written by the scheduled job (service role function), marked read through a function.
  - Preferences: owner only; the generator reads participants' preferences on the server after verifying the caller is in the household.
  - Purchases and shops: shops are household scoped (or the person's own without a household); a purchase is readable with its shopping list (G7).
  - Skips (I2): a `meal_plan_skips` row is readable with its plan; written only by `set_meal_plan_slot()` and `apply_meal_plan_swap()`.
  - Plan adjustment interpretations (I3): `plan_adjustment_interpretations` has no policy; only the service role reads and writes it.
- **Service role** is used only in server code (the gateway always runs as the signed-in user), and only after reading as the user.
- **Invites:** random single-use tokens stored hashed, with expiry; accepting is a server function.
- **Secrets:** only in Coolify env vars. `.env.example` lists names without values.
- **Rate limiting:** basic limits on invite acceptance, login-adjacent endpoints and AI routes (in the app or at the Coolify proxy).

## 6. Key flows

**Generate a plan (E4).** Client calls `POST /api/plans/:id/generate` -> server verifies membership -> loads participants, their diets and preferences, recipes with protein metadata and swaps, and recent plan history (for cooldown) -> pure `planner` returns slot assignments -> server writes slots -> shopping list is built by the pure `shopping` module and stored -> client shows the result. Same code is used by the scheduled job.

**Lock, swap, regenerate (E5).** Locks are a slot column changed through `set_meal_plan_slots_locked()` (a recipe chosen by hand is locked). "Regenerate unlocked" is the same generate call with `mode: "regenerate_unlocked"`; a swap (`POST /api/plans/:id/slots/:slotId/swap`) runs the same pure planner on one slot (or its batch) with every other slot kept and the current recipe excluded. Every write names the recipe each slot held when it was read, so a change made meanwhile refuses the write (`plan_changed`) instead of being overwritten.

**Plan adjustments (I3).** `POST /api/plans/:id/adjustment` sends the request text with the plan's dates, meal types and canonical ingredient names (never a person) to Gemini, validates the structured answer against the plan (`validatePlanAdjustment()`), and caches it in `plan_adjustment_interpretations` by prompt hash (service role only). The answer is shown for confirmation; applying it is the ordinary generate call with `constraints` (excluded proteins and ingredients per day and meal, quick lunches and dinners), which the pure planner applies as extra rules. The AI never writes slots or nutrition, the write goes through `apply_meal_plan_generation()` (no skips), and without an AI key the page does not offer it.

**Preference insights (I2).** "Liked" is the viewer's own `enjoy` ratings, ranked by how many meals of each are on the plans they eat from (participant) in the range. "Skipped" needed a record, since a replaced slot kept no history: `meal_plan_skips` gets a row whenever a person takes a recipe out of a slot (a swap, through `apply_meal_plan_swap()`, which the swap route now writes with; or replacing or clearing it in the picker, through `set_meal_plan_slot()`), in the same transaction as the change. A generation or "regenerate unlocked" records nothing. `get_preference_insights(range_days)` is security invoker and sums both up for the page.

**Plan overview and history (E6).** The plan list asks Postgres for current and upcoming plans (`end_date >= today`) and pages through past ones (`end_date < today`); `end_date` is a generated column and "today" is the viewer's date, so the server never decides what is past. Row level security alone decides which plans are listed. The week view and the picker filters are computed in the browser from data the viewer can already read (own ratings, members' diets, visible plans); no new function exposes anyone's ratings or individual plans.

**Plans side by side (E7).** An individual plan for days a household plan also covers is an ordinary plan; the database neither links nor forbids them. The plan page reads the overlapping plans the viewer can already see and decides in the browser what to say about them (`getPlanAlongside()`); the New plan screen is prefilled from its address. Each plan keeps its own participants, so each will get its own shopping list.

**Nutrition on request (F1).** Hidden until the user turns on "Show nutrition", which is stored on the profile (`profiles.show_nutrition`). Only then does the browser read the library's macros (one paged read, like the recipe list) and the ready protein swaps' estimates for the plan's recipes and its participants' diets; row level security already allowed both. The pure `nutrition` module turns them into per-meal values, day totals and the daily average for the participant the viewer picks, leaving recipes with incomplete macros out of the totals.

**Ingredient canonicalisation (G1).** Recipes keep their free-text items. `ingredient_aliases` maps each item, spelled exactly as written, to a canonical `ingredients` row with its shopping category; the mapping is a reviewed migration, and anything without an alias (a new seed item, or a protein swap replacement the AI named) shows up in `unmapped_ingredient_items` and the mapping report instead of being guessed. The list (G2) merges by ingredient and base unit (`toBaseQuantity()`: kg to g, l to ml; pieces and other units on their own).

**Shopping list from the plan (G2).** Each plan gets its `shopping_lists` row when it is created. Triggers move the list's `source_version` whenever its inputs change (slot recipes, participants, snack options, a participant's diet, a protein swap becoming ready), so the database itself knows when a list is out of date, whatever wrote the change. Opening the list calls `POST /api/plans/:id/shopping-list`, which rebuilds it only then: the pure `shopping` module (`buildShoppingList()`) scales each participant's portion (with their ready protein swap) and merges by canonical ingredient and base unit, and `apply_shopping_list_generation()` writes it against the version it was built from (`list_changed` otherwise, and the server builds again). A rebuild writes only the generated columns of `shopping_items` and keeps lines people changed, so G4/G5 edits survive; everything runs as the signed-in user. Open lists hear a moved `source_version` live and rebuild themselves (G6).

**Categorised list view (G3).** The list's groups and their counts come from the pure `getShoppingListView()`; the order is `INGREDIENT_CATEGORIES` (a walk through a shop) and then the extras. Which groups are open is a per-viewer convenience, so it lives in the browser's `localStorage` per list (not in the database and not shared live), and every group starts open until the browser's choice is read.

**Changing the list (G4).** People never write `shopping_items` directly: security definer functions (`add_shopping_item()`, `set_shopping_item_amount()`, `set_shopping_item_state()`, `remove_shopping_item()`, `restore_shopping_item()`) check `can_access_shopping_list()`, lock the one row they change and write only its own fields, so the rebuild's generated columns and people's columns stay apart and two people's changes to different lines cannot collide. A change to a generated line's amount is an override that wins over later plan amounts (the page shows the plan's amount next to it); a removed generated line is only marked removed, so a rebuild cannot bring it back; a removed manual line is deleted. The page applies each change at once and puts back only the fields it changed when the database refuses.

**Bought items (G5).** Ticking a line bought is `set_shopping_item_state(…, 'bought')`, the same one-row, one-field change as "at home", so it needs no new function and a rebuild keeps it. The page sends one line's calls in order, so quick taps cannot arrive reversed. Progress ("12 of 31 bought") and the bought-last order are computed in the browser by `getShoppingListView()`; whether bought lines go last is a per-viewer convenience in `localStorage`. The page's `handleToggleBought()` is the single place a tick happens; G7 records the shop there.

**Shared shopping list (G6).** Triggers on `shopping_items`, `purchases` and `shopping_lists` record each change in the writing transaction (`20261202000000_record_shopping_list_changes.sql`); once it commits, the server sends them on the list's private Reverb channel `shopping-list.<id>` in the shape Supabase Realtime used (`{eventType, new, old}`), so the page's handling did not change. A write that changes more than 20 lines of one list (a rebuild) sends a single `refresh`, and the page reads the list again; a rolled-back write sends nothing. Joining the channel runs `can_access_shopping_list()` as the user, so only people who can open the plan hear it. Every edit is still one locked row and its own fields (G4), so concurrent edits to different lines, or different fields of one line, never overwrite each other; on the same field the later write wins. Payloads are validated with zod and merged by pure functions (`shoppingListLiveMerge.ts`): fields the viewer has on the way keep the viewer's value until the database's echo arrives (`createShoppingItemFieldGuards()`), so a late or stale change never flicks a pending tick back. When the list row says the plan moved ahead (`source_version > generated_version`) the page rebuilds the list as on opening it. Changes missed while not subscribed are caught up by reading the list again on every (re)subscription and when the tab becomes visible; changes that arrive during a read are applied again on top of it. The header shows "Live" or "Reconnecting…". Presence ("Monika is shopping") is not built; Reverb's presence channels would carry it.

**Record the shop (G7).** A bought line has one `purchases` row (key: the line), written by `set_shopping_item_state()` in the same call that ticks it and deleted in the same call that unticks it, so state and purchase never disagree. The shop is optional and given by name: `find_or_add_shop()` finds it by `name_key` in the caller's household (or the caller's own shops without one) or adds it, with the id the app suggested; `set_shopping_item_shop()` changes it later. The purchase keeps the amount the line said to buy, so the page can say when the plan later needs more. Purchase changes are sent live and merged into the page's lines like the lines' own fields (guarded while on the way); shops are not sent, and the page reads them again when a purchase names one it does not know. The shop the viewer is shopping at is a per-tab convenience in `sessionStorage`, not shared.

**Schedule settings (H1).** `plan_schedules` holds one schedule per person and one per household (weekday to create on, weekday the plan starts on, length, snacks on the list, everyone or the chosen members in `plan_schedule_participants`, and the IANA time zone of whoever saved it last). It is read under the same rules as plans and written only through `save_plan_schedule()` (the household's owner for the household's). `getScheduleRun()` in `shared/utils/planSchedule.ts` turns a schedule and a date into the run day and the plan's days; the settings screen previews the next run with it.

**Scheduled plan creation (H2).** The `scheduler` service (`./app schedule:work`) runs `plans:create-scheduled` every hour, one run at a time; it is a command, so there is no endpoint or secret. It reads the enabled schedules as the service role, finds those due today on their own `time_zone` clock (`planning/schedule.go`, the port of `getScheduleRun()`), and for each one: `create_scheduled_meal_plan()` makes the plan idempotently (`meal_plans.schedule_id`, unique on schedule + `start_date`; a plan already there, or one people made for some of those days, is returned untouched, and a period whose plan was deleted is skipped), the same generation as E4 fills it and the same list build as G2 builds its list, through service-role stores that write with `write_meal_plan_generation()` / `write_shopping_list_generation()` (the user-facing `apply_` functions are their access check plus these writes). Each schedule stands alone: a failure is logged as a JSON line and the command exits 1 when any failed, while the others go on. Missed run days are not caught up; hourly runs retry a failure within the run day. Failures are kept in the logs only, not in a table. After the list, `create_plan_created_notifications()` writes the notification rows (H3, step `notify`), also for a plan made before a later step failed.

**Plan created notice (H3).** `notifications` has one row per person and plan (`kind = 'plan_created'`, unique on plan + person + kind, `read_at`), written by the scheduled job through `create_plan_created_notifications()` (service role only): the individual plan's owner, or every current member of the household. The home screen reads the viewer's unread notices of plans that are not over (row level security, plus an inner join on the plan) on each visit, without Realtime since plans are made once a day; opening the plan marks them read with `mark_plan_notifications_read()`. No bell or notification list yet: the home screen is the one place notices show. Email notifications stay out of scope (section 9, item 9).

**AI protein swaps (D2, X1c).** Generated ahead of time, never at view time: `./app swaps:generate` claims each recipe and diet pair in `recipe_protein_swaps`, calls the Gemini API once, validates the structured output (ingredient exists, replacement fits the diet) and stores it in Lithuanian; it then translates each stored swap once into English (validated: every item, no excluded protein named) and stores that in `recipe_protein_swap_translations` and `recipe_protein_swap_item_translations`. Already stored swaps and translations are read, not asked for again, so each pair costs one generation and one translation per language; failed pairs retry on a later run after a growing wait. `GET /api/recipes/:id/swaps/:diet` only reads (a pair not generated yet is "missing" and the page shows the original recipe) and returns every language at once, so the page picks the viewer's and follows a language switch.

**Translations (X1, X1b).** UI strings come from `i18n/locales/*.json` through vue-i18n; numbers, dates and lists are formatted by `shared/utils/localeFormat.ts` only. Recipe content (recipes, their ingredient lines, canonical ingredients, tips) has one translation row per language (`recipe_translations`, `recipe_ingredient_translations`, `ingredient_translations`, `tip_translations`); the Lithuanian source columns stay, and triggers keep their `lt` rows in step. The browser reads every language's rows with the content and picks the active one (`pickTranslation()`, LT fallback), so a language switch needs no new read. Shopping list lines are named through their ingredient id; units are translated by UI messages (`resources/js/utils/unitLabel.ts`). `missing_content_translations` and `npm run translations:report` list what is missing.

**Tips in context (X3).** Tips keep their free-form tags; canonical ingredients got `tip_tags`, and a tip matches an ingredient when they share a tag. Shopping list lines show their ingredient's tips, recipes the tips of the ingredients their lines map to (through `ingredient_aliases`), and the plan page the tips tagged `plan` (those also tagged `family` only on plans for several people). The rules are pure functions in `shared/utils/tips.ts`; the browser reads the tips and tagged ingredients once, after the page is up (`useTips()`), so tips never delay a page.

## 7. Cross-cutting concerns

- **i18n:** vue-i18n, LT and EN, browser language then cookie then profile, EN fallback; a language picked while signed out is saved to the profile at the next sign-in instead (X1a). The switcher is in the app bar of both layouts. `npm run lint` refuses literal template text and runs `npm run i18n:check` (missing keys, placeholders, plural forms, keys the code names); CI runs it (X2).
- **Theming:** existing Vuetify themes plus CSS tokens; the server reads the cookie into the root view to avoid a flash. "System" (the default) is rendered from the `Sec-CH-Prefers-Color-Scheme` client hint or the last reported OS theme, and an inline head script sets the OS theme before the body paints (X1d). A signed-out choice is saved to the profile at sign-in, as for the language. `npm run theme:check` (in `npm run lint`) refuses colors that are not theme tokens.
- **Responsive/mobile-first:** shared layout shell, breakpoints and layout components (X4, README "Responsive layout"); the app is installable (X5: manifest, a network-first service worker served uncached with the build version, update prompts, optional Web Push for new plans; README "Installable app and notifications"). An offline-tolerant shopping list view remains a later improvement, since shopping happens in stores with weak signal.
- **Performance:** recipes are static-ish, so cache reads (HTTP cache headers or in-memory with short TTL); paginate and index by `meal_type`; generation loads only candidate recipes.
- **Accessibility:** Vuetify defaults, 44 px targets, contrast checked in both themes.
- **Observability:** structured logs, health endpoint, error tracking (optional self-hosted tool such as GlitchTip or Sentry on Coolify).
- **Privacy:** data is personal (diet, preferences). Minimise it, document what is stored, support account and household deletion (cascade), and send only recipe/diet text, never personal identifiers, to the AI provider (Gemini free-tier data may be used for product improvement, so this matters).

## 8. Testing and CI/CD

- **Unit tests (Vitest, Go)** for the pure modules: planner (fixed seeds and golden results), cooldown, scaling and merging, diet compatibility, nutrition averages, protein swap rules.
- **Feature tests (Go)** through HTTP and the console on a real database: sign-in, the data gateway, plan endpoints, scheduled plans, live list broadcasts.
- **Database tests** for RLS (pgTAP, `database/tests`): a member sees household data, an outsider does not, individual plans stay private.
- **Component/e2e tests (Playwright)** for the main journeys: login, create household, create plan, tick items on the list, at phone and desktop widths and in both themes.
- **CI** (GitHub Actions, `.github/workflows/ci.yml`, X2): on every pull request and push to `main`: the pages (install, lint with the translation and theme checks, type check, unit tests with coverage with a floor for `shared/`, build), the server (gofmt, vet, Go tests, and the pgTAP tests on a fresh PostgreSQL 18 database with every migration applied, which is also the migration dry run) and the Docker image (README, "Testing and CI"). Playwright journeys are not in CI yet. Coolify deploys on merge to `main`; the `app` service applies migrations before it starts.
- **Definition of done** adds: translation keys in both languages; colors only from theme tokens (`npm run theme:check`); layout only at the defined breakpoints with the shared layout components (`npm run layout:check`, README "Responsive layout"); every new or changed screen checked in both themes, at phone and desktop widths, in both languages, and accepted only once it is: no sideways scrolling at 320 px and every control at least 44 px, at 320, 390, 768, 1024 and 1280 px (X4); RLS policy for any new table; unit tests for new pure logic, and CI green (X2).

## 9. Decisions and open questions

| # | Question | Default taken |
|---|---|---|
| 1 | Supabase cloud or self-hosted on Coolify? | Neither: a Laravel Go app on a plain PostgreSQL 18 in Coolify. The RLS policies and functions are kept, with the Supabase roles and `auth` schema added by the first migration; accounts and data are moved once with `scripts/migrate-from-supabase.sh`. |
| 2 | How are migrations applied on deploy? | `./app migrate --force` when the `app` service starts (the framework locks while migrating). |
| 3 | Scheduled job runner | The `scheduler` service (`schedule:work`) running a console command hourly. |
| 4 | i18n library | vue-i18n. |
| 5 | Testing stack | Vitest, Go tests, Playwright, pgTAP for RLS. |
| 6 | Where does plan generation run? | Server endpoint using the pure Go `planning` package (ported from the shared TypeScript modules, checked against their results). |
| 7 | AI provider and key handling | Google Gemini API (free tier suits the low, one-off volume; paid tier if limits bite). Wrapped behind a small `ai` module so the provider can be swapped. Key as Coolify secret, server-side only, outputs cached. Note: free-tier prompts may be used by Google to improve its products, so send only recipe text. |
| 8 | Error tracking | Optional; self-hosted tool on Coolify when needed. |
| 9 | Email (invites, password reset, notifications) | Password reset mail from the app through Resend (`MAIL_MAILER=resend`). Other notifications are in-app for now. |

## 10. Mapping to the roadmap

| Phase | Architecture work |
|---|---|
| 1 | CI, tests setup, i18n foundation, responsive shell, `/api/health`, staging environment in Coolify, profile/household tables and RLS helper functions. |
| 2 | Plan, list and preference tables with RLS, `shopping` pure module, ingredient canonicalisation and translation tables. |
| 3 | `planner` module and generate endpoint, Realtime for lists. |
| 4 | Gemini integration and swap batch script, scheduled job endpoint, notification table. |
| 5 | Insight queries/views, PWA install with update prompts and optional push (X5); offline list view later. |
