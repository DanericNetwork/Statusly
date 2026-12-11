# Statusly

Statusly runs on one server with docker compose: a Go backend, a Next.js web app, Caddy in front and Postgres for all data.

> [!NOTE]
> Statusly is being built. Sections marked _TODO_ are filled in by the tickets that add those parts.

## Layout

```text
apps/web/              Next.js web app (App Router, TypeScript, Tailwind, shadcn/ui)
backend/               Go module github.com/DanericNetwork/statusly/backend
scripts/               server bootstrap, backups, restore drill
docs/                  deploy guide
.github/workflows/     CI checks and image releases
Makefile               backend tasks, dev stack, checks and images
.env.example           every setting, with the 3 required ones on top
```

## Requirements

* Node 24 (see `.nvmrc`) and pnpm 10 (pinned in `package.json`; run `corepack enable` to use it).
* Go 1.24 or newer.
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

_TODO._

## Logs and health

_TODO._
