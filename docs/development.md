# Developing Statusly

Repo layout, tooling, the dev stack, CI, images, the database and background work. Back to the [README](../README.md).

* [Layout](#layout)
* [Requirements](#requirements)
* [Common tasks](#common-tasks)
* [Web app](#web-app)
  * [Languages](#languages)
* [Dev stack](#dev-stack)
  * [Caddy](#caddy)
  * [Checks](#checks)
* [CI](#ci)
* [Production images](#production-images)
* [Database](#database)
  * [Migrations](#migrations)
  * [Queries](#queries)
  * [Database tests](#database-tests)
* [Background queues](#background-queues)
* [Housekeeping](#housekeeping)

## Layout

```text
apps/web/              Next.js web app (App Router, TypeScript, Tailwind, shadcn/ui)
  app/                 routes, root layout and the PWA manifest
    (app)/             signed-in pages, inside the app shell
    login/link/        sign-in links from mail (/login/link#token=…), and asking for one
    reset-password/    password resets from mail (/reset-password#token=…), and asking for one
    signup/            the sign-up page
    setup/             the first-run setup wizard
    status/[slug]/     public status pages, rendered on the server from public data
  components/          app components; components/ui/ comes from the shadcn CLI
    app-shell/         sidebar, top bar, user menu and the session context
    auth/              the sign-in form, the form that asks for a link by mail and the frame around
                       signed-out pages
    monitors/          the monitor editor, its fields (shared with the channel dialog), its channel picker,
                       the status dot, maintenance and degraded badges and uptime bar, and one file per monitor type in types/
    maintenance/       the maintenance window dialog
    notifications/     the notification channel dialog, and one file per channel type in types/
    public-status/     a status page as the public sees it, with one component per style in styles/
    settings/          the settings form, shared by the setup wizard and the admin settings page,
                       and the admin settings page's tabs
    servers/           the server charts with their threshold lines (metric-chart.tsx) and the newest sample
                       (snapshot.tsx), shared by the server pages and the monitor page
    setup/             the setup wizard's steps
  hooks/               React hooks: use-live-events.ts (live updates), use-agent-summaries.ts (agent names for
                       locations), use-coalesced.ts (one read at a time, for pages that read again on events),
                       use-duration.ts (durations such as "2 h 5 min"); use-mobile.ts comes from the shadcn CLI
  i18n/                languages (config.ts) and the per-request language (request.ts)
  lib/                 api.ts (fetch helper), session.ts (writes), auth.ts (accounts client),
                       setup.ts (setup wizard client), admin-settings.ts (admin settings client),
                       admin-users.ts (admin users client), settings.ts (settings to form values and back),
                       monitors.ts (monitors client), notifications.ts (notification channels client),
                       status-pages.ts (status pages client), displays.ts (displays client),
                       public-status.ts (a status page's public data),
                       incidents.ts (incidents client),
                       maintenance.ts (maintenance windows client), agents.ts (agents client, location names and
                       the install commands), servers.ts (servers client and its chart points),
                       http.ts (URL and header helpers for forms), backend.ts (BACKEND_URL for server code)
  proxy.ts             sends every page to /setup until setup is finished, then 404s /setup;
                       404s a status page that isn't published
  messages/            UI copy in nl.json, en.json and de.json
  test/                vitest setup, render helper and a fake EventSource
  public/icons/        app icons
  PRODUCT.md           who Statusly is for and what copy may claim
  Dockerfile.dev       dev image: Node and pnpm, for `next dev`
  Dockerfile           production image: the standalone Next.js server
backend/               Go module github.com/DanericNetwork/statusly/backend
  cmd/statusly/        the one binary: serve, migrate, check-db, export, import, config, healthcheck, version, agent
  internal/server/     HTTP server, health probes, request log
  internal/database/   Postgres pool and migration runner
  internal/dbcheck/    checks that a database fits this build, for `statusly check-db` and the restore drill
  internal/transfer/   export files: the whole instance in one encrypted file, and restoring one on another server
  internal/configdoc/  the config file: monitors, status pages, channels and maintenance windows as readable JSON
  internal/kuma/       the Uptime Kuma import: a kuma.db or JSON backup turned into a config file
  internal/move/       move mode: freezes the old master during a move, and tells agents the new URL
  internal/identity/   the instance identity: the Ed25519 key agents check a move with
  internal/updates/    the update check: the newest release on GitHub, its changelog, and the agents behind
  internal/settings/   the settings catalog: env, database or default, live reload
  internal/crypt/      AES-256-GCM for secrets stored in Postgres
  internal/auth/       accounts, sessions, CSRF, roles and login throttling
  internal/setup/      first-run setup: the setup token, the gate and the wizard API
  internal/clientip/   the visitor's address behind Caddy, for rate limits
  internal/ratelimit/  in-memory rate limits per key (golang.org/x/time/rate), for the push and enrollment routes
  internal/mail/       email: the outbox and its worker, on the SMTP settings
  internal/mail/smtpmail/ the templates and the SMTP client, with no database code, so agents can send email alerts too
  internal/notify/     notification channel types: the Notifier interface, a registry and the alert texts
  internal/notify/webhook/ the generic webhook channel type
  internal/notify/discord/ the Discord channel type
  internal/notify/slack/ the Slack channel type
  internal/notify/telegram/ the Telegram channel type
  internal/notify/ntfy/ the ntfy channel type
  internal/notify/gotify/ the Gotify channel type
  internal/notify/email/ the email channel type, sent through internal/mail/smtpmail with the site's SMTP settings (or an agent's copy)
  internal/notify/webpush/ the web push channel type: RFC 8291 encryption and VAPID signing
  internal/push/       web push: the VAPID key, the devices of each user and the /api/push routes
  internal/notification/ notification channels: the /api/notifications routes, the notification outbox and its
                       worker
  internal/queue/      background workers for job tables in Postgres
  internal/housekeeping/ scheduled jobs, once across all backends
  internal/monitor/    monitors: data model, the /api/monitors routes, the push route, the check engine,
                       uptime stats and the /api/servers routes of the server pages
  internal/statuspage/ status pages: data model, the /api/status-pages admin routes, layouts, logos, favicons and custom CSS
  internal/display/    wall displays and rotations: data model, admin routes, tokens, and the screens' routes and stream
  internal/incident/   incidents: data model and the /api/incidents routes, with their timeline of updates
  internal/maintenance/ maintenance windows: data model, the /api/maintenance routes and applying the windows
  internal/maintenance/schedule/ when a window is in effect, from its recurrence; no database code
  internal/agents/     agents: the /api/admin/agents routes, enrollment, the agents' bearer auth and the sync API
                       (config long poll, result batches, going offline)
  internal/agentapi/   the wire format of /api/agent/v1, shared by the master and the agent; no database code
  internal/agent/      the agent itself (`statusly agent`): enrolling, the check schedule, syncing with the master
                       and the heartbeat; no database code
  internal/agent/buffer/ the agent's bbolt file: results until the master acks them, and the last config
  internal/events/     live updates to the browser: GET /api/events (Server-Sent Events)
  internal/check/      monitor types: each a checker in Go code, kept in a registry
  internal/check/state/ a monitor's state machine per location, and its overall state from its locations
  internal/check/httpcheck/ the HTTP(S) monitor type
  internal/check/tcpcheck/ the TCP port monitor type
  internal/check/pingcheck/ the ping (ICMP) monitor type
  internal/check/dnscheck/ the DNS record monitor type
  internal/check/dockercheck/ the Docker container monitor type (agents only)
  internal/check/pushcheck/ the push (heartbeat) monitor type
  internal/check/servercheck/ the server monitor type: an agent's own CPU, memory, disk, load and network, from /proc
  internal/store/      generated queries (sqlc); SQL in internal/store/queries/
  internal/dbtest/     a fresh database per test
  migrations/          goose migrations, embedded in the binary
  sqlc.yaml            sqlc settings
  .air.toml            hot reload for the dev stack
  Dockerfile.dev       dev image: Go and air
  Dockerfile           production image: serve, and agents with `agent run`
scripts/               server bootstrap, backups, restore drill, install-agent.sh (an agent as a systemd service)
deploy/agent/          compose.yml: an agent in Docker
deploy/helm/           Helm charts: statusly (the master) and statusly-agent
docs/                  the reference and operations guides, the status page CSS hooks, and the JSON Schema of the config file
.github/workflows/     CI checks and image releases
docker-compose.yml     production stack
compose.dev.yml        dev stack with hot reload
Caddyfile              Caddy config, shared by the dev and production stacks
Makefile               backend tasks, dev stack, checks, images and the agent's release files
.env.example           every setting, with the 3 required ones on top
```

## Requirements

* Node 24 (see `.nvmrc`) and pnpm 10 (pinned in `package.json`; run `corepack enable` to use it).
* Go 1.26 or newer.
* PostgreSQL 16, for the backend and for the database tests.
* [golangci-lint](https://golangci-lint.run) v2, for `make lint` and `make fmt`.
* [ShellCheck](https://www.shellcheck.net), for `make check`.
* Docker with the compose plugin, for the dev stack and `make check`.
* [Helm](https://helm.sh) 3.14 or newer, for `make check`.

## Common tasks

Run `make help` to list every target.

| Task | Command |
| -- | -- |
| Install web dependencies | `pnpm install` |
| Build the backend | `make build` |
| Run the Go tests | `make test` |
| Lint the Go code | `make lint` |
| Format the Go code | `make fmt` |
| Tidy `go.mod` | `make tidy` |
| Generate the store code | `make sqlc` |
| Check that the store code is up to date | `make sqlc-diff` |
| Apply migrations | `make migrate` |
| Set up a fresh server | `scripts/bootstrap-server.sh` as root (see [Server](server.md#server)) |
| Check a restored dump on the server | `scripts/restore-drill.sh` (see [Restore drill](server.md#restore-drill)) |
| Move to a new server | Follow [`docs/move.md`](move.md) (see [Moving to a new server](server.md#moving-to-a-new-server)) |
| Start the dev stack | `make dev` |
| Stop the dev stack | `make dev-down` |
| Follow the dev stack logs | `make dev-logs` |
| Reset the dev stack and its data | `make dev-reset` |
| Build the production images | `make images` |
| Build the agent's release files into `dist/` | `make agent-binaries` |
| Release | `gh release create v1.2.3 --target main --generate-notes` (see [Deploys](server.md#deploys)) |
| Deploy on the server | `git pull && docker compose pull && docker compose up -d` (see [Deploys](server.md#deploys)) |
| Run what CI runs | `make check` |
| Run one CI job | `make check-scripts`, `make check-config`, `make check-charts`, `make check-backend`, `make check-web` |
| Lint, typecheck, test or build the web app | `pnpm lint`, `pnpm typecheck`, `pnpm test`, `pnpm build` |

## Web app

`apps/web` is a Next.js 16 app (App Router, Turbopack, React 19) with Tailwind CSS 4 and shadcn/ui (style `radix-nova`, base colour neutral, `lucide` icons).

> [!IMPORTANT]
> Next.js 16 differs from older versions. Read the guides in `apps/web/node_modules/next/dist/docs/` before writing Next.js code. For example, middleware is now `proxy.ts`.

| Task | Command |
| -- | -- |
| Start the dev server on http://localhost:3000 | `pnpm --filter web dev` |
| Lint (ESLint with `eslint-config-next`) | `pnpm lint` |
| Typecheck (`next typegen && tsc --noEmit`) | `pnpm typecheck` |
| Run the tests once (vitest, jsdom, Testing Library) | `pnpm test` |
| Run the tests on every change | `pnpm --filter web test:watch` |
| Build `.next/standalone` | `pnpm --filter web build` |
| Add a shadcn component | `pnpm dlx shadcn@latest add <name>` from `apps/web` |

* **Components.** Add UI components with the shadcn CLI and commit what it writes to `components/ui/`. Don't hand-write what shadcn has.
* **Charts.** The shadcn `chart` component (Recharts): `ChartContainer` with a `ChartConfig` of colours from the theme (`var(--chart-1)` and so on), and `ChartTooltip` with `ChartTooltipContent`. Don't add another chart library.
* **Root layout.** It mounts the theme provider (light, dark or system), the tooltip provider, the next-intl provider and the sonner `Toaster`. Show toasts with `toast()` from `sonner`. The app renders inside `Suspense`, because every page reads the language cookie.
* **Cookies.** Only strictly necessary ones: the language cookie `NEXT_LOCALE`, and the backend's session and CSRF cookies. The theme and the sidebar state live in `localStorage`, so no cookie banner is needed. (`components/ui/sidebar.tsx` is changed for this; keep it when updating the component.)
* **Backend calls.** `request<T>(method, url, headers?, body?)` in `lib/api.ts` sends and reads JSON at the same origin and throws an `ApiError` with the backend's `error` message, the status, the body and the headers. `errorCode(err)` and `fieldErrors(err)` read its `code` and `fields`. A `Blob` body, such as a picked file, is sent as it is with its own type rather than as JSON.
* **Writes.** Send every write with `change<T>(method, url, body?)` from `lib/session.ts`. It fetches the CSRF token once, sends it in `X-CSRF-Token`, fetches a new one and retries once after a CSRF `403`, and takes the new token from sign-in, sign-up and logout answers. A `401` fires `SIGNED_OUT_EVENT`, which shows the sign-in form.
* **API clients.** One typed client per area in `lib/<area>.ts`, with its types and zod schemas. `lib/auth.ts` is the one for accounts and sessions.
* **Live updates.** `useLiveEvents({ check_result, monitor_state, agent_state, onOpen })` from `hooks/use-live-events.ts` keeps `GET /api/events` open while the component is mounted and calls the matching handler with each event's parsed data. `onOpen` runs on every (re)connect: read the current state there, because events sent while the stream was down are not sent again. After an error it closes the stream and reconnects after 1 s, doubling up to 30 s (half of each wait is random), and starts over at 1 s once a stream opens.
* **Drag and drop.** `@dnd-kit/react` (`DragDropProvider`, `useSortable`, `useDroppable`) is the only drag-and-drop library. Give every sortable a handle button, so it can also be picked up with Space and moved with the arrow keys.
* **Scoped themes.** The `dark:` variant applies under `.dark` unless a `.light` inside it is closer, and the light colours are set on `:root` and `.light`. So a wrapper with `light` or `dark` gives its contents that theme whatever the app's theme is; the [status page](public-pages.md#the-status-page-editor) and its preview use this.
* **App shell.** Signed-in pages go in `app/(app)/`. Its layout renders `AppShell`, which reads the session in the browser with `GET /api/auth/me` (the server never renders signed-in data) and shows the sign-in form in place of the page while signed out. It checks again when the tab becomes visible, so a session ended elsewhere (for example by a password change) shows the sign-in form. Read the user with `useSession()`; wrap admin pages in `AdminOnly`. Sidebar entries live in `components/app-shell/app-sidebar.tsx`; admin entries show to admins only.
* **Server-rendered data.** The only pages the server renders with data are the [public status pages](public-pages.md#the-public-page): public data, read from `BACKEND_URL` (`lib/backend.ts`) with the visitor's address passed on in `X-Forwarded-For`, so the backend's per-IP limits count the visitor.
* **Instant navigation.** Every page in `app/(app)/` exports `instant = false`: the shell renders it only once the browser knows the session, so Next.js can't validate it.
* **Forms.** react-hook-form with `zodResolver` on the shadcn `Field` components; `TextField` in `components/form-field.tsx` does the common case. Schema messages are keys under `FormErrors` in the message files. `applyFieldErrors()` puts the backend's `fields` on the matching fields; map known `code`s to translated messages where the UI can.
* **Tests.** They sit next to the code as `*.test.ts(x)`. `renderWithProviders()` from `@/test/render` renders inside the same providers as the root layout and returns a `user` from `user-event`.
* **Build.** `output: "standalone"` with `outputFileTracingRoot` at the repo root, because pnpm keeps `node_modules` there. The server is `.next/standalone/apps/web/server.js`; copy `.next/static` and `public` next to it.
* **PWA.** `app/manifest.ts` and the icons in `public/icons/` make the app installable. The icon source is `app/icon.svg`, also the favicon. `public/sw.js` is the service worker, registered by the app shell, for [web push](alerts.md#web-push) only: it shows pushed notifications and opens their page on a click. It has no `fetch` handler, so it caches nothing, and `next.config.ts` serves it with `Cache-Control: no-cache` so a new version takes over at once.
* **Copy.** Read `apps/web/PRODUCT.md` before writing UI text. Copy lives in the message files, never inline.

### Languages

The app speaks Dutch (`nl`, the default), English (`en`) and German (`de`) with [next-intl](https://next-intl.dev). The language is not in the URL.

* **Picking the language.** `i18n/request.ts` uses the `NEXT_LOCALE` cookie, else the selectable language the browser prefers most in `Accept-Language` (by `q` weight), else Dutch. The time zone is `Europe/Amsterdam`.
* **Switching.** `LanguageSwitcher` sets the cookie and refreshes the page. It lists `SELECTABLE_LOCALES`, each in its own language.
* **Config.** `i18n/config.ts` holds `LOCALES`, `DEFAULT_LOCALE`, `SELECTABLE_LOCALES`, the language names and the cookie name.
* **Messages.** `messages/{nl,en,de}.json`, grouped by page or component. English is the reference: `global.d.ts` types every key against `en.json`.
* **Using them.** Server components call `getTranslations`, client components `useTranslations`. Tests render in English.
* **New strings.** Every new string goes into all three files in the same PR. `pnpm test` fails when a file misses a key or has an extra one, when a message isn't valid ICU, or when a Dutch message is still the English text.
* **A new language.** Add it to `LOCALES` and add its file with the English text for every key. Add it to `SELECTABLE_LOCALES` only once it is fully translated.

## Dev stack

`make dev` starts the whole app with hot reload on http://localhost. It needs only Docker: no `.env`, Go or Node on the host.

| Service | What it runs | Health check |
| -- | -- | -- |
| `caddy` | `caddy:2.11-alpine` with the shared `Caddyfile`, on host port 80 | Caddy's admin API |
| `web` | `next dev` on the bind-mounted repo (`apps/web/Dockerfile.dev`). Runs `pnpm install` on every start. | `GET /manifest.webmanifest` |
| `backend` | `statusly serve` under [air](https://github.com/air-verse/air) (`backend/Dockerfile.dev`, `backend/.air.toml`) | `statusly healthcheck` |
| `postgres` | `postgres:16` on `127.0.0.1:5432`. User, password and database are all `statusly`. | `pg_isready` |

Services start in health order: `postgres`, then `backend`, then `web`, then `caddy`. The first start takes a few minutes, because it downloads the Go modules and installs the web dependencies.

* **Hot reload.** Saving a `.go` or `.sql` file under `backend/` rebuilds and restarts the backend. air stops the old process with SIGINT, so it shuts down cleanly, and keeps it running when the new code doesn't build. Saving a file under `apps/web/` hot-reloads the page.
* **Volumes.** `node_modules`, `.next`, the pnpm store, the Go caches and the database live in Docker volumes, so they never mix with the host's. air writes the binary to `backend/tmp/` (ignored by git).
* **Settings.** The stack sets `DATABASE_URL`, `PGPASSWORD`, a fixed dev `APP_SECRET_KEY` and `PUBLIC_URL=http://localhost` itself. When `.env` exists the backend reads it too, but these values win, so a production `.env` can't point the dev stack elsewhere.
* **Ports.** Set `HTTP_PORT` and `POSTGRES_PORT` in `.env` or the shell when 80 or 5432 are taken, for example `HTTP_PORT=8080 make dev`. Then open http://localhost:8080.
* **Ping.** The backend sets `net.ipv4.ping_group_range` to `0 2147483647` (`sysctls` in `compose.dev.yml`), so [ping monitors](monitoring.md#ping-monitors) work without root.
* **Database tests.** With the stack running, the dev Postgres can host them: `TEST_DATABASE_URL='postgres://statusly@localhost:5432/statusly?sslmode=disable' PGPASSWORD=statusly make test`.

| Task | Command |
| -- | -- |
| Start the stack and follow its logs | `make dev` |
| Stop it | `make dev-down` (or Ctrl-C in `make dev`) |
| Follow the logs of a running stack | `make dev-logs` |
| Show the services and their health | `docker compose -f compose.dev.yml ps` |
| Open `psql` | `docker compose -f compose.dev.yml exec postgres psql -U statusly` |
| Stop it and delete every volume, the database included | `make dev-reset` |

### Caddy

The `Caddyfile` serves both the dev stack and production, so it holds no dev-only settings.

* `/api/*` goes to `backend:8080`, everything else to `web:3000`. Both send `X-Forwarded-For` with exactly one entry: the visitor's address.
* Request bodies to `/api/*` are limited to 32 MB, except the setup wizard's restore upload (`/api/setup/import/upload`), which takes up to 100 GB, and the Uptime Kuma import (`/api/admin/kuma/import*`), which takes up to 2 GiB. The backend streams both to disk.
* Responses are compressed with zstd or gzip, except on paths ending in `/events` and on `/api/agent/*`. Server-Sent Events routes must end in `/events`, because compression buffers the stream. The [agent API](agents.md#syncing), with its config long poll, passes through unchanged. `reverse_proxy` flushes every `text/event-stream` answer at once, so the stream needs no `flush_interval`.
* The site address is `{$SITE_ADDRESS::80}`: plain HTTP on port 80 when `SITE_ADDRESS` is unset. Set it to a domain to get a Let's Encrypt certificate. Leave it out rather than empty: an empty `SITE_ADDRESS` breaks the config.
* Forwarding headers are trusted only from private networks (`trusted_proxies static private_ranges`, `trusted_proxies_strict`). The visitor's address comes from `Cf-Connecting-Ip`, else `X-Forwarded-For`.

### Checks

`make check` runs exactly what CI runs. It runs on the host, so it needs the tools from [Requirements](#requirements), Node 24 included, and `pnpm install`. CI runs one job per target:

| Target | CI job | What it checks |
| -- | -- | -- |
| `make check-scripts` | Scripts and config | shellcheck on every `*.sh` file |
| `make check-config` | Scripts and config | `docker compose config --quiet` on every compose file, with dummy values for the required settings, and `caddy validate` on the `Caddyfile` with and without `SITE_ADDRESS` |
| `make check-charts` | Scripts and config | `helm lint` and `helm template` on both charts in `deploy/helm` |
| `make check-backend` | Backend | golangci-lint, `sqlc diff` (fails when the store code is out of date) and the Go tests |
| `make check-web` | Web | `pnpm lint`, `pnpm typecheck` and `pnpm test` |

Without `TEST_DATABASE_URL`, `make check` skips the database tests. Set it as in [Database tests](#database-tests) to run them, as CI does.

## CI

`.github/workflows/ci.yml` runs every check. It runs on every pull request, so a failing check shows up before the merge; you can also run it by hand, and a release runs it too.

* **On a pull request.** Each push to the pull request starts a new run and cancels the run before it. To block merges until CI passes, make the **CI** checks required in the branch protection for `main`.
* **By hand.** In GitHub, open Actions, pick **CI**, then **Run workflow**. Or run `gh workflow run ci.yml --ref main`, then `gh run watch`.
* **From a release.** `release.yml` calls it with `workflow_call` before it builds any image (see [Deploys](server.md#deploys)).
* **Jobs.** Each job runs one `make check-*` target, so CI and `make check` can't drift apart. The Backend job runs the tests against a Postgres 16 service container through `TEST_DATABASE_URL`. The Web job installs with `pnpm install --frozen-lockfile`, so a stale `pnpm-lock.yaml` fails it.
* **Versions.** Go comes from `backend/go.mod`, Node from `.nvmrc` and pnpm from `package.json`. golangci-lint is pinned in the workflow.

## Production images

`backend/Dockerfile` builds `statusly-backend` from `backend/`. Go cross-compiles on the builder's own platform (`CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}"`, with BuildKit cache mounts), and the final stage is `gcr.io/distroless/static-debian12:nonroot`: CA certificates and tzdata, no shell, the binary owned by root. Entrypoint `statusly`, command `serve`, health check `statusly healthcheck`. It builds for `linux/amd64` and `linux/arm64`, because [agents](agents.md#installing-an-agent) run it on ARM hosts too:

```sh
docker build -t statusly-backend --build-arg VERSION=v1.2.3 backend
docker buildx build --platform linux/amd64,linux/arm64 -t statusly-backend backend
```

`/var/lib/statusly-agent` in the image belongs to `nonroot` with mode `0700`, so a new volume mounted there takes that owner and an agent can write to it.

`apps/web/Dockerfile` builds `statusly-web` from the repo root, because it needs the pnpm workspace and its lockfile. It runs `pnpm install --frozen-lockfile --filter web...` and `pnpm --filter web build`, with BuildKit caches for the pnpm store and `.next/cache`. The final stage is `node:24-alpine` running as `node`. It copies `.next/standalone`, `.next/static` and `public` and runs `node apps/web/server.js` on port 3000. The health check fetches `/manifest.webmanifest`, which loads without the backend. The app files belong to root. The one exception is `apps/web/.next/cache`, which `node` owns because Next writes its runtime cache there. Point it at the backend with `BACKEND_URL`:

```sh
docker build -f apps/web/Dockerfile -t statusly-web .
docker run -p 3000:3000 -e BACKEND_URL=http://backend:8080 statusly-web
```

`make images` builds both images for your own machine as `statusly-backend:$VERSION` and `statusly-web:$VERSION`. `VERSION` defaults to `dev` and is stamped into the backend binary:

```sh
make images VERSION=v1.2.3
```

## Database

Postgres is the only data store. The backend connects with:

| Setting | What it is |
| -- | -- |
| `DATABASE_URL` | Postgres URL **without** the password, for example `postgres://statusly@postgres:5432/statusly?sslmode=disable`. The backend refuses a URL with a password in it. |
| `PGPASSWORD` | The password for that user. |

The pool holds at most 20 connections.

### Migrations

Migrations live in `backend/migrations/` and are embedded in the binary. To change the schema, add the next numbered file, `000NN_<what>.sql`, with a `-- +goose Up` and a `-- +goose Down` section. Production only goes forward, but every file still has its Down section.

`statusly serve` applies pending migrations before it starts listening. It holds a Postgres advisory lock while it does, so two backends that start together never apply a migration twice: the second waits (up to 5 minutes) and then finds nothing to do. `statusly migrate` (or `make migrate`) applies them and exits.

### Queries

Write SQL in `backend/internal/store/queries/<area>.sql`, then run `make sqlc` and commit the generated code in `backend/internal/store/`. sqlc reads the schema from the migrations. `make sqlc` runs a pinned sqlc version through `go run`, so nothing needs installing, and `make sqlc && git diff --exit-code` stays clean. Types: `timestamptz` becomes `time.Time` (`*time.Time` when nullable), `timestamp` (a wall-clock time without a zone) a UTC `time.Time`, `inet` becomes `netip.Addr`, and other nullable columns become pointers.

### Database tests

`dbtest.EmptyDB(t)` creates a database with a random name, applies every migration, returns a pool and drops the database when the test ends. Set `TEST_DATABASE_URL` to a server where the user may create databases; without it, tests that need a database are skipped.

```sh
TEST_DATABASE_URL='postgres://postgres@localhost:5432/postgres?sslmode=disable' make test
```

## Background queues

`backend/internal/queue` runs the workers for job tables such as the mail outbox and the notification outbox. A `queue.Queue[J]` supplies the table's SQL, the `queue.Worker` the loop around it: **claim** a due job (with `FOR UPDATE SKIP LOCKED` and a lease, as above), **run** it, mark it **done**, or record the failure and **back off** (`queue.Backoff(attempt, base, limit)`).

* **Waking.** Each worker holds one connection that `LISTEN`s on the queue's channel, so a job added with `NOTIFY` in its transaction runs right after the commit. An idle worker otherwise sleeps until the next job is due, at most a minute, so a missed notification costs at most that.
* **Panics** in a job, or in the queue's own SQL, are recovered and logged with their stack; a job that panicked counts as failed. The worker goes on.
* **Shutdown.** On SIGTERM a worker stops claiming. A running job gets 20 seconds to finish before its context is canceled, and its outcome is still recorded. `serve` waits for it before it closes the pool.
* **Pausing.** `Worker.PauseWhile` stops a worker claiming while a check is true; `serve` pauses every worker, the check engine, maintenance windows and housekeeping during a [move](data.md#move-mode).

## Housekeeping

`statusly serve` runs scheduled jobs from a ticker (`backend/internal/housekeeping`) that looks for due jobs at start and every minute. Every backend runs the ticker, but a job runs once per interval across all of them: the backend takes `pg_try_advisory_lock` for the job (the others skip it rather than wait), checks the job's last start in `housekeeping_runs`, then runs it and records when it finished and any error. A panic in a job is recovered, logged and recorded like an error. On shutdown a running job sees the cancellation, and `serve` waits for it.

| Job | Every | What it does |
| -- | -- | -- |
| `prune_login_attempts` | 1 hour | Deletes login attempts older than the 15-minute throttle window |
| `prune_auth_tokens` | 1 hour | Deletes expired sign-in and reset links |
| `build_rollups` | 5 minutes | Sums up recent check results and server metrics into hourly and daily rollups (see [Uptime stats](monitoring.md#uptime-stats)) |
| `prune_check_results` | 1 hour | Deletes check results and server metrics older than `retention_raw_days` once they are rolled up |
| `prune_check_rollups` | 1 hour | Deletes check and server metric rollups older than `retention_rollup_days` |
| `prune_notifications` | 1 hour | Deletes sent and given-up notifications older than `retention_raw_days` |
| `mark_agents_offline` | every tick (1 minute) | Takes agents that haven't called for 3 minutes offline (see [Syncing](agents.md#syncing)) |
| `probe_agent_hosts` | every tick (1 minute) | Checks the hosts of agents that just went offline from outside and sends their offline alert (see [Publicly reachable agents](agents.md#publicly-reachable-agents)) |
| `scheduled_export` | every tick (1 minute) | Writes a scheduled export when one is due (see [Scheduled exports](data.md#scheduled-exports)). It has a runner of its own, so a long export doesn't hold up the jobs above |

A new job is a `housekeeping.Job{Name, Every, Run}` added in `serve` (`backend/cmd/statusly/main.go`).
