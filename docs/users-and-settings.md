# Users and settings

Settings, accounts, sign-in, first-run setup and user management. Back to the [README](../README.md).

* [Settings](#settings)
* [Accounts and sessions](#accounts-and-sessions)
  * [Sign-in links and password resets](#sign-in-links-and-password-resets)
* [First-run setup](#first-run-setup)
  * [The setup wizard](#the-setup-wizard)
* [Admin settings](#admin-settings)
* [User management](#user-management)

## Settings

Every setting is declared once in `backend/internal/settings/catalog.go`, with its name, environment variable, default and check, and listed in `.env.example`:

```go
SiteName = define(spec[string]{Name: "site_name", Env: "SITE_NAME", Default: "Statusly", Check: siteName})

name := settings.Get(cfg, settings.SiteName) // typed: string
```

* **Where a value comes from**, in order: the environment variable, the `settings` table, the default. An empty variable counts as unset. A setting set in the environment is **locked**: `Set` returns `ErrLocked`, so a change in the UI can't be undone silently by the next restart.
* **Live.** Reads come from an in-memory cache. `Set` writes the row and sends `NOTIFY settings_changed` in the same transaction; `Watch`, started by `serve`, reloads every backend's cache. Read a setting when you need it, not once at startup. `OnChange` runs code after a reload, as the log level does.
* **Names are row keys.** Never rename one once released.
* **Secrets** (`Secret: true`, strings only) are stored encrypted with AES-256-GCM under `APP_SECRET_KEY`. `List` and `Describe` return them masked with `crypt.Mask` (`sk_live_…a1b2`), and `Set` refuses a value that holds the mask. Other areas encrypt their own secrets with `crypt.Box`, passing a context such as `"channels:<id>"` so a value copied to another row won't decrypt.
* **The key.** `serve` refuses to start when `APP_SECRET_KEY` is missing, is not 32 bytes of base64, or is not the key the database was set up with (checked against `secret_key_check`), or when a stored secret won't decrypt. Lose the key and every stored secret is lost with it: back it up.
* **Admin API.** `List` and `Describe` give each setting's value, default, options, source (`env`, `db` or `default`) and whether it is locked. `Set(ctx, key, json)` takes the value as JSON; `null` resets it to the default. Invalid values return an `*InvalidError` (`errors.Is(err, settings.ErrInvalid)`).

| Setting | Variable | Default |
| -- | -- | -- |
| `site_name` | `SITE_NAME` | `Statusly` |
| `public_url` | `PUBLIC_URL` | none, required |
| `default_language` | `DEFAULT_LANGUAGE` | `nl` (`nl`, `en` or `de`) |
| `time_zone` | `TIME_ZONE` | `Europe/Amsterdam` |
| `noindex` | `NOINDEX` | `false` |
| `signup_open` | `SIGNUP_OPEN` | `false`: one instance is shared |
| `update_check` | `UPDATE_CHECK` | `true`: ask GitHub for new releases (see [Updates](server.md#updates)) |
| `smtp_host` | `SMTP_HOST` | none (see [Email](alerts.md#email)) |
| `smtp_port` | `SMTP_PORT` | `587` |
| `smtp_tls` | `SMTP_TLS` | `starttls` (`starttls`, `tls` or `none`) |
| `smtp_username` | `SMTP_USERNAME` | none: send without signing in |
| `smtp_password` | `SMTP_PASSWORD` | none; secret |
| `smtp_from` | `SMTP_FROM` | none |
| `log_level` | `LOG_LEVEL` | `info` |
| `check_concurrency` | `CHECK_CONCURRENCY` | `32` (1 to 1000): checks one backend runs at once (see [The check engine](monitoring.md#the-check-engine)) |
| `retention_raw_days` | `RETENTION_RAW_DAYS` | `14` (3 to 365): days every check result is kept (see [Uptime stats](monitoring.md#uptime-stats)) |
| `retention_rollup_days` | `RETENTION_ROLLUP_DAYS` | `400` (90 to 3650): days the hourly and daily rollups are kept |
| `vapid_private_key` | `VAPID_PRIVATE_KEY` | generated on first start; secret (see [Web push](alerts.md#web-push)) |
| `instance_key` | `INSTANCE_KEY` | generated on first start; secret: the Ed25519 key agents check a move with (see [Agents follow the move](data.md#agents-follow-the-move)) |
| `export_schedule` | `EXPORT_SCHEDULE` | `off` (`off`, `daily` or `weekly`; see [Scheduled exports](data.md#scheduled-exports)) |
| `export_time` | `EXPORT_TIME` | `04:00` (HH:MM in `time_zone`) |
| `export_keep` | `EXPORT_KEEP` | `7` (1 to 365): scheduled export files kept on the server |
| `export_include_history` | `EXPORT_INCLUDE_HISTORY` | `true` |
| `export_passphrase` | `EXPORT_PASSPHRASE` | none; secret, at least 12 characters, required while the schedule is on |

## Accounts and sessions

`backend/internal/auth` signs people in with email and password. One instance is shared: every signed-in user sees the same monitors, status pages and channels. Members create and edit them; admins also manage settings, users and agents.

* **Passwords** need at least 10 characters. They are hashed with argon2id (19 MiB, 2 passes). A stored hash keeps its own parameters; a hash made with older ones is replaced at the next sign-in.
* **Sessions.** Signing in sets a random token in the `statusly_session` cookie (`__Host-statusly_session` when `public_url` is https): `HttpOnly`, `SameSite=Lax`, `Path=/`, valid 30 days. `GET /api/auth/me` renews it once less than half is left. The `sessions` table keeps only the token's SHA-256, with the user, expiry, IP and user agent. The user and role are read on every request, so a role change or a disabled account applies to open sessions at once.
* **CSRF** is double-submit. `GET /api/auth/csrf` sets the `statusly_csrf` cookie and returns the same token; every write sends it in `X-CSRF-Token`. A missing or wrong token gets `403` with `"code": "csrf_invalid"`: fetch a new one and retry once. Sign-in, sign-up and logout answer with a new token.
* **Sign-up** is only open while `signup_open` is on; otherwise it answers `403` with `"code": "signup_closed"`. New accounts are members. Sign-up is closed by default, so most accounts come from an admin (see [User management](#user-management)).
* **Changing the password** ends every session of the account, voids its open [sign-in and reset links](#sign-in-links-and-password-resets) and answers with a new session for this browser. A temporary password set by an admin does the same, without the new session.
* **Login throttling.** Sign-ins are counted in the `login_attempts` table, so the limits hold across restarts and backends. In a sliding 15-minute window, one email may fail 10 times (from any IP, known account or not) and one client IP 50 times (over all emails); the next sign-in gets `429` with `"code": "too_many_attempts"` and `Retry-After` in seconds, until the oldest failure leaves the window. A refused sign-in isn't counted, so retrying doesn't extend the wait. A successful sign-in clears that email's failures only. The `prune_login_attempts` [housekeeping](development.md#housekeeping) job deletes rows older than the window every hour.

Other areas wrap their routes with the middleware:

```go
member := func(h func(http.ResponseWriter, *http.Request, auth.User)) http.Handler {
	return a.RequireUser(func(w http.ResponseWriter, r *http.Request, u auth.User) {
		w.Header().Set("Cache-Control", "no-store")
		a.RequireCSRF(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h(w, r, u) })).ServeHTTP(w, r)
	})
}
```

`RequireUser` answers `401` (`"code": "unauthenticated"`) when signed out, `RequireAdmin` also answers `403` (`"code": "admin_only"`) for members, and `RequireCSRF` lets `GET` and `HEAD` through and checks every other method. `clientip.From(r)` gives the visitor's address: the last `X-Forwarded-For` entry, which Caddy writes (it sends exactly one), else the connection's address. Sessions, login throttling and other rate limits use it.

| Route | CSRF | What it does |
| -- | -- | -- |
| `GET /api/auth/csrf` | | `{"csrf_token"}`; sets the cookie when there is none |
| `GET /api/auth/options` | | `{"email_links", "signup_open", "site_name"}`; `email_links` is `true` once [email](alerts.md#email) is set up and `public_url` is filled in. The app shell shows `site_name` in the sidebar |
| `GET /api/auth/me` | | `{"user"}`, or `401` when signed out; renews the session past halfway |
| `POST /api/auth/signup` | yes | `{"email", "password"}` → `201 {"user", "csrf_token"}`; `409` with `"code": "email_taken"`, `422` with `fields` |
| `POST /api/auth/login` | yes | `{"email", "password"}` → `{"user", "csrf_token"}`; `401` with `"code": "invalid_credentials"`, `429` with `"code": "too_many_attempts"` and `Retry-After` |
| `POST /api/auth/logout` | yes | Ends the session, if any → `{"csrf_token"}` |
| `POST /api/auth/password` | yes | Signed in. `{"current_password", "password"}` → `{"user"}` and a new session cookie; `422` with `"code": "wrong_password"` |
| `POST /api/auth/login-link` | yes | `{"email"}` → `202`, whether or not the account exists; mails a sign-in link to an active account. `409` with `"code": "email_links_off"` while email is not set up, `422` with `fields` |
| `POST /api/auth/login-link/use` | yes | `{"token"}` → `{"user", "csrf_token"}` and a new session cookie; `400` with `"code": "link_invalid"` |
| `POST /api/auth/password-reset` | yes | `{"email"}` → `202`, as `login-link`, with a reset link |
| `POST /api/auth/password-reset/use` | yes | `{"token", "password"}` → `{"user", "csrf_token"}`; sets the password, ends every session, voids open links and signs this browser in. `400` with `"code": "link_invalid"`, `422` with `fields` (the link still works then) |

A user is `{"id", "email", "role", "created_at"}`, with `role` `admin` or `member`.

### Sign-in links and password resets

Once [email](alerts.md#email) is set up, the sign-in form offers "Email me a sign-in link" (`/login/link`) and "Forgot your password?" (`/reset-password`). Both pages ask for an email address and mail a link to that account. Without email the form shows neither, and an admin sets a temporary password instead (see [User management](#user-management)).

* **Tokens** are 32 random bytes in the `auth_tokens` table, which keeps only their SHA-256, the user, the purpose (`login` or `reset`) and the expiry. A link works **once**, for **15 minutes**: using it deletes the row, so of two requests with the same token only one gets in. A login token doesn't reset a password, nor the other way round. The `prune_auth_tokens` [housekeeping](development.md#housekeeping) job deletes expired rows every hour.
* **No account lookup.** A request answers `202` for every address; an unknown or disabled account gets no mail. An account gets at most 3 working links per purpose; further requests answer `202` and mail nothing until one expires, so the routes can't flood an inbox.
* **The token sits in the fragment**: `{public_url}/login/link#token=…` and `{public_url}/reset-password#token=…`. Browsers don't send the fragment to the server, so it stays out of logs and `Referer`. The page posts the token only when the user clicks "Sign in" or sets the new password, so a mail scanner that opens the link doesn't use it up. A used or expired link shows the form for a new one.
* **Voided** by a password change, a reset, a temporary password from an admin and a disabled account: each deletes every open link of the account.
* The mails are the `login_link` and `password_reset` [templates](alerts.md#email).

## First-run setup

`backend/internal/setup` keeps the API closed until the first-run setup is finished, and serves the setup wizard's API.

* **The gate.** Until setup is finished, every route answers `503 {"error": "setup is not finished", "setup_url": "/setup"}`, and a browser (`Accept: text/html`) is redirected to `/setup`. Open: `/healthz`, `/readyz`, everything under `/api/setup` (the test buttons included), `/api/auth/csrf`, `/api/auth/me` and `/api/auth/logout`. Once setup is finished, the gate costs nothing.
* **The setup token.** On first start `serve` generates a token, stores it encrypted in `setup_state`, and logs it on every start until setup is done: `docker compose logs backend | grep setup_token`. `SETUP_TOKEN` in `.env` (16 characters or more) overrides it and is never logged. Every wizard call sends it in `X-Setup-Token`: no token or a wrong one gets `401` (`setup_token_required`, `setup_token_invalid`). The tenth wrong token in 15 minutes locks the wizard for 15 minutes: every call, with any token, then gets `429` (`too_many_attempts`) with `Retry-After`. The count lives in Postgres, so it holds across restarts and backends.
* **Steps**, in order: `token` (the version, whether the database answers and whether every migration ran), `admin` (the first admin account), `site` (name, public URL, default language, time zone, sign-up, noindex), the optional integrations, and `review`. Each step is `green`, `amber` (an optional step not filled in) or `red`. `site` stays red until there is a public URL. An integration is a `setup.Step` in `setup.Config.Integrations`, with its test buttons in `setup.Config.Tests`; `serve` adds them in `backend/cmd/statusly/main.go`. The only one so far is `email` (see [Email](alerts.md#email)).
* **Test buttons** run for an admin: the one the browser is signed in as (the admin step signs it in), else the first admin. Before there is an admin they answer `409` with `"code": "admin_required"`.
* **Each step saves as it goes**, so a reload resumes at `current_step`: the first step that is neither green nor skipped. A setting set in `.env` comes back with `"source": "env", "locked": true`, so the wizard can show it read-only with a "from .env" badge.
* **Finishing** sets `setup_state.setup_completed_at` and deletes the stored token. The wizard's routes then answer `404`; only `GET /api/setup/status` stays.

| Route | Token | What it does |
| -- | -- | -- |
| `GET /api/setup/status` | | `{"completed", "token_from_env"}`, at any time |
| `GET /api/setup` | yes | `{"current_step", "steps"}`; a step is `{"name", "status", "optional", "skipped"}` plus `settings` (as `Describe` gives them), `tests`, or for `token` its `checks` (`{"version", "database", "migrations"}`) |
| `PUT /api/setup/steps/admin` | yes | `{"email", "password", "password_confirm"}` → `201 {"user", "csrf_token"}`, signed in at once; `422` with `fields`; `409` with `"code": "admin_exists"` once an admin exists |
| `PUT /api/setup/steps/{step}` | yes | `{"settings": {"key": value}}`, `null` resets to the default → the step. Valid values are saved even when others are not; those come back with `422` and `fields` |
| `POST /api/setup/steps/{step}/skip` | yes | Optional steps only → the step; `409` with `"code": "step_required"`. Saving the step later takes the skip back |
| `POST /api/setup/test/{thing}` | yes | `{"ok": true}` or `{"ok": false, "error"}`; `409` with `"code": "test_not_ready"` when the test can't run yet, or `"admin_required"` before the admin step |
| `POST /api/setup/finish` | yes | `{"completed": true}`; `409` with `"code": "setup_incomplete"` and `steps` while a step is red |

The wizard's routes need no CSRF token: the `X-Setup-Token` header is a secret a cross-site form can't send.

### The setup wizard

`/setup` in the web app (`components/setup/`) walks through the steps above. To set up a fresh dev stack, run `make dev-reset && make dev`, open http://localhost and paste the token from `docker compose -f compose.dev.yml logs backend | grep setup_token`.

* **Every page goes to `/setup` until setup is finished.** `apps/web/proxy.ts` asks `GET /api/setup/status` (at `BACKEND_URL`) on each page request and redirects to `/setup`. Once the answer is `completed` it remembers that, and `/setup` answers `404`. When the backend can't answer, pages load as usual and the backend's own gate decides.
* **The token** is kept in `sessionStorage` (`statusly.setup_token`) and sent in `X-Setup-Token`, so it ends with the tab. A wrong token, a token that stopped working (`401`) and the lockout (`429`, with the minutes from `Retry-After`) each have their own message.
* **A reload resumes at `current_step`.** Each step saves on its own and then moves on to the next one; the stepper on top shows every step's light and opens any step.
* **Settings steps** use `SettingsForm` (`components/settings/settings-form.tsx`), which the admin settings page uses too. The input follows the setting: a switch for booleans, a select for `options`, a password field for secrets (empty keeps the stored one), a number field for numbers, else a text field. Settings set in `.env` are read-only with a "from .env" badge. Saving sends only what changed, `null` for an emptied setting with a default, and an empty setting with no default, so the backend says it is needed. A `422` puts each `fields` message on its input. Test buttons save first, then show the result. Labels and descriptions come from `SettingFields.<key>` in `messages/*.json`, option labels from `SettingFields.<key>.options.<option>`; a setting without one shows its key, an option its value.
* **Integrations** show Skip, and their test buttons. A step name or test without a translation under `Setup.steps` or `SettingFields.tests` shows its id.
* **Finishing** sends the admin, already signed in by the admin step, to the dashboard.
* **Restore from an export.** The token step offers **Restore from an export** next to **Continue**. It replaces the other steps with an upload, the passphrase, a summary and the restore itself (see [Restore](data.md#restore)), and ends on the sign-in page.
* **Transfer from another Statusly server.** The token step offers this too: paste a transfer code of the old server, check what it is, and pull everything from it (see [Direct transfer](data.md#direct-transfer)).

## Admin settings

After setup, admins change the same settings at `/admin/settings`: one tab per wizard step that saves settings (`site`, then each integration, such as `email`). The tabs use the wizard's step names, so a new integration step shows up in both places. The routes live in `backend/internal/setup/admin.go` and reuse the wizard's steps, validation and test buttons; a test runs for the admin who pressed it.

* **Admins only.** Members get `403` (`"code": "admin_only"`), signed-out visitors `401`, and writes need the CSRF token (`403`, `"code": "csrf_invalid"`). Until setup is finished the gate answers `503`. Members don't see the page in the sidebar.
* **Changes apply at once**, on every backend, without a restart (see [Settings](#settings)). The sidebar shows the new site name right after a save, and other tabs pick it up when they come back into view.
* **Locked settings** (set in `.env`) are read-only with a "from .env" badge, and the API refuses them with `422`: "This setting comes from .env and can't be changed here."
* **Badges.** Every other setting shows where its value comes from: "default" or "saved".
* **Secrets** come back masked. Their input starts empty, with the mask as a placeholder; leaving it empty keeps the stored secret, and sending the mask back is refused.

| Route | Who | What it does |
| -- | -- | -- |
| `GET /api/admin/settings` | admin | `{"tabs"}`; a tab is `{"name", "status", "optional", "settings", "tests"}`, with `settings` as `Describe` gives them |
| `PUT /api/admin/settings/{tab}` | admin, CSRF | `{"settings": {"key": value}}`, `null` resets to the default → the tab. The same validation as the wizard: valid values are saved even when others are not; those come back with `422` and `fields`. `404` for a tab that doesn't exist |
| `POST /api/admin/settings/test/{thing}` | admin, CSRF | `{"ok": true}` or `{"ok": false, "error"}`; `409` with `"code": "test_not_ready"` when the test can't run yet |

## User management

Admins create and manage accounts at `/admin/users`. The routes live in `backend/internal/auth/users.go`.

* **New accounts get a temporary password.** The backend makes it (16 random characters in four groups, such as `k7mq-x2pd-9vbn-c4tr`), stores only its hash and returns it once. The web app shows it in a dialog with a copy button; the admin passes it on, and the user changes it on the account page. Admins can set a new temporary password later; that ends every session of the account.
* **Roles.** Admins can make anyone an admin or a member. Sessions read the user on every request, so a role change applies to open sessions at once, without a new sign-in.
* **Disabling** an account ends all its sessions at once, voids its open sign-in and reset links and blocks sign-in until an admin enables it again. Enabling keeps the old password.
* **Admins can't demote, disable or reset themselves**, so one admin always remains. The API answers `409` with `"code": "cannot_demote_self"`, `"cannot_disable_self"` or `"cannot_reset_self"`; the page shows no actions on the admin's own row. Every change runs under a Postgres advisory lock and checks again that the acting admin is still an active admin, so two admins who demote each other at the same moment can't leave none.
* **Admins only**, like the admin settings: members get `403` (`"code": "admin_only"`), signed-out visitors `401`, writes need the CSRF token, and the gate answers `503` until setup is finished.

| Route | Who | What it does |
| -- | -- | -- |
| `GET /api/admin/users` | admin | `{"users"}`, oldest first |
| `POST /api/admin/users` | admin, CSRF | `{"email", "role"}` (`role` defaults to `member`) → `201 {"user", "temporary_password"}`; `409` with `"code": "email_taken"`, `422` with `fields` |
| `PATCH /api/admin/users/{id}` | admin, CSRF | `{"role"}` and/or `{"disabled"}` → `{"user"}`. Disabling ends every session of the account. `409` for the admin's own account, `404` for an unknown id |
| `POST /api/admin/users/{id}/password` | admin, CSRF | Sets a new temporary password and ends every session → `{"user", "temporary_password"}`; `409` with `"code": "cannot_reset_self"`, `404` for an unknown id |

Here a user also has `disabled_at`: when the account was disabled, or `null` while it is active.
