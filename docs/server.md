# Running a server

Server setup, the production stack, releases and deploys, backups and logs. Back to the [README](../README.md).

* [Server](#server)
* [Production stack](#production-stack)
* [Deploys](#deploys)
  * [Updates](#updates)
* [Moving to a new server](#moving-to-a-new-server)
* [Backups](#backups)
  * [Dumps](#dumps)
  * [Offsite copy](#offsite-copy)
  * [.env](#env)
  * [Restore drill](#restore-drill)
  * [Restoring for real](#restoring-for-real)
* [Logs and health](#logs-and-health)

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

Then continue as `deploy` with the [install steps in the README](../README.md#install-on-a-server): clone, fill in `.env`, start, finish the setup wizard and run the restore drill.

## Production stack

`docker-compose.yml` runs Statusly on one server, in a checkout of the repo. Copy `.env.example` to `.env` and set the three required values: `POSTGRES_PASSWORD`, `APP_SECRET_KEY` (`openssl rand -base64 32`) and `PUBLIC_URL`. Then build from the checkout, or pull the released images:

```sh
docker compose build && docker compose up -d
docker compose pull && docker compose up -d
```

Open `PUBLIC_URL` and finish the [setup wizard](users-and-settings.md#the-setup-wizard). Its token is in `docker compose logs backend | grep setup_token`.

| Service | Image | Memory | Networks | Notes |
| -- | -- | -- | -- | -- |
| `caddy` | `caddy:2.11-alpine` | 256 MB | `edge` | The only service with published ports: `HTTP_PORT` (80), and `HTTPS_PORT` (443, TCP and UDP for HTTP/3) |
| `web` | `ghcr.io/danericnetwork/statusly-web:${IMAGE_TAG:-latest}` | 512 MB | `edge` | `BACKEND_URL=http://backend:8080` |
| `backend` | `ghcr.io/danericnetwork/statusly-backend:${IMAGE_TAG:-latest}` | 512 MB | `edge`, `internal`, `agent` | Reads `.env`; applies the migrations before it listens; `stop_grace_period: 30s`; the [ping sysctl](monitoring.md#ping-monitors) |
| `agent` | `ghcr.io/danericnetwork/statusly-backend:${IMAGE_TAG:-latest}` | 256 MB | `agent`, `agent-docker-proxy` | The [built-in agent](agents.md#the-built-in-agent), for this server's own server and docker monitors |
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

* **Volumes.** `postgres_data` holds the database and `caddy_data` the certificates. Keep both. The dumps go in `BACKUP_DIR` on the host (`./backups`). `transfer` holds an export uploaded in the setup wizard until it is [restored](data.md#restore) (`STATUSLY_TRANSFER_DIR`); it is empty otherwise.

Two ways to reach it, chosen in `.env`:

| | Behind a Cloudflare tunnel | Direct |
| -- | -- | -- |
| `SITE_ADDRESS` | unset: plain HTTP on port 80 | the domain, for example `status.example.com`: a Let's Encrypt certificate, HTTPS and HTTP/3 |
| `HTTP_PORT` | `127.0.0.1:80` | unset (80) |
| `HTTPS_PORT` | `127.0.0.1:443` | unset (443) |
| `PUBLIC_URL` | `https://status.example.com` | `https://status.example.com` |

Behind a tunnel, binding both ports to `127.0.0.1` leaves nothing exposed: the tunnel connects from the server itself. Direct, the domain's DNS must point at the server and ports 80 and 443 must be open, for Let's Encrypt. Either way, agents connect to `PUBLIC_URL`, and Caddy passes `/api/agent/*` through uncompressed.

## Deploys

Nothing deploys by itself, and GitHub never connects to the server. [`docs/deploy.md`](deploy.md) has every step, rollback and agent updates included.

* **Release.** Merge into `main`, then `gh release create v1.2.3 --target main --generate-notes`. Publishing the release starts `.github/workflows/release.yml`.
* **Release workflow.** It calls `ci.yml` first; if a check fails, nothing is pushed. Then buildx builds `statusly-backend` (`linux/amd64`, `linux/arm64`) and `statusly-web` (`linux/amd64`), with a GitHub Actions cache per image, and pushes them to GHCR. The release tag goes in as the `VERSION` build arg, and OCI labels carry the source, revision and version. It also attaches the [agent's release files](agents.md#installing-an-agent) to the release.
* **Tags.** A full release gets its own tag (`v1.2.3`) and `latest`. A pre-release (`v1.2.3-rc.1`) gets only its own tag, and `releases/latest` skips it.
* **Deploy.** On the server, in `~/statusly`: `git pull && docker compose pull && docker compose up -d`. The backend applies the migrations on start. Afterwards: `docker compose ps` and `docker image prune -f`.
* **Rollback.** Set `IMAGE_TAG=v1.2.2` in `.env`, then pull and up again; delete the line to follow `latest` again. Migrations are forward only: when the old backend can't run on the new schema, fix forward with a new release.

### Updates

**Admin → Updates** (`/admin/updates`) shows the version this server runs next to the newest full release on GitHub, the release notes of every release since, each agent's version, and the commands that update the master and the agents (the same as in [`docs/deploy.md`](deploy.md)). The sidebar marks Updates with a dot when a release is out or an agent is behind. The code lives in `backend/internal/updates`.

* **When it asks GitHub.** Only when an admin opens a page: the backend calls `api.github.com/repos/DanericNetwork/Statusly/releases` without a token, keeps the answer for 6 hours (a failure for 15 minutes), and **Check now** asks again at most every 30 seconds. With `update_check` off it never calls GitHub.
* **Latest** is the newest full release, as `releases/latest` picks it: pre-releases and drafts are left out. A build that isn't a release (`dev`) can't be compared, so it shows the latest release without calling it an update.
* **Agents.** Each agent reports its version on every call (its `User-Agent`). An agent is behind when it runs an older release than the newest of the latest release and the master's own version, so agents are still compared with the master when the check is off.

| Route | Access | |
| -- | -- | -- |
| `GET /api/admin/updates` | admin | `{"current", "current_release", "check_enabled", "latest", "update_available", "checked_at", "check_error", "changelog", "target", "agents", "outdated_agents", "repo_url"}`. A release is `{"tag", "name", "notes", "url", "published_at", "prerelease"}`; `changelog` is every full release newer than `current`, newest first; an agent is `{"id", "name", "status", "builtin", "version", "outdated"}` |
| `POST /api/admin/updates/check` | admin, CSRF | Asks GitHub now (at most every 30 seconds) → the same as `GET` |

## Moving to a new server

[`docs/move.md`](move.md) moves a running master to a new server, step by step: by file or by direct transfer, keeping the domain or changing it. Everything comes along, history and secrets included, and the agents keep working without enrolling again. It also records how long each step took in the rehearsal.

* **Install the new server first**, with its own `.env` and a new `APP_SECRET_KEY`, but don't run its setup wizard.
* **Then freeze the old one** with [move mode](data.md#move-mode), and move the data with a final [export](data.md#export) and a [restore](data.md#restore), or with a [direct transfer](data.md#direct-transfer).
* **Same domain:** switch the DNS, and the agents reconnect by themselves. **New domain:** tell the old server the new address, and the agents [follow the move](data.md#agents-follow-the-move).
* **Keep the old server in move mode for a few days**, then switch it off once every agent shows as reconnected on the new one.

Monitors the master checks itself aren't checked during the freeze. Agent monitors have no gap.

## Backups

Three copies, kept apart: nightly dumps on the server, the same dumps in a bucket at another provider, and `.env` in a password manager.

| What | Where | Made by |
| -- | -- | -- |
| Database dumps (`pg_dump -Fc`) | `BACKUP_DIR` on the server (default `./backups`) | the `backup` service |
| The same dumps | an S3-compatible bucket in the EU, at another provider | the `offsite` service |
| `.env`, with `APP_SECRET_KEY` | a password manager | you, with `scripts/env-backup.sh` |
| [Scheduled exports](data.md#scheduled-exports) (optional) | `BACKUP_DIR/exports`, and the bucket | the backend, on the schedule set at `/admin/transfer` |

To move to another server instead, an [export](data.md#export) is easier: one file that holds everything, secrets included, so the new server needs no copy of `APP_SECRET_KEY`. [Scheduled exports](data.md#scheduled-exports) keep a recent one next to the dumps.

### Dumps

`backup` (`scripts/backup.sh`) dumps the database when it starts and every day at `BACKUP_TIME` (default `03:00`) in `TIME_ZONE`, and removes dumps older than `BACKUP_KEEP_DAYS` (default 14). There is no cron daemon: a loop sleeps until the next run and works the time out again each day, so daylight saving time doesn't move it.

* **Files.** `statusly-<UTC time>.dump`, readable by root only. A dump is written to a `.partial` file and renamed once `pg_restore --list` reads it back, so a `.dump` file is always complete. A failed dump is tried again 15 minutes later and old dumps are kept.
* **Health.** After each good dump the service touches `BACKUP_DIR/.last-good`. When that file is more than 25 hours old the service turns unhealthy, so a stopped schedule shows up in `docker compose ps` and in any monitor that watches container health.
* **The exports folder.** At every start the service also makes `BACKUP_DIR/exports` and gives it to the backend's user (65532), for [scheduled exports](data.md#scheduled-exports). The backend mounts only that folder, so it can't touch the dumps.
* **By hand.** `docker compose restart backup` makes a dump now. `docker compose logs backup` says when the next one runs.

### Offsite copy

`offsite` (`scripts/offsite.sh`) checks every 5 minutes for a dump or a [scheduled export](data.md#scheduled-exports) (in `exports/`) it hasn't copied yet, and copies it with `rclone copy --immutable` to `OFFSITE_BUCKET` (a bucket, optionally with a path: `statusly-backups/status.example.com`). It never deletes or overwrites: files removed on the server stay in the bucket, and a file that already exists there is never changed. Without `OFFSITE_BUCKET` it logs a warning once a day and does nothing else. After a failed copy it turns unhealthy until a later copy succeeds.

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

## Logs and health

The backend is one binary, `statusly`:

| Command | What it does |
| -- | -- |
| `statusly serve` | Checks `APP_SECRET_KEY`, applies pending migrations, loads the settings, logs the setup token while setup isn't finished, then runs the API on `LISTEN_ADDR` (default `:8080`), the [housekeeping](development.md#housekeeping) ticker and the [outbox](alerts.md#the-outbox) worker. Stops cleanly on SIGTERM: open requests and a running job get 20 seconds to finish. |
| `statusly migrate` | Applies pending migrations and exits. |
| `statusly check-db` | Checks that the schema has every migration of this release and that `APP_SECRET_KEY` opens every stored secret, prints one line per check and exits 0 when all pass, else 1. It changes nothing. The [restore drill](#restore-drill) runs it against a restored dump. |
| `statusly export --out <file> [--no-history]` | Writes the whole instance to one encrypted file (see [Export](data.md#export)). Reads one snapshot and changes nothing, so it is safe while `serve` runs. |
| `statusly import <file>` | Restores an export file into an empty database (see [Restore](data.md#restore)). Refuses a database that has data. |
| `statusly config export [--out <file>]` | Writes the [config file](data.md#config-file) to `<file>`, or to stdout. Reads one snapshot, so it is safe while `serve` runs. |
| `statusly config import [--dry-run] [--json] <file>` | Imports a [config file](data.md#config-file) in one transaction, and prints what it did; `--dry-run` only shows what it would do, `--json` prints the report as JSON. Exits 1 with the JSON path of each problem when the file is refused. Safe while `serve` runs. |
| `statusly healthcheck` | Calls the local `/healthz` and exits 0 when it answers 200, else 1. The Docker health check uses it, because the image has no shell or curl. |
| `statusly version` | Prints the version. Release builds set it with `-ldflags "-X main.version=${VERSION}"`; other builds say `dev`. |
| `statusly agent …` | The agent: `enroll`, `run` and `healthcheck` (see [Running an agent](agents.md#running-an-agent)). |

Health probes:

| Route | Answer |
| -- | -- |
| `GET /healthz` | `200 {"status": "ok", "version": "..."}` while the process runs. It checks nothing else, so a Postgres hiccup never makes Docker restart the backend. |
| `GET /readyz` | `200 {"status": "ok"}` when Postgres answers a ping within 2 seconds, else `503 {"error": "not ready"}`. |

The backend logs JSON to stderr, one line per request (`method`, `path`, `status`, `bytes`, `duration_ms`). The probes are logged only at debug level. The level is the `log_level` setting: `debug`, `info` (default), `warn` or `error`. It changes without a restart; `LOG_LEVEL` locks it.

Errors use one format: `{"error": "message"}`, plus `"fields": {"field": "message"}` for validation errors and a machine-readable `"code"` for refusals such as `"limit_reached"`.
