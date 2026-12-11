# Statusly

Statusly runs on one server with docker compose: a Go backend, a Next.js web app, Caddy in front and Postgres for all data.

> [!NOTE]
> Statusly is being built. Sections marked _TODO_ are filled in by the tickets that add those parts.

## Layout

```text
apps/web/              Next.js web app (App Router, TypeScript, Tailwind, shadcn/ui)
  app/                 routes, root layout and the PWA manifest
  components/          app components; components/ui/ comes from the shadcn CLI
  i18n/                languages (config.ts) and the per-request language (request.ts)
  lib/                 api.ts (fetch helper) and utils
  messages/            UI copy in nl.json, en.json and de.json
  test/                vitest setup and render helper
  public/icons/        app icons
  PRODUCT.md           who Statusly is for and what copy may claim
backend/               Go module github.com/DanericNetwork/statusly/backend
  cmd/statusly/        the one binary: serve, migrate, healthcheck
  internal/server/     HTTP server, health probes, request log
  internal/database/   Postgres pool and migration runner
  internal/store/      generated queries (sqlc); SQL in internal/store/queries/
  internal/dbtest/     a fresh database per test
  migrations/          goose migrations, embedded in the binary
  sqlc.yaml            sqlc settings
scripts/               server bootstrap, backups, restore drill
docs/                  deploy guide
.github/workflows/     CI checks and image releases
Makefile               backend tasks, dev stack, checks and images
.env.example           every setting, with the 3 required ones on top
```

## Requirements

* Node 24 (see `.nvmrc`) and pnpm 10 (pinned in `package.json`; run `corepack enable` to use it).
* Go 1.26 or newer.
* PostgreSQL 16, for the backend and for the database tests.
* [golangci-lint](https://golangci-lint.run) v2, for `make lint` and `make fmt`.
* Docker with the compose plugin, for the dev stack.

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
| Apply migrations | `make migrate` |
| Start the dev stack | `make dev` |
| Stop the dev stack | `make dev-down` |
| Follow the dev stack logs | `make dev-logs` |
| Reset the dev stack and its data | `make dev-reset` |
| Build the production images | `make images` |
| Run what CI runs | `make check` |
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
* **Root layout.** It mounts the theme provider (light, dark or system), the tooltip provider, the next-intl provider and the sonner `Toaster`. Show toasts with `toast()` from `sonner`. The app renders inside `Suspense`, because every page reads the language cookie.
* **Cookies.** Only strictly necessary ones: the language cookie `NEXT_LOCALE`. The theme lives in `localStorage`, so no cookie banner is needed.
* **Backend calls.** `request<T>(method, url, headers?, body?)` in `lib/api.ts` sends and reads JSON at the same origin and throws an `ApiError` with the backend's `error` message, the status and the body.
* **Tests.** They sit next to the code as `*.test.ts(x)`. `renderWithProviders()` from `@/test/render` renders inside the same providers as the root layout and returns a `user` from `user-event`.
* **Build.** `output: "standalone"` with `outputFileTracingRoot` at the repo root, because pnpm keeps `node_modules` there. The server is `.next/standalone/apps/web/server.js`; copy `.next/static` and `public` next to it.
* **PWA.** `app/manifest.ts` and the icons in `public/icons/` make the app installable. The icon source is `app/icon.svg`, also the favicon.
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

_TODO._

## Production images

_TODO._

## Server

_TODO._

## Production stack

_TODO._ Copy `.env.example` to `.env` and set the three required values: `POSTGRES_PASSWORD`, `APP_SECRET_KEY` (`openssl rand -base64 32`) and `PUBLIC_URL`.

## Deploys

_TODO._

## Backups

_TODO._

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

Write SQL in `backend/internal/store/queries/<area>.sql`, then run `make sqlc` and commit the generated code in `backend/internal/store/`. sqlc reads the schema from the migrations. `make sqlc` runs a pinned sqlc version through `go run`, so nothing needs installing, and `make sqlc && git diff --exit-code` stays clean. Types: `timestamptz` becomes `time.Time` (`*time.Time` when nullable), `inet` becomes `netip.Addr`, and other nullable columns become pointers.

### Database tests

`dbtest.EmptyDB(t)` creates a database with a random name, applies every migration, returns a pool and drops the database when the test ends. Set `TEST_DATABASE_URL` to a server where the user may create databases; without it, tests that need a database are skipped.

```sh
TEST_DATABASE_URL='postgres://postgres@localhost:5432/postgres?sslmode=disable' make test
```

## Logs and health

The backend is one binary, `statusly`:

| Command | What it does |
| -- | -- |
| `statusly serve` | Applies pending migrations, then runs the API on `LISTEN_ADDR` (default `:8080`). Stops cleanly on SIGTERM: open requests get 20 seconds to finish. |
| `statusly migrate` | Applies pending migrations and exits. |
| `statusly healthcheck` | Calls the local `/healthz` and exits 0 when it answers 200, else 1. The Docker health check uses it, because the image has no shell or curl. |
| `statusly version` | Prints the version. Release builds set it with `-ldflags "-X main.version=${VERSION}"`; other builds say `dev`. |

Health probes:

| Route | Answer |
| -- | -- |
| `GET /healthz` | `200 {"status": "ok", "version": "..."}` while the process runs. It checks nothing else, so a Postgres hiccup never makes Docker restart the backend. |
| `GET /readyz` | `200 {"status": "ok"}` when Postgres answers a ping within 2 seconds, else `503 {"error": "not ready"}`. |

The backend logs JSON to stderr, one line per request (`method`, `path`, `status`, `bytes`, `duration_ms`). The probes are logged only at debug level. Set `LOG_LEVEL` to `debug`, `info` (default), `warn` or `error`.

Errors use one format: `{"error": "message"}`, plus `"fields": {"field": "message"}` for validation errors and a machine-readable `"code"` for refusals such as `"limit_reached"`.
