# Statusly

Statusly runs on one server with docker compose: a Go backend, a Next.js web app, Caddy in front and Postgres for all data. It also runs on Kubernetes, with a Helm chart for the master and one for agents: see [`docs/kubernetes.md`](docs/kubernetes.md).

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
docs/                  deploy and server-move guides, the status page CSS hooks, and the JSON Schema of the config file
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
| Set up a fresh server | `scripts/bootstrap-server.sh` as root (see [Server](#server)) |
| Check a restored dump on the server | `scripts/restore-drill.sh` (see [Restore drill](#restore-drill)) |
| Move to a new server | Follow [`docs/move.md`](docs/move.md) (see [Moving to a new server](#moving-to-a-new-server)) |
| Start the dev stack | `make dev` |
| Stop the dev stack | `make dev-down` |
| Follow the dev stack logs | `make dev-logs` |
| Reset the dev stack and its data | `make dev-reset` |
| Build the production images | `make images` |
| Build the agent's release files into `dist/` | `make agent-binaries` |
| Release | `gh release create v1.2.3 --target main --generate-notes` (see [Deploys](#deploys)) |
| Deploy on the server | `git pull && docker compose pull && docker compose up -d` (see [Deploys](#deploys)) |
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
* **Scoped themes.** The `dark:` variant applies under `.dark` unless a `.light` inside it is closer, and the light colours are set on `:root` and `.light`. So a wrapper with `light` or `dark` gives its contents that theme whatever the app's theme is; the [status page](#the-status-page-editor) and its preview use this.
* **App shell.** Signed-in pages go in `app/(app)/`. Its layout renders `AppShell`, which reads the session in the browser with `GET /api/auth/me` (the server never renders signed-in data) and shows the sign-in form in place of the page while signed out. It checks again when the tab becomes visible, so a session ended elsewhere (for example by a password change) shows the sign-in form. Read the user with `useSession()`; wrap admin pages in `AdminOnly`. Sidebar entries live in `components/app-shell/app-sidebar.tsx`; admin entries show to admins only.
* **Server-rendered data.** The only pages the server renders with data are the [public status pages](#the-public-page): public data, read from `BACKEND_URL` (`lib/backend.ts`) with the visitor's address passed on in `X-Forwarded-For`, so the backend's per-IP limits count the visitor.
* **Instant navigation.** Every page in `app/(app)/` exports `instant = false`: the shell renders it only once the browser knows the session, so Next.js can't validate it.
* **Forms.** react-hook-form with `zodResolver` on the shadcn `Field` components; `TextField` in `components/form-field.tsx` does the common case. Schema messages are keys under `FormErrors` in the message files. `applyFieldErrors()` puts the backend's `fields` on the matching fields; map known `code`s to translated messages where the UI can.
* **Tests.** They sit next to the code as `*.test.ts(x)`. `renderWithProviders()` from `@/test/render` renders inside the same providers as the root layout and returns a `user` from `user-event`.
* **Build.** `output: "standalone"` with `outputFileTracingRoot` at the repo root, because pnpm keeps `node_modules` there. The server is `.next/standalone/apps/web/server.js`; copy `.next/static` and `public` next to it.
* **PWA.** `app/manifest.ts` and the icons in `public/icons/` make the app installable. The icon source is `app/icon.svg`, also the favicon. `public/sw.js` is the service worker, registered by the app shell, for [web push](#web-push) only: it shows pushed notifications and opens their page on a click. It has no `fetch` handler, so it caches nothing, and `next.config.ts` serves it with `Cache-Control: no-cache` so a new version takes over at once.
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
* **Ping.** The backend sets `net.ipv4.ping_group_range` to `0 2147483647` (`sysctls` in `compose.dev.yml`), so [ping monitors](#ping-monitors) work without root.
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
* Responses are compressed with zstd or gzip, except on paths ending in `/events` and on `/api/agent/*`. Server-Sent Events routes must end in `/events`, because compression buffers the stream. The [agent API](#syncing), with its config long poll, passes through unchanged. `reverse_proxy` flushes every `text/event-stream` answer at once, so the stream needs no `flush_interval`.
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
* **From a release.** `release.yml` calls it with `workflow_call` before it builds any image (see [Deploys](#deploys)).
* **Jobs.** Each job runs one `make check-*` target, so CI and `make check` can't drift apart. The Backend job runs the tests against a Postgres 16 service container through `TEST_DATABASE_URL`. The Web job installs with `pnpm install --frozen-lockfile`, so a stale `pnpm-lock.yaml` fails it.
* **Versions.** Go comes from `backend/go.mod`, Node from `.nvmrc` and pnpm from `package.json`. golangci-lint is pinned in the workflow.

## Production images

`backend/Dockerfile` builds `statusly-backend` from `backend/`. Go cross-compiles on the builder's own platform (`CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}"`, with BuildKit cache mounts), and the final stage is `gcr.io/distroless/static-debian12:nonroot`: CA certificates and tzdata, no shell, the binary owned by root. Entrypoint `statusly`, command `serve`, health check `statusly healthcheck`. It builds for `linux/amd64` and `linux/arm64`, because [agents](#installing-an-agent) run it on ARM hosts too:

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

## Server

Statusly runs on one EU VPS (for example Hetzner) with Debian 12 or an Ubuntu LTS. `scripts/bootstrap-server.sh` turns a fresh one into a Statusly host. Run it once as root. Running it again is safe, and changes nothing on a server that is already set up:

```sh
scp scripts/bootstrap-server.sh root@server: && ssh root@server sh bootstrap-server.sh
```

It refuses to start until root has a key in `/root/.ssh/authorized_keys`, because it turns off password sign-in. It then:

* installs Docker Engine and the compose plugin from Docker's apt repository. Container logs rotate at 5 × 10 MB (`/etc/docker/daemon.json`), which applies to containers created after the change: run `docker compose up -d --force-recreate` to apply it to older containers;
* creates the `deploy` user in the `docker` group. The user has no password and gets root's SSH keys, copied again on every run;
* allows SSH sign-in with keys only, root included (`/etc/ssh/sshd_config.d/00-statusly.conf`);
* turns on ufw with only 22, 80 and 443 open (TCP, plus UDP 443 for HTTP/3). It leaves other rules alone, but lists them;
* turns on unattended security upgrades.

It prints each change it makes, and `No changes` when there were none.

> [!IMPORTANT]
> Docker bypasses ufw for published ports: a port in a compose file is open to the internet, whatever ufw says. That is why only Caddy publishes ports. Check it with `docker ps --format '{{.Names}}\t{{.Ports}}'`: only `statusly-caddy-1` may list any.

Then, as `deploy` (`ssh deploy@server`):

1. Make a deploy key and add it to the repo, read-only (GitHub: **Settings → Deploy keys → Add deploy key**, with **Allow write access** off):

   ```sh
   ssh-keygen -t ed25519 -N '' -C "statusly@$(hostname)" -f ~/.ssh/statusly_deploy
   cat ~/.ssh/statusly_deploy.pub
   printf 'Host github.com\n  IdentityFile ~/.ssh/statusly_deploy\n  IdentitiesOnly yes\n' >> ~/.ssh/config
   ```

2. Clone into `~/statusly`, and fill in `.env` as [Production stack](#production-stack) describes:

   ```sh
   git clone git@github.com:DanericNetwork/Statusly.git ~/statusly
   cd ~/statusly && cp .env.example .env && chmod 600 .env && nano .env
   ```

3. Back up `.env` in a password manager: `scripts/env-backup.sh` prints it and records its fingerprint (see [.env](#env)).

4. If the images are private, log in to GHCR with a GitHub token that has only `read:packages`:

   ```sh
   docker login ghcr.io -u <github-user> --password-stdin
   ```

5. Start the stack: `docker compose pull && docker compose up -d`. The images exist once the first release is out (see [Deploys](#deploys)). Before that, `docker compose build` builds them from the checkout.

6. Open `PUBLIC_URL` and finish the [setup wizard](#the-setup-wizard). Its token is in `docker compose logs backend | grep setup_token`.

7. Run the [restore drill](#restore-drill): `scripts/restore-drill.sh`. The `backup` service makes a dump when it starts, so there is one to drill at once. Run it again after the first nightly dump.

## Production stack

`docker-compose.yml` runs Statusly on one server, in a checkout of the repo. Copy `.env.example` to `.env` and set the three required values: `POSTGRES_PASSWORD`, `APP_SECRET_KEY` (`openssl rand -base64 32`) and `PUBLIC_URL`. Then build from the checkout, or pull the released images:

```sh
docker compose build && docker compose up -d
docker compose pull && docker compose up -d
```

Open `PUBLIC_URL` and finish the [setup wizard](#the-setup-wizard). Its token is in `docker compose logs backend | grep setup_token`.

| Service | Image | Memory | Networks | Notes |
| -- | -- | -- | -- | -- |
| `caddy` | `caddy:2.11-alpine` | 256 MB | `edge` | The only service with published ports: `HTTP_PORT` (80), and `HTTPS_PORT` (443, TCP and UDP for HTTP/3) |
| `web` | `ghcr.io/danericnetwork/statusly-web:${IMAGE_TAG:-latest}` | 512 MB | `edge` | `BACKEND_URL=http://backend:8080` |
| `backend` | `ghcr.io/danericnetwork/statusly-backend:${IMAGE_TAG:-latest}` | 512 MB | `edge`, `internal`, `agent` | Reads `.env`; applies the migrations before it listens; `stop_grace_period: 30s`; the [ping sysctl](#ping-monitors) |
| `agent` | `ghcr.io/danericnetwork/statusly-backend:${IMAGE_TAG:-latest}` | 256 MB | `agent`, `agent-docker-proxy` | The [built-in agent](#the-built-in-agent), for this server's own server and docker monitors |
| `agent-docker-proxy` | `tecnativa/docker-socket-proxy:3.4` | 64 MB | `agent-docker-proxy` | The built-in agent's read-only view of the Docker socket |
| `postgres` | `postgres:16` | 1 GB | `internal` | Data in the `postgres_data` volume |
| `backup` | `postgres:16` | 256 MB | `internal` | `pg_dump` at start and daily into `BACKUP_DIR`; see [Backups](#backups) |
| `offsite` | `rclone/rclone:1` | 256 MB | `offsite` | Copies new dumps to an S3-compatible bucket; see [Backups](#backups) |

* **Health and order.** Every service has a health check, `restart: unless-stopped` and a `mem_limit`, and starts once the services it depends on are healthy: Postgres, then the backend, then web, then Caddy. `backup` waits for Postgres; `offsite` for nothing.
* **Images.** `web` and `backend` have both `image:` and `build:`, so `docker compose build` works before the first release. `IMAGE_TAG` in `.env` pins a release; it defaults to `latest`.
* **Networks.** `internal` is an `internal: true` network: Postgres can't reach the internet, and nothing outside the stack can reach Postgres. `edge` carries Caddy, web and the backend's own checks. `offsite` has only the `offsite` service, so the one container holding the bucket key can't reach Postgres.
* **Settings.** Compose sets `DATABASE_URL` and `PGPASSWORD` (from `POSTGRES_PASSWORD`) on the backend; everything else comes from `.env`. A missing required value stops compose before anything starts, with the fix in the message:

  ```text
  $ docker compose config --quiet
  error while interpolating services.backend.environment.APP_SECRET_KEY: required variable APP_SECRET_KEY is missing a value: set APP_SECRET_KEY in .env (openssl rand -base64 32)
  ```

* **Volumes.** `postgres_data` holds the database and `caddy_data` the certificates. Keep both. The dumps go in `BACKUP_DIR` on the host (`./backups`). `transfer` holds an export uploaded in the setup wizard until it is [restored](#restore) (`STATUSLY_TRANSFER_DIR`); it is empty otherwise.

Two ways to reach it, chosen in `.env`:

| | Behind a Cloudflare tunnel | Direct |
| -- | -- | -- |
| `SITE_ADDRESS` | unset: plain HTTP on port 80 | the domain, for example `status.example.com`: a Let's Encrypt certificate, HTTPS and HTTP/3 |
| `HTTP_PORT` | `127.0.0.1:80` | unset (80) |
| `HTTPS_PORT` | `127.0.0.1:443` | unset (443) |
| `PUBLIC_URL` | `https://status.example.com` | `https://status.example.com` |

Behind a tunnel, binding both ports to `127.0.0.1` leaves nothing exposed: the tunnel connects from the server itself. Direct, the domain's DNS must point at the server and ports 80 and 443 must be open, for Let's Encrypt. Either way, agents connect to `PUBLIC_URL`, and Caddy passes `/api/agent/*` through uncompressed.

## Deploys

Nothing deploys by itself, and GitHub never connects to the server. [`docs/deploy.md`](docs/deploy.md) has every step, rollback and agent updates included.

* **Release.** Merge into `main`, then `gh release create v1.2.3 --target main --generate-notes`. Publishing the release starts `.github/workflows/release.yml`.
* **Release workflow.** It calls `ci.yml` first; if a check fails, nothing is pushed. Then buildx builds `statusly-backend` (`linux/amd64`, `linux/arm64`) and `statusly-web` (`linux/amd64`), with a GitHub Actions cache per image, and pushes them to GHCR. The release tag goes in as the `VERSION` build arg, and OCI labels carry the source, revision and version. It also attaches the [agent's release files](#installing-an-agent) to the release.
* **Tags.** A full release gets its own tag (`v1.2.3`) and `latest`. A pre-release (`v1.2.3-rc.1`) gets only its own tag, and `releases/latest` skips it.
* **Deploy.** On the server, in `~/statusly`: `git pull && docker compose pull && docker compose up -d`. The backend applies the migrations on start. Afterwards: `docker compose ps` and `docker image prune -f`.
* **Rollback.** Set `IMAGE_TAG=v1.2.2` in `.env`, then pull and up again; delete the line to follow `latest` again. Migrations are forward only: when the old backend can't run on the new schema, fix forward with a new release.

### Updates

**Admin → Updates** (`/admin/updates`) shows the version this server runs next to the newest full release on GitHub, the release notes of every release since, each agent's version, and the commands that update the master and the agents (the same as in [`docs/deploy.md`](docs/deploy.md)). The sidebar marks Updates with a dot when a release is out or an agent is behind. The code lives in `backend/internal/updates`.

* **When it asks GitHub.** Only when an admin opens a page: the backend calls `api.github.com/repos/DanericNetwork/Statusly/releases` without a token, keeps the answer for 6 hours (a failure for 15 minutes), and **Check now** asks again at most every 30 seconds. With `update_check` off it never calls GitHub.
* **Latest** is the newest full release, as `releases/latest` picks it: pre-releases and drafts are left out. A build that isn't a release (`dev`) can't be compared, so it shows the latest release without calling it an update.
* **Agents.** Each agent reports its version on every call (its `User-Agent`). An agent is behind when it runs an older release than the newest of the latest release and the master's own version, so agents are still compared with the master when the check is off.

| Route | Access | |
| -- | -- | -- |
| `GET /api/admin/updates` | admin | `{"current", "current_release", "check_enabled", "latest", "update_available", "checked_at", "check_error", "changelog", "target", "agents", "outdated_agents", "repo_url"}`. A release is `{"tag", "name", "notes", "url", "published_at", "prerelease"}`; `changelog` is every full release newer than `current`, newest first; an agent is `{"id", "name", "status", "builtin", "version", "outdated"}` |
| `POST /api/admin/updates/check` | admin, CSRF | Asks GitHub now (at most every 30 seconds) → the same as `GET` |

## Moving to a new server

[`docs/move.md`](docs/move.md) moves a running master to a new server, step by step: by file or by direct transfer, keeping the domain or changing it. Everything comes along, history and secrets included, and the agents keep working without enrolling again. It also records how long each step took in the rehearsal.

* **Install the new server first**, with its own `.env` and a new `APP_SECRET_KEY`, but don't run its setup wizard.
* **Then freeze the old one** with [move mode](#move-mode), and move the data with a final [export](#export) and a [restore](#restore), or with a [direct transfer](#direct-transfer).
* **Same domain:** switch the DNS, and the agents reconnect by themselves. **New domain:** tell the old server the new address, and the agents [follow the move](#agents-follow-the-move).
* **Keep the old server in move mode for a few days**, then switch it off once every agent shows as reconnected on the new one.

Monitors the master checks itself aren't checked during the freeze. Agent monitors have no gap.

## Backups

Three copies, kept apart: nightly dumps on the server, the same dumps in a bucket at another provider, and `.env` in a password manager.

| What | Where | Made by |
| -- | -- | -- |
| Database dumps (`pg_dump -Fc`) | `BACKUP_DIR` on the server (default `./backups`) | the `backup` service |
| The same dumps | an S3-compatible bucket in the EU, at another provider | the `offsite` service |
| `.env`, with `APP_SECRET_KEY` | a password manager | you, with `scripts/env-backup.sh` |
| [Scheduled exports](#scheduled-exports) (optional) | `BACKUP_DIR/exports`, and the bucket | the backend, on the schedule set at `/admin/transfer` |

To move to another server instead, an [export](#export) is easier: one file that holds everything, secrets included, so the new server needs no copy of `APP_SECRET_KEY`. [Scheduled exports](#scheduled-exports) keep a recent one next to the dumps.

### Dumps

`backup` (`scripts/backup.sh`) dumps the database when it starts and every day at `BACKUP_TIME` (default `03:00`) in `TIME_ZONE`, and removes dumps older than `BACKUP_KEEP_DAYS` (default 14). There is no cron daemon: a loop sleeps until the next run and works the time out again each day, so daylight saving time doesn't move it.

* **Files.** `statusly-<UTC time>.dump`, readable by root only. A dump is written to a `.partial` file and renamed once `pg_restore --list` reads it back, so a `.dump` file is always complete. A failed dump is tried again 15 minutes later and old dumps are kept.
* **Health.** After each good dump the service touches `BACKUP_DIR/.last-good`. When that file is more than 25 hours old the service turns unhealthy, so a stopped schedule shows up in `docker compose ps` and in any monitor that watches container health.
* **The exports folder.** At every start the service also makes `BACKUP_DIR/exports` and gives it to the backend's user (65532), for [scheduled exports](#scheduled-exports). The backend mounts only that folder, so it can't touch the dumps.
* **By hand.** `docker compose restart backup` makes a dump now. `docker compose logs backup` says when the next one runs.

### Offsite copy

`offsite` (`scripts/offsite.sh`) checks every 5 minutes for a dump or a [scheduled export](#scheduled-exports) (in `exports/`) it hasn't copied yet, and copies it with `rclone copy --immutable` to `OFFSITE_BUCKET` (a bucket, optionally with a path: `statusly-backups/status.example.com`). It never deletes or overwrites: files removed on the server stay in the bucket, and a file that already exists there is never changed. Without `OFFSITE_BUCKET` it logs a warning once a day and does nothing else. After a failed copy it turns unhealthy until a later copy succeeds.

The remote comes from the `RCLONE_CONFIG_OFFSITE_*` variables in `.env` (see `.env.example`): type `s3` and the provider's endpoint, region and key. Compose passes only these to the container, not the rest of `.env`. Set up the bucket like this:

1. **Another provider, in the EU.** A bucket at the server's own provider goes down with the server's account. Pick an EU region for the GDPR.
2. **A lifecycle rule.** Old dumps expire through a rule on the bucket, since `offsite` never deletes anything. For example: expire objects under the prefix after 90 days. Turn on versioning too, and expire noncurrent versions after 30 days: then a stolen key can't destroy a dump by uploading over it. Object lock in governance mode does the same, where the provider offers it.
3. **A key that can't delete.** Give `offsite` a key limited to that bucket that can put, get and list, but not delete. Someone who takes over the server can then add files to the bucket, but can't remove the history. On AWS-style policies:

   ```json
   {
     "Version": "2012-10-17",
     "Statement": [
       { "Effect": "Allow", "Action": ["s3:ListBucket", "s3:GetBucketLocation"], "Resource": "arn:aws:s3:::statusly-backups" },
       { "Effect": "Allow", "Action": ["s3:PutObject", "s3:GetObject"], "Resource": "arn:aws:s3:::statusly-backups/*" }
     ]
   }
   ```

   Check it: `docker compose exec offsite rclone deletefile offsite:<bucket>/<a dump>` must fail with `AccessDenied`. `offsite` doesn't create the bucket, so the key needs no rights for that either.

### .env

The dumps hold the database, including the secrets stored in it (the SMTP password, the VAPID key, push tokens and secret monitor settings), encrypted with `APP_SECRET_KEY`. That key lives only in `.env`, and the split is on purpose: someone who gets a dump, from the server or the bucket, can't read those secrets without the key, and a leaked `.env` holds no data. So keep `.env` somewhere else than the dumps: in a password manager.

```sh
scripts/env-backup.sh          # prints .env to copy into the password manager, and records its fingerprint
scripts/env-backup.sh check    # says whether .env changed since: exit 0 unchanged, 1 changed, 2 never backed up
```

The fingerprint (a SHA-256 of `.env`) goes in `.env.fingerprint`, next to `.env`. Run `check` after changing `.env`, or from a login script, to know when the copy in the password manager is out of date. A dump is no use without its key: the backend checks the key on start and refuses a database that was set up with another one.

### Restore drill

A backup counts once it has been restored. `scripts/restore-drill.sh` proves that a dump restores into a working Statusly. Run it on the server, from the checkout, with the stack up: before going live and after any change to backups.

```sh
scripts/restore-drill.sh                                  # drills the newest dump
scripts/restore-drill.sh statusly-20261212T030000Z.dump   # drills that one
```

It restores the dump into a scratch database (`statusly_drill_<time>`) next to the live one, runs [`statusly check-db`](#logs-and-health) against it with the `APP_SECRET_KEY` from `.env`, compares the row count of every table with the live database, and drops the scratch copy, also when it fails. The live database is only read. It exits 0 when the drill passes and 1 when it fails. The Postgres tools run in the `backup` service and `check-db` in the backend image, so the server needs nothing else.

`check-db` checks that the schema has every migration of this release and none from a newer one, and that `APP_SECRET_KEY` opens every stored secret: the key check, encrypted settings, notification channel secrets, secret monitor settings, push tokens and the setup token. It changes nothing, so it is safe on the live database too. The row counts differ a little, because the live database keeps changing after the dump; the drill fails only when a live table is missing from the restore, or is empty there while live has rows.

To see it fail, give it another key: `APP_SECRET_KEY=$(openssl rand -base64 32) scripts/restore-drill.sh`. The key check fails first, then every secret, with `can't decrypt with this APP_SECRET_KEY`.

### Restoring for real

Restore next to the live database and swap the names, so the old one stays until the restored one works. With a dump from the bucket, copy it into `BACKUP_DIR` first. On a new server, put the `.env` from the password manager in place and start the stack first: the dump only opens with its own `APP_SECRET_KEY`.

```sh
dump=statusly-20261212T030000Z.dump

# 1. Restore into a new database and check it.
docker compose exec backup createdb statusly_restore
docker compose exec backup pg_restore --exit-on-error --no-owner --dbname=statusly_restore /backups/$dump
docker compose run --rm --no-deps -e DATABASE_URL='postgres://statusly@postgres:5432/statusly_restore?sslmode=disable' backend check-db

# 2. Stop what connects to the live database, and swap the names.
docker compose stop backend backup
docker compose exec postgres psql -U statusly -d postgres \
  -c 'ALTER DATABASE statusly RENAME TO statusly_old' \
  -c 'ALTER DATABASE statusly_restore RENAME TO statusly'

# 3. Start again.
docker compose start backend backup
```

A dump from an older release is fine: `serve` applies the missing migrations on start (`check-db` in step 1 then reports the schema as behind and skips the secrets; `serve` still refuses a wrong key when it starts). Once the site works, drop the old database: `docker compose exec postgres dropdb -U statusly statusly_old`. To go back instead, stop `backend` and `backup` and swap the names the other way.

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

## Logs and health

The backend is one binary, `statusly`:

| Command | What it does |
| -- | -- |
| `statusly serve` | Checks `APP_SECRET_KEY`, applies pending migrations, loads the settings, logs the setup token while setup isn't finished, then runs the API on `LISTEN_ADDR` (default `:8080`), the [housekeeping](#housekeeping) ticker and the [outbox](#the-outbox) worker. Stops cleanly on SIGTERM: open requests and a running job get 20 seconds to finish. |
| `statusly migrate` | Applies pending migrations and exits. |
| `statusly check-db` | Checks that the schema has every migration of this release and that `APP_SECRET_KEY` opens every stored secret, prints one line per check and exits 0 when all pass, else 1. It changes nothing. The [restore drill](#restore-drill) runs it against a restored dump. |
| `statusly export --out <file> [--no-history]` | Writes the whole instance to one encrypted file (see [Export](#export)). Reads one snapshot and changes nothing, so it is safe while `serve` runs. |
| `statusly import <file>` | Restores an export file into an empty database (see [Restore](#restore)). Refuses a database that has data. |
| `statusly config export [--out <file>]` | Writes the [config file](#config-file) to `<file>`, or to stdout. Reads one snapshot, so it is safe while `serve` runs. |
| `statusly config import [--dry-run] [--json] <file>` | Imports a [config file](#config-file) in one transaction, and prints what it did; `--dry-run` only shows what it would do, `--json` prints the report as JSON. Exits 1 with the JSON path of each problem when the file is refused. Safe while `serve` runs. |
| `statusly healthcheck` | Calls the local `/healthz` and exits 0 when it answers 200, else 1. The Docker health check uses it, because the image has no shell or curl. |
| `statusly version` | Prints the version. Release builds set it with `-ldflags "-X main.version=${VERSION}"`; other builds say `dev`. |
| `statusly agent …` | The agent: `enroll`, `run` and `healthcheck` (see [Running an agent](#running-an-agent)). |

Health probes:

| Route | Answer |
| -- | -- |
| `GET /healthz` | `200 {"status": "ok", "version": "..."}` while the process runs. It checks nothing else, so a Postgres hiccup never makes Docker restart the backend. |
| `GET /readyz` | `200 {"status": "ok"}` when Postgres answers a ping within 2 seconds, else `503 {"error": "not ready"}`. |

The backend logs JSON to stderr, one line per request (`method`, `path`, `status`, `bytes`, `duration_ms`). The probes are logged only at debug level. The level is the `log_level` setting: `debug`, `info` (default), `warn` or `error`. It changes without a restart; `LOG_LEVEL` locks it.

Errors use one format: `{"error": "message"}`, plus `"fields": {"field": "message"}` for validation errors and a machine-readable `"code"` for refusals such as `"limit_reached"`.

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
| `update_check` | `UPDATE_CHECK` | `true`: ask GitHub for new releases (see [Updates](#updates)) |
| `smtp_host` | `SMTP_HOST` | none (see [Email](#email)) |
| `smtp_port` | `SMTP_PORT` | `587` |
| `smtp_tls` | `SMTP_TLS` | `starttls` (`starttls`, `tls` or `none`) |
| `smtp_username` | `SMTP_USERNAME` | none: send without signing in |
| `smtp_password` | `SMTP_PASSWORD` | none; secret |
| `smtp_from` | `SMTP_FROM` | none |
| `log_level` | `LOG_LEVEL` | `info` |
| `check_concurrency` | `CHECK_CONCURRENCY` | `32` (1 to 1000): checks one backend runs at once (see [The check engine](#the-check-engine)) |
| `retention_raw_days` | `RETENTION_RAW_DAYS` | `14` (3 to 365): days every check result is kept (see [Uptime stats](#uptime-stats)) |
| `retention_rollup_days` | `RETENTION_ROLLUP_DAYS` | `400` (90 to 3650): days the hourly and daily rollups are kept |
| `vapid_private_key` | `VAPID_PRIVATE_KEY` | generated on first start; secret (see [Web push](#web-push)) |
| `instance_key` | `INSTANCE_KEY` | generated on first start; secret: the Ed25519 key agents check a move with (see [Agents follow the move](#agents-follow-the-move)) |
| `export_schedule` | `EXPORT_SCHEDULE` | `off` (`off`, `daily` or `weekly`; see [Scheduled exports](#scheduled-exports)) |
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
* **Login throttling.** Sign-ins are counted in the `login_attempts` table, so the limits hold across restarts and backends. In a sliding 15-minute window, one email may fail 10 times (from any IP, known account or not) and one client IP 50 times (over all emails); the next sign-in gets `429` with `"code": "too_many_attempts"` and `Retry-After` in seconds, until the oldest failure leaves the window. A refused sign-in isn't counted, so retrying doesn't extend the wait. A successful sign-in clears that email's failures only. The `prune_login_attempts` [housekeeping](#housekeeping) job deletes rows older than the window every hour.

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
| `GET /api/auth/options` | | `{"email_links", "signup_open", "site_name"}`; `email_links` is `true` once [email](#email) is set up and `public_url` is filled in. The app shell shows `site_name` in the sidebar |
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

Once [email](#email) is set up, the sign-in form offers "Email me a sign-in link" (`/login/link`) and "Forgot your password?" (`/reset-password`). Both pages ask for an email address and mail a link to that account. Without email the form shows neither, and an admin sets a temporary password instead (see [User management](#user-management)).

* **Tokens** are 32 random bytes in the `auth_tokens` table, which keeps only their SHA-256, the user, the purpose (`login` or `reset`) and the expiry. A link works **once**, for **15 minutes**: using it deletes the row, so of two requests with the same token only one gets in. A login token doesn't reset a password, nor the other way round. The `prune_auth_tokens` [housekeeping](#housekeeping) job deletes expired rows every hour.
* **No account lookup.** A request answers `202` for every address; an unknown or disabled account gets no mail. An account gets at most 3 working links per purpose; further requests answer `202` and mail nothing until one expires, so the routes can't flood an inbox.
* **The token sits in the fragment**: `{public_url}/login/link#token=…` and `{public_url}/reset-password#token=…`. Browsers don't send the fragment to the server, so it stays out of logs and `Referer`. The page posts the token only when the user clicks "Sign in" or sets the new password, so a mail scanner that opens the link doesn't use it up. A used or expired link shows the form for a new one.
* **Voided** by a password change, a reset, a temporary password from an admin and a disabled account: each deletes every open link of the account.
* The mails are the `login_link` and `password_reset` [templates](#email).

## First-run setup

`backend/internal/setup` keeps the API closed until the first-run setup is finished, and serves the setup wizard's API.

* **The gate.** Until setup is finished, every route answers `503 {"error": "setup is not finished", "setup_url": "/setup"}`, and a browser (`Accept: text/html`) is redirected to `/setup`. Open: `/healthz`, `/readyz`, everything under `/api/setup` (the test buttons included), `/api/auth/csrf`, `/api/auth/me` and `/api/auth/logout`. Once setup is finished, the gate costs nothing.
* **The setup token.** On first start `serve` generates a token, stores it encrypted in `setup_state`, and logs it on every start until setup is done: `docker compose logs backend | grep setup_token`. `SETUP_TOKEN` in `.env` (16 characters or more) overrides it and is never logged. Every wizard call sends it in `X-Setup-Token`: no token or a wrong one gets `401` (`setup_token_required`, `setup_token_invalid`). The tenth wrong token in 15 minutes locks the wizard for 15 minutes: every call, with any token, then gets `429` (`too_many_attempts`) with `Retry-After`. The count lives in Postgres, so it holds across restarts and backends.
* **Steps**, in order: `token` (the version, whether the database answers and whether every migration ran), `admin` (the first admin account), `site` (name, public URL, default language, time zone, sign-up, noindex), the optional integrations, and `review`. Each step is `green`, `amber` (an optional step not filled in) or `red`. `site` stays red until there is a public URL. An integration is a `setup.Step` in `setup.Config.Integrations`, with its test buttons in `setup.Config.Tests`; `serve` adds them in `backend/cmd/statusly/main.go`. The only one so far is `email` (see [Email](#email)).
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
* **Restore from an export.** The token step offers **Restore from an export** next to **Continue**. It replaces the other steps with an upload, the passphrase, a summary and the restore itself (see [Restore](#restore)), and ends on the sign-in page.
* **Transfer from another Statusly server.** The token step offers this too: paste a transfer code of the old server, check what it is, and pull everything from it (see [Direct transfer](#direct-transfer)).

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

## Monitors

A monitor says what to check, how often and from where. The routes live in `backend/internal/monitor`. One instance is shared, so every signed-in user sees and changes every monitor; the routes need a session, writes need the CSRF token, and the gate answers `503` until setup is finished.

* **Types are Go code.** A monitor's `type` names a checker in `backend/internal/check`, registered by name in a `check.Registry` in `serve`; there is no table of types. `config` is a JSON object with that type's own settings, which its checker's `Validate` checks before anything is stored, and its `Check` uses to check the target (see [The check engine](#the-check-engine)). A problem with one setting comes back under `fields` as `config.<setting>`, a problem with the whole config as `config`. An unknown type answers `422` with `fields.type`. The package imports no database code, so the agent can reuse the checkers.
* **Secrets in a config**, such as a password, are the settings the type's checker names in `Secrets()` (`check.SecretHolder`). They are stored encrypted with `crypt.Box` (context `monitor_config:<setting>`), the API shows them masked (`crypt.Mask`), and the check engine decrypts them right before a check. To keep a secret when editing a config, leave it out; send `""` or `null`, or drop the object that holds it, to remove it. Sending the mask back answers `422` under `config.<setting>`. A secret that no longer decrypts (another `APP_SECRET_KEY`) shows as `…`, and its checks are down ("the stored secret …: can't decrypt with this APP_SECRET_KEY").
* **Limits.** `interval_seconds` is 20 to 86400 (default 60), `timeout_seconds` is at least 1 and shorter than the interval (default 10), `retries` is 0 to 10 (default 0): the failed checks in a row a monitor tolerates before it goes down. A `name` has 1 to 100 characters. `tags` are trimmed, with empty ones and repeats dropped; at most 20, of at most 40 characters each.
* **Status** is `pending` (not checked yet), `up`, `down`, `degraded` (some of its [locations](#locations) are down, but not enough for its rule), `paused` or `maintenance` (in a [maintenance window](#maintenance-windows)); `status_since` says since when. A new monitor is `pending`.
* **Pausing** sets the status to `paused`; the check engine claims no paused monitor. **Resuming** sets it to `pending` and starts over: due at once, with no failed checks counted. Both are recorded in `monitor_events` and sent as `monitor_state`, like a change the check engine makes. Pausing a paused monitor, or resuming a running one, changes nothing.
* **Changes wake the check engine.** Every write sends `NOTIFY monitors_changed` (payload: the monitor's id) in its transaction, so listeners hear it on commit and a refused write sends nothing. A shorter interval applies from now, not only once the old one ends.

| Route | Who | What it does |
| -- | -- | -- |
| `GET /api/monitors` | signed in | `{"monitors"}`, by name |
| `POST /api/monitors` | signed in, CSRF | `{"name", "type", "config", "interval_seconds", "timeout_seconds", "retries", "tags", "channel_ids", "locations", "confirmation"}`; `name` and `type` are required; without `channel_ids` the monitor gets the default channels, without `locations` it runs on the master, without `confirmation` it is `quorum` → `201 {"monitor"}`; `422` with `fields` (`channel_ids` for an unknown channel; `locations` for none, more than 10, an unknown agent, a push monitor on an agent, a docker or server monitor on the master or on more than one agent, or a second server monitor on one agent; `confirmation` for another rule) |
| `GET /api/monitors/{id}` | signed in | `{"monitor"}`; `404` for an unknown id |
| `PATCH /api/monitors/{id}` | signed in, CSRF | The same fields as `POST`; a missing one stays as it is, and `channel_ids` and `locations` replace the monitor's. The result is checked as a whole, so a new `type` needs a `config` that fits it. A location added starts over there: pending, due at once; a location removed stops being checked, and its results stay. The other locations keep their state, and the status is derived again → `{"monitor"}`; `400` without any field, `422` with `fields`, `404` for an unknown id |
| `DELETE /api/monitors/{id}` | signed in, CSRF | Deletes the monitor with its results and events → `204`; `404` for an unknown id |
| `POST /api/monitors/{id}/pause` | signed in, CSRF | → `{"monitor"}`; `404` for an unknown id |
| `POST /api/monitors/{id}/resume` | signed in, CSRF | → `{"monitor"}`; `404` for an unknown id |
| `POST /api/monitors/{id}/push-token` | signed in, CSRF | A push monitor's new push token; the old URL stops working at once → `{"monitor"}`; `409` (`"code": "not_push_monitor"`) for another type, `404` for an unknown id |
| `GET`, `POST /api/push/{token}` | anyone with the token | Records a push (see [Push monitors](#push-monitors)) → `{"ok": true}`; `404` for an unknown token, `400` for a bad query, `429` over a rate limit |
| `GET /api/monitors/{id}/stats` | signed in | `?range=24h`, `7d`, `30d` or `90d` (default `24h`) → uptime, average latency, a series for charts and the response times per location (see [Uptime stats](#uptime-stats)); `400` with `fields.range` for another range, `404` for an unknown id |
| `GET /api/monitors/{id}/locations` | signed in | `{"locations"}`, master first, then the agents by id: each `{"location", "status", "failures", "counts", "last_check"}` (see [Locations](#locations)); `404` for an unknown id |
| `GET /api/monitors/{id}/server-metrics` | signed in | A [server monitor](#server-monitors)'s metrics: `?range=` as for `stats` → the newest sample and a series for charts; `400` with `fields.range` for another range, `404` for an unknown id or a monitor of another type |
| `GET /api/monitors/{id}/results` | signed in | The raw results, newest first, a page at a time: `?limit=` (1 to 100, default 25), `?before=` (the `next` of the previous page) and `?location=` (only that location's results, also one the monitor no longer runs from) → `{"results", "next"}`, each result `{"id", "checked_at", "status", "latency_ms", "message", "source", "maintenance"}` (`maintenance`: checked during a maintenance window); `next` is `null` on the last page. `400` with `fields.limit` or `fields.before`, `404` for an unknown id |
| `GET /api/monitors/{id}/outages` | signed in | The outages, newest first, paged like `results` → `{"outages", "next"}`, each `{"id", "started_at", "ended_at", "message"}` (see [The monitor page](#the-monitor-page)) |
| `GET /api/monitors/{id}/notifications` | signed in | The notifications of the monitor's events, newest first, paged like `results` → `{"notifications", "next"}`, each `{"id", "event", "channel": {"id", "name", "type"}, "status", "attempts", "created_at", "sent_at", "next_attempt_at", "last_error"}`. `status` is `pending` (not tried yet), `retrying` (failed, tried again at `next_attempt_at`), `sent` or `failed` (given up on); `last_error` is the latest failed try's, also after a retry succeeded |
| `GET /api/monitors/summary` | signed in | `{"monitors"}`, by name: each `{"id", "name", "url", "status", "status_since", "uptime_24h", "uptime_30d", "last_check", "uptime_bar"}` (`url` is an `http` monitor's address as a status page may show it, else `null`), read in two queries for the dashboard (see [Uptime stats](#uptime-stats)) |

A monitor is `{"id", "name", "type", "config", "interval_seconds", "timeout_seconds", "retries", "paused", "tags", "channel_ids", "locations", "confirmation", "status", "status_since", "created_at", "updated_at"}`, and for a push monitor also `"push_token"` and `"push_url"` (`PUBLIC_URL` + `/api/push/` + the token). `channel_ids` are the ids of the notification channels its alerts go to (see [Notifications](#notifications)). `locations` are where it runs from, master first, then the agents by id: `"master"` (this backend) and [agents](#agents)' ids, such as `"7"`. `confirmation` is the rule that derives its status from theirs (see [Locations](#locations)). Push monitors always run on the master alone, which receives the pushes. Docker and server monitors always run from one agent, since they check the server they run on (`check.AgentOnly`); an agent runs at most one server monitor, since one says all there is about its server (`check.OnePerAgent`).

### Locations

A monitor runs from up to 10 locations: the master and any agents. Each checks it on its own schedule and keeps its own state and run of failed checks; the monitor's status is derived from theirs with its rule (`confirmation`), by `state.Derive` in `backend/internal/check/state`, so the agent could apply the same rule:

| Rule | The monitor is down when |
| -- | -- |
| `any` | one location is down |
| `quorum` (default) | more than half of the locations are down |
| `all` | every location is down |

* **Degraded.** When some locations are down but fewer than the rule needs, the monitor is `degraded`: no down alert, a warning in the web app. Otherwise it is `up` when a location is up, else `pending`. With one location, every rule gives that location's state.
* **Offline agents don't count.** A location on an agent that isn't online (offline, or not enrolled yet) counts neither toward the locations the rule needs nor as up or down. When an agent goes offline or comes back online, the status of each of its monitors is derived again. A monitor whose locations are all offline is `pending`.
* **Changing locations.** A location added starts over there, `pending` and due at once; a location removed stops being checked, and its results stay. Changing the locations or the rule derives the status again at once.
* **Alerts** name the locations that are down, out of those that count: "API is down from 2 of 3 locations (master, agent-ams): connection refused". The master is `master`, an agent its name. A monitor that goes from `down` to `degraded` is no longer down by its rule, so it sends `monitor_up`; going from `up` to `degraded` sends nothing.
* **Uptime** counts the monitor as a whole, not each location: each result records (`check_results.monitor_down`) whether the rule, applied to the newest result of each location up to that one, made the monitor down. So one location's network costs no uptime. Response times stay per location (see [Uptime stats](#uptime-stats)).
* **`GET /api/monitors/{id}/locations`** answers each location's `status` (`pending`, `up` or `down`), `failures` (failed checks in a row), `counts` (`false` for an agent that isn't online) and `last_check` (its newest result, `{"checked_at", "status", "latency_ms", "message"}`, or `null`).
* **Public status pages** show the derived status only, never the locations.

The tables:

| Table | What it holds |
| -- | -- |
| `monitors` | The settings above and the current status. A paused monitor's status is always `paused` (a check constraint); a paused monitor is never put in `maintenance`. A push monitor's token is in `push_token`, encrypted with `crypt.Box` (context `monitor_push_token`) so the editor can show it, and its SHA-256 in `push_token_hash` (unique), which a push is looked up by. |
| `monitor_locations` | Where a monitor runs from: `master` (the backend itself) or an agent's id, one row each, with its own `next_run_at`, status and run of failed checks (`failures`). A row is due at once when it is added. `monitors.confirmation` holds the rule (`any`, `quorum` or `all`). |
| `check_results` | One row per check: `checked_at`, `status` (`up` or `down`), `latency_ms`, a short `message`, the `source` location, `maintenance` (checked while the monitor was in maintenance) and `monitor_down` (whether the monitor as a whole counted as down by its rule, which uptime counts). Indexed by monitor and time (the latest results, one monitor over a range), by monitor, location and time (one location's results) and by time alone (every monitor over a range). |
| `check_rollups` | The results per monitor per hour and per UTC day (`period` `hour` or `day`, `bucket_start`): `checks`, `up`, `latency_count` (checks that measured a latency) and the average, minimum, maximum and 95th percentile latency. Keyed by monitor, period and start; indexed by period and start (every monitor over a range). `check_location_rollups` holds the response times per location of the same buckets (`location`, `checks`, `latency_count` and the four latencies), keyed by monitor, period, start and location. `check_rollup_backfill` holds the oldest `checked_at` of agent results that arrived too late for the regular builds; the next build starts there and clears it. |
| `server_metrics` | One row per sample of a [server monitor](#server-monitors), keyed by monitor and `checked_at`: CPU, load, memory, swap, the fullest disk's `disk_used_percent`, the network rates summed over the interfaces, uptime, OS and kernel in columns, and every mount and interface in `disks` and `interfaces` (`jsonb`). Indexed by time for pruning. |
| `server_metric_rollups` | The samples per monitor per hour and per UTC day, like `check_rollups`: `samples`, average and highest CPU, average load (1, 5 and 15 minutes), memory, swap and network, and the fullest disk's highest percentage. |
| `server_disk_rollups` | Each mount of a server monitor's samples per UTC hour, for the [server pages](#servers): `samples` that had it, and how full it was on average and at its fullest. Keyed by monitor, start and mount; indexed by start for pruning. |
| `server_interface_rollups` | Each network interface of a server monitor's samples per UTC hour: `samples` that had it and its average receive and send rates. Keyed by monitor, start and name; indexed by start for pruning. |
| `monitor_events` | Every change of status: `from_status`, `to_status`, `at` and a `message`. Indexed like `check_results`. |

Deleting a monitor deletes its locations, results, rollups, server metrics, events and channel links with it, and removes it from every [status page](#status-pages), [display](#displays) and [incident](#incidents).

### The dashboard

`/monitors` in the web app (`app/(app)/monitors/`) is the home page: `/` redirects there (`redirects()` in `next.config.ts`).

* **What it shows.** Every monitor, grouped by tag (a monitor shows under each of its tags, untagged ones last; without any tags it is one list), with its status dot, name (a link to [its page](#the-monitor-page)), target, type, last latency and the last 24 hours as one bar per hour with the share of checks that were up. A monitor in a [maintenance window](#maintenance-windows) has a blue dot and a "Maintenance" badge; a `degraded` one an amber dot and a "Degraded" badge. A monitor that runs from anywhere but this server alone says where ("from This server and Amsterdam"). Search matches the name, the target and the tags; the status chips, the tag and the type filter narrow the list. A new install shows an empty state with an "Add monitor" button.
* **How it loads.** `GET /api/monitors` and `GET /api/monitors/summary` together, again on every (re)connect of the event stream, and again when an event names a monitor the page doesn't know (one added in another tab).
* **Live.** `check_result` sets the last latency and counts the check in its hour of the bar (as up unless `monitor_down`, as the rollups count it), so the bar and its percentage move with every check instead of trailing by the rollups' 5 minutes. `monitor_state` sets the status, a pause or resume in another tab included. A load that answers after a newer event keeps the event's check.
* **Actions.** Edit opens the editor; pause and resume apply at once; delete asks first.

**The editor** (`components/monitors/monitor-editor.tsx`) is a sheet with a type picker (new monitors only), name, tags, the type's own fields, the check settings (interval, timeout, retries; a push monitor has no timeout), **Run from** (a checkbox per location: this server and the online agents, from `GET /api/agents`, plus any offline or not-yet-enrolled agent the monitor already runs from, marked; hidden for push monitors, which run on this server), **Confirm down when** (the [rule](#locations), shown once two or more locations are picked, with a line on what the chosen one means) and the notification channels. An agent-only type (docker, server) runs from one agent, picked from a select; it can only be picked once there is an agent; picking it moves **Run from** to an agent (an online one first), and **Run from** leaves this server out, unless the monitor is there now because its agent was revoked. The form checks the backend's limits before sending, and the backend's `422` `fields` land on the matching fields, `config.<setting>` included; a problem without a field of its own, such as `config`, shows in a toast. A saved secret is never shown: leave its field empty to keep it.

**Notification channels** (`components/monitors/channels-field.tsx`) are one checkbox per channel from `GET /api/notifications/channels`, with its type icon and "Default" or "Off" badges. A new monitor starts with the default channels picked; an edit starts with the monitor's own. The editor sends `channel_ids`, except for a new monitor whose channel list didn't load: the backend then gives it the defaults, as the picker would have.

**Monitor types** are a registry in `components/monitors/types/`: one file per type exports a `MonitorTypeDef` (`registry.ts`) with its icon, the zod schema and defaults of its config form, the conversions between the API's config and the form's, the config settings the backend reports errors for, its fields component, a short target (such as the URL) for the dashboard, `pushed` for a type whose results are pushed rather than checked, and `agentOnly` for a type that runs only from an agent. To add a type, add its file, list it in `MONITOR_TYPES` (`types/index.ts`) and add its name and description under `MonitorTypes` in the message files.

### The monitor page

`/monitors/[id]` in the web app (`app/(app)/monitors/[id]/`) shows one monitor with its history. The page reads the id from the route inside `Suspense` and loads everything in the browser.

* **Header.** The status with since when (`status_since`), the target, the type, the interval and, for a monitor that runs from anywhere but this server alone, the names of its locations; a "Maintenance" badge while the monitor is in a maintenance window, and a "Degraded" badge with "Some locations fail, but not enough to count as down." while it is `degraded`.
* **Locations.** One row per location from `GET /api/monitors/{id}/locations`: its name, status (with "Offline, doesn't count" for an agent that isn't online), and its newest check's time, response time and message. It is read again on each `check_result` and `monitor_state` of the monitor and on every reconnect. Edit opens the editor, pause and resume apply at once, and delete asks first, then goes back to `/monitors`. An unknown id shows "This monitor doesn't exist."
* **Uptime.** One tile per range (`24h`, `7d`, `30d`, `90d`) with its uptime and average response time, from `GET /api/monitors/{id}/stats`; all four are read when the page loads.
* **Response time chart.** The average response time of the chosen range (`components/ui/chart.tsx`, Recharts), one line per location from the stats' `locations`, with a legend when there are several: every check for 24 hours, else one point per hourly or daily bucket. The line breaks wherever no check ran, so paused time shows as a gap: a 24-hour series breaks where two checks are more than two intervals apart, a bucketed one at every bucket without checks (`chartPoints()` in `lib/monitors.ts`).
* **Server metrics.** A [server monitor](#server-monitors) shows its server instead of the response time, from `GET /api/monitors/{id}/server-metrics`: the newest sample (CPU, memory, swap, load, uptime, OS and kernel, each disk with how full it is, each interface's traffic) and charts of CPU, memory, the fullest disk and network over the chosen range. Each `check_result` of the monitor, and every reconnect, reads them again.
* **Last 90 days.** One bar per UTC day from the daily buckets of the `90d` stats, coloured like the dashboard's bar.
* **Outages.** From `GET /api/monitors/{id}/outages`, newest first: each event that took the monitor `down` is an outage, and the next event of the monitor ends it, whatever it changed to (`up`, `paused`, …). Each row has its start, end ("Ongoing" while it lasts), duration, the check's message and "Create incident" (see [Incidents](#the-incidents-pages)). "Show more" reads the next page.
* **Notifications.** From `GET /api/monitors/{id}/notifications`, newest first: when each alert was queued, its event (down or back up), the channel, how its delivery went (queued, retrying with the next try, sent with the number of tries, or failed) and the last error. "Show more" reads the next page.
* **Latest checks.** From `GET /api/monitors/{id}/results`, 25 a page, with "Newer" and "Older". Each check shows where it ran from ("This server" or the agent's name). A location filter (all locations, or one of the monitor's) reads `?location=` and goes back to the first page. A check taken during maintenance has a "Maintenance" badge.
* **Live.** `monitor_state` sets the status and reads the first page of outages and notifications again, so a new outage and its alerts appear at the top. `notification_result` for this monitor reads the first page of notifications again, so a send shows as it ends. `check_result` adds the check to the 24-hour chart and, while the first page of checks is shown, reads it again. A later page stays as it is. Every (re)connect of the event stream reads everything again.

### The check engine

`statusly serve` runs the check engine (`Worker` in `backend/internal/monitor`) on every backend. It checks each monitor's `master` location; an agent checks the monitors that run on it and sends the results back (see [Agents](#agents)), and they are recorded the same way.

* **Checkers.** A `check.Checker` has `Validate(config)` and `Check(ctx, config) Result`. A `Result` is `up` or `down`, a latency and a short message. `check.Run` runs one check under the monitor's `timeout_seconds` and cleans up the result: a panic is logged with its stack and becomes `down` ("the check crashed: …"), a result without a valid status is `down`, the message is cut to 200 characters (only a short reason is kept, never a response body), and a checker that doesn't measure its latency gets how long `Check` took. A monitor whose type is no longer registered is `down` ("unknown monitor type"). A monitor of an agent-only type (`check.AgentOnly`, such as docker) is never checked on the master: one that lands there because its agent was revoked is `down` ("this monitor type runs from an agent; choose one in its settings") until it moves to an agent. Checkers share a few helpers, so every type reads its config and words its failures the same way: `check.Decode` reads a config, refuses unknown settings and turns a setting of the wrong kind into a field error; `check.TimeoutReason` and `check.NetReason` give the messages for a timeout and for DNS and connection failures.
* **Claiming.** The engine claims due `monitor_locations` rows of location `master`, as many as it has free slots (`check_concurrency`, read before every claim, so a change applies at once). The claim takes the rows with `FOR UPDATE SKIP LOCKED` and moves each `next_run_at` to the claim time plus the interval in the same statement. Two backends therefore never check a monitor twice, and a backend that dies mid-check delays that monitor by at most one interval. Paused monitors are never claimed.
* **Waking.** The engine `LISTEN`s on `monitors_changed`, so a new, edited or resumed monitor is checked right after the commit. Otherwise it sleeps until the next location is due, at most a minute.
* **Recording.** Each result is written in one transaction: a `check_results` row, the location's new state, and the monitor's status, derived from its locations with its rule (see [Locations](#locations); with one location the two are equal). A status change also writes a `monitor_events` row with the result's message. A monitor paused or deleted while it was checked keeps nothing from that check. A monitor in maintenance keeps its status: the result is written with `maintenance` set and the location's state moves on, but there is no status change, event or alert (see [Maintenance windows](#maintenance-windows)).
* **State machine.** `backend/internal/check/state` turns a location's state and its failed checks in a row into the next state for each result, with no database code, so the agent applies the same rules. One success makes a location `up` and clears its failures. A failure counts; on failure `retries + 1` in a row the location goes `down`. Until then it keeps its state, so a new monitor with `retries = 2` stays `pending` through two failures and goes down on the third.
* **Notifications.** In the result's transaction, so listeners hear them on commit; pausing and resuming send `monitor_state` too. Browsers get them through [live updates](#live-updates):

  | Channel | When | Payload |
  | -- | -- | -- |
  | `check_result` | Every result | `{"monitor_id", "location", "checked_at", "status", "latency_ms", "message", "maintenance", "monitor_down"}`; `latency_ms` is `null` when the result measured none (a push without `ping`, a missed push); `maintenance` is `true` for a check during maintenance; `monitor_down` says whether the monitor as a whole counted as down by its [rule](#locations) at this check, which is what uptime counts |
  | `monitor_state` | The monitor's status changes | `{"monitor_id", "from", "to", "at", "message"}` |

* **Move mode.** During a [move](#move-mode) the engine claims nothing; a cancel wakes it at once.
* **Shutdown.** On SIGTERM the engine stops claiming. Running checks get 20 seconds to finish and are recorded. A check still running after that is canceled and not recorded, since it says nothing about the target; its monitor is checked again one interval after the claim, on this backend or another.

### HTTP(S) monitors

Type `http` (`backend/internal/check/httpcheck`) requests a URL and checks the answer: is a website or API up and answering what we expect. Only `url` is required:

| Setting | Default | What it does |
| -- | -- | -- |
| `url` | | An `http://` or `https://` URL, at most 2048 characters, without a user name or password in it |
| `method` | `GET` | `GET`, `HEAD`, `POST`, `PUT`, `PATCH`, `DELETE` or `OPTIONS` |
| `headers` | none | An object of header names and values, at most 50. A `Host` header sets the host asked for; a `User-Agent` header replaces Statusly's |
| `body` | none | Sent as is, at most 64 KB. Set a `Content-Type` header to match |
| `follow_redirects` | `true` | Follow up to 10 redirects. Without it, a redirect is the answer and its status code is checked |
| `accepted_statuses` | `["200-299"]` | Status codes (`"204"`) and ranges (`"200-399"`) that count as up |
| `ignore_tls_errors` | `false` | Accept an expired, self-signed or wrong-host certificate |
| `basic_auth` | none | `{"username", "password"}`. The password is a secret (see [Monitors](#monitors)) |
| `keyword` | none | `{"value", "absent"}`: the body's first 1 MB holds `value` (case-sensitive), or with `"absent": true`, doesn't |
| `json` | none | `{"path", "op", "value"}`: the JSON body (at most 1 MB) has `value` at `path`. A path is keys and array indexes, such as `data.items[0].status` (`.0` works too, a leading `$.` is allowed, `$` alone is the whole body). `op` is `equals` (the default: the same text, or the same number, so `1.0` equals `"1"`) or `contains` (a string holds `value`, or an array has an element equal to it) |

* **Every check is fresh.** Keep-alives are off, so each check looks up the host, connects and shakes hands anew, and sees a DNS, connection or certificate problem as it is now. Two transports are built once: one that verifies certificates and one that doesn't.
* **The timeout bounds the whole check**, redirects and body included: the monitor's `timeout_seconds` is the only timeout.
* **The User-Agent** is `Statusly/<version>`.
* **Latency** is the time from sending the request to the answer, with the body when an assertion reads it.
* **One line says why.** The checks run in this order, and the first failure is the result's message:

  | Failure | Message |
  | -- | -- |
  | Too slow | `timed out after 10s` (`… while reading the body` once the answer started) |
  | DNS | `DNS: no such host example.invalid` |
  | Connection | `connection refused`, `connection reset`, `host unreachable`, `the server closed the connection without an answer` |
  | TLS | `TLS: certificate expired`, `TLS: certificate is not valid for example.com`, `TLS: certificate signed by an unknown authority`, `TLS: the server didn't answer with TLS` |
  | Redirects | `redirect loop at https://example.com/a` (at the first repeated request), `more than 10 redirects` |
  | Status code | `status 503` |
  | Keyword | `keyword "ok" not found`, `keyword "error" found` |
  | JSON | `JSON path "status" is "degraded", not "ok"`, `JSON path "tags" doesn't contain "eu"`, `JSON path "data.status" not found`, `body is not JSON`, `body is over 1 MB, too large for the JSON check` |

  An up result says `status 200`.

### TCP monitors

Type `tcp` (`backend/internal/check/tcpcheck`) checks that a host accepts connections on a port: a database, SSH, a mail server, a game server. It is up when the TCP connect succeeds. Both settings are required:

| Setting | What it is |
| -- | -- |
| `host` | A host name (`db.example.com`) or an IP address (`192.0.2.10`, `2001:db8::1`, brackets allowed), without a port |
| `port` | 1 to 65535 |

* **The timeout** is the monitor's `timeout_seconds`, and bounds the DNS lookup and the connect together.
* **Nothing is sent.** The check connects and closes the connection at once, so it never logs in or speaks the protocol.
* **Latency** is the connect alone, without the DNS lookup. With IPv4 and IPv6 addresses the dialer tries them the usual way (Happy Eyeballs), and the latency is that of the address that answered.
* **One line says why.** Failures read like the HTTP check's: `timed out after 10s`, `DNS: no such host db.example.invalid`, `connection refused`, `connection reset`, `host unreachable`, `network unreachable`. An up result says which address answered: `connected to 192.0.2.10:5432`.

In the editor, the TCP type has a host and a port field; the dashboard shows the target as `host:port` (`[2001:db8::1]:22` for an IPv6 address).

### Ping monitors

Type `ping` (`backend/internal/check/pingcheck`) checks that a host answers ICMP echo: for routers, servers and devices without an HTTP service. Only `host` is required:

| Setting | Default | What it does |
| -- | -- | -- |
| `host` | | A host name, or an IPv4 or IPv6 address, without `http://` or a port |
| `count` | `3` | Echo requests per check, 1 to 5, sent 200 ms apart |

* **Up when at least one reply comes back.** A check waits for the replies until all are in or the monitor's `timeout_seconds` passes; that is the only timeout. A lost packet therefore makes the check take the whole timeout.
* **Latency** is the average round trip of the replies.
* **The message gives the packet loss**: `0% packet loss (3/3 replies)`, `33% packet loss (2/3 replies)`, `100% packet loss (0/3 replies)`. When sending fails, the reason follows: `100% packet loss (0/3 replies): network unreachable`. A host name that doesn't resolve is `DNS: no such host router.invalid`.
* **A host name** is looked up on every check, and its first address is pinged.
* **No root needed.** The checker uses unprivileged ICMP sockets (`udp4` and `udp6` in [`golang.org/x/net/icmp`](https://pkg.go.dev/golang.org/x/net/icmp)), so the backend runs as a normal user, without `CAP_NET_RAW`. On Linux the kernel only allows them for the groups in the `net.ipv4.ping_group_range` sysctl (it covers IPv6 too). The sysctl is per network namespace, so a compose file sets it on the backend container, for every group (`compose.dev.yml` and `docker-compose.yml` both do):

  ```yaml
  sysctls:
    net.ipv4.ping_group_range: "0 2147483647"
  ```

  To run `statusly` outside Docker, allow it on the host: `sudo sysctl -w net.ipv4.ping_group_range="0 2147483647"`, and to keep it after a reboot, put `net.ipv4.ping_group_range = 0 2147483647` in `/etc/sysctl.d/60-statusly-ping.conf`. Many distributions already set it this way through systemd. Without it, every ping check is down with `this process may not ping: add its group to net.ipv4.ping_group_range`. macOS allows these sockets for everyone.

### DNS monitors

Type `dns` (`backend/internal/check/dnscheck`) looks up one record type of a domain: does it resolve, and when asked, to the value we expect. It uses the standard library's `net.Resolver`, no DNS library. Only `hostname` is required:

| Setting | Default | What it does |
| -- | -- | -- |
| `hostname` | | The domain name to look up, such as `example.com` or `_sip._tcp.example.com` (labels of letters, digits, hyphens and underscores; at most 253 characters; a trailing dot is allowed; not an IP address) |
| `record_type` | `A` | `A`, `AAAA`, `CNAME`, `MX`, `TXT`, `NS` or `SRV` |
| `resolver` | the system's | The DNS server to ask, as `IP` or `IP:port` (port 53 by default; IPv6 as `[2606:4700:4700::1111]:53`) |
| `expected` | none | The check is up only when one of the records has this value. `A` and `AAAA`: an IPv4 or IPv6 address, compared as an address (`2001:DB8::1` equals `2001:db8::1`). `CNAME`, `MX`, `NS` and `SRV`: a host name (for `MX` the mail server, for `SRV` the target), case-insensitive, a trailing dot ignored. `TXT`: the record's whole text, case-sensitive, at most 1000 characters |

* **Names are looked up as given.** The name is always rooted, so no search domain from `resolv.conf` is tried.
* **A chosen resolver** gets every query: the checker builds a `net.Resolver` with Go's own resolver (`PreferGo`) and a `Dial` that connects to it, over UDP, or TCP when an answer is truncated. Retries come from the host's `resolv.conf`. Like the system's resolver, it may answer `A`, `AAAA` and `CNAME` from `/etc/hosts` first, where `nsswitch.conf` says so.
* **`CNAME`** is the name's CNAME target. A name without a CNAME record is down, even when it has addresses.
* **The timeout bounds the whole lookup**, retries included. **Latency** is the time the lookup took.
* **One line says why.** An up result lists the records, such as `resolves to 10 mx1.example.com, 20 mx2.example.com` (`MX` with its preference, `SRV` as priority, weight, port and target, `TXT` quoted). A down result says:

  | Failure | Message |
  | -- | -- |
  | No such name, or no record of the type | `no MX record found for example.com` (Go's resolver doesn't tell NXDOMAIN from a name without records of the type) |
  | Value not found | `expected 192.0.2.9, got 192.0.2.1, 192.0.2.2` |
  | Too slow | `timed out after 10s` |
  | Nothing listens at the resolver | `no DNS server answers at 192.0.2.53:53` |
  | The server fails | `DNS: server misbehaving` (`SERVFAIL`, `REFUSED`) |

* **Tests** run the checker against a stub DNS server on `127.0.0.1` (`dnscheck_test.go`) that answers from a small zone, NXDOMAIN and SERVFAIL included.

### Docker monitors

Type `docker` (`backend/internal/check/dockercheck`) checks that a container on an agent's server is running, and when asked, healthy. It runs only from one [agent](#agents): it checks the server it runs on, so the master refuses it at its own location or at several (`422` with `fields.locations`). Only `container` is required:

| Setting | Default | What it does |
| -- | -- | -- |
| `container` | | The container's name or ID (or a unique ID prefix), as `docker ps` shows it; a leading `/` is allowed. Letters, digits, `_`, `.` and `-`, starting with a letter or digit; at most 255 characters |
| `require_healthy` | `false` | Down unless Docker reports the container `healthy`: `unhealthy`, still `starting`, or without a health check at all is down then |

* **One call per check.** The agent asks the Docker Engine API for `GET /containers/{container}/json` and reads the state, the health and the restart count. The client is hand-written (`net/http` over the unix socket), not the Docker SDK. The path carries no API version, so Docker answers with its own; the fields read have been there since API 1.24.
* **Up while running.** Only the state `running` is up; `created`, `restarting`, `paused`, `exited`, `removing` and `dead` are down. Stopping a container turns its monitor down at its next check (after its `retries`), so within one interval.
* **The message** always gives the state, the health and the restart count, such as `running, healthy, 0 restarts`. A down result says why first:

  | Failure | Message |
  | -- | -- |
  | Not running | `not running: exited (code 137, out of memory), no health check, 3 restarts` |
  | Not healthy (with `require_healthy`) | `not healthy: running, unhealthy, 0 restarts; last health check: db: connection refused` (the first line of the newest health check's output) |
  | No such container | `no such container: web` |
  | No Docker | `can't reach Docker at /var/run/docker.sock: permission denied` (or `no such file or directory`, `connection refused`) |
| The compose file's socket proxy isn't running | `Docker monitoring isn't enabled on this agent: the docker-proxy service isn't running. Start it with: docker compose --profile docker up -d (or set COMPOSE_PROFILES=docker in .env)`, instead of the DNS error (`DNS: server misbehaving`) for `docker-proxy`. The agent's container list says the same, so the monitor editor shows it too |
  | Refused by a socket proxy | `Docker answered 403 Forbidden` |
  | Too slow | `Docker didn't answer: timed out after 10s` |

* **Which Docker.** `DOCKER_HOST` on the agent: `unix:///path/to/docker.sock` (the default is `unix:///var/run/docker.sock`) or `tcp://host[:port]` (port `2375` by default) for a socket proxy. TLS (`DOCKER_TLS_VERIFY`) is not supported; a socket proxy sits on the same server or network. A `DOCKER_HOST` the agent can't use stops `agent run` with an error.
* **Containers in the editor.** Before each config poll the agent lists the server's containers (`GET /containers/json?all=1`) and sends their names to `PUT /api/agent/v1/containers` when they changed (see [Syncing](#syncing)). The editor reads them from `GET /api/agents/{id}/containers` for the agent under **Run from** and offers them as suggestions in the container field; it also says when the agent can't list them, and why. Any other name can still be typed.
* **Tests** run the checker against saved Docker Engine 29.8 answers in `testdata/` (`dockercheck_test.go`): running, healthy, unhealthy, health starting, exited, paused, restarting, created and an unknown container, over the unix socket and TCP.

> [!WARNING]
> Access to the Docker socket is root on that server: whoever can use it can start a privileged container. Don't mount `/var/run/docker.sock` into the agent. The [agent's compose file](#installing-an-agent) runs [`tecnativa/docker-socket-proxy`](https://github.com/Tecnativa/docker-socket-proxy) for it, with only `CONTAINERS=1` (read-only `GET` on `/containers`), on an `internal` network that only the agent reaches, and points the agent at it with `DOCKER_HOST=tcp://docker-proxy:2375`. An agent installed as a [Linux service](#installing-an-agent) uses the socket itself: `--docker` adds its user to the `docker` group.

### Push monitors

Type `push` (`backend/internal/check/pushcheck`) is a heartbeat, for cron jobs, backups and services behind a firewall: they call a URL, and the monitor goes down when the calls stop. Its one setting:

| Setting | Default | What it does |
| -- | -- | -- |
| `grace_seconds` | `60` | 0 to 86400: how late a push may be, after the interval, before it counts as missed |

* **The push URL** is `PUBLIC_URL/api/push/{token}`. Each push monitor gets a random token (`rand.Text`, 26 characters) when it is created or becomes a push monitor; it loses it when it changes to another type. `POST /api/monitors/{id}/push-token` makes a new one, and the old URL answers `404` at once.
* **A push** is `GET` or `POST /api/push/{token}` with an optional query: `status` (`up`, the default, or `down`), `msg` (the result's message, cut to 200 characters; a down push without one says "The push reported down.") and `ping` (a latency in milliseconds, 0 or more). The body is ignored. It needs no session or CSRF token, and the [setup gate](#first-run-setup) keeps it closed until setup is finished. An unknown token answers `404`, a bad `status` or `ping` `400`. A paused monitor keeps nothing, but the push still answers `200`, so a job doesn't fail while its monitor is paused.
* **Each push** is recorded like a check, in the same transaction: a `check_results` row (latency from `ping`, else none), the [state machine](#the-check-engine) and `check_result`/`monitor_state` notifications. So `status=down` turns the monitor down at once, or after its `retries` like any failed check. Then it moves the monitor's `next_run_at` to the interval plus the grace from now.
* **Missed pushes.** The check engine claims a push monitor only once its `next_run_at` passes without a push, and records a down result, "No push arrived in time.", without a latency. A cron job that calls every minute keeps the monitor up; once the calls stop, it goes down at the interval plus the grace after the last one. Each missed push counts as a failed check, so with `retries` it goes down that many intervals later. The claim moves `next_run_at` one interval on, so a silent job adds one missed push per interval until the calls resume. A push that comes in while a missed push is being recorded wins: the missed push keeps nothing.
* **Not down before it could be called.** A new or resumed push monitor, or one that just became a push monitor, is first due at the interval plus the grace, not at once.
* **Rate limits** (`internal/ratelimit`, in memory per backend): 100 pushes at once per client IP, then 10 a second, taken before the token is looked up, so guessing tokens is slow; and 10 at once per monitor, then one every 2 seconds. Past a limit the push answers `429` (`"code": "too_many_requests"`) with `Retry-After`.
* **The editor** shows the grace and, once the monitor is saved, the push URL with copy buttons and `curl` and cron examples, and a button that makes a new URL (after a confirmation). Adding a push monitor keeps the editor open on it, so its URL is there to copy.

Examples:

```sh
# Report up after a job.
curl -fsS -m 10 --retry 3 -o /dev/null "https://status.example.com/api/push/TOKEN"
# Report a failure.
curl -fsS -m 10 --retry 3 -o /dev/null "https://status.example.com/api/push/TOKEN?status=down&msg=Backup%20failed"
# Cron: report after every successful run.
* * * * * /usr/local/bin/backup.sh && curl -fsS -m 10 --retry 3 -o /dev/null "https://status.example.com/api/push/TOKEN"
```

### Server monitors

Type `server` (`backend/internal/check/servercheck`) runs only on an [agent](#agents), one per agent: at each check the agent samples the server it runs on, sends the sample with the result, and the monitor goes down while a value is past its threshold. It needs Linux; on another OS the check is down, "Server monitors need Linux; this agent runs on …". Its settings, all optional:

| Setting | Default | What it does |
| -- | -- | -- |
| `cpu_percent` | `90` | 0 to 100: down while CPU use is above it; `0` turns it off |
| `memory_percent` | `90` | 0 to 100: down while memory use is above it; `0` turns it off |
| `disk_percent` | `90` | 0 to 100: down while a disk is fuller than it; `0` turns it off. Applies to every mount without an entry in `disks` |
| `disks` | none | Up to 32 `{"mount", "percent"}`: a threshold of its own for one mount point (an absolute path, each once); `percent` `0` ignores that mount |
| `load` | `0` (off) | 0 to 1000: down while the 1-minute load average is above it |

* **What is measured.** The sample is read from `/proc` and `statfs`, with no library:

  | Value | Source | Compare with |
  | -- | -- | -- |
  | CPU % | `/proc/stat`: time neither idle nor waiting for I/O, over every core, since the previous check | `top` (100 − `id` − `wa`) |
  | Load 1, 5, 15 | `/proc/loadavg` | `uptime`, `top` |
  | Memory and swap used, total | `/proc/meminfo`: used is `MemTotal` − `MemAvailable` | `free` (`used`) |
  | Disk used, available, total per mount | `/proc/1/mounts` and `statfs`; how full a disk is counts like `df`: used out of used plus available | `df` (`Use%`) |
  | Network rx/tx bytes per second per interface | `/proc/1/net/dev`, since the previous check | `ip -s link` |
  | Uptime, OS, kernel | `/proc/uptime`, `PRETTY_NAME` in `/etc/os-release`, `/proc/sys/kernel/osrelease` | `uptime`, `uname -r` |

* **Two samples.** CPU and network are rates, so they need a previous sample. The agent keeps the last one; its first check after a start takes a baseline and samples again a second later.
* **What counts as a disk.** Mounted file systems backed by storage: pseudo and virtual file systems (`proc`, `sysfs`, `tmpfs`, `overlay`, `squashfs` snaps, `cgroup` and the like) are left out, as is a mount whose `statfs` fails or that has no size. A file system mounted at several places (the same device, or the same file system id from `statfs`) counts once, at its shortest mount point; so a mount the agent can't see from its container, whose `statfs` reports the file system below it, drops out rather than showing that one's numbers. At most 32 disks, by mount point.
* **What counts as an interface.** Every interface but loopback and container plumbing (`veth…`, `docker…`, `br-…` and the like), at most 32, by name. A counter that went back (a reboot or a reset) counts as no traffic for that check.
* **Thresholds.** A value past its threshold makes the check down with the reason, such as "Disk /data is 96% full (threshold 95%).", several reasons in one message. Like any failed check, the monitor goes down after `retries` + 1 such checks in a row and comes back up at the first check below every threshold; the alerts go through the monitor's notification channels as usual. An up check's message sums up the sample, such as "CPU 12%, memory 40%, load 0.52, fullest disk / at 71%."
* **In a container.** The agent then reads the container's `/proc` and file systems. Mount the host's root read-only with `rslave`, so mounts below it (`/boot`, `/data`) show too, also ones made later, and point `HOST_PROC` and `HOST_ROOT` at it, so it reads the host's view: `/proc/1/…` is then the host's first process, so its mounts and network are the host's, and each mount point is read under `HOST_ROOT`. The [agent's compose file](#installing-an-agent) does this: `/:/host:ro,rslave` with `HOST_PROC=/host/proc` and `HOST_ROOT=/host`.
* **Storing.** The master stores each sample with its result, in the same transaction, in `server_metrics`. A sample that isn't sane (a negative or infinite number, CPU above 100%, more than 32 disks or interfaces) is logged and skipped; the result still counts. `build_rollups` sums the samples up into `server_metric_rollups` with the check rollups, and each mount and interface per hour into `server_disk_rollups` and `server_interface_rollups` for the [server pages](#servers); `prune_check_results` and `prune_check_rollups` prune them with the results and rollups (`retention_raw_days`, `retention_rollup_days`).
* **Revoking the agent** moves its server monitor to the master like its other monitors; there it is `down` ("this monitor type runs from an agent; choose one in its settings") until it is moved to another agent. Its metrics stay.

The answer of `GET /api/monitors/{id}/server-metrics`:

| Field | What it is |
| -- | -- |
| `range`, `from`, `to`, `resolution` | As in the [stats](#uptime-stats): `raw` for `24h`, `hour` for `7d`, `day` for `30d` and `90d`. For `24h`, `from` is exactly 24 hours ago |
| `latest` | The newest sample, whatever the range, or `null` before the first: `{"checked_at", "cpu_percent", "load1", "load5", "load15", "memory_used_bytes", "memory_total_bytes", "swap_used_bytes", "swap_total_bytes", "uptime_seconds", "os", "kernel", "disks", "interfaces"}`; each disk `{"mount", "fs_type", "used_bytes", "available_bytes", "total_bytes", "used_percent"}`, each interface `{"name", "rx_bytes_per_second", "tx_bytes_per_second"}` |
| `series` | Oldest first: `{"at", "samples", "cpu_percent", "cpu_percent_max", "load1", "load5", "load15", "memory_used_bytes", "memory_total_bytes", "swap_used_bytes", "swap_total_bytes", "disk_used_percent", "net_rx_bytes_per_second", "net_tx_bytes_per_second"}`. A raw point is one sample; a bucket has the averages, the highest CPU and the fullest disk's highest percentage. `disk_used_percent` is `null` without disks; `load5` and `load15` are `null` in a bucket rolled up before they were kept (before migration 22) whose samples were pruned |

### Servers

Every [agent](#agents) runs on a server, and its [server monitor](#server-monitors) reports that server's health, so the server pages show each agent as a server. An agent without a server monitor is a server without metrics. A server monitor whose agent was revoked runs on the master and belongs to no server; its [monitor page](#the-monitor-page) still shows its metrics. The routes live in `backend/internal/monitor/servers.go`; they need a session, like the monitor routes.

* **Thresholds and breaches.** A server carries its monitor's thresholds with the defaults filled in, an off one (`0`) as `null`, and `breaches`: the thresholds its newest sample is past, worked out by `servercheck.Breaches`, the same code the check uses. A value is past its threshold when it is above it.
* **Ranges.** `1h` and `24h` are every sample; `7d` and `30d` are the hourly rollups, so 30 days of a sample a minute is 720 points rather than 43,200, read from the rollups' primary keys. The rollups trail the samples by up to 5 minutes, like the [stats](#uptime-stats); buckets without samples are left out.
* **Mounts and interfaces.** Each gets a series of its own: in a raw range read from the samples' `disks` and `interfaces`, else from `server_disk_rollups` (how full on average and at its fullest per hour) and `server_interface_rollups` (the average rates per hour). A mount or interface shows from its first point in the range on, so one added later starts there.
* **Live.** There is no event of its own: each sample arrives with its monitor's `check_result`, a change of status with `monitor_state`, and an agent going offline or online with `agent_state`.

| Route | Who | What it does |
| -- | -- | -- |
| `GET /api/servers` | signed in | `{"servers"}`, by agent name |
| `GET /api/servers/{id}` | signed in | `{"server"}` for the agent `id`; `404` for an unknown id |
| `GET /api/servers/{id}/metrics` | signed in | `?range=1h`, `24h`, `7d` or `30d` (default `24h`) → the history; `400` with `fields.range` for another range, `404` for an unknown id and with `"code": "no_monitor"` for an agent without a server monitor |

A server is `{"id", "name", "status", "last_seen_at", "hostname", "os", "arch", "version", "host_monitor_id", "host_status", "host_probe", "monitor", "thresholds", "latest", "breaches"}`: the agent's id, name, status (`pending`, `online`, `offline`), last call and what it reported about its host; the [host check](#publicly-reachable-agents)'s monitor and status (`null` without one) and its answer since the agent went offline; `monitor` its server monitor `{"id", "name", "status", "status_since", "interval_seconds"}` or `null`; `thresholds` `{"cpu_percent", "memory_percent", "disk_percent", "load", "disks"}` (each mount of its own `{"mount", "percent"}`, `null` when the mount is ignored; `disk_percent` is for every other mount) or `null` without a monitor; `latest` the newest sample as in `server-metrics`, or `null`; and `breaches`, each `{"metric", "mount", "value", "threshold"}` (`metric` `cpu`, `memory`, `load` or `disk`; `mount` only for a disk). The history is `{"range", "from", "to", "resolution", "series", "disks", "interfaces"}`: `resolution` `raw` or `hour`, `from` exactly the range ago for raw and the start of the first hour else, `series` as in `server-metrics`, `disks` each `{"mount", "points"}` with points `{"at", "used_percent", "used_percent_max"}`, and `interfaces` each `{"name", "points"}` with points `{"at", "rx_bytes_per_second", "tx_bytes_per_second"}`, by name, oldest first.

**The server pages** in the web app (`app/(app)/servers/`, **Servers** in the sidebar):

* **`/servers`** lists every agent by name with its status (the agent's while it is pending or offline, else its server monitor's), CPU (with the 1-minute load), memory, the fullest disk, uptime and when it was last seen. A breached value is red with a warning sign and the row counts the breaches. An agent without a server monitor shows dashes and says so, with **Monitor this server**, which adds its server monitor with the default thresholds (90% CPU, memory and disks, load off) in one click. Each `check_result` of a listed server monitor (or from an agent without one, which may be a new one), each `monitor_state` of one, each `agent_state` and every reconnect reads the list again, one read at a time (`useCoalesced`).
* **`/servers/[id]`** shows the agent's status and server monitor (a link to its monitor page), the host (hostname, OS, kernel, architecture, agent version, uptime, interval), the newest sample with its breaches in red, and charts over `1h`, `24h`, `7d` or `30d`: CPU, load (1, 5 and 15 minutes), memory and swap, one per mount and one per interface. Each chart with a threshold draws it as a dashed red line; when the chart goes above it, the band above the line is shaded, each point above it gets a red dot and the title an "Above threshold" badge. In hourly ranges the busiest sample and the fullest the disk got are held against the threshold, since the check counts any sample above it. Lines break where no sample was taken, as on the monitor page. Each sample of its monitor reads the server and the chosen range again.
* **The monitor page** of a server monitor that runs on an agent links to its server page ("Open server page"). Both use the charts and the sample view in `components/servers/`.

### Uptime stats

Uptime is the share of checks at which the monitor as a whole was not down by its [rule](#locations): with several locations, a check of a location that fails alone counts as up. A paused monitor has no checks, so paused time counts as neither up nor down. Checks during a [maintenance window](#maintenance-windows) are kept but left out of the rollups, so maintenance counts as neither too, for latency as well. A failed check counts as down even while retries keep the monitor from going down.

* **Rollups.** The `build_rollups` [housekeeping](#housekeeping) job sums up `check_results` into `check_rollups` (per monitor) and `check_location_rollups` (response times per location) every 5 minutes, per hour and per UTC day, the current hour and day included. It rebuilds each bucket it touches from all of its results, so building one again is safe. Each run rebuilds every bucket from the newest hourly bucket on, and from as far back as the longest monitor timeout plus a few minutes, because a result is written up to its monitor's timeout after its `checked_at`.
* **Ranges.** The totals of a range come from the rollups: hourly for `24h` and `7d`, from the start of the hour that long ago; daily for `30d` and `90d`, from the start of that UTC day. So they trail the checks by up to 5 minutes. The series is every result of the last 24 hours for `24h`, else one point per hourly (`7d`) or daily bucket. Buckets without checks are left out.
* **Retention.** `prune_check_results` deletes results older than `retention_raw_days`, but never one the next build still reads, so every result is rolled up before it goes. `prune_check_rollups` deletes buckets that start before the UTC day `retention_rollup_days` ago. Both run every hour and read the setting when they run.

The answer of `GET /api/monitors/{id}/stats`:

| Field | What it is |
| -- | -- |
| `range`, `from`, `to` | The range asked for, the start of its first bucket and now |
| `resolution` | `raw` (`24h`), `hour` (`7d`) or `day` (`30d`, `90d`): what one point of the series is |
| `checks`, `up` | Checks in the range, and how many were up |
| `uptime` | `up` as a percentage of `checks` (for example `99.93`); `null` without checks |
| `latency_avg_ms` | Average latency of the checks that measured one; `null` without any |
| `series` | Oldest first: `{"at", "checks", "up", "latency_avg_ms", "latency_min_ms", "latency_max_ms", "latency_p95_ms"}`, over every location. A raw point is one result: `checks` is 1, `up` 1 or 0 (0 when the monitor counted as down), and all four latencies are its own |
| `locations` | The response times per location with checks in the range, past locations included, master first: `{"location", "series"}`, each point `{"at", "latency_avg_ms", "latency_min_ms", "latency_max_ms", "latency_p95_ms"}`, one per bucket, or per result for `24h` |

The summary's `uptime_24h` and `uptime_30d` are computed as the stats of `24h` and `30d` compute `uptime`. Its other two fields are for the dashboard:

* **`last_check`.** The monitor's newest result, `{"checked_at", "status", "latency_ms", "message"}`, or `null` without results. It is read from `check_results`, so it is live: it shows a check as soon as it is written. `latency_ms` is `null` when the check measured none.
* **`uptime_bar`.** Always 24 hours, oldest first: the UTC hour that holds now and the 23 before it. Each hour is `{"at", "checks", "up"}`, `at` being its start, from the hourly rollups. An hour without checks has `checks` and `up` of 0. Like the other rollup totals, it trails the checks by up to 5 minutes.

## Live updates

`GET /api/events` pushes changes to the browser over Server-Sent Events, so the dashboard updates the moment a check finishes, without polling. The route lives in `backend/internal/events`; the web app reads it with [`useLiveEvents()`](#web-app).

* **One listener per backend.** `statusly serve` runs a hub that holds one Postgres connection and `LISTEN`s on `check_result`, `monitor_state`, `notification_result` (see [the notification outbox](#the-notification-outbox)) and `agent_state` (see [Agents](#agents)). It fans every notification out to the streams open on that backend. Postgres delivers a notification on commit, so a rolled-back change sends nothing, and every backend hears the changes made through the others.
* **Messages.** Each event is named after its channel and carries the channel's payload as `data` (see [the check engine](#the-check-engine)): `event: check_result` then `data: {"monitor_id": 7, ...}`. The stream opens with a `: connected` comment and gets a `: keep-alive` comment every 25 seconds, so Caddy, a Cloudflare tunnel (which drops a connection silent for 100 seconds) and the browser keep it open.
* **No history.** A stream only carries what happens while it is open: read the current state when it opens. When the hub loses its listener, for example while Postgres restarts, it ends every stream, because they would miss events; it refuses new ones with `503` until it listens again (every 5 seconds). A stream more than 64 events behind is ended too, so one slow browser never holds up the others. In each case the browser reconnects and reads the state again.
* **Ending.** A stream ends when the browser closes it, on shutdown, or at the next keep-alive once the session is gone (signed out, expired or disabled).

| Route | Who | What it does |
| -- | -- | -- |
| `GET /api/events` | signed in | `200` with `Content-Type: text/event-stream`, open until one of the above; `401` when signed out, `503` while the hub isn't listening |

## Email

`backend/internal/mail` sends email over SMTP with the standard library's `net/smtp`: sign-in links, password resets and [email alerts](#email-alerts). Rendering and sending live in `backend/internal/mail/smtpmail`, which takes the SMTP settings it is given and imports no database code, so an [agent](#local-alerts) can send email alerts too; `internal/mail` adds the outbox and reads the settings. Email is **set up** once `smtp_host` and `smtp_from` are filled in; until then nothing is sent and `GET /api/auth/options` answers `"email_links": false`.

* **Settings.** The setup wizard's `email` step and the Email tab of `/admin/settings` hold the `smtp_*` settings (see [Settings](#settings)). They are read for every mail, so a change applies at once. `smtp_tls` is `starttls` (upgrade a plain connection, usually port 587; refused when the server doesn't offer it), `tls` (encrypted from the start, usually port 465) or `none`. The server's certificate must be valid for `smtp_host`. Without encryption the password is only sent to `localhost`. Sign-in uses `PLAIN`, or `LOGIN` when the server offers only that.
* **Timeouts.** Connecting may take 10 seconds, the whole conversation 30 seconds.
* **Messages** are `multipart/alternative`: a text part and an HTML part. The From display name is the site name, so mail comes from `"Statusly" <status@example.com>`.
* **Templates** live in `internal/mail/smtpmail/templates/`: one file per mail and language, `<name>.<lang>.tmpl`, which defines `subject`, `text` and `html` (the body only). `layout.tmpl` is the HTML page around every mail and `layout.<lang>.tmpl` the footer. Mail goes out in the `default_language`; a mail without a file in that language goes out in English. Templates see `.Site.Name`, `.Site.URL` and the mail's own values as `.Data`. Render one with `mailer.Render(name, data)`, or without the database with `smtpmail.Settings{...}.Render(name, data)`.
* **The test button** (`POST /api/setup/test/email`, `POST /api/admin/settings/test/email`) sends the `test` mail at once, not through the outbox, to the admin who pressed it. It answers `{"ok": true}`, or `{"ok": false, "error"}` with the SMTP server's own error (for example `sign in as mailer: 535 "5.7.8 Authentication credentials invalid"`), or `409` (`test_not_ready`) while email is not set up.
* **Sending at once.** `mailer.Send(ctx, to, content)` sends without the outbox, to one or more addresses in one SMTP transaction with all of them in the `To` header. A refused address fails the whole send, so nobody gets a mail twice when it is tried again. The test button and email alerts use it; alerts have their own outbox.

### The outbox

Every other mail goes through the `outbox` table, so a slow or failing SMTP server never holds up a request and nothing is lost while it is down.

* **Queueing.** `mailer.Queue(ctx, q, to, content)` inserts the rendered mail and sends `NOTIFY outbox`. Pass the `*store.Queries` of the caller's transaction: the mail is then queued only if the transaction commits, and Postgres delivers the notification on commit. `nil` uses its own transaction. It fails with `smtpmail.ErrNotConfigured` while email is not set up.
* **The worker** runs in `statusly serve` on every backend. It claims the oldest due mail with `FOR UPDATE SKIP LOCKED` and moves its `run_at` 2 minutes ahead in the same statement (the lease), so two workers never send the same mail and a mail whose backend crashed mid-send goes out once the lease runs out. A sent mail is deleted, so the links in it don't stay in the database.
* **Retries.** A failed send records the error in `last_error`, counts the attempt and waits 15 seconds, doubling each time up to 10 minutes, so a mail queued while the server is down goes out at most 10 minutes after it is back. After 72 hours the worker gives up on a mail and logs an error.

## Notifications

A notification channel is a place alerts go to, such as a webhook, a Discord or Slack channel, a Telegram chat or an ntfy topic. The routes and the outbox live in `backend/internal/notification`, the channel types in `backend/internal/notify`. Like monitors, channels are shared by every signed-in user; the routes need a session, writes need the CSRF token, and the gate answers `503` until setup is finished.

* **Types are Go code.** A channel's `type` names a `notify.Notifier`, registered by name in a `notify.Registry` in `serve`: `webhook`, `discord`, `slack`, `telegram`, `ntfy`, `gotify`, `email` and `webpush`. `config` is a JSON object with that type's own settings, checked by its `Validate` before anything is stored. A problem with one setting comes back under `fields` as `config.<setting>`; an unknown type answers `422` with `fields.type`.
* **Types that need setting up.** A type that implements `notify.Availability` can be unavailable, as `email` is until email is set up. A new channel of it, or a change to it, answers `422` with the reason under `fields.type`. A channel made before keeps its type and can still be edited; its sends fail, and are retried, until the type is available again.
* **Secrets in a config** are the settings the type names in `Secrets()`. They are stored encrypted with `crypt.Box` (context `notification_channel:<setting>`) and shown masked. To keep a secret when editing, leave it out; send `""` or `null` to remove it. Sending the mask back answers `422` under `config.<setting>`. A secret left out is filled in from the stored channel before `Validate` runs, so a type can require one, as Discord and Slack require their URL and Telegram its bot token.
* **Channels of a monitor.** A monitor's `channel_ids` say which channels its alerts go to. A new monitor without `channel_ids` gets every channel with `is_default` set. A new channel is `enabled` and not a default. A disabled channel gets no alerts.
* **Events.** A monitor going down (from `up`, `degraded` or `pending`) sends `monitor_down` with the reason of the failed check, and for a monitor with several [locations](#locations) the ones that are down. A monitor coming back from `down` (to `up`, or to `degraded`: no longer down by its rule) sends `monitor_up` with how long it was down. The first success after `pending` sends nothing, and neither does `degraded` from `up`. There is no separate flapping protection: a monitor's `retries` decide when it goes down. A monitor in maintenance sends nothing; a [maintenance window](#maintenance-windows) that asks for it sends `maintenance_started` and `maintenance_ended` once each, to every enabled channel of the monitors it covers. An [agent](#agents) that goes offline sends `agent_offline` (for a [publicly reachable](#publicly-reachable-agents) one `agent_offline_host_reachable` or `agent_offline_host_unreachable` instead), and `agent_online` when it calls again, once to every enabled channel of the monitors that run on it. An agent with [local alerts](#local-alerts) sends `master_unreachable` and `master_reachable` itself, to its local alert channels. A failed [scheduled export](#scheduled-exports) sends `export_failed`, with the reason, to every enabled default channel.
* **Messages** are in the site's `default_language` (nl, en or de) and link to `<public_url>/monitors/{id}`.

| Route | Who | What it does |
| -- | -- | -- |
| `GET /api/notifications/types` | signed in | `{"types": [{"type", "available"}]}`, sorted by type; `available` is `false` while a new channel of the type would be refused |
| `GET /api/notifications/channels` | signed in | `{"channels"}` |
| `POST /api/notifications/channels` | signed in, CSRF | `{"name", "type", "config", "is_default", "enabled"}`; `name` and `type` are required → `201 {"channel"}`; `422` with `fields` |
| `PATCH /api/notifications/channels/{id}` | signed in, CSRF | The same fields as `POST`; a missing one stays as it is → `{"channel"}`; `400` without any field, `422` with `fields`, `404` for an unknown id |
| `DELETE /api/notifications/channels/{id}` | signed in, CSRF | Deletes the channel, its monitor links and its notifications → `204`; `404` for an unknown id |
| `POST /api/notifications/channels/{id}/test` | signed in, CSRF | Sends a `test` message to the stored channel at once → `{"ok": true}` or `{"ok": false, "error"}`; `404` for an unknown id |
| `POST /api/notifications/test` | signed in, CSRF | `{"type", "config", "channel_id"}`: sends a `test` message to settings that aren't stored (yet) → `{"ok": true}`, `{"ok": false, "error"}`, or `{"ok": false, "error", "fields"}` for an invalid config. With `channel_id`, a secret left out of `config` is that channel's stored one, as on a `PATCH`, so an edit can be tested before it is saved; `404` for an unknown `channel_id` |

A channel is `{"id", "name", "type", "config", "is_default", "enabled", "created_at", "updated_at"}`, with secrets in `config` masked.

The tables:

| Table | What it holds |
| -- | -- |
| `notification_channels` | The channels above, with secrets encrypted in `config`. |
| `monitor_channels` | Which channels each monitor's alerts go to. |
| `notifications` | The notification outbox and delivery log: one row per alert and channel, with `attempts`, `next_attempt_at`, `sent_at`, `sent_by` and `last_error`, and the `monitor_id` the alert is about (set to `NULL` when the monitor is deleted, so a queued alert is still sent). Indexed by monitor and time for the monitor page. |

### The notification outbox

* **Queueing.** A status change inserts one row per linked, enabled channel in the same transaction as the change, and sends `NOTIFY notifications`. A change that rolls back sends nothing.
* **The worker** runs in `statusly serve` on every backend, on `backend/internal/queue`. It claims a due row with `FOR UPDATE SKIP LOCKED` and a 2-minute lease, and wakes on `LISTEN notifications`.
* **Retries.** A failed send records the error and waits 30 seconds, doubling each time up to 1 hour. A send that fails with a `notify.RetryAfterError`, such as a rate limit, waits at least the time it names, up to 1 hour. After 10 attempts the worker gives up. A send that can't succeed, such as to a channel that was turned off, is given up on at once. Channel types that a receiver rate-limits wait out a short limit themselves with `notify.RateLimit` (Discord, Slack and Telegram: up to 5 seconds, 3 requests in all) and return a `RetryAfterError` for a longer one.
* **The delivery log.** Sent and given-up rows stay, so they show what was delivered. The housekeeping job `prune_notifications` deletes them after `retention_raw_days`. The monitor page reads them with `GET /api/monitors/{id}/notifications` (see [Monitors](#monitors)).
* **Live.** After each try the worker sends `NOTIFY notification_result` with `{"id", "monitor_id", "channel_id", "status"}`, `status` being `sent`, `retrying` or `failed`; [`GET /api/events`](#live-updates) passes it on. The outcome is stored first, so a failed `NOTIFY` is only logged.

### The notifications page

`/notifications` in the web app (`app/(app)/notifications/`) lists every channel by name, with its type icon, its target (the webhook's host, a Discord or Slack channel's masked URL, a Telegram chat ID, an ntfy channel's host and topic, or a Gotify server's host), a "Default" badge and a switch that turns it on or off at once. Each row's menu edits it, sends it a test as stored (`POST /api/notifications/channels/{id}/test`) or deletes it after asking. A new install shows an empty state with an "Add channel" button. The sidebar links to it for every signed-in user.

**The channel dialog** (`components/notifications/channel-dialog.tsx`) has a type picker (new channels only), the name, the type's own fields, and the on and default switches. The picker reads `GET /api/notifications/types` and turns off a type that isn't available, with the reason in place of its description (for email: an admin fills in the SMTP settings on the Email tab of `/admin/settings`). "Send test" checks the type's fields, then sends them with `POST /api/notifications/test` (with `channel_id` on an edit, so a saved secret left empty is used). A failed test shows the backend's error in a toast, and `fields` land on the matching fields. A saved secret is shown only as its mask: leave the field empty to keep it, or turn on "Remove the saved secret".

**Channel types** are a registry in `components/notifications/types/`, like [monitor types](#the-dashboard): one file per type exports a `ChannelTypeDef` (`registry.ts`) with its icon, the zod schema and defaults of its config form, the conversions between the API's config and the form's, the config settings the backend reports errors for, its fields component and a short target for the list. To add a type, add its notifier in `backend/internal/notify`, its file here, list it in `CHANNEL_TYPES` (`types/index.ts`) and add its name and description under `ChannelTypes` in the message files, plus an `unavailable` message if it can need setting up first. The first type in `CHANNEL_TYPES` is picked for a new channel, so it must need nothing set up.

### Webhooks

The `webhook` type sends every message as a `POST` with a JSON body.

| Setting | What it is |
| -- | -- |
| `url` | Required. An `http://` or `https://` URL, at most 2048 characters, without credentials in it. |
| `headers` | Optional. Extra request headers. They are stored and shown as entered, so they are not secret. |
| `secret` | Optional, at most 256 characters. Signs the body. Stored encrypted and shown masked. |

The body is `{"event", "monitor", "maintenance", "agent", "status", "message", "reason", "downtime_seconds", "time", "url"}`; the locations a monitor is down from, and an agent's "seen from … only", are in `message`:

* `event` is `monitor_down`, `monitor_up`, `maintenance_started`, `maintenance_ended`, `agent_offline`, `agent_online`, `master_unreachable`, `master_reachable`, `export_failed` or `test`.
* `monitor` is `{"id", "name"}`, or `null` for a test, a maintenance window, an agent or a scheduled export.
* `maintenance` is `{"id", "title"}` of the window for `maintenance_started` and `maintenance_ended`, and left out otherwise; `agent` is `{"id", "name"}` for `agent_offline`, `agent_online`, `master_unreachable` and `master_reachable`, and left out otherwise.
* `message` is the text in the site's language; `time` is RFC 3339 in UTC.
* `reason` is the failed check's message, or for `export_failed` why the export failed.
* `status`, `reason`, `downtime_seconds` and `url` are left out when empty; a maintenance event links to `/maintenance`, an agent event to `/admin/agents`, `export_failed` to `/admin/transfer`.

With a secret, the header `X-Statusly-Signature` is `sha256=` plus the hex HMAC-SHA256 of the raw body, keyed with the secret. Check it against the raw body, before parsing it, for example in Node:

```js
const expected = Buffer.from("sha256=" + crypto.createHmac("sha256", secret).update(rawBody).digest("hex"));
const given = Buffer.from(req.headers["x-statusly-signature"] ?? "");
const ok = given.length === expected.length && crypto.timingSafeEqual(given, expected);
```

A request may take 10 seconds. Redirects are not followed. Any `2xx` answer counts as delivered; anything else is a failure and is retried.

### Discord

The `discord` type posts every message to a Discord channel through one of its webhooks (in Discord: the channel's settings, Integrations, Webhooks, Copy Webhook URL).

| Setting | What it is |
| -- | -- |
| `url` | Required. The webhook URL: `https://discord.com/api/webhooks/<id>/<token>` (also on `discordapp.com`, `ptb.discord.com` and `canary.discord.com`, with an optional `/v<n>` after `/api`), with at most a `thread_id` in the query for a forum channel. It holds the webhook's token, so it is a secret: stored encrypted and shown masked. |
| `username` | Optional, at most 80 characters, without "discord" or "clyde" (Discord refuses those). Replaces the webhook's own name as the sender. |
| `mention` | Optional. `@here`, or a role ID (digits) to mention that role, above every message. |

In the channel dialog the URL field starts empty on an edit and keeps the saved URL unless a new one is typed. The mention is a choice of no one, `@here` or a role, which asks for the role ID.

Each message has one embed: the monitor's name as the title, linked to its page, the text (with the reason, or how long the monitor was down) as the description, and the time. Its colour is red for down, green for up and blurple for a test; a test has its text as the title, linked to the site. `allowed_mentions` allows only the configured mention, and an embed notifies no one, so a monitor name with `@everyone` in it pings nobody. The payloads are pinned by golden files in `backend/internal/notify/discord/testdata/`; after a deliberate change, rewrite them with `go test ./internal/notify/discord -update`.

A request may take 10 seconds, and redirects are not followed. A `429` is Discord's rate limit: a wait of up to 5 seconds (`retry_after` in the body, else the `Retry-After` header) is waited out and the message sent again, up to 3 requests; a longer one fails the send, and [the outbox](#the-notification-outbox) tries again no sooner than Discord asked. Other errors show Discord's own message, such as `status 404: Unknown Webhook`.

### Slack

The `slack` type posts every message to a Slack channel through an incoming webhook (in Slack: add the Incoming Webhooks app to the channel and copy its webhook URL).

| Setting | What it is |
| -- | -- |
| `url` | Required. The incoming webhook's URL: `https://hooks.slack.com/services/<workspace>/<webhook>/<token>` (also on `hooks.slack-gov.com`), without a query. It holds the webhook's token, so it is a secret: stored encrypted and shown masked. |

In the channel dialog the URL field starts empty on an edit and keeps the saved URL unless a new one is typed.

Each message is a Block Kit message: a header with the status emoji (🔴 down, 🟢 up) and the monitor's name, the text (with the reason, or how long the monitor was down) as a section, how long the monitor was down as a context line (up only), and an "Open the monitor" button to its page when the site's public URL is set. A test is one section with 🔔 and its text. The labels are in the site's language. The blocks are plain text and the notification text is escaped, so a monitor name with `<!channel>` in it pings nobody. The payloads are pinned by golden files in `backend/internal/notify/slack/testdata/`; after a deliberate change, rewrite them with `go test ./internal/notify/slack -update`.

A request may take 10 seconds, and redirects are not followed. A `429` is Slack's rate limit: a wait of up to 5 seconds (the `Retry-After` header, else 1 second) is waited out and the message sent again, up to 3 requests; a longer one fails the send, and [the outbox](#the-notification-outbox) tries again no sooner than Slack asked. Other errors show Slack's own answer, such as `status 404: no_service` for a removed webhook.

### Telegram

The `telegram` type sends every message to a Telegram chat with a bot, through the Bot API's `sendMessage`. Make the bot by sending `/newbot` to [@BotFather](https://t.me/BotFather) in Telegram; it answers with the bot's token. Then add the bot to the group (or make it an admin of the channel, which a bot needs to post there), or start a chat with it for alerts to yourself.

| Setting | What it is |
| -- | -- |
| `bot_token` | Required. The token @BotFather gave, such as `123456789:AAH…`: the bot's id, a colon and 20 to 100 letters, digits, `_` or `-`. It lets anyone act as the bot, so it is a secret: stored encrypted and shown masked. |
| `chat_id` | Required, a string. The chat's numeric ID (a group's or channel's is negative, such as `-1001234567890`), or a public channel's or group's `@username`. To find the ID, send a message in the chat, open `https://api.telegram.org/bot<token>/getUpdates` and copy the chat's `id`. |
| `message_thread_id` | Optional. For a group with topics: the topic to post in, a whole number from 1 (the last number in a link to the topic). |
| `silent` | Optional, `false` by default. Sends with `disable_notification`, so members get the message without a sound. |

In the channel dialog the token field starts empty on an edit and keeps the saved token unless a new one is typed. The fields explain where the token and the chat ID come from.

Each message is HTML (`parse_mode: HTML`): the monitor's name in bold, linked to its page, and the text (with the reason, or how long the monitor was down) on the next line. A test has only its text, linked to the site. Without a public URL there are no links. Names, reasons and URLs are HTML-escaped, so markup in a monitor's name shows as text. The name is clipped at 256 characters and the text at 3500, within Telegram's limit of 4096. Link previews are off. The payloads are pinned by golden files in `backend/internal/notify/telegram/testdata/` (rewrite them with `go test ./internal/notify/telegram -update`), and the error handling by saved Bot API answers in `testdata/answers/`.

A request may take 10 seconds, and redirects are not followed. A `429` is Telegram's flood limit: a wait of up to 5 seconds (`parameters.retry_after`) is waited out and the message sent again, up to 3 requests; a longer one fails the send, and [the outbox](#the-notification-outbox) tries again no sooner than Telegram asked. Other errors show Telegram's own `description`, such as `status 401: Unauthorized` for a wrong token or `status 400: Bad Request: chat not found`. No error repeats the token.

### ntfy

The `ntfy` type publishes every message to a topic on an [ntfy](https://ntfy.sh) server: the public `ntfy.sh` or a self-hosted one. People get the alerts by subscribing to the topic in the ntfy app.

| Setting | What it is |
| -- | -- |
| `server` | Optional. The server's `http://` or `https://` URL, at most 2048 characters, without credentials, a query or a fragment; a path is kept, for a server behind a proxy under one. Empty is `https://ntfy.sh`. |
| `topic` | Required. 1 to 64 letters, digits, `-` and `_`, as ntfy allows. On a public server anyone who knows the topic can read it. |
| `token` | Optional, at most 256 characters, without spaces. An access token (`tk_…`), sent as `Authorization: Bearer`. Stored encrypted and shown masked. |
| `username`, `password` | Optional, instead of a token: sent with basic auth. The username has no colon and at most 128 characters; the password, at most 256 characters, is stored encrypted and shown masked. Each needs the other. |
| `down_priority`, `up_priority` | Optional. The priority, `1` (min) to `5` (max), of a monitor going down (default `4`, high) and coming back up (default `3`, default). A test has `3`. |
| `tags` | Optional. At most 20 tags of at most 40 characters, on every message. A tag that is an emoji's short code, such as `warning`, shows as that emoji. |
| `click` | Optional. An `http://` or `https://` URL that a tap on the notification opens, instead of the monitor's page. |

The message is published as JSON to the server's root: `{"topic", "title", "message", "priority", "tags", "click"}`. The title is the monitor's name (left out for a test), the message the text, and the tags start with `red_circle` for down or `green_circle` for up, then the configured ones. `click` is the setting, else the link to the monitor's page, and is left out when the site has no public URL. In the channel dialog the server starts as `https://ntfy.sh`, and the login is a choice of none, an access token or a username and password; choosing another removes the saved token or password.

### Gotify

The `gotify` type sends every message to a [Gotify](https://gotify.net) server as a message of one of its applications (in Gotify: Apps, Create Application, then copy its token).

| Setting | What it is |
| -- | -- |
| `server` | Required. The server's `http://` or `https://` URL, at most 2048 characters, without credentials, a query or a fragment; a path is kept. |
| `token` | Required, at most 256 characters, without spaces. The application's token, sent in the `X-Gotify-Key` header, never in the URL. Stored encrypted and shown masked. |
| `down_priority`, `up_priority` | Optional. The priority, `0` to `10`, of a monitor going down (default `8`) and coming back up (default `5`). A test has `5`. Gotify's Android app shows a pop-up from 8 and makes a sound from 4. |

The message is a `POST` to `<server>/message` with `{"title", "message", "priority", "extras"}`: the monitor's name as the title (left out for a test, so Gotify shows the application's name), the text as the message, and the link to the monitor's page in `extras` as `client::notification.click.url`, which the Android app opens on a tap; `extras` is left out when the site has no public URL.

For both, a request may take 10 seconds and redirects are not followed. Any `2xx` answer counts as delivered; anything else fails and [the outbox](#the-notification-outbox) tries again. Errors show the server's own reason, such as `status 403: forbidden` from ntfy or `status 401: you need to provide a valid access token or user credentials to access this api` from Gotify. The payloads are pinned by golden files in `testdata/` of `backend/internal/notify/ntfy` and `backend/internal/notify/gotify`; after a deliberate change, rewrite them with `go test ./internal/notify/ntfy ./internal/notify/gotify -update`.

### Email alerts

The `email` type mails every message through the [SMTP settings](#email). It can be picked for a new channel only once email is set up.

| Setting | What it is |
| -- | -- |
| `to` | Required. A list of 1 to 20 bare addresses, such as `["ops@example.com"]`, each at most 254 characters and each once (ignoring case). The form takes one per line, or separated by commas. |

Each message is one mail to all of the addresses, rendered from the `alert` templates in `internal/mail/smtpmail/templates/` in the site's `default_language`:

* **Subject:** `[Down] <monitor>` or `[Up] <monitor>`, and `[Test] <site name>` for a test. In Dutch `[Storing]` and `[Hersteld]`, in German `[Störung]` and `[Behoben]`.
* **Body:** the message text (with the reason, or how long the monitor was down), the time of the event in the site's `time_zone`, and a button and link to `<public_url>/monitors/{id}`. A test links to no monitor.

A send that fails, such as a refused address or an SMTP server that is down, gets the SMTP server's error in the delivery log and is retried like any other notification.

### Web push

The `webpush` type sends every message as a native notification to the phones and computers of chosen users, through the installed Statusly app (PWA) or the browser. Each user turns push on per device on their account page.

| Setting | What it is |
| -- | -- |
| `user_ids` | Optional. The ids of up to 100 users, each once. Empty or left out: every admin, looked up at send time, so a new admin gets the alerts too. A user who doesn't exist (any more), is disabled or has no device with push on is skipped. |

* **Devices.** A user turns push on in **Push notifications** on `/account`: the browser asks for permission, subscribes with the server's public key and sends the subscription to `POST /api/push/subscriptions`. The same card lists the user's devices, marks this one, and removes any of them. **iPhone and iPad** deliver push only to the app added to the Home Screen (iOS 16.4 or later; Share, Add to Home Screen), and the card says so in Safari. Android Chrome, desktop Chrome, Edge and Firefox work in the browser or as an installed app.
* **The notification** has the monitor's name as the title (the site name for a test) and the message text (with the reason, or how long the monitor was down) as the body, in the site's `default_language`. A click opens `/monitors/{id}` (or `/` for a test) in an open Statusly window, or a new one. A new notification about the same monitor replaces the last one on the device.
* **Sending.** Each device gets its own encrypted request (RFC 8291, `aes128gcm`) signed with VAPID (RFC 8292), all at once, each within 10 seconds. `TTL` is one day, `Urgency` is `high` for a down alert and `normal` otherwise, and `Topic` is `monitor-<id>`, so a push service still holding an older alert about the monitor replaces it. The send counts as delivered when at least one device took it: retrying would notify the others twice. Failures of single devices are logged.
* **Expired devices.** A push service answers `404` or `410` for a subscription it has dropped (the user turned notifications off, uninstalled the app or cleared the site's data). That device is deleted at once, after the first send to it fails. A send with no devices left fails with "nobody it sends to has turned on push on a device", and is retried like any other.
* **The VAPID key** is a P-256 key pair. `serve` generates it on first start and stores the private key as the secret setting `vapid_private_key`; the public key is derived from it, so the two can't drift apart. `VAPID_PRIVATE_KEY` sets it instead (base64url without padding). Every subscription is bound to the key: a new key cuts off every device until its user turns push on again (the account page renews a subscription made with another key). The token's `sub` is the public URL when it is `https`, else `mailto:` plus `smtp_from`. Apple refuses pushes without one, and only reaches sites served over `https` anyway.
* **Why no library.** The encryption and the signature take about 150 lines on the standard library (`crypto/ecdh`, `crypto/hkdf`, `crypto/ecdsa`, AES-GCM), checked against the example in RFC 8291. `webpush-go` would add a dependency and a JWT library for that.

The routes need a session; writes need the CSRF token. They share the `/api/push/` prefix with the [push monitors](#push-monitors)' `/api/push/{token}`; these literal paths win, and a push token can't be one of them.

| Route | Who | What it does |
| -- | -- | -- |
| `GET /api/push/vapid-key` | signed in | `{"public_key"}`: the VAPID public key, base64url, for `applicationServerKey` |
| `GET /api/push/subscriptions` | signed in | `{"subscriptions"}`: the user's own devices, newest first, each `{"id", "endpoint", "user_agent", "created_at"}` |
| `POST /api/push/subscriptions` | signed in, CSRF | `PushSubscription.toJSON()`: `{"endpoint", "keys": {"p256dh", "auth"}}` → `201 {"subscription"}`. The endpoint must be `https`, at most 2048 characters; `p256dh` a P-256 public key and `auth` 16 bytes, both base64url. `422` with `fields`. An endpoint that is already stored moves to this user with the new keys (one browser, one row), with the request's `User-Agent` |
| `DELETE /api/push/subscriptions/{id}` | signed in, CSRF | Removes one of the user's devices → `204`; `404` for an unknown id or another user's |
| `GET /api/push/recipients` | signed in | `{"users"}`: every active user for the channel form, by email, each `{"id", "email", "role", "devices"}` |

The table `push_subscriptions` holds one row per device: `user_id`, the unique `endpoint`, the browser's keys `p256dh` and `auth` (they only let the server encrypt for that browser, so they are stored as is), `user_agent` and `created_at`. A user's devices go with the user.

## Status pages

A status page is a public page that shows a selection of monitors, in groups. There can be many, each at its own address (`slug`) and with its own looks. The routes live in `backend/internal/statuspage`. Like monitors, pages are shared by every signed-in user; the admin routes need a session, writes need the CSRF token, and the gate answers `503` until setup is finished. A page is not public until `published` is set; then anyone can read it under `/api/public/status/{slug}` and open it at `/status/<slug>`.

* **Slug.** 1 to 64 characters: lower-case letters, digits and hyphens, starting and ending with a letter or digit. It is trimmed and put in lower case before it is checked. The app's own paths are reserved and refused (`admin`, `api`, `setup`, `login`, `signup`, `monitors`, `notifications`, `status-pages`, `maintenance`, `account`, `reset-password` and a few more; `reservedSlugs` in `statuspage.go`). A slug another page uses answers `422` with `fields.slug`; the unique index decides, so two pages saved at once can't both get it.
* **Styles are Go code.** `style` is one of `statuspage.Styles`: `bars` (the default), `list` or `cards`. The database only checks that it is set, so a new style needs a new value there and a component in the web app, and no migration.
* **Looks.** `title` (1 to 100 characters), `description` (up to 1000), `accent_color` (`#rrggbb`, stored in lower case; `""` or `null` uses the theme's colour), `theme` (`light`, `dark` or `auto`, the default, which follows the visitor's system), `show_uptime` (default `true`), `show_response_times` (default `false`: response times say something about the infrastructure, so they are shown only when asked for), `history_days` (`30`, `60` or `90`, the default), `published` and `noindex` (both default `false`).
* **Custom CSS.** `custom_css` is the page's own stylesheet, up to 64 KB (checked by the database too). Saving refuses CSS that contains `</style`, or an `@import` of anything but an `https://` address, under `fields.custom_css`; `checkCSS` in `css.go`. It is served on its own at `GET /api/public/status/{slug}/custom.css` and never inlined into the page. `allow_external_resources` (default `false`) lets it load images and fonts from other sites: the public page's Content-Security-Policy follows it (see [the public page](#the-public-page)). Members can change how public pages look, as in Uptime Kuma; the page's `updated_at` records when.
* **Header and footer HTML.** `header_html` and `footer_html` are HTML above and below the page, such as a link to the main site or to support, up to 16 KB each, both as sent and once sanitized (checked by the database too), else `422` under `fields.header_html` or `fields.footer_html`. They are sanitized with an allow-list ([bluemonday](https://github.com/microcosm-cc/bluemonday), `html.go`) on save and again whenever a page is served, editor and public data alike: `a`, `p`, `br`, `strong`, `em`, `span`, `div`, `ul`, `ol`, `li`, `h2` to `h4` and `img`, with `class`, `title`, `href` (on `a`: `https`, `http`, `mailto`, `tel` or relative), `src` (on `img`: `https://` or a path on this site, not `//host`) and `alt`. Anything else, such as `style`, `on…` handlers, `script`, `iframe`, `form` or a `javascript:` address, is removed and the rest kept. Links to other sites get `rel="nofollow noopener"` and `target="_blank"`. The result is parsed and written again, so every element is closed and a stray `</div>` can't close one of the page's. The web app puts it in the page as it is and never sanitizes it itself, so the rules live in one place. They replace the earlier plain `footer_text`: migration 00030 turned that into `footer_html`, escaped and with its line breaks as `<br/>`, so it shows as before.
* **Layout.** A page has groups in order, each with a name (may be empty: the monitors show without a heading) and monitors in order. A monitor is on a page at most once; its `display_name`, when set, replaces its own name there, and `show_url` puts the URL an `http` monitor checks under that name, without its user, password, query and fragment (other types have none). It is off by default; turn it on only for addresses visitors may know. `PUT …/layout` replaces the whole layout in one transaction: the page row is locked, so two saves don't interleave, and the monitors are locked with `FOR KEY SHARE`, so none can be deleted halfway. A refused layout leaves the stored one as it was. At most 50 groups and 200 monitors per page; names up to 100 characters. A problem comes back under `fields` by its place, such as `groups.1.monitors.0.monitor_id`.
* **Deleting a monitor** removes it from every page (`ON DELETE CASCADE`); its group stays.
* **Logo and favicon** are uploaded as the request body (any `Content-Type`; the type is read from the file) and stored in Postgres, so a backup holds them. PNG, SVG or WebP, at most 512 KB; anything else answers `422` under `fields.logo` or `fields.favicon`. SVGs must be well-formed XML with an `<svg>` root, and are refused with `<script>`, `<foreignObject>`, `on…` event attributes or `javascript:` links. Every image is served with `Content-Security-Policy: default-src 'none'; style-src 'unsafe-inline'; sandbox` and `X-Content-Type-Options: nosniff`, so an SVG opened on its own can't run anything either.

| Route | Who | What it does |
| -- | -- | -- |
| `GET /api/status-pages` | signed in | `{"status_pages"}`, by title |
| `POST /api/status-pages` | signed in, CSRF | `{"slug", "title", "description", "style", "accent_color", "theme", "show_uptime", "show_response_times", "history_days", "published", "noindex", "custom_css", "allow_external_resources", "header_html", "footer_html"}`; `slug` and `title` are required → `201 {"status_page"}`; `422` with `fields` |
| `GET /api/status-pages/{id}` | signed in | `{"status_page", "groups"}`; `404` for an unknown id |
| `PATCH /api/status-pages/{id}` | signed in, CSRF | The same fields as `POST`; a missing one stays as it is → `{"status_page"}`; `400` without any field, `422` with `fields`, `404` for an unknown id |
| `DELETE /api/status-pages/{id}` | signed in, CSRF | Deletes the page with its layout and images, and removes it from every [incident](#incidents) → `204`; `404` for an unknown id |
| `POST /api/status-pages/html-preview` | signed in, CSRF | `{"header_html", "footer_html"}` → the same, sanitized as a save would, for the editor's preview; `422` with `fields` when one is too long |
| `PUT /api/status-pages/{id}/layout` | signed in, CSRF | `{"groups": [{"name", "monitors": [{"monitor_id", "display_name", "show_url"}]}]}`, in order; `[]` removes every group → `{"groups"}`; `400` without `groups`, `422` with `fields` (`groups.<i>.monitors.<j>.monitor_id` for an unknown monitor or one already on the page), `404` for an unknown id |
| `GET /api/status-pages/{id}/logo` | signed in | The logo as stored, with its `Content-Type`; `404` for an unknown id or a page without one |
| `PUT /api/status-pages/{id}/logo` | signed in, CSRF | The image file as the body → `{"status_page"}`; `422` with `fields.logo`, `404` for an unknown id |
| `DELETE /api/status-pages/{id}/logo` | signed in, CSRF | Removes the logo; a page without one stays as it is → `{"status_page"}`; `404` for an unknown id |
| `GET`, `PUT`, `DELETE /api/status-pages/{id}/favicon` | as for the logo | The same for the favicon, with `fields.favicon` |
| `GET /api/public/status/{slug}` | anyone | A published page's public data → `{"status_page"}` (below), with `Cache-Control: public, max-age=30`; `HEAD` only checks that it is there. `404` for a draft or an unknown slug, `429` over the rate limit |
| `GET /api/public/status/{slug}/history?page=` | anyone | What ended in the last 90 days, 20 per page (`page` from 1, the default) → `{"history": {"items", "page", "pages"}}` (below), with `Cache-Control: public, max-age=30`; a page past the last is empty. `400` for a `page` that isn't a whole number from 1, `404` for a draft or an unknown slug, `429` over the rate limit |
| `GET /api/public/status/{slug}/logo` | anyone | A published page's logo, with `Cache-Control: public, max-age=86400`; `404` for a draft, an unknown slug or a page without one |
| `GET /api/public/status/{slug}/favicon` | anyone | The same for the favicon |
| `GET /api/public/status/{slug}/custom.css` | anyone | A published page's custom CSS as `text/css`, with `Cache-Control: public, max-age=86400`; empty for a page without any. `404` for a draft or an unknown slug |

A page is `{"id", "slug", "title", "description", "style", "accent_color", "theme", "show_uptime", "show_response_times", "history_days", "published", "noindex", "custom_css", "allow_external_resources", "header_html", "footer_html", "logo", "favicon", "created_at", "updated_at"}`. `logo` and `favicon` are `null` or `{"url", "content_type", "size", "updated_at"}`; `url` is the `GET` route above with `?v=` the upload's time, so a new image never shows from a cache. A group is `{"name", "monitors"}`, each monitor `{"monitor_id", "display_name", "show_url", "monitor_name"}` (`display_name` is `null` when the page uses the monitor's own name). Saving the layout or an image moves the page's `updated_at`.

The tables:

| Table | What it holds |
| -- | -- |
| `status_pages` | The settings above. `slug` is unique; the slug, accent colour, theme and history length are also checked by the database. |
| `status_page_images` | At most one `logo` and one `favicon` per page: `content_type`, `data` (`bytea`, 1 byte to 512 KB) and `updated_at`. Apart from `status_pages`, so reading a page never reads its images. |
| `status_page_groups` | A page's groups: `name` and `position` (0, 1, 2, …, unique per page). |
| `status_page_monitors` | The monitors of each group: `monitor_id`, `display_name`, `show_url` and `position` (unique per group). It repeats the group's `status_page_id`, kept equal to it by a foreign key, so `(status_page_id, monitor_id)` is unique. Indexed by monitor, for deleting a monitor. |

Deleting a page deletes its images, groups and monitor rows with it.

**The public data** holds only what the page shows: never a monitor's own settings, host or check messages, its URL unless the page shows it (see Layout), who wrote an incident update, monitors that aren't on the page, nor anything of drafts (a test asserts the shape). A page is `{"title", "description", "header_html", "footer_html", "style", "theme", "accent_color", "show_uptime", "show_response_times", "history_days", "noindex", "logo_url", "favicon_url", "custom_css_url", "status", "incidents", "maintenance", "groups"}`; `logo_url` and `favicon_url` are the public image routes with `?v=` the upload's time, or `null`. `custom_css_url` is the `custom.css` route with `?v=` a hash of the CSS, or `null` without any: the CSS itself is never in the data, so it never ends up in the page's HTML. The answer (`HEAD` too) has `X-Statusly-External-Resources: allow` or `block`, from `allow_external_resources`, for the web app's Content-Security-Policy. Groups without monitors are left out; a group is `{"name", "monitors"}` and each monitor `{"name", "url", "status", "incident_impact", "uptime", "latency_ms", "days"}`. `name` is the display name, or the monitor's own name when the page sets none. `days` has one `{"at", "checks", "up", "latency_ms", "incidents"}` per UTC day of the page's history, oldest first and ending today, from the daily rollups; a day's `latency_ms` is its average response time (for the `cards` sparkline), and its `incidents` (`{"title", "impact"}`) are the page's incidents that affected the monitor that day. `uptime` is the share of those checks that were up and `latency_ms` their average response time; each is `null` without checks, and also while the page hides it (`show_uptime`, `show_response_times`; hidden response times are `null` on every day too). The data is the same for every style, so switching styles needs nothing from the backend. Every time is in UTC.

* **Incidents.** `incidents` are the open [incidents](#incidents) linked to the page, the latest to start first, each `{"title", "impact", "status", "started_at", "resolved_at", "monitors", "updates"}`. `monitors` are the display names of the affected monitors on the page, in its order; `updates` the timeline, newest first, each `{"status", "message", "created_at"}`. A monitor's `incident_impact` is the worst impact of the open ones that affect it, or `null`.
* **Maintenance.** `maintenance` holds one entry per enabled [window](#maintenance-windows) that covers a monitor on the page (directly or through a location): the occurrence in effect, else the next one if it starts within 7 days, as `{"title", "description", "starts_at", "ends_at", "active", "monitors"}`. Those in effect come first, then the soonest to start; an occurrence leaves the list once it ends (or is ended early). A monitor covered by one in effect shows `maintenance` as its status at once, before the windows are next applied, unless it is paused.
* **`status`** is the page as a whole, the worse of what the monitors and the open incidents say. From the monitors: `operational` while every monitor that is up, degraded or down is up, `degraded` when some are degraded and none is down, `major_outage` when all of them are down, `partial_outage` in between, and `unknown` while none is up, degraded or down (pending, paused and maintenance monitors don't count). A monitor's own status is the one derived from its [locations](#locations); the page never names them. An open incident raises it to at least `degraded` (impact `minor`), `partial_outage` (`major`) or `major_outage` (`critical`), even while its monitors are up; one with impact `none` changes nothing.

**The history** lists the page's resolved incidents and finished maintenance occurrences that ended in the last 90 days, the latest to end first. Each item is `{"incident": {…}}` (as above, with its whole timeline) or `{"maintenance": {…}}` (as above, `active` false); `pages` is how many pages there are, at least 1. Nothing about past maintenance is stored: it is worked out from each window's rule as it is now, so a window that is off or deleted shows none, a changed schedule changes its past too, and an occurrence ended early shows once its planned end has passed.

The public routes need no session or CSRF token. They are limited per client IP in memory (`internal/ratelimit`): 120 requests at once, then 4 per second; over that they answer `429` with `Retry-After`.

### The status page editor

`/status-pages` in the web app (`app/(app)/status-pages/`) lists every page by title, with its slug, a "Published" or "Draft" badge and, for a published page, a link to its public address `/status/<slug>`. A draft isn't public, so it has no link. Each row's menu edits the page, opens the public page (published only) or deletes it after asking. "Add status page" asks for a title and an address (the slug follows the title until it is typed), creates the page as a draft and opens its editor. The sidebar links to it for every signed-in user.

**The editor** (`/status-pages/[id]`) has four tabs, with a live preview of the public page next to them:

* **General:** title, address, description, the logo and favicon, and whether the page is published and hidden from search engines. A picked image is uploaded at once (`PUT …/logo` or `…/favicon`), apart from Save; one over 512 KB is refused before it is sent.
* **Appearance:** the style, the theme (automatic, light or dark), the accent colour (typed as `#rrggbb` or picked; empty uses the theme's own), uptime percentages and response times on or off, and 30, 60 or 90 days of history.
* **Custom HTML:** the header and footer HTML in code editors (CodeMirror with HTML highlighting) and what the allow-list permits. The form checks only the size. The preview shows the HTML as the backend sanitizes it: it sends it to `POST /api/status-pages/html-preview` (300 ms after the last change) and shows the answer, so it shows exactly what saving keeps. Saving answers the sanitized HTML, which the editor then shows.
* **Custom CSS:** the page's own CSS in a code editor (CodeMirror with CSS highlighting, loaded only when the tab opens), a link to the [CSS hooks](docs/status-page-css.md), and "Allow external images and fonts", with a note about the GDPR; it also lets header and footer images come from other sites. The form checks the CSS as the backend does. The preview applies it as it is typed: the browser parses it and it is written out again inside an `@scope` of the preview (`preview-css.ts`), so a stray brace can't reach the editor around it. Rules for `html`, `body` or `:root` therefore don't show in the preview.
* **Layout:** groups with an optional name, each with its monitors and an optional display name per monitor, and for a monitor with a URL a switch to show it. Groups and monitors are dragged by their handles; a monitor can go into another group, an empty one too, and Escape puts a drag back. "Add monitors" picks from the monitors not on the page yet.

Save sends what changed: the settings with `PATCH`, the layout with `PUT …/layout`. Each is saved on its own, so a problem with one keeps the other. The backend's `fields` land on the matching fields (layout problems by their place, such as `groups.1.monitors.0.monitor_id`), and the tab with the first problem opens. The header shows the page as stored: its "Draft" or "Published" badge and, once published, "Open public page".

**The preview** renders `StatusPageView` (`components/public-status/`), the same component the public page uses, from the form as it is, saved or not. Its data has the public page's shape (`PublicStatusPage` in `lib/public-status.ts`): only display names, the URLs switched on, status, uptime, response times and one entry per day, never a monitor's messages. The preview builds it from each monitor's current status (`GET /api/monitors/summary`) and its daily buckets (`GET /api/monitors/{id}/stats?range=90d`, read once per monitor). It shows no incidents or maintenance: they come and go on their own, apart from the page's settings. The page as a whole is operational while every monitor that is up or down is up, a major outage when all of them are down and a partial outage in between; pending, paused and maintenance monitors don't count. The page brings its own theme (a `light` or `dark` wrapper, see [scoped themes](#web-app); automatic follows the system) and sets `--primary` to the accent colour.

**Styles** are a registry in `components/public-status/styles/`: one component per style (`bars.tsx`, `list.tsx`, `cards.tsx`), each taking the same `PublicStatusPage`. `StatusPageView` draws the banner, the incident and maintenance notices (`notices.tsx`) and the footer around whichever style the page has, so a new style gets them for free; group headings, uptime formatting and the inline incident and maintenance marks are shared (`styles/shared.tsx`). The editor offers only styles listed there; a style the backend allows without a component renders as `bars`. To add one, add its component, list it in `styles/index.ts` and add its name and description under `StatusPageEditor.styles` in the message files. `status-page-view.test.tsx` holds a snapshot of every style in light and dark mode; after a deliberate change, update them with `pnpm --filter web exec vitest run -u`. The tests run with `TZ=UTC` (`test/setup.ts`), so times render the same on every machine.

### The public page

`/status/<slug>` (`app/status/[slug]/`) is outside the `(app)` route group, so it needs no session. It is the one place where the server renders data, and only public data: the page reads `GET /api/public/status/{slug}` at `BACKEND_URL`, once for both the metadata and the page.

* **Header and footer HTML** go in as they are (`dangerouslySetInnerHTML`), in `sl-custom-header` above the page's header and in `sl-custom-footer` inside `sl-footer`, so custom CSS can style them; a `custom-html` utility gives lists, links and headings a plain look back after preflight. The backend sanitized them; the Content-Security-Policy below applies to their images as to the CSS.
* **404.** A draft or an unknown slug answers `404`, for `/status/<slug>/history` too. The page streams, and a stream has sent its `200` before the page knows, so `proxy.ts` asks the backend first (`HEAD`) and rewrites to a path without a page. When the backend can't say, the page loads and shows the not-found page in place.
* **Custom CSS** is loaded by a `<link rel="stylesheet">` to `custom_css_url` at the top of the page's root, after the built-in styles in the head, so it wins where it is as specific; on the history page too. `proxy.ts` sets the Content-Security-Policy of `/status/<slug>` and its history from the backend's `X-Statusly-External-Resources`: `style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:`, so the CSS can't load trackers or fonts from elsewhere, and with external resources allowed each also gets `https:`. While the backend can't say, the strict policy applies. Inline styles stay allowed for the components' own `style` attributes; they can't load anything the other directives don't allow.
* **Metadata.** The title is the page's own (without "· Statusly"), the description the page's or a generic one, the favicon the page's when it has one, and `noindex` adds `robots: noindex, nofollow`.
* **Live.** The browser reads the data again every 30 seconds, not while the tab is hidden, and at once when it is shown again after longer. A failed read keeps what the page shows; a page taken down meanwhile (`404`) is rendered again by the server, which shows it as not found. The toolbar shows when the data was read and the language switcher; the language is the visitor's, as on every page.
* **Banner and notices.** The banner shows `status`: green when operational, amber when degraded or a partial outage, red for a major outage. Under it, in every style, a card per open incident (its title and impact in the impact's colour, amber for minor and major, red for critical; the status, affected monitors and latest update, with the earlier updates folded away) and per maintenance in effect or coming up (title, "in progress" or "scheduled", its time range, description and monitors). Times show in the visitor's own time zone, with its name; the server renders the site's time zone and the browser switches after loading. Monitors an open incident affects are marked "Ongoing incident" in the impact's colour, and monitors in maintenance "Under maintenance" (the `cards` style already says so in its status line).
* **The `bars` style** shows each group with one row per monitor: its status, uptime and (when shown) average response time, and a bar per day of history. Pointing at a day, or tapping it, shows its date, checks and the incidents that affected the monitor that day; screen readers get the uptime of the whole bar.
* **The `list` style** is for pages with many monitors: one short row per monitor with its status dot, name and (when shown) uptime over the last 30 days, whatever the page's history.
* **The `cards` style** shows each group as a grid of tiles: the monitor's name, status, uptime over the page's history and, when response times are shown, a sparkline of each day's average response time in the accent colour with the overall average under it. Days without one break the line. The grid follows the width it gets (one, two or three columns), so the editor's preview shows it as the public page would at that width.
* **CSS hooks.** Every meaningful element has an `sl-` class (`sl-page`, `sl-banner`, `sl-monitor`, `sl-bar-day` and so on), state is in `data-status`, `data-style`, `data-theme`, `data-impact` and `data-state`, and the root sets theme variables (`--sl-up`, `--sl-down`, `--sl-degraded`, `--sl-maintenance`, `--sl-bg`, `--sl-fg`, `--sl-muted`, `--sl-accent`, `--sl-radius`, `--sl-font`) that every style takes its colours, corners and font from: the `status-theme` utility in `globals.css` gives them the theme's values on the root and points the theme's tokens back at them inside it. [docs/status-page-css.md](docs/status-page-css.md) lists them all with examples. They are a public contract for custom CSS: the Tailwind classes stay, the `sl-` classes sit next to them and nothing in Statusly styles with them, and renaming or removing one is a breaking change the release notes mention. The tests read the doc's tables: each style (`status-page-view.test.tsx`) and the history page (`history.test.tsx`) must have every documented class, and `globals.css` every documented variable, so a new hook goes in the doc and the markup together.
* **History.** "Past incidents and maintenance" under the monitors opens `/status/<slug>/history` (`app/status/[slug]/history/`), in the page's own looks: the history, 20 entries per page with links to newer and older pages (`?page=`), each past incident with its whole timeline. An invalid `?page=` answers `404`.

## Displays

A display is a page meant to run full screen on an office TV or monitor, for weeks on end. `backend/internal/display` holds them, serves their admin routes and the routes a screen opens a display by (see [display access](#display-access)). Displays show servers, which only admins manage, so every admin route is for admins (members get `403` with `"code": "admin_only"`).

* **Address.** `slug`: 1 to 64 lower-case letters, digits and hyphens, starting and ending with a letter or digit, unique (`422` with `fields.slug` when another display has it), and not `t`, which starts the token links. `name`: 1 to 100 characters.
* **Template** (`template`): `overview` (the default: every monitor and server at a glance), `server_wall` (the servers with their resource use, only with `token` access: `422` with `fields.template` otherwise) or `incident_focus` (calm while all is well, what is down front and centre). Like a status page's style, a template is a Go value (`display.Templates`) and a component in the web app, so the database only checks that one is set and a new template needs no migration.
* **Access** (`access`): `token` (the default: a screen needs a display token) or `public` (anyone with the link).
* **Screen care.** `theme` is `dark` (the default) or `light`; `low_power` asks for less animation and fewer redraws on a weak device (off by default); `pixel_shift` moves the page a few pixels now and then against burn-in (on by default). `dim_schedule` is `null` (never dims) or `{"start", "end", "time_zone"}`: times of day as `HH:MM` and a time zone of the zone database, such as `Europe/Amsterdam`. An end before the start runs past midnight; start and end can't be the same.
* **Outage alert.** `alert` draws attention when a monitor goes down or a server goes offline: `off` (the default), `pulse` (a red pulse around the screen's edge) or `banner` (a banner over the whole screen for a few seconds, then the template again). There is no sound. It plays once per new problem, not on every update or after a reload, and `alert_repeat_minutes` plays it again while the problem lasts (0, the default, never; at most 1440). Recovery clears it. With `low_power` or a browser that asks for reduced motion, the pulse is a plain red edge that doesn't move. A rotation alerts for all its displays, not only the one on screen, each by its own setting.
* **Contents.** Groups of monitors, each with an optional name and an optional display name per monitor, as on a status page, and a list of servers (agents). Both are in order and replaced as a whole. Every template gets both and shows what it uses, so switching templates loses nothing. At most 50 groups, 200 monitors and 100 servers; a monitor or server can be on a display once.

| Route | Who | What it does |
| -- | -- | -- |
| `GET /api/displays` | admin | `{"displays"}`, by name |
| `POST /api/displays` | admin, CSRF | `{"slug", "name"}`, the rest optional with the defaults above → `201` `{"display"}` |
| `GET /api/displays/{id}` | admin | `{"display", "groups", "servers"}`: each group `{"name", "monitors"}`, each monitor `{"monitor_id", "display_name", "monitor_name"}`, each server `{"agent_id", "agent_name"}` |
| `PATCH /api/displays/{id}` | admin, CSRF | The fields sent; the rest stays. `dim_schedule: null` turns dimming off → `{"display"}` |
| `DELETE /api/displays/{id}` | admin, CSRF | Deletes the display and its contents → `204` |
| `PUT /api/displays/{id}/contents` | admin, CSRF | `{"groups": [{"name", "monitors": [{"monitor_id", "display_name"}]}], "servers": [{"agent_id"}]}`, both required (empty lists for none) → `{"groups", "servers"}` |

A display is `{"id", "slug", "name", "template", "access", "theme", "low_power", "pixel_shift", "dim_schedule", "alert", "alert_repeat_minutes", "created_at", "updated_at"}`. Invalid input answers `422` with `fields`, as the status pages do: `fields.dim_schedule.start` and so on for the schedule, and contents problems by their place, such as `groups.1.monitors.0.monitor_id` or `servers.2.agent_id` (a monitor or server that doesn't exist, or is there twice). Refused contents leave the old ones as they were. An unknown id is `404`.

The tables are `displays` (a check keeps the dim schedule's three columns all set or all `NULL`), `display_groups`, `display_monitors`, `display_servers` and `display_tokens`. Deleting a display deletes its contents and tokens and takes it out of every [rotation](#rotations); deleting a monitor or an agent removes it from every display. Displays go with an [export](#export) and a [direct transfer](#direct-transfer), but not in the [config file](#config-file).

### The displays pages

`/admin/displays` in the web app (`app/(app)/admin/displays/`) lists every display by name with its address, template and access. Each row's menu edits the display or deletes it after asking. "Add display" asks for a name, an address (it follows the name until it is typed) and a template, each with a short description, and opens the editor. The sidebar links to it for admins.

**The editor** (`/admin/displays/[id]`) has three tabs: **General** (name, address and access), **Appearance** (the template, the theme, low-power mode, pixel shift and the dim schedule, whose time zone defaults to the browser's), and **Contents**: the monitor groups, edited as on a status page, for templates that show monitors, and the servers, added from the agents and put in order with the arrows, for templates that show servers. Save sends what changed, the settings with `PATCH` and the contents with `PUT …/contents`, each on its own; the backend's `fields` land on the matching fields and the tab with the first problem opens.

The General tab also has the **screen links**, which follow the saved access and save on their own: the public link while the display is public, and the display tokens, each with its label, when it was made and last used, and a button to revoke it after asking. "Create link" takes a label and shows the new link once, to copy.

### Display access

A screen opens a display without signing in: by its public link, `/display/{slug}`, or with a display token, `/display/t/{token}`. These pages live outside the app shell, so they never ask anyone to sign in; `proxy.ts` answers `404` before rendering when the backend can't open the display, and sends them with `Referrer-Policy: no-referrer` (a token never leaves the site in a `Referer`) and `X-Robots-Tag: noindex`.

* **The data follows the display's access.** A `public` display shows only what a [public status page](#the-public-page) shows, whoever asks: each monitor's name and status and each server's name and status. A `token` display may also show internal details: what a monitor checks (`target`: an http monitor's URL without its user info, query or fragment, a host, `host:port`, a container), its last result and message, each location's state, and each server's host and newest metrics. So the public link of a token display is `404`, and a token of a display made public reads the public data. A test asserts the public shape.
* **Keys, not ids.** Monitors and servers carry a `key`, their place on the display (0, 1, 2, ... in order); events name them the same way.
* **Tokens** are `rand.Text` (26 characters), kept only as their SHA-256, read-only, and each opens one display. A display has at most 50, each with a label of 1 to 100 characters. `last_used_at` is recorded at most once a minute. Revoking a token deletes it; its open streams end at once.
* **Live updates.** `GET …/events` (below) is a Server-Sent Events stream of the display's own monitors and servers, without a session. It takes the notifications of the [events hub](#live-updates) through a subscription of its own (`events.Hub.Subscribe`), so the signed-in stream stays as it was. The first event is `hello` `{"updated_at"}`; then `monitor` (`{"key", "status", "at"}`, plus `from` and `message` on a token display), `server` (`{"key", "status", "from", "at"}`) and, on a token display only, `check` (a check result at one location) and `server_sample` (`{"key", "checked_at"}`: new metrics to read, or on a server wall a status change of one of a server's monitors). A change of the display's settings or contents, its deletion or the revocation of the stream's token (`NOTIFY display_changed`) sends `changed` and ends the stream: the screen reads the data again and opens a new one, or finds its link gone. Each keep-alive opens the display again too, in case a notification was missed.
* **Rate limits** (`internal/ratelimit`, per backend): reads 60 at once and one a second per client IP, and for a token also 30 at once and one every 2 seconds per token; stream opens 20 at once and one every 5 seconds per client IP. Over a limit answers `429` with `Retry-After`. Wrong tokens count against the client IP.

| Route | Who | What it does |
| -- | -- | -- |
| `GET /api/public/displays/{slug}` | anyone | A public display's data `{"display", "status", "groups", "servers"}`; `404` for a token display or an unknown slug. `HEAD` only says whether it opens |
| `GET /api/public/displays/{slug}/events` | anyone | Its stream |
| `GET /api/display-token/{token}` | anyone with the token | The display's data, as its access allows; `404` for an unknown or revoked token |
| `GET /api/display-token/{token}/events` | anyone with the token | Its stream |
| `GET /api/displays/{id}/tokens` | admin | `{"tokens"}`, each `{"id", "label", "created_at", "last_used_at"}`, oldest first; never the token itself |
| `POST /api/displays/{id}/tokens` | admin, CSRF | `{"label"}` → `201` `{"token", "secret"}`: `secret` is the token, shown this once. `422` with `fields.label`, `409` at 50 tokens |
| `DELETE /api/displays/{id}/tokens/{token_id}` | admin, CSRF | Revokes the token → `204`; `404` for a token of another display |

`display` in the data is `{"slug", "name", "template", "access", "theme", "low_power", "pixel_shift", "dim_schedule", "alert", "alert_repeat_minutes", "updated_at"}` and `status` the overall state of the monitors, by the status pages' rule. Groups without monitors are left out. The plain view at these pages (`components/display/display-screen.tsx`, kept current by `hooks/use-screen.ts`) is what the templates build on.

A token display's servers carry `latest`, `breaches`, `thresholds` (the server monitor's, or `null`) and `monitors` (`{"name", "status"}`: those that run on the server and the one that checks its host). A screen reads its data again after a `server` or `server_sample` event, at most every 10 seconds.

**Burn-in protection** (`lib/burn-in.ts`, applied by `components/display/screen-shell.tsx` for every template). Both follow the wall clock, so every screen of a display does the same.

* **Pixel shift** moves the whole page one pixel on each axis every 3 minutes, over an area of 5 by 7 pixels, back where it began after 72 minutes. It is a CSS transform, so it costs no layout work; the few pixels that move out of the screen are clipped.
* **The dim schedule** lays a dark veil over the screen during its hours, in the schedule's time zone, but only while everything is up: no open incident, no monitor down or degraded, no server offline and, on a token display, no server in the red. Stale data counts as not up. A new problem lifts the veil on the render that brings it, without a fade.

### The server wall

`components/display/server-wall.tsx` shows one tile per server: its agent's status (with how long ago it was last seen when offline), CPU, memory and the fullest disk, a CPU trend (not in low-power mode) and its monitors. A metric is red past the server monitor's threshold and amber within 10 points below it; a threshold that is off colours nothing. Offline servers come first, then red ones: a metric past a threshold (load too) or a monitor that is down. The banner speaks of the servers, not of the display's monitors. The rules are in `lib/server-wall.ts`.

### Incident focus

`components/display/incident-focus.tsx` is calm while no monitor is down or degraded and no incident is open: the overall status, the clock and the maintenance in progress or coming, without the banner. Otherwise each open incident and each down or degraded monitor gets a large card, incidents first (worst impact first), then down before degraded, the longest-lasting first; six fit, the rest are counted. A monitor's card says how long it has had its status, from `status_since`, which a public display's data carries too. On a token display it also shows the last error, by location for a monitor that runs from agents. Maintenance has its own strip and a monitor under it is never a problem. The rules are in `lib/incident-focus.ts`.

### Rotations

A rotation is one screen that shows several displays in turn, for example the overview, then the server wall, then incident focus (`internal/display/rotation.go`, `rotation_screen.go`). It is an ordered list of displays, each shown for 5 to 3600 seconds, at most 20 of them and each at most once, with its own address and access, by the displays' rules:

* **Access.** A `public` rotation opens at `/rotation/{slug}` and may hold only public displays: saving one with a token display answers `422` with `fields["items.1.display_id"]`, and a display a public rotation shows can't be given token access (`422` with `fields.access`) until it leaves the rotation or the rotation gets token access. A `token` rotation opens with a rotation token at `/rotation/t/{token}` and may hold any display; each display shows what its own link would, so a public display in it shows only public data. Rotation tokens work as display tokens do (at most 50, label, last use, revoke). Rotation slugs are apart from display slugs, and `t` is taken.
* **Stop on problem** (`stop_on_problem`, on by default): while a display shows a problem (its banner is degraded or worse, or a server on it is offline), the screen stays on it until the problem is resolved, then shows it for its full time and goes on. A problem on another display moves the screen there at once. The footer says which display is on, and when it is held.
* **One stream for all.** The screen reads all of its displays' data at once and keeps it current with one stream, so switching only draws another display: it neither reads nor reconnects, and the screen keeps nothing that grows with time beyond the per-display histories a display keeps. Each event carries `screen`, the display's place in `screens`, beside what the display's own stream sends; `notices` comes once for all. The stream's `hello` names the newest change of the rotation or any of its displays; a change of either (or of a display's contents, its deletion, or the revocation of the stream's token) sends `changed`. A rotation never runs in low-power mode: its displays' own setting is ignored there.

| Route | Who | What it does |
| -- | -- | -- |
| `GET /api/display-rotations` | admin | `{"rotations"}`, each a rotation with `displays`, how many it shows |
| `POST /api/display-rotations` | admin, CSRF | `{"slug", "name", "access", "stop_on_problem", "items"}` → `201` `{"rotation"}`; `slug` and `name` are required, `access` defaults to `token` |
| `GET /api/display-rotations/{id}` | admin | `{"rotation"}` with `items`, each `{"display_id", "seconds"}`, in order |
| `PATCH /api/display-rotations/{id}` | admin, CSRF | Changes the fields sent; `items` replace the displays. `422` with `fields`, such as `items.0.seconds` |
| `DELETE /api/display-rotations/{id}` | admin, CSRF | → `204`. Deleting a display takes it out of every rotation |
| `GET`, `POST /api/display-rotations/{id}/tokens`, `DELETE …/tokens/{token_id}` | admin, CSRF on writes | Its tokens, as for a display |
| `GET /api/public/rotations/{slug}`, `…/events` | anyone | A public rotation's data `{"rotation", "screens"}` (each screen `{"seconds", "screen"}`, the display's data) and its stream |
| `GET /api/rotation-token/{token}`, `…/events` | anyone with the token | A token rotation's data and its stream |

The tables are `display_rotations`, `display_rotation_items` and `display_rotation_tokens`; they go with an export. In the web app, the rotations are listed under the displays on `/admin/displays`, and `/admin/displays/rotations/[id]` edits one: name, address, its displays in order with their seconds, stop on problem, access and its screen links. The screen is `components/display/rotation-screen.tsx`.

## Incidents

An incident tells visitors what's going on during an outage: a title, an impact, the monitors it affects, the status pages that show it and a timeline of updates. The routes live in `backend/internal/incident`. Like monitors, incidents are shared by every signed-in user; the routes need a session, writes need the CSRF token, and the gate answers `503` until setup is finished.

People write incidents by hand. Statusly never opens one on its own: a monitor that goes down stays a monitor event (an outage on the monitor page) until someone opens an incident for it.

* **Impact** is `none`, `minor`, `major` or `critical`. A new incident needs one; there is no default.
* **Status** is `investigating`, `identified`, `monitoring` or `resolved`, and always the status of the newest update. Posting an update with status `resolved` resolves the incident and sets `resolved_at` to when it was posted; a later update with another status reopens it and clears `resolved_at`. Editing or deleting the newest update moves the incident with it. There is no other way to change the status, so the timeline is the record.
* **Updates.** Each has a status, a `message` in Markdown (1 to 10000 characters, trimmed), its author and when it was posted. The web app renders messages as Markdown without raw HTML: `<script>` shows as text. An update keeps its place and author when it is edited. An incident always has at least one update: the message it was opened with is the first, and deleting the only one answers `409` with `"code": "last_update"` (delete the incident instead).
* **Started.** `started_at` is when the trouble began: now by default, set earlier when the incident is opened late. It can't be more than a minute in the future.
* **Links.** `monitor_ids` (at most 200) are the affected monitors, `status_page_ids` (at most 200) the pages that show the incident. Repeats are dropped. Deleting a monitor or a status page removes its links and keeps the incident. A [public status page](#the-public-page) shows the open incidents linked to it, marks the affected monitors that are on it, and lists the resolved ones in its history for 90 days.
* **Concurrency.** Every write locks the incident row, so two updates posted at once don't interleave, and the linked monitors and pages are locked with `FOR KEY SHARE`, so none can be deleted halfway.

| Route | Access | What it does |
| -- | -- | -- |
| `GET /api/incidents` | signed in | `{"incidents"}`: open ones first, the latest to start on top, then resolved ones, the latest to be resolved on top. Each has its `monitors` (`id`, `name`) and `status_pages` (`id`, `title`, `slug`), without updates |
| `POST /api/incidents` | signed in, CSRF | `{"title", "impact", "message", "status", "started_at", "monitor_ids", "status_page_ids"}`; `title`, `impact` and `message` are required, `status` defaults to `investigating`. The message is the first update → `201 {"incident"}` with its `updates`; `422` with `fields` |
| `GET /api/incidents/{id}` | signed in | `{"incident"}` with its `updates`, oldest first, each with `author` (`id`, `email`); `404` for an unknown id |
| `PATCH /api/incidents/{id}` | signed in, CSRF | Any of `title`, `impact`, `started_at`, `monitor_ids` and `status_page_ids`; a missing one stays as it is, a list replaces the links → `{"incident"}`; `400` without any field, `422` with `fields` (also for `status` or `message`: post an update instead), `404` for an unknown id |
| `DELETE /api/incidents/{id}` | signed in, CSRF | Deletes the incident with its updates and links → `204`; `404` for an unknown id |
| `POST /api/incidents/{id}/updates` | signed in, CSRF | `{"status", "message"}`, both required → `201 {"incident"}`; `422` with `fields`, `404` for an unknown id |
| `PATCH /api/incidents/{id}/updates/{updateId}` | signed in, CSRF | Any of `status` and `message` → `{"incident"}`; `400` without any field, `422` with `fields`, `404` for an unknown id or an update of another incident |
| `DELETE /api/incidents/{id}/updates/{updateId}` | signed in, CSRF | → `{"incident"}`; `409` with `"code": "last_update"` for the only update, `404` as above |

| Table | What it holds |
| -- | -- |
| `incidents` | `title`, `impact`, `status`, `started_at` and `resolved_at` (set exactly while `resolved`, checked by the table). |
| `incident_updates` | The timeline: `status`, `message`, `author_id` (set to `NULL` should the account go) and when it was posted and last edited. Indexed by incident and time. |
| `incident_monitors` | The affected monitors; goes with the incident or the monitor. |
| `incident_status_pages` | The status pages that show the incident; goes with the incident or the page. |

### The incidents pages

`/incidents` in the web app (`app/(app)/incidents/`) lists open incidents and then resolved ones, in the API's order, each with its title, the affected monitors, impact, status, and when it started and was resolved. "Create incident" opens the create dialog (`components/incidents/create-incident-dialog.tsx`): title, impact (minor by default), the first message, an optional start time (now when left empty), and checkboxes for the affected monitors and the status pages. It then opens the new incident. The sidebar link is "Incidents".

**The incident page** (`/incidents/[id]`) shows the title, status and impact, when it started and was resolved, and links to the affected monitors and status pages. Edit changes the title, impact, start and links (`PATCH`, only what changed); the status isn't there, because it follows the updates. Delete asks first. Under "Post an update" a status (the current one to start with) and a message go on the timeline, which shows the newest update first, each with its status, message, author and time. Each update can be edited in place or deleted; deleting the only one shows why it can't go.

**Markdown.** Messages render with `react-markdown` (`components/incidents/markdown.tsx`) and its defaults: no `rehype-raw`, so raw HTML such as `<script>` shows as text, and its URL check drops links such as `javascript:`.

**From an outage.** Each outage on the [monitor page](#the-monitor-page) has "Create incident", which opens the same dialog with that monitor ticked and the outage's start as the start time.

## Maintenance windows

A maintenance window is planned work: while it is in effect, its monitors don't alert and don't count as downtime. The routes live in `backend/internal/maintenance`. Like monitors, windows are shared by every signed-in user; the routes need a session, writes need the CSRF token, and the gate answers `503` until setup is finished.

* **What it covers.** Chosen monitors (`monitor_ids`), every monitor run from chosen locations (`locations`: an agent's id, or `master` for the backend itself), or both. A monitor added later to a location is covered too. At least one monitor or location is required.
* **When.** `starts_at` is a wall-clock time (`2026-12-13T02:00`) in `time_zone` (an IANA name, the site's `time_zone` by default), and `duration_minutes` how long each occurrence lasts (default 60). Instead of the duration, `ends_at` (a wall-clock time in the same zone) may be sent. `recurrence` is `once` (the default), `daily`, `weekly` on `weekdays` (0 is Sunday to 6 Saturday; the start's weekday by default) or `monthly` on `day_of_month` (1 to 31, the start's day by default; a month without that day uses its last day). A recurring window runs from the date of `starts_at` on, at its time of day. An occurrence lasts at most 31 days (`once`), a day (`daily`), a week (`weekly`) or 28 days (`monthly`).
* **Time zones.** Occurrences are worked out from the rule in `backend/internal/maintenance/schedule`, with no database code, so the agent can apply the same windows. A window at 02:00 stays at 02:00 local time across DST changes. On the night the clocks change, a start that doesn't exist (clocks going forward) moves on by the gap, a start that exists twice (clocks going back) is the first of the two, and an occurrence never lasts shorter than its duration: Sunday 02:00–03:00 in Europe/Amsterdam runs 03:00–04:00 on the last Sunday of March, and 02:00 CEST–03:00 CET on the last Sunday of October.
* **`enabled`** (default `true`) turns a window on or off; a window that is off never applies.
* **During a window** its monitors are `maintenance`. Their checks keep running and are recorded with `maintenance` set, but they make no status changes, events or alerts, and they are left out of the rollups, so maintenance time counts toward neither uptime nor latency (see [Uptime stats](#uptime-stats)). A paused monitor stays paused; one resumed during a window goes into maintenance. On a public status page a monitor in maintenance doesn't count toward the overall status, like a paused one; the page announces a window that covers its monitors from 7 days before it starts, and lists it in its history once it is over.
* **When it ends**, each of the monitor's locations starts over from its newest check, as if that were its first: `up` when it was up; when it failed, `down` (with the alert) once the monitor's `retries` are used up, so at once without retries, else `pending` until the checks after it use them up. The monitor's status follows as after any check, with a `monitor_events` row.
* **Notifications.** With `notify` set (default off), the start and the end of each occurrence send `maintenance_started` and `maintenance_ended` (see [Notifications](#notifications)) to every enabled channel linked to a monitor the window covers, once per channel.
* **End now** ends the occurrence in effect at once; a recurring window still runs its later occurrences. Changing a window's schedule starts it over.
* **Applying the windows.** `statusly serve` runs `Run` on every backend. It applies the windows at start, after every window or monitor write (`LISTEN maintenance_changed` and `monitors_changed`), and at the next start or end of any window, at least once a minute. Each run is one transaction under `pg_try_advisory_xact_lock`, so one backend at a time does it and a start or end is announced once; `running_since` remembers the occurrence in effect, also across restarts. The routes also apply them before they answer, so the answer and the monitors already show a change.

| Route | Who | What it does |
| -- | -- | -- |
| `GET /api/maintenance` | signed in | `{"windows", "locations"}`: every window by title, and every location monitors run from, by name, as `{"location", "monitors"}`, for the agent picker |
| `POST /api/maintenance` | signed in, CSRF | `{"title", "description", "recurrence", "starts_at", "duration_minutes" or "ends_at", "weekdays", "day_of_month", "time_zone", "enabled", "notify", "monitor_ids", "locations"}`; `title` and `starts_at` are required → `201 {"window"}`; `422` with `fields` (`monitor_ids` for an unknown monitor or when nothing is covered) |
| `GET /api/maintenance/{id}` | signed in | `{"window"}`; `404` for an unknown id |
| `PATCH /api/maintenance/{id}` | signed in, CSRF | The same fields as `POST`; a missing one stays as it is → `{"window"}`; `400` without any field, `422` with `fields`, `404` for an unknown id |
| `DELETE /api/maintenance/{id}` | signed in, CSRF | Deletes the window; one in effect announces its end (with `notify`) and its monitors leave maintenance → `204`; `404` for an unknown id |
| `POST /api/maintenance/{id}/end-now` | signed in, CSRF | Ends the occurrence in effect → `{"window"}`; `409` (`"code": "not_active"`) when none is, `404` for an unknown id |

A window is `{"id", "title", "description", "recurrence", "starts_at", "ends_at", "duration_minutes", "weekdays", "day_of_month", "time_zone", "enabled", "notify", "monitor_ids", "locations", "state", "current", "next", "created_at", "updated_at"}`. `starts_at` and `ends_at` are wall-clock times in `time_zone`; `current` (the occurrence in effect) and `next` (the next one to start) are `{"starts_at", "ends_at"}` instants in UTC, or `null`. `state` is `active` (in effect), `upcoming`, `past` (no occurrence left) or `disabled`. Title: 1 to 100 characters; description: at most 1000; at most 500 monitors and 50 locations.

The tables:

| Table | What it holds |
| -- | -- |
| `maintenance_windows` | The settings above; `starts_at` is a `timestamp` (no time zone). `running_since` is the start of the occurrence in effect as last applied, `ended_occurrence` the start of one ended with "end now". |
| `maintenance_monitors` | What each window covers: one row per monitor (`monitor_id`) or location (`location`). Deleting a window or a monitor deletes its rows. |

### The maintenance page

`/maintenance` in the web app (`app/(app)/maintenance/`) lists every window in three groups: in progress, upcoming (a window that is off shows there with a "Disabled" badge) and past. Each row has the title, the recurrence with its local times and time zone, the current or next occurrence in the viewer's time, how many monitors and agents it covers, and a bell when it sends notifications. Each row's menu edits the window, ends it now (in progress only) or deletes it after asking. The list reads again on every `monitor_state` event to or from `maintenance`, and every 30 seconds. The sidebar links to it for every signed-in user.

**The editor** (`components/maintenance/window-dialog.tsx`) asks for the title, description and recurrence: a one-off window has a start and an end, a recurring one a first day, a start time and a duration, plus the weekdays (weekly) or the day of the month (monthly). Then the time zone (the browser's for a new window), the monitors and agents it covers (`master` shows as "This server", an agent by its name), and the enabled and notify switches. The backend's `422` `fields` land on the matching fields.

## Agents

An agent is another server that runs checks for this one (the master), for example inside a network the master can't reach. The registry lives in `backend/internal/agents`. Agents always call the master, never the other way around, so an agent can sit behind NAT.

* **Adding an agent** makes a `pending` agent with a one-time **enrollment token**, valid 24 hours. The answer shows the token once, with `master_url` (the site's `public_url`); only its SHA-256 is stored. A new token replaces the open one.
* **Enrolling.** The agent sends the token to `POST /api/agent/v1/enroll` as `Authorization: Bearer <token>`, with what it knows about itself. It gets back a long-lived random **credential**, which the master also keeps only as a SHA-256. The token is used up in the same statement that stores the credential, so it works once, even when two agents race for it. An unknown, used or expired token gets `401`. Enrolling is limited to 10 tries per client IP, then one every 6 seconds (`429` with `Retry-After`).
* **Calling the master.** Every other `/api/agent/v1/` route takes the credential as `Authorization: Bearer <credential>` (`RequireAgent`), never a cookie, so these routes need no CSRF token. Each call sets `last_seen_at` and `last_ip`, and the agent's status to `online`. An agent sends `User-Agent: statusly-agent/<version>`, and each call stores that version, so an upgraded agent shows its new version without enrolling again. The path is versioned, so the agent API can change without breaking agents in the field. The request and answer types live in `backend/internal/agentapi`, which both sides build on.
* **Re-enrolling.** A new token for an enrolled agent leaves its credential working until the token is used; enrolling with it replaces the credential, so the old install stops working.
* **Revoking** an agent deletes it with its credential: its next call gets `401`.
* **Admins only.** Members get `403` (`"code": "admin_only"`) on every admin route, so they never see a token; the credential is only ever in the enrollment answer to the agent. Signed-out visitors get `401`, writes need the CSRF token, and the gate answers `503` until setup is finished, for the agent routes too.
* **Status** is `pending` until the agent enrolls, then `online`. An agent that misses three polls goes `offline` (see [Syncing](#syncing)), and its next call brings it back `online`.
* **Revoking moves its monitors.** In the same transaction, a revoked agent's location is taken out of every monitor that also runs from somewhere else, and the monitors that ran only on it move to the master and start over there as `pending`, so they go on being checked. Their results stay. A docker or server monitor can't be checked on the master: it is `down` until it is moved to another agent.

The agent itself is the `statusly agent` subcommand of the same binary and image; see [Running an agent](#running-an-agent) and [Installing an agent](#installing-an-agent).

| Route | Who | What it does |
| -- | -- | -- |
| `GET /api/admin/agents` | admin | `{"agents", "builtin"}`: the agents by name, each with `"builtin"`, and `{"available", "removed"}` for the [built-in agent](#the-built-in-agent) |
| `POST /api/admin/agents` | admin, CSRF | `{"name"}` → `201 {"agent", "enrollment"}`; `409` with `"code": "name_taken"` (names are unique, ignoring case), `422` with `fields` |
| `PATCH /api/admin/agents/{id}` | admin, CSRF | `{"name"}`, `{"allow_local_alerts"}` and/or `{"local_alert_channel_ids"}`; a missing field stays as it is → `{"agent"}`; `400` without any field, `409` with `"code": "name_taken"`, `422` with `fields` (`local_alert_channel_ids` for an unknown channel), `404` for an unknown id |
| `DELETE /api/admin/agents/{id}` | admin, CSRF | Revokes the agent: it is deleted with its credential, and its monitors move to the master → `204`; `404` for an unknown id |
| `POST /api/admin/agents/{id}/enrollment-token` | admin, CSRF | A new enrollment token, replacing the open one → `{"agent", "enrollment"}`; `404` for an unknown id, `409` with `"code": "builtin"` for the built-in agent |
| `POST /api/admin/agents/builtin` | admin, CSRF | Adds the [built-in agent](#the-built-in-agent) back after it was revoked → `201 {"agent"}`; `404` when this server runs none |
| `POST /api/agent/v1/enroll` | enrollment token | `{"version", "hostname", "os", "arch"}` (each cut to 100 characters; `{}` is fine) → `{"agent": {"id", "name"}, "credential"}`; `401` with `"code": "unauthenticated"`, `429` past the rate limit |
| `GET /api/agent/v1/me` | credential | `{"agent": {"id", "name"}}`, so an agent can check its credential; `401` once it is revoked |
| `GET /api/agent/v1/config` | credential | The agent's config → `{"revision", "monitors", "maintenance", "local_alerts"}` with `ETag: "<revision>"`; each monitor `{"id", "name", "type", "config", "interval_seconds", "timeout_seconds", "retries"}`, its secrets in the clear; `maintenance` and `local_alerts` as in [Local alerts](#local-alerts), plus `local_alerts_withheld` when they are withheld. `If-None-Match` with the current revision answers `304`; with `?wait=60s` (a duration, at most `60s`) it first waits for a change. `400` for a bad `wait` |
| `POST /api/agent/v1/results` | credential | `{"seq", "results"}` → `{"acked_seq"}` (see [Syncing](#syncing)); `422` with `fields` (`seq`, `results`, `results.<i>.<field>`) |
| `PUT /api/agent/v1/containers` | credential | `{"names", "error"}`: the Docker containers on the agent's server, by name, or why it couldn't list them (see [Syncing](#syncing)) → `204`; `422` with `fields.names` for more than 1000 names or a name that is empty or over 255 characters |
| `GET /api/agent/v1/identity` | credential | `{"instance_id", "public_key"}`: the instance identity, for agents enrolled before it existed (see [Agents follow the move](#agents-follow-the-move)). The enrollment answer carries it as `identity` |
| `POST /api/instance/challenge` | anyone | `{"challenge"}` (32 random bytes, base64url) → `{"instance_id", "public_key", "signature"}`, signed with the instance key; 30 a second per IP |
| `GET /api/agents` | signed in | `{"agents"}`, by name: each `{"id", "name", "status", "last_seen_at", "host_monitor_id", "host_status"}`, so every user can name the places monitors run from; the last two are the [host check](#publicly-reachable-agents)'s monitor and its status, `null` without one |
| `GET /api/agents/{id}/events` | signed in | `{"events"}`, the agent's history, newest first, at most 50: each `{"id", "kind", "at", "message"}`, `kind` one of `online`, `offline`, `host_reachable`, `host_unreachable`, `host_unknown` (see [Publicly reachable agents](#publicly-reachable-agents)). `404` for an unknown id |
| `GET /api/agents/{id}/containers` | signed in | `{"names", "error"}`: the containers the agent last reported, sorted, for the [docker](#docker-monitors) monitor editor. `names` is `null` until it reports; `error` is `""` unless it couldn't list them. `404` for an unknown id |

An agent is `{"id", "name", "status", "enrolled_at", "last_seen_at", "version", "hostname", "os", "arch", "last_ip", "allow_local_alerts", "local_alert_channel_ids", "enrollment_expires_at", "created_at", "updated_at", "host_check", "host_probe", "moved_told_at", "reconnected"}`. `hostname`, `os` and `arch` are what the agent reported when it enrolled (`""` before); `version` too, kept up to date from the `User-Agent` of its calls. `enrollment_expires_at` is when the open enrollment token expires, or `null` when there is none. An enrollment is `{"token", "expires_at", "master_url"}`. Name: 1 to 100 characters; at most 50 local alert channels. `allow_local_alerts` and `local_alert_channel_ids` (default off and none) say whether the agent may send alerts itself while it can't reach the master, and through which channels (see [Local alerts](#local-alerts)). `host_check` is how the agent's host is checked from outside, or `null`; `host_probe` what that check answered since the agent went offline (see [Publicly reachable agents](#publicly-reachable-agents)). A `PATCH` with `host_check` turns it on or changes it (an object) or off (`null`). `moved_told_at` is when this server, after a move, told the agent the new address (`null` before), and `reconnected` whether the agent called this server since an export was restored on it, for 30 days after the restore (`null` otherwise; see [Agents follow the move](#agents-follow-the-move)).

The table `agents` holds the fields above, with the credential's SHA-256 in `credential_hash` and the open enrollment token's in `enrollment_token_hash` (both unique), `enrollment_expires_at`, `acked_seq`, the newest result batch stored (back to 0 when the agent enrolls again), and `containers` and `containers_error`, the agent's newest container report (`containers` is `NULL` until it reports). Check constraints keep an agent `pending` exactly until it has a credential.

### Syncing

A monitor runs from the master, from agents, or both (its [`locations`](#locations)). The master's check engine claims only `master` locations; an agent pulls the monitors that run on it and sends their results back. Every call goes out from the agent, over HTTPS.

* **Config.** `GET /api/agent/v1/config` answers the agent's running monitors (paused ones are left out; each with `locations`, how many locations it runs from), the maintenance windows that cover them, its [local alerts](#local-alerts), and a `revision`, a hash of all of it, also sent as the `ETag`. An agent long-polls with `?wait=60s` and `If-None-Match`: the answer comes as soon as its monitors or its local alert settings change, else `304` after the wait; any other change (a window, a channel, a setting) reaches it with the next poll, within a minute. Every monitor write, and every change to an agent's local alerts, sends `NOTIFY agent_config_changed` for the agents concerned; one connection per backend listens and wakes the waiting polls, so they hold no database connection while they wait. A monitor whose stored secret no longer decrypts is left out, with a warning in the log; so is such a channel.
* **Results.** `POST /api/agent/v1/results` takes `{"seq", "results"}`: `seq` numbers the agent's batches from 1 up, and each of at most 500 results is `{"monitor_id", "checked_at", "status", "latency_ms", "message", "notified_locally"}` (`status` `up` or `down`, `latency_ms` may be `null`), and for a [server monitor](#server-monitors) also `"metrics"`, the sample. The answer `{"acked_seq"}` is the highest batch stored; the agent can drop every batch up to it. A batch whose `seq` is not above `acked_seq` was stored before: nothing of it is stored again, and it gets the same answer, so a resend after a lost answer is safe. The agent row is locked while a batch is stored, so two copies sent at once can't both pass.
* **Containers.** Before each config poll the agent lists the Docker containers on its server and, when the list or its error changed since the master last took it, sends `PUT /api/agent/v1/containers` with `{"names", "error"}`. The master keeps only the newest report, names sorted with repeats dropped and the error cut to 200 characters. A failed report is tried again before the next poll. An agent without Docker reports why once (`can't reach Docker at /var/run/docker.sock: no such file or directory`) and logs it at `info`.
* **Recording.** A batch is stored in one transaction, its results sorted by `checked_at`, through the same state machine as the master's checks, so results the agent held back while it couldn't reach the master replay as they happened. `check_results.source` is the agent's id. A result for a monitor that doesn't run on this agent, or is paused, is skipped. A `checked_at` in the future counts as now. A status change happens at its result's time, but never before the monitor's previous change, so events stay in order. Results more than a minute old ask the next `build_rollups` run to rebuild from them (`check_rollup_backfill`), so late results count in the rollups too.
* **Alerts the agent sent.** A result with `notified_locally` makes the alerts of the change it causes, if any, as usual, but those for the agent's local alert channels are logged as sent (`sent_by` the agent's id) instead of sent again. The monitor's other channels, which the agent doesn't alert through, get theirs from the master as usual, late.
* **Last seen.** Every call sets `last_seen_at`. The housekeeping job `mark_agents_offline` takes an online agent `offline` once it hasn't called for 3 minutes (three missed polls); the job runs every minute. Its location of each of its monitors becomes `pending` and stops counting toward the monitor's [rule](#locations); a monitor that runs only there becomes `pending` (with a `monitor_events` row, "The agent is offline."), not `down`, so a stopped agent sends no down alerts for it, and `agent_offline` is queued (see [Notifications](#notifications)), or held back for the [host check](#publicly-reachable-agents)'s answer. Its next call brings it back `online` with `agent_online`, which says how long it was offline; its locations count again, `pending` until its next results, and its monitors' statuses are derived again.
* **Live.** Going offline and coming back send `NOTIFY agent_state` with `{"agent_id", "name", "from", "to", "at"}`, which [live updates](#live-updates) pass on. Enrolling sends it too (from `pending` or `offline`), without an alert.

### Running an agent

`statusly agent` (`backend/internal/agent`) is the agent: the same binary and image as the backend, without Postgres. It imports no database code; a test on the import graph keeps it that way.

| Command | What it does |
| -- | -- |
| `statusly agent enroll --master <url> --token <token>` | Trades a one-time enrollment token for the agent's credential and stores it in the state directory, replacing any from before. It checks that the directory is writable first, so the token isn't used up on a credential that couldn't be kept. A plain `http` master URL other than localhost gets a warning: the credential and the monitors' secrets would travel unencrypted. |
| `statusly agent set-master <url>` | Points the agent at its master's new address by hand, for when the old master was switched off before the agent [followed the move](#agents-follow-the-move). The new master must prove it is the same instance, as when the agent follows by itself, and take the agent's credential. Restart `agent run` afterwards. |
| `statusly agent run` | Runs the agent until SIGTERM or SIGINT (below). Exits 1 when the master refuses its credential (`401`: revoked, or enrolled again elsewhere), so a restart picks up a credential enrolled meanwhile. |
| `statusly agent healthcheck` | Exits 0 while `agent run` is alive, else 1: it reads the heartbeat file, which the run loop writes every 15 seconds, and fails when it is more than a minute old. It says nothing about the master. The agent never listens on a port, so the Docker health check uses this. |

The state directory is `STATUSLY_AGENT_STATE_DIR` (default `/var/lib/statusly-agent`, created with mode `0700`). It holds `credential.json` (the master's URL, the agent's id and name, the credential, and the instance id and public key the agent checks a move with; mode `0600`), `buffer.db` (mode `0600`; with local alerts on, it holds their channels sealed, see [Local alerts](#local-alerts)) and `heartbeat`. Only one `agent run` can use a state directory at a time.

* **Config.** The agent long-polls `GET /api/agent/v1/config?wait=60s` with the revision it has. Each new config is kept in the buffer, so an agent restarted while the master is down checks from the last config it got.
* **Checks.** Each monitor runs on its own schedule: once at start (or when its settings change), then every `interval_seconds` from the start of the previous check, under its `timeout_seconds`, with the same checkers as the master (`http`, `tcp`, `ping`, `dns`; push monitors only run on the master), and `docker` and `server`, which only agents run (see [Docker monitors](#docker-monitors) and [Server monitors](#server-monitors)). A type the agent doesn't know (the master is newer) is checked as `down`, "this agent can't check … monitors; update the agent". Each result goes through the shared state machine (`backend/internal/check/state`), and a change of state is logged. A check cut off by shutdown or a config change is dropped.
* **Buffer.** Every result goes into `buffer.db` (bbolt, pure Go, so the binary builds with `CGO_ENABLED=0`) before it is sent, and stays there until the master acks it. Results leave oldest first in batches of up to 500, and of at most 512 KiB of results, so a backlog of server samples stays under the master's 1 MiB body limit. A batch keeps its `seq` and its results until it is acked, across restarts too, so a batch whose answer got lost is sent again unchanged and stored once. When the master answers an `acked_seq` above the batch sent (the buffer is newer than the credential), the master stored nothing of it, and the same results go out again after that number.
* **Limits.** While the master is unreachable the buffer keeps at most `STATUSLY_AGENT_BUFFER_DAYS` days (default 7) and `STATUSLY_AGENT_BUFFER_MB` MB (default 200, counting the results themselves; the file is somewhat larger) of results. Past either, the oldest results are dropped, with a warning at most once a minute. A batch the master refuses (`4xx` other than `401`, `408` and `429`) is dropped with an error, so it can't hold up the results after it.
* **Backoff.** While the master doesn't answer, the poller and the sender each retry after 1 second, doubling up to 1 minute, half of each wait random, so the backlog starts going out at most a minute after the master is back. Each logs a warning at its first failure (`"call": "config"` or `"results"`) and that the master answers again at its first success, and the tries in between only at `debug`.
* **Logs.** JSON on stderr, at `LOG_LEVEL` (default `info`); each check is logged at `debug`.

Settings (environment):

| Variable | Default | What it does |
| -- | -- | -- |
| `STATUSLY_AGENT_TOKEN` | | An enrollment token for `agent run`: with `STATUSLY_MASTER_URL`, it enrolls first when it has no credential or the master refuses it. The [Helm chart](docs/kubernetes.md#agents) uses it |
| `STATUSLY_AGENT_STATE_DIR` | `/var/lib/statusly-agent` | Where the credential, buffer and heartbeat live |
| `STATUSLY_MASTER_URL` | | The master's URL for `agent enroll` when `--master` is left out. Once enrolled, the URL in `credential.json` wins, since the agent may have followed a move; `agent run` logs a warning when the two differ |
| `STATUSLY_AGENT_BUFFER_DAYS` | `7` | The oldest results kept while the master is unreachable, in days |
| `STATUSLY_AGENT_BUFFER_MB` | `200` | The most results kept while the master is unreachable, in MB |
| `STATUSLY_AGENT_MASTER_GRACE` | `2m` | How long the master may be unreachable before the agent sends its alerts itself, with [local alerts](#local-alerts) on. A Go duration of at least `90s`: a quiet master answers a poll only after a minute |
| `DOCKER_HOST` | `unix:///var/run/docker.sock` | The Docker that [docker monitors](#docker-monitors) check: `unix:///path/to/docker.sock`, or `tcp://host:port` for a socket proxy |
| `HOST_PROC` | `/proc` | Where [server monitors](#server-monitors) read `/proc`: `/host/proc` with the host's root mounted at `/host` |
| `HOST_ROOT` | `/` | Where server monitors find the host's file systems and `/etc/os-release`: `/host` with the host's root mounted there |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |

### Installing an agent

An agent runs as a systemd service from the static binary, or in Docker from the backend image. **Add agent** on [the agents page](#the-agents-page) shows the command for each, with the token filled in. Either way the agent needs only outgoing HTTPS to the master.

**Linux service.** `scripts/install-agent.sh` (POSIX `sh`, shellchecked) installs the agent on a Linux server with systemd, amd64 or arm64 (an ARM VPS, a Raspberry Pi with a 64-bit kernel):

```sh
curl -fsSL https://github.com/DanericNetwork/Statusly/releases/latest/download/install-agent.sh \
  | sh -s -- --master https://status.example.com --token <token>
```

It runs as root, or calls `sudo` for the steps that need root, and:

1. downloads `statusly-linux-<arch>` and `SHA256SUMS` from the release, and stops, with nothing installed, unless the checksum matches;
2. installs the binary as `/usr/local/bin/statusly`;
3. creates the `statusly-agent` system user (no login shell) and its state directory `/var/lib/statusly-agent` (mode `0700`);
4. writes `/etc/systemd/system/statusly-agent.service`: `statusly agent run` as that user, restarted whenever it stops, with the rest of the system read-only to it (`ProtectSystem=strict`); and, only when it is missing, `/etc/statusly-agent.env` for the [settings](#running-an-agent), all commented out;
5. enrolls, enables and starts the service, and waits until its heartbeat shows that it runs.

| Option | What it does |
| -- | -- |
| `--master <url>`, `--token <token>` | Enroll with this token. Without them the script updates an enrolled agent, and stops on one that isn't enrolled |
| `--version <tag>` | Install this release, such as `v1.2.3`, instead of the newest |
| `--download-url <url>` | Download the binary and `SHA256SUMS` from here instead of the GitHub release, such as a mirror |
| `--docker` | Add `statusly-agent` to the `docker` group, for [docker monitors](#docker-monitors). That group is root on the server |
| `--uninstall` | Stop and remove the service and the binary; keeps the state directory and the user |
| `--purge` | With `--uninstall`, also delete the state directory (credential and result buffer), the settings file and the user |

* **Update:** the same command without `--master` and `--token`. It installs the newest release, writes the unit again and restarts the agent; the credential and the buffered results stay.
* **Uninstall:** the same command with `--uninstall --purge` instead, then revoke the agent on the agents page, so its monitors move to the master.
* **Ping monitors** need the agent's group in `net.ipv4.ping_group_range`. systemd sets it to every group (`0 2147483647`) on Debian and Ubuntu; elsewhere check `sysctl net.ipv4.ping_group_range`.
* **Logs:** `journalctl -u statusly-agent -f`; status: `systemctl status statusly-agent`.

**Docker.** `deploy/agent/compose.yml` runs the agent from the backend image (`linux/amd64` and `linux/arm64`) with `agent run`. In a directory of its own on the agent's server:

```sh
curl -fsSLo compose.yml https://github.com/DanericNetwork/Statusly/releases/latest/download/agent-compose.yml
docker compose run --rm statusly-agent agent enroll --master https://status.example.com --token <token>
docker compose up -d
```

| Mount or setting | What it is for |
| -- | -- |
| `statusly-agent:/var/lib/statusly-agent` | The state directory: credential, result buffer and heartbeat. Without it the agent has to enroll again and loses the results it hasn't sent |
| `/:/host:ro,rslave` with `HOST_PROC=/host/proc` and `HOST_ROOT=/host` | The host's root, read-only, so [server monitors](#server-monitors) measure the host and not the container. `rslave` shows the mounts below it, also ones made later |
| `net.ipv4.ping_group_range: "0 2147483647"` (`sysctls`) | Lets the agent, which runs as `nonroot`, open the unprivileged ICMP sockets of [ping monitors](#ping-monitors) |
| `docker-proxy` | The socket proxy for [docker monitors](#docker-monitors): `/var/run/docker.sock` is mounted read-only into the proxy, never into the agent, and the proxy answers only `GET` on `/containers`. It starts with `docker compose up -d`. Older versions of the compose file put it behind the profile `docker`: with one of those, start it with `docker compose --profile docker up -d` or `COMPOSE_PROFILES=docker` in a `.env` next to `compose.yml`, or download the compose file again. Without the proxy, docker monitors are down with a message that says how to start it |
| `healthcheck` | `statusly agent healthcheck`, instead of the image's own, which is serve's |

`IMAGE_TAG` in that `.env` pins a release (default `latest`) and `LOG_LEVEL` sets the log level; add other [settings](#running-an-agent) under `environment`. Update with `docker compose pull && docker compose up -d`. Uninstall with `docker compose down --volumes` (the volume holds the credential), then revoke the agent.

**Kubernetes.** The chart `statusly-agent` installs an agent with one `helm` command; see [`docs/kubernetes.md`](docs/kubernetes.md#agents).

**Release files.** `make agent-binaries VERSION=v1.2.3` builds what a release carries for agents into `dist/`: `statusly-linux-amd64` and `statusly-linux-arm64` (static, `CGO_ENABLED=0`), `install-agent.sh`, `agent-compose.yml` and `SHA256SUMS`. The release workflow attaches them, and the commands above download them from the newest release. GitHub serves them, and the image, only to signed-in users while the repository is private: then point `--download-url` at a copy of `dist/`, and `docker login ghcr.io` with a `read:packages` token.

### The built-in agent

Server and docker monitors check the server they run on, so they always run from an agent. The production stack brings one for the master's own server: the `agent` service, with its own socket proxy `agent-docker-proxy`. Nothing needs installing; `git pull && docker compose up -d` starts it on an existing server too.

The master makes it and enrolls it itself (`backend/internal/agents/builtin.go`, `backend/internal/agent/builtin.go`). The agent's state directory is the `builtin_agent` volume, which the backend mounts too, at `STATUSLY_BUILTIN_AGENT_DIR`. Every 10 seconds the backend checks that the credential there is the built-in agent's; when it isn't, it leaves a one-time enrollment token next to it (`enroll-token`), and the agent (`agent run` with `STATUSLY_AGENT_BUILTIN=true`) enrolls with it, at `http://backend:8080` over the `agent` network, so its traffic never leaves the server. Once the master refuses its credential, the agent waits for a new token, healthy. It reports the host's name (from `/etc/hostname`), not the container's.

* **After setup.** The master makes the agent only once setup is finished, so a [restore](#restore) in the setup wizard still finds an empty database. After a restore or [direct transfer](#direct-transfer), the restored built-in agent's credential is the old server's, so the agent on the new server enrolls in its place within seconds, with its monitors.
* **On the agents page** it is named `Master server` (with a number if that name is taken; it can be renamed) and marked **Built-in**. It has no enrollment tokens and no [local alerts](#local-alerts): it goes down with the master. On the [servers page](#servers), **Monitor this server** adds its server monitor with the default thresholds.
* **Revoking sticks.** Revoking it moves its monitors to the master as for any agent, and the master doesn't make it again (the `builtin_agent_removed` table, which an export carries) until an admin presses **Add it back** on the agents page. The container stays running, idle. To stop it too: `docker compose stop agent agent-docker-proxy`.
* **Moves.** It belongs to its server, not the instance: when the old server [tells agents the new address](#agents-follow-the-move), it isn't told, and gets `503` with `"code": "moving"`. The new server's own built-in agent takes over.

### Local alerts

An agent can send alerts itself while it can't reach the master, for example during a server outage, so its monitors still alert, and the master's outage does too. It is off by default and turned on per agent, because it **copies channel secrets to the agent's server**: webhook URLs and signing secrets, bot tokens, and for email channels the SMTP password, for web push channels the site's VAPID private key and the devices of the channel's users. Turn it on only for agents on servers you trust as much as the master.

* **Turning it on.** An admin sets `allow_local_alerts` and picks `local_alert_channel_ids` (`PATCH /api/admin/agents/{id}`, or **Local alerts** on the [agents page](#the-agents-page)). Both are needed; a channel that is turned off is left out.
* **What the agent gets.** Its config's `local_alerts` is `{"agent", "site", "channels", "smtp", "webpush"}`: `agent` is `{"id", "name"}` (the name as it is now), `site` `{"name", "language", "public_url", "time_zone"}` to render messages as the master does, and each channel `{"id", "name", "type", "config", "monitor_ids"}` with its secrets in the clear and which of the agent's monitors link to it (a webpush channel adds `subscriptions`, its devices as they are now). `smtp` (`{"host", "port", "username", "password", "from", "security"}`) comes only when an email channel is picked, `webpush` (`{"private_key", "subject"}`) only with a webpush channel. Otherwise `local_alerts` is `null`.
* **Over TLS only.** The master sends `local_alerts` only when the call came over TLS: to the backend directly, or through Caddy, which says so in `X-Forwarded-Proto` (also behind a Cloudflare tunnel). A call to `localhost` counts too. Over plain `http` to any other host `local_alerts` is `null` and `local_alerts_withheld` says why; the agent logs it as a warning.
* **Kept encrypted.** The agent keeps `local_alerts` in `buffer.db`, sealed with AES-256-GCM under a key derived with HKDF-SHA256 from its credential, so the buffer alone (a backup, say) doesn't give the secrets away. A config without them replaces the sealed copy, so turning local alerts off removes the secrets from the agent at its next sync, at once when it is connected. Enrolling again makes a new credential, which can't open the old copy; the next config brings them back.
* **When the master is unreachable.** After `STATUSLY_AGENT_MASTER_GRACE` (default 2 minutes) without a successful call, the agent sends `master_unreachable` to every local alert channel. From then on it sends the `monitor_down` and `monitor_up` alerts of its own monitors itself, as the master would (down from up or pending with the reason, up after down with the downtime), each to the local alert channels the monitor links to, and marks the result `notified_locally`. It knows only its own location's state, so the alert of a monitor that also runs from elsewhere says so: "API is down, seen from agent-ams only: timeout". A change it made during the grace period, whose result the master doesn't have yet, is sent then too. When a call succeeds again it sends `master_reachable`, and the master sends the alerts again.
* **No duplicates.** The master records a `notified_locally` result as usual but logs its alert to the agent's local alert channels as sent by the agent (see [Syncing](#syncing)), so each alert goes out once. While the master answers, the agent sends nothing itself.
* **Maintenance.** The config carries every enabled [maintenance window](#maintenance-windows) in effect or still to come that covers the agent's monitors, as `{"id", "title", "recurrence", "starts_at", "duration_minutes", "weekdays", "day_of_month", "time_zone", "ended_occurrence", "monitor_ids"}`. The agent works out when each is in effect with the same code as the master (`internal/maintenance/schedule`); a monitor in one sends no alerts and stays `pending`, so it starts over when the window ends.
* **Sending.** Each channel's alerts go out in order, each tried up to 10 times, from 15 seconds apart doubling up to 5 minutes (longer when the receiver asks, as with a rate limit). The agent has the same channel types as the master. These alerts wait in memory only: those still unsent when the agent stops are lost, and an agent restarted during an outage sends `master_unreachable` again.

### Publicly reachable agents

An agent stopping says nothing about its server: the server may be down, or only the agent process or its outbound network stopped. For an agent marked **publicly reachable**, Statusly checks the host from outside to tell the two apart. The agent still opens no listening port: the check targets the host itself or a service on it (SSH, a website), never the agent.

* **Settings.** `host_check` is `{"method", "address", "port", "url", "expected_status", "locations"}`: `ping` or `tcp` (with `port`) on `address` (a hostname or IP), or `http` on `url`, which must answer `expected_status` (default `200`). `locations` are the places it runs from, `master` by default, plus other agents (never the agent itself). Problems answer `422` under `host_check.<field>`. In answers it also has `monitor_id`, `status` and `status_since`.
* **A monitor of its own.** Turning it on creates a linked monitor ("Host of <agent>") with the [ping](#ping-monitors), [TCP](#tcp-monitors) or [HTTP](#https-monitors) checker, every 5 minutes with 2 retries, rule `all`: the host is down only when every location that counts finds it down, so trouble with the master's own network doesn't blame the host. It runs all the time, so the host has uptime history. `monitors.host_of_agent` links it; the agent's settings own it, so the monitor routes answer `409` with `"code": "host_monitor"` to edits, pauses and deletes. It links no channels and queues no alerts of its own: its answer is part of the agent's alerts. Renaming the agent renames it; turning the check off or revoking the agent deletes it.
* **When the agent goes offline.** `mark_agents_offline` holds the offline alert back (`agents.host_probe` is `pending`), and right after it the housekeeping job `probe_agent_hosts` has the master check the host at once, up to retries + 1 tries a few seconds apart, each recorded as a check of the master location. Any location that reached the host since the agent's last call (the master's probe, or another agent's check) makes it **reachable**; the master's probe failing every try makes it **unreachable**. A check that doesn't run from the master waits until every location that counts has checked, or one interval and 2 minutes, then answers from what it has (`unknown` with nothing at all). The answer sends one alert, `agent_offline_host_reachable` ("Agent X is offline, but its host is still reachable. The agent process or its outbound network failed.") or `agent_offline_host_unreachable` ("Agent X is offline and its host is unreachable: connection refused. The server is probably down."), or the plain `agent_offline` for `unknown`, to the channels the agent's alerts go to.
* **When it comes back,** `agent_online` says how long it was offline and what the check saw ("It was offline for 12 minutes. Its host stayed reachable."). An agent that comes back before the answer gets the plain `agent_offline` first, then `agent_online`.
* **History.** Every status change and every answer is a row in `agent_events`, shown by `GET /api/agents/{id}/events` and the agents page.
* **Without the setting** nothing changes: the offline alert is the plain `agent_offline`, sent at once.

### The agents page

`/admin/agents` in the web app (`app/(app)/admin/agents/`) lists every agent with its status, when it was last seen, its version and host (hostname, OS and architecture). A pending agent shows until when its token is valid, or that it expired; an agent with local alerts on shows a **Local alerts** badge, so it is clear which agents hold channel secrets. **Add agent** asks for a name, then shows the token once with the commands to copy: the install script's for a Linux service (the default), the compose commands for Docker and the Helm command for Kubernetes (see [Installing an agent](#installing-an-agent)). Each row's menu makes a new enrollment token, renames the agent, sets its local alerts, sets whether it is publicly reachable, shows its history, or revokes it after asking (its monitors move to this server). **Publicly reachable** opens a dialog with a switch, the check (ping, TCP port or HTTP URL; the address starts as the one the agent last called from) and the places to check from (this server and other enrolled agents). An agent with the check shows a **Host reachable**, **Host unreachable** or **Checking host** badge next to its status, which follows the check's `monitor_state` events; the [server pages](#servers) show it too, next to an offline agent's status. **History** lists the agent's events with the check's message. **Local alerts** opens a dialog with a warning that the channels' secrets are copied to the agent's server, a switch, and the channels to pick from (a channel that is off is marked so); it can't be turned on without a channel. The status follows `agent_state` events live, and the list is read again on every reconnect of the event stream. The sidebar links to it for admins only.

## Export

An export is one file (`.statusly`) that holds a complete Statusly master, so it can be [restored](#restore) on another server without setting anything up again. The code lives in `backend/internal/transfer`.

Admins download one at `/admin/transfer`: enter a passphrase twice (at least 12 characters), choose whether to include history, and press **Download export**. On the server, the CLI does the same:

```sh
# The passphrase comes from STATUSLY_EXPORT_PASSPHRASE, or is asked for twice.
docker compose exec backend statusly export --out /tmp/statusly.statusly
docker compose cp backend:/tmp/statusly.statusly .
```

The file only appears once it is complete; until then it is `<file>.partial`.

* **What's in it.** Settings (also those set through the environment, except `PUBLIC_URL`, `POSTGRES_PASSWORD` and `APP_SECRET_KEY`, which each server sets for itself), users, monitors and their locations, status pages and their logos, displays, notification channels, agents (with their credential hashes, so they keep working), the instance id and the instance key (so agents follow the move, see [Agents follow the move](#agents-follow-the-move)), incidents, maintenance windows, push subscriptions and the setup state.
* **History** (check results, rollups, server metrics, monitor and agent events, the notification log) is included by default. Leave it out with `--no-history` or the checkbox for a much smaller file.
* **Never in it.** Sessions, login attempts, sign-in and reset links, the setup token, the transfer code, the mail outbox, the housekeeping state and the record of scheduled exports. Everyone signs in again on the new server.
* **Secrets.** Stored secrets (encrypted settings, channel and monitor secrets, push tokens) are decrypted into the file, so the new server can encrypt them under its own `APP_SECRET_KEY`. The whole file is encrypted, so without the passphrase it shows nothing, not even user emails. Keep the passphrase safe: nobody can open the file without it.
* **One snapshot.** Every table is read in one `REPEATABLE READ READ ONLY` transaction with `COPY … TO STDOUT`, so the export is consistent while the app keeps running, and it needs no `pg_dump`. It streams: the backend holds one 8 MiB part and scrypt's 64 MiB at a time, however big the instance is. One export runs at a time; a second gets `409` with `"code": "export_running"`.
* **The schema must be current.** An export from a database whose migrations don't match the binary is refused, and so is one whose secrets `APP_SECRET_KEY` can't open (`statusly check-db` lists them).

| Route | Who | What it does |
| -- | -- | -- |
| `POST /api/admin/transfer/export` | admin, CSRF (form field) | Streams an export file. A plain form post (`passphrase`, `history`, `csrf_token`), so the browser saves it to disk as it arrives. `422` with `fields` for a short passphrase. |

### Scheduled exports

The backend can also write a full export on a schedule, so a recent one is always at hand for a move or a full restore. In the production stack it goes to `BACKUP_DIR/exports` (mounted at `STATUSLY_EXPORT_DIR`), next to the nightly dumps, and `offsite` copies it to the bucket with them. The code lives in `backend/internal/transfer/schedule.go`.

Admins set it up in the **Scheduled exports** card at `/admin/transfer`: the schedule (`off`, `daily` or `weekly`), the time, how many files to keep, whether to include history, and the passphrase. The same settings can come from `.env` (`EXPORT_*`, see [Settings](#settings)); they are then locked in the card.

* **Files.** `statusly-<UTC time>.statusly`, readable by the backend's user only, written to a `.partial` file and renamed once complete. They are ordinary exports: [restore](#restore) one like any other. After each good export, the oldest files past `export_keep` are removed from the server; the copies in the bucket stay.
* **When.** A housekeeping job (`scheduled_export`) looks every minute. A daily export runs once a day, within a minute of `export_time` in `time_zone`. A weekly one runs at `export_time` on the first day at least six days after the last good one. When the backend was down at that time, the export runs as soon as it is back. Turning the schedule on writes the first export within a minute when today's time has passed.
* **The passphrase** is stored encrypted like other secrets and never shown again. Without it nobody can open the files: keep it in the password manager next to `.env`. The schedule can't be turned on without one.
* **Failures.** A failed export is recorded and shown in the card with the reason, and `export_failed` goes to every enabled default channel (see [Notifications](#notifications)). A daily export is tried again the next day; a weekly one also the next day, until one succeeds. An export cut off by a shutdown runs again after the restart, without an alert.
* **One at a time.** A download from the transfer page and a scheduled export never run together: the schedule waits a minute while a download runs, and a download gets `409` while the schedule writes. During a [move](#move-mode) the schedule pauses with the rest of housekeeping.
* **Without an export directory** (`STATUSLY_EXPORT_DIR` unset, as in the dev stack), the card says so and the schedule can't be turned on.

| Route | Who | What it does |
| -- | -- | -- |
| `GET /api/admin/transfer/scheduled` | admin | `{"available", "settings", "last_run", "next_run", "files"}`: the settings as `Describe` gives them; `last_run` is `{"started_at", "finished_at", "file", "size", "error"}` or `null`; `next_run` is `null` while the schedule is off; `files` are `{"name", "size", "created_at"}`, newest first |
| `PUT /api/admin/transfer/scheduled` | admin, CSRF | `{"settings": {"key": value}}` with the `export_*` settings, `null` resets one → the same as `GET`. `422` with `fields` for an invalid value, for another setting, or for a save that would leave the schedule on without a passphrase or an export directory (nothing is saved then) |
| `GET /api/admin/transfer/scheduled/{file}` | admin | Sends one scheduled export file. `404` for any other name |

### Move mode

An export is a snapshot: whatever the old server records after it is not in the file. To move without losing anything, freeze the old server first. At `/admin/transfer`, press **Start move** and confirm, then download the final export and restore it on the new server. The code lives in `backend/internal/move`; the state is `instance.moving_since`.

While the server moves:

* **No writes.** Every write to `/api/*` answers `503` with `"code": "moving"` and `Retry-After: 60`. Reads keep working, so the web app and the public status pages stay up, read-only. Still allowed: signing in and out, the setup routes (which only answer before setup is done), `/api/admin/transfer/*`, so the final export and **Cancel move** work, and `/api/transfer/*`, so a [direct transfer](#direct-transfer) can run. The web app shows a banner on every page and makes its forms read-only.
* **Agents hold their results.** The agent API answers `503` with `"code": "moving"` to every call, the config poll included. Agents keep checking and keep their results in their local buffer, and log that the master is moving. After `master_grace` they send their alerts themselves, as with any unreachable master. Once they [follow the master](#agents-follow-the-move) to the new server, or the move is cancelled, they upload their buffers.
* **Nothing runs in the background.** The check engine, housekeeping, maintenance windows, the mail outbox and the notification outbox claim no work. Work already running finishes.
* **A gap for master monitors.** Monitors the master checks itself are not checked during the move, and push monitors can't take pushes. Agent monitors have no gap. Run important monitors from an agent too.
* **The export is final.** An export taken in move mode has `"final": true` in its manifest; the restore summary shows it.

**Cancel move** ends it: writes come back, the workers are woken at once and the checks resume, and agents upload what they kept to this server. Every backend follows a start or cancel through `NOTIFY move_changed`, and re-reads the state every minute in case it missed one. A restored server never starts in move mode: the move state stays with each server. It does take over the instance id the export names, so it is the same instance.

| Route | Who | What it does |
| -- | -- | -- |
| `GET /api/move` | signed in | `{"moving", "since", "moved_to", "announced_at"}`. `moved_to` is the new server's URL once a [direct transfer](#direct-transfer) finished or an admin announced it; the banner then says where the server went. `announced_at` is when agents started being told to follow it. |
| `POST /api/admin/transfer/move` | admin, CSRF | Starts the move. `409` with `"code": "already_moving"` when it already started. |
| `DELETE /api/admin/transfer/move` | admin, CSRF | Cancels the move. `409` with `"code": "not_moving"` when there is none. |
| `POST /api/admin/transfer/announce` | admin, CSRF | `{"url"}`: checks that the server there is this instance, then tells agents to follow it (below). `422` with `"code"` `"url"` (not an `http(s)` URL with a host), `"same_url"` (this server's own `PUBLIC_URL`) or `"identity"` (the server didn't prove it is this instance); `409` `"not_moving"`. |

### Agents follow the move

After a move to a new domain, every agent switches to the new master by itself, without enrolling again: the new master has the agents' credential hashes from the export. A move that keeps the domain (only the DNS changes) needs none of this: agents simply reconnect.

* **The instance identity.** Every master has an Ed25519 key pair, generated on first start and stored as the secret setting `instance_key` (`backend/internal/identity`), and an instance id (the `instance` table). An export carries both, and a restore takes them over, so the restored server is the same instance with the same key. Agents get the id and public key when they enroll and keep them in `credential.json`; an agent enrolled before the key existed fetches them with `GET /api/agent/v1/identity` on its next poll, over its own authenticated connection.
* **Announce the new URL.** Once the export is restored on the new server, go to `/admin/transfer` on the old one, still in move mode, and enter the new server's URL under **Tell agents the new address** (a direct transfer fills it in). The old server asks the new one to sign a random challenge (`POST /api/instance/challenge`, no credential needed) and checks the id, the public key and the signature. Only then does it tell agents.
* **Agents are told.** From then on the old master answers every agent call with `503`, `"code": "moved"` and `"moved_to": {"instance_id", "url", "issued_at", "signature"}`, signed with the instance key. An agent older than this keeps its results and tries again, as during the move, so update agents before a move to a new domain.
* **Agents check before they follow.** An agent follows only a `moved_to` signed with the key it kept; one with a bad signature is ignored and logged. It then sends the new master a random challenge of its own, checks the answer the same way, and checks that the new master takes its credential (`GET /api/agent/v1/me`). Then it stores the new URL in `credential.json` (with `followed_from` and `followed_at`), which wins over `STATUSLY_MASTER_URL` from then on, and uploads the results it kept during the move to the new master, none missing and none twice. A follow that can't finish (the new server is down, say) is tried again on the next poll.
* **Who followed.** The agents page of the old server marks each agent the old server told (`moved_told_at`); the agents page of the new server shows, for 30 days after the restore, which agents reconnected since (`reconnected`). Cancelling the move clears what the old server told.
* **Keep the old server running for a few days**, in move mode, so agents that were offline during the move still learn the new address when they come back. An agent that never reached the old master before it was switched off can't follow by itself: point it at the new master with `statusly agent set-master <url>`, which makes the same challenge check.

### Restore

Install Statusly on the new server as usual, with its own `.env`, and give it the export file: the new server then runs exactly like the old one. Everyone signs in with their old account.

* **In the setup wizard.** Open `/setup`, enter the setup token and press **Restore from an export**. Upload the file (with a progress bar), enter its passphrase, check the summary (where it came from, when it was made, its size, whether history is in it, whether it is the final export of a move) and press **Restore**. The page shows each step and ends on the sign-in page. The upload goes to the `transfer` volume, never to memory, and is deleted once it is restored.
* **On the command line.** For a file too big to upload, such as behind Cloudflare, which takes at most 100 MB per request:

  ```sh
  # The passphrase comes from STATUSLY_EXPORT_PASSPHRASE, or is asked for once.
  docker compose cp statusly.statusly backend:/var/lib/statusly/transfer/
  docker compose exec backend statusly import /var/lib/statusly/transfer/statusly.statusly
  ```

  Remove the file from the volume afterwards. `statusly import` also runs on a database `serve` never started on.

What a restore does, in order:

1. **Checks the whole file** before it writes anything: the passphrase, the SHA-256 and size of every entry against the manifest, and the format. A wrong passphrase or a damaged file fails here.
2. **Refuses a database that has data**: a row in any exported table besides the settings and the setup state, or a finished setup. A fresh install has its own web push key and setup token; the restore replaces them.
3. **Migrates the empty database to the export's schema version**, down or up, so the data loads into the schema it came from.
4. **Loads every table in one transaction** with `COPY … FROM STDIN`, in the order of `tables.go`, and moves every sequence past the rows it loaded.
5. **Encrypts every secret under this server's `APP_SECRET_KEY`**, from `secrets.json`. The settings the old server set through its environment are stored as this server's own. `public_url` is dropped: it comes from this server's `PUBLIC_URL`.
6. **Migrates to the newest schema.** An export from an older Statusly is the normal upgrade path: the migrations bring its data up to date.
7. **Runs the `check-db` checks**, then **marks setup finished** and wakes the running backends, so their settings, checks and maintenance windows pick up the restored data without a restart.

* **A failure leaves the database empty.** Steps 4 and 5 are one transaction, so a failure there writes nothing. A failure after them empties every exported table again and puts back the install's own settings and setup token, so the restore can be retried.
* **This server's `.env` wins.** Settings it sets stay locked, as always; the restored values only apply to settings it leaves unset.
* **A newer export is refused.** An export from a newer schema or file format than this binary fails with "update this server to vX.Y first".
* **Kept by this server.** Its own instance id, its key check and its setup token until the restore finishes.

| Route | Who | What it does |
| -- | -- | -- |
| `POST /api/setup/import/upload` | setup token | Stores the request body (the file) in `STATUSLY_TRANSFER_DIR`, replacing an earlier upload. `409` with `"code": "not_empty"` when the database has data, `"restore_running"` while a check or restore runs. |
| `POST /api/setup/import/check` | setup token | Starts checking the upload with `{"passphrase"}`. `202`; poll the status. |
| `POST /api/setup/import/start` | setup token | Starts the restore of the checked upload. `202`; poll the status. `409` with `"code": "not_checked"` before a check passed. |
| `GET /api/setup/import/status` | setup token | `{"state", "size", "summary", "progress", "error", "code", "version"}`. `state` is `none`, `uploaded`, `checking`, `checked`, `restoring`, `done` or `failed`. A failure's `code` is `passphrase_wrong`, `file_damaged`, `export_too_new` (with the `version` to update to), `not_empty`, `restore_running` or `restore_failed`. It keeps answering to the token the file came with once the restore finished setup. |
| `DELETE /api/setup/import` | setup token | Deletes the upload. |

Like the rest of the wizard, these answer `404` once setup is finished. An upload left behind by a restart is deleted when `serve` starts.

### Direct transfer

Move without handling a file: the new server pulls everything straight from the old one with a one-time transfer code. The new server connects out to the old one, as agents do, so only the old one needs to be reachable. The code lives in `backend/internal/transfer` (`send.go` on the old server, `pull.go` on the new one).

1. **On the old server**, at `/admin/transfer`, press **Create transfer code**. The code holds the old server's `PUBLIC_URL` and a random secret, works once and for one hour, and is shown only this once. Creating it freezes nothing yet. A new code replaces the old one.
2. **On the new server**, install Statusly as usual, open `/setup`, enter the setup token and press **Transfer from another Statusly server**. Paste the code and press **Connect**: the new server checks that it can reach the old one and shows its name, address, version and database size. Nothing changes on the old server yet.
3. **Press Start transfer.** The old server enters [move mode](#move-mode) and streams a final export with history over HTTPS; the new server receives it into the `transfer` volume, checks it and [restores](#restore) it. Both pages show the progress: the old one the bytes sent, the new one the bytes received and then each restore step.
4. **On success** the new server tells the old one, which shows **Moved to &lt;new URL&gt;** on its transfer page and in its banner and stays in move mode, so the agent hand-over can start: confirm the URL under **Tell agents the new address** (see [Agents follow the move](#agents-follow-the-move)). Switch the old server off a few days later, once the agents page of the new one shows every agent reconnected.

* **Encrypted twice.** The stream is the export file format, encrypted with the code's secret as its passphrase, on top of HTTPS. The secret is also the bearer token of the old server's `/api/transfer` routes; only its SHA-256 is stored.
* **HTTPS only.** A code with a plain `http://` address is refused, unless both servers run on localhost (two dev stacks). The new server never follows a redirect, so the secret only goes to the address in the code.
* **Wrong codes lock the routes.** A wrong, used or expired code is refused, and five in a row lock the old server's transfer routes for 15 minutes, even for the right code (`429` with `Retry-After`). The count is in the database, so it holds across backends.
* **A failure leaves the old server working.** When the restore fails, the new server's database is empty again and it tells the old server, which leaves move mode at once. When the stream just stops (the connection broke, the new server is gone), the old server leaves move mode by itself 15 minutes after the last byte; after a complete stream, it waits an hour for the new server's report. **Cancel transfer** (or **Cancel move**) on the old server ends it sooner and stops a stream that still runs. Then create a new code, and the new server tries again. A timeout only ends the move the transfer started: a move an admin started by hand stays.
* **When the old server didn't hear of the success** (it could not be reached for the report), the new server says so: the old server would leave move mode after an hour, so switch it off or keep it in move mode.

| Route | Who | What it does |
| -- | -- | -- |
| `GET /api/admin/transfer/code` | admin | `{"state", "created_at", "expires_at", "started_at", "sent_at", "deadline", "sent_bytes", "new_url", "error"}`. `state` is `none`, `ready`, `expired`, `sending`, `waiting` (sent, the new server restores), `done` or `failed`. `deadline` is when move mode ends by itself unless the new server reports success. |
| `POST /api/admin/transfer/code` | admin, CSRF | Makes a new code; the answer holds it in `code`, this once. `409` with `"code": "transfer_running"` while a transfer runs, `"no_public_url"` without a public URL. |
| `DELETE /api/admin/transfer/code` | admin, CSRF | Discards the code, or cancels the transfer under way: it fails, and the move it started ends at once. |
| `GET /api/transfer` | transfer code (bearer) | What the old server is: `{"name", "url", "version", "schema_version", "instance_id", "database_bytes"}`. Doesn't spend the code. |
| `GET /api/transfer/stream` | transfer code (bearer) | Spends the code, enters move mode and streams the export. |
| `POST /api/transfer/report` | transfer code (bearer) | `{"ok", "new_url", "error"}` from the new server after the restore. |
| `POST /api/setup/transfer/connect` | setup token | `{"code", "new_url"}`: reads the code and asks the old server what it is. Answers with the restore status, `state` `connected` and the old server in `source`. A refusal has `code` `code_invalid`, `code_wrong`, `code_expired`, `code_used`, `transfer_locked`, `insecure_url`, `unreachable`, `export_too_new` or `not_empty`. |
| `POST /api/setup/transfer/start` | setup token | Starts the transfer. `202`; poll `GET /api/setup/import/status`, whose `state` goes `receiving` (with `received` bytes), `checking`, `restoring`, then `done` (with `report_failed` when the old server didn't hear of it) or `failed` (`transfer_broken` when the connection broke). `DELETE /api/setup/import` clears a failed transfer. |

The old server's transfer routes pass the Caddy proxy uncompressed. In the dev stack, a transfer code names `localhost`, which inside the backend's container is the container itself: `STATUSLY_TRANSFER_LOCALHOST=host.docker.internal` makes the backend dial the host instead, both for the transfer and for the identity check of **Tell agents the new address**. To try a transfer between two dev stacks, run the second one with its own `HTTP_PORT` and `PUBLIC_URL=http://localhost:<HTTP_PORT>`.

### The file format

An age file ([age-encryption.org](https://age-encryption.org), passphrase recipient, scrypt work factor 16) around a tar archive with, in order:

| Entry | What it holds |
| -- | -- |
| `data/<table>/000001.csv`, … | One table, as `COPY (SELECT <columns> FROM <table>) TO STDOUT WITH (FORMAT csv, HEADER true)` writes it, in UTC and ISO dates, split into parts of at most 8 MiB. Join the parts in order to get the table back. |
| `settings_env.json` | Settings set through the environment, by key, as JSON values. |
| `secrets.json` | Every stored secret, decrypted: `settings` by key, `monitors` (push token and config secrets by path) and `notification_channels` (config secrets by path), by id. |
| `manifest.json` | Format and version, app version, schema version, instance id, creation time, the source's `public_url`, whether history is included, whether it is final (taken in [move mode](#move-mode)), every table with its columns, row count and parts, and the SHA-256 and size of every entry before it. It comes last because it holds their hashes. |

Every table in the schema is listed in `backend/internal/transfer/tables.go`, either as exported (in restore order) or as excluded with a reason. A migration that adds a table must add it there: `TestEveryTableIsListed` fails otherwise, and an export refuses to run on a database with an unlisted table. Each instance has an id (the `instance` table, made by its migration), which the manifest names; a restored server keeps its own.

## Config file

The config file is readable JSON with the monitors, status pages, notification channels and maintenance windows, for templates, test setups or keeping the config in git. It holds no secrets and no history; for a full copy of an instance, use an [export](#export). The code lives in `backend/internal/configdoc`, and `docs/statusly.config.v1.schema.json` is a JSON Schema for it: put `"$schema": "<path to the schema>"` at the top of a file and an editor autocompletes and checks it (Statusly ignores the key).

Admins download it and import one on `/admin/transfer`. An import shows a preview first: what it creates, updates, leaves unchanged or skips, which secrets still need values, and what it leaves out. Nothing changes until **Import** is pressed. On the server, the CLI does the same:

```sh
docker compose exec -T backend statusly config export > statusly-config.json
docker compose cp statusly-config.json backend:/tmp/config.json
docker compose exec backend statusly config import --dry-run /tmp/config.json
docker compose exec backend statusly config import /tmp/config.json
```

```json
{
  "format": "statusly.config/v1",
  "monitors": [
    {"ref": "api", "name": "API", "type": "http", "config": {"url": "https://api.example.com/health"},
     "master": true, "agents": ["Amsterdam"], "channels": ["ops"]}
  ],
  "status_pages": [
    {"ref": "public", "title": "Example status", "published": true,
     "groups": [{"name": "Services", "monitors": [{"monitor": "api", "display_name": "Public API"}]}]}
  ],
  "channels": [
    {"ref": "ops", "name": "Ops", "type": "webhook",
     "config": {"url": "https://hooks.example.com/ops", "secret": {"secret": true, "value": null}}}
  ],
  "maintenance_windows": [
    {"ref": "weekly-patching", "title": "Weekly patching", "recurrence": "weekly",
     "starts_at": "2026-12-14T02:00", "duration_minutes": 60, "monitors": ["api"]}
  ]
}
```

* **Refs.** Every object has a `ref`, which an import matches on. A status page's ref is its slug. For the others it is the slug of the name (a window's title): lower case, accents dropped, other characters a dash, with `-2`, `-3`, … when names repeat, in the order the objects were made. A file's refs must follow that rule, so that importing it again finds what it made; renaming an object in the file gives it a new ref, so the import adds it as a new object. Objects refer to each other by ref, and to agents by name (case ignored); `"master": true` means this server.
* **Defaults.** A field left out takes the value a new object gets in the editor; an export writes every field. A monitor without `master` runs on this server unless it names agents. A monitor without `channels` gets the default channels when it is new and keeps its links when it is matched; a page without `groups` keeps its layout.
* **Secrets.** A secret setting is exported as `{"secret": true, "value": null}`. On import, a value there (or a plain string in its place) is stored encrypted. Without one, a matched object keeps its stored secret and a new one has none, and the preview lists it under the secrets that still need values. A channel that can't work without its secret, such as a Discord webhook URL, is skipped. Push monitors get a new push URL.
* **Older files.** A status page's `footer_text`, from files written before `footer_html`, is read as `footer_html` (escaped, as the migration did) when that is left out. An export never writes it.
* **Not in it.** Monitors that check an agent's host (the agent's settings own them), status page logos and favicons, agents, incidents, users, settings and all history. An import deletes nothing.
* **One transaction.** An import writes through the same code as the editors, so it validates and encrypts the same way, in one transaction: a refused file changes nothing. Each object is written in a savepoint; one that ends up the same as before is rolled back, so importing the same file twice changes nothing the second time, not even `updated_at`. The preview is the same import, rolled back.
* **References that don't resolve.** An agent, channel or monitor that the file names but that doesn't exist (in the file or the instance) is left out, with a warning in the preview, never silently.
* **Problems.** A file that can't be imported answers `422` with `"code": "invalid_config"` and the JSON path of each problem in `fields`, such as `"$.monitors[2].interval_seconds": "Use an interval of at least 20 seconds."`, and the warnings found before them.

| Route | Who | What it does |
| -- | -- | -- |
| `GET /api/admin/config/export` | admin | Downloads the config file (`statusly-config-<date>.json`). |
| `POST /api/admin/config/import/preview` | admin, CSRF | Takes a config file as the body (at most 8 MiB) and answers what importing it would do: `items` (each with `kind`, `ref`, `name`, `action` `create`/`update`/`unchanged`/`skip` and its JSON path `at`), `counts`, `secrets` and `warnings`. Changes nothing. `422` for a file with problems. |
| `POST /api/admin/config/import` | admin, CSRF | Imports a config file and answers the same report, with `"applied": true`. `422` for a file with problems. |

## Import from Uptime Kuma

Switching from Uptime Kuma takes a few minutes: admins pick its data on `/admin/transfer` under **Import from Uptime Kuma** and get matching monitors, status pages, notification channels and maintenance windows. The code lives in `backend/internal/kuma`. It converts the Kuma file into a [config file](#config-file) and imports that, so the preview, the matching by name, the single transaction and "nothing is deleted" all work the same. Importing the same file again changes nothing.

* **Files.** It reads `kuma.db` from Uptime Kuma 1.23 and 2.x (SQLite), or the JSON backup from 1.x (**Settings → Backup → Export**). The backup has no status pages or maintenance windows. `kuma.db` is in Kuma's data folder, the volume at `/app/data` in Docker. Stop Kuma before copying it: while it runs, its latest changes wait in `kuma.db-wal`, which the import doesn't read. Kuma 2.x on MariaDB isn't supported; use a JSON backup or a SQLite copy instead. Uploads go up to 2 GiB (the history makes `kuma.db` large) and are streamed to a temporary file, which is deleted afterwards.
* **Monitors.** http, keyword and json-query become HTTP monitors (a keyword check, an inverted one as "absent", and a JSON check when the query is a plain path compared with `==` or `contains`). port becomes TCP, and ping, dns and push keep their type. docker becomes a Docker monitor on the agent chosen in the import; without one, Docker monitors are skipped. Interval, retries, timeout, accepted status codes, method, headers, body, basic auth, TLS errors, redirects, paused state and notifications are kept. A tag with a value becomes `name:value`. Kuma's upside-down monitors are imported paused. Groups and the other types are skipped.
* **Push monitors** get new URLs, since Statusly makes its own tokens. The preview lists them, and the result after the import shows each new URL to put in the cron jobs.
* **Notifications.** Discord, Slack, Telegram, webhook, ntfy, Gotify and SMTP become channels of the same kind, with their secrets (stored encrypted). SMTP becomes an email channel that sends through Statusly's own mail settings; it is skipped until those are filled in. Every other type is skipped.
* **Status pages.** Slug, title, description, theme, published and search engine settings, groups in order, the footer text, and the custom CSS, copied as it is (its selectors are Kuma's: change them to the [`sl-` hooks](docs/status-page-css.md)). A slug Statusly reserves, such as `status`, becomes `status-page`.
* **Maintenance windows.** Single, weekly, monthly and daily windows, with their time zone and monitors. A window on several days of the month becomes one per day. Manual and cron windows, and windows every N days, are skipped.
* **Left out, never silently.** The preview lists each object that isn't imported, with the reason, and what was changed on the way in. An object Statusly refuses, such as a monitor with a URL it can't check, is skipped with the problem rather than refusing the whole file. History isn't imported.
* **Size.** Reading SQLite adds `modernc.org/sqlite` (pure Go, so `CGO_ENABLED=0` builds keep working), imported only by `internal/kuma`. It adds about 3.9 MB to the binary.

| Route | Who | What it does |
| -- | -- | -- |
| `POST /api/admin/kuma/import/preview[?docker_agent=<name>]` | admin, CSRF | Takes a `kuma.db` or JSON backup as the body and answers what importing it would do: the config import's report, plus `source` (`format`, `version`), `skipped`, `notes` and `push`. Changes nothing. `422` with `"code": "not_kuma"` or `"kuma_mariadb"` for a file it can't read. |
| `POST /api/admin/kuma/import[?docker_agent=<name>]` | admin, CSRF | Imports it and answers the same report, with `"applied": true` and each push monitor's new `url`. |

## Background queues

`backend/internal/queue` runs the workers for job tables such as the mail outbox and the notification outbox. A `queue.Queue[J]` supplies the table's SQL, the `queue.Worker` the loop around it: **claim** a due job (with `FOR UPDATE SKIP LOCKED` and a lease, as above), **run** it, mark it **done**, or record the failure and **back off** (`queue.Backoff(attempt, base, limit)`).

* **Waking.** Each worker holds one connection that `LISTEN`s on the queue's channel, so a job added with `NOTIFY` in its transaction runs right after the commit. An idle worker otherwise sleeps until the next job is due, at most a minute, so a missed notification costs at most that.
* **Panics** in a job, or in the queue's own SQL, are recovered and logged with their stack; a job that panicked counts as failed. The worker goes on.
* **Shutdown.** On SIGTERM a worker stops claiming. A running job gets 20 seconds to finish before its context is canceled, and its outcome is still recorded. `serve` waits for it before it closes the pool.
* **Pausing.** `Worker.PauseWhile` stops a worker claiming while a check is true; `serve` pauses every worker, the check engine, maintenance windows and housekeeping during a [move](#move-mode).

## Housekeeping

`statusly serve` runs scheduled jobs from a ticker (`backend/internal/housekeeping`) that looks for due jobs at start and every minute. Every backend runs the ticker, but a job runs once per interval across all of them: the backend takes `pg_try_advisory_lock` for the job (the others skip it rather than wait), checks the job's last start in `housekeeping_runs`, then runs it and records when it finished and any error. A panic in a job is recovered, logged and recorded like an error. On shutdown a running job sees the cancellation, and `serve` waits for it.

| Job | Every | What it does |
| -- | -- | -- |
| `prune_login_attempts` | 1 hour | Deletes login attempts older than the 15-minute throttle window |
| `prune_auth_tokens` | 1 hour | Deletes expired sign-in and reset links |
| `build_rollups` | 5 minutes | Sums up recent check results and server metrics into hourly and daily rollups (see [Uptime stats](#uptime-stats)) |
| `prune_check_results` | 1 hour | Deletes check results and server metrics older than `retention_raw_days` once they are rolled up |
| `prune_check_rollups` | 1 hour | Deletes check and server metric rollups older than `retention_rollup_days` |
| `prune_notifications` | 1 hour | Deletes sent and given-up notifications older than `retention_raw_days` |
| `mark_agents_offline` | every tick (1 minute) | Takes agents that haven't called for 3 minutes offline (see [Syncing](#syncing)) |
| `probe_agent_hosts` | every tick (1 minute) | Checks the hosts of agents that just went offline from outside and sends their offline alert (see [Publicly reachable agents](#publicly-reachable-agents)) |
| `scheduled_export` | every tick (1 minute) | Writes a scheduled export when one is due (see [Scheduled exports](#scheduled-exports)). It has a runner of its own, so a long export doesn't hold up the jobs above |

A new job is a `housekeeping.Job{Name, Every, Run}` added in `serve` (`backend/cmd/statusly/main.go`).
