# Export, restore and import

Exports, moving data, the config file and the Uptime Kuma import. Back to the [README](../README.md).

* [Export](#export)
  * [Scheduled exports](#scheduled-exports)
  * [Move mode](#move-mode)
  * [Agents follow the move](#agents-follow-the-move)
  * [Restore](#restore)
  * [Direct transfer](#direct-transfer)
  * [The file format](#the-file-format)
* [Config file](#config-file)
* [Import from Uptime Kuma](#import-from-uptime-kuma)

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
* **Secrets.** Stored secrets (encrypted settings, channel and monitor secrets, push tokens, status page passwords) are decrypted into the file, so the new server can encrypt them under its own `APP_SECRET_KEY`. The whole file is encrypted, so without the passphrase it shows nothing, not even user emails. Keep the passphrase safe: nobody can open the file without it.
* **One snapshot.** Every table is read in one `REPEATABLE READ READ ONLY` transaction with `COPY … TO STDOUT`, so the export is consistent while the app keeps running, and it needs no `pg_dump`. It streams: the backend holds one 8 MiB part and scrypt's 64 MiB at a time, however big the instance is. One export runs at a time; a second gets `409` with `"code": "export_running"`.
* **The schema must be current.** An export from a database whose migrations don't match the binary is refused, and so is one whose secrets `APP_SECRET_KEY` can't open (`statusly check-db` lists them).

| Route | Who | What it does |
| -- | -- | -- |
| `POST /api/admin/transfer/export` | admin, CSRF (form field) | Streams an export file. A plain form post (`passphrase`, `history`, `csrf_token`), so the browser saves it to disk as it arrives. `422` with `fields` for a short passphrase. |

### Scheduled exports

The backend can also write a full export on a schedule, so a recent one is always at hand for a move or a full restore. In the production stack it goes to `BACKUP_DIR/exports` (mounted at `STATUSLY_EXPORT_DIR`), next to the nightly dumps, and `offsite` copies it to the bucket with them. The code lives in `backend/internal/transfer/schedule.go`.

Admins set it up in the **Scheduled exports** card at `/admin/transfer`: the schedule (`off`, `daily` or `weekly`), the time, how many files to keep, whether to include history, and the passphrase. The same settings can come from `.env` (`EXPORT_*`, see [Settings](users-and-settings.md#settings)); they are then locked in the card.

* **Files.** `statusly-<UTC time>.statusly`, readable by the backend's user only, written to a `.partial` file and renamed once complete. They are ordinary exports: [restore](#restore) one like any other. After each good export, the oldest files past `export_keep` are removed from the server; the copies in the bucket stay.
* **When.** A housekeeping job (`scheduled_export`) looks every minute. A daily export runs once a day, within a minute of `export_time` in `time_zone`. A weekly one runs at `export_time` on the first day at least six days after the last good one. When the backend was down at that time, the export runs as soon as it is back. Turning the schedule on writes the first export within a minute when today's time has passed.
* **The passphrase** is stored encrypted like other secrets and never shown again. Without it nobody can open the files: keep it in the password manager next to `.env`. The schedule can't be turned on without one.
* **Failures.** A failed export is recorded and shown in the card with the reason, and `export_failed` goes to every enabled default channel (see [Notifications](alerts.md#notifications)). A daily export is tried again the next day; a weekly one also the next day, until one succeeds. An export cut off by a shutdown runs again after the restart, without an alert.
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
* **Defaults.** A field left out takes the value a new object gets in the editor; an export writes every field. A monitor without `master` runs on this server unless it names agents. A monitor without `channels` gets the default channels when it is new and keeps its links when it is matched; a page without `groups` keeps its layout, and one without `password_protected` keeps its protection.
* **Secrets.** A secret setting is exported as `{"secret": true, "value": null}`. On import, a value there (or a plain string in its place) is stored encrypted. Without one, a matched object keeps its stored secret and a new one has none, and the preview lists it under the secrets that still need values. A channel that can't work without its secret, such as a Discord webhook URL, is skipped. Push monitors get a new push URL.
* **Older files.** A status page's `footer_text`, from files written before `footer_html`, is read as `footer_html` (escaped, as the migration did) when that is left out. An export never writes it.
* **Not in it.** Monitors that check an agent's host (the agent's settings own them), status page logos, favicons and passwords (a page's `password_protected` is there; a protected page imported without passwords opens for nobody until some are added in the editor), agents, incidents, users, settings and all history. An import deletes nothing.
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
* **Status pages.** Slug, title, description, theme, published and search engine settings, groups in order, the footer text, and the custom CSS, copied as it is (its selectors are Kuma's: change them to the [`sl-` hooks](status-page-css.md)). A slug Statusly reserves, such as `status`, becomes `status-page`.
* **Maintenance windows.** Single, weekly, monthly and daily windows, with their time zone and monitors. A window on several days of the month becomes one per day. Manual and cron windows, and windows every N days, are skipped.
* **Left out, never silently.** The preview lists each object that isn't imported, with the reason, and what was changed on the way in. An object Statusly refuses, such as a monitor with a URL it can't check, is skipped with the problem rather than refusing the whole file. History isn't imported.
* **Size.** Reading SQLite adds `modernc.org/sqlite` (pure Go, so `CGO_ENABLED=0` builds keep working), imported only by `internal/kuma`. It adds about 3.9 MB to the binary.

| Route | Who | What it does |
| -- | -- | -- |
| `POST /api/admin/kuma/import/preview[?docker_agent=<name>]` | admin, CSRF | Takes a `kuma.db` or JSON backup as the body and answers what importing it would do: the config import's report, plus `source` (`format`, `version`), `skipped`, `notes` and `push`. Changes nothing. `422` with `"code": "not_kuma"` or `"kuma_mariadb"` for a file it can't read. |
| `POST /api/admin/kuma/import[?docker_agent=<name>]` | admin, CSRF | Imports it and answers the same report, with `"applied": true` and each push monitor's new `url`. |
