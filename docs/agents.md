# Running agents

Checks from other locations and servers. Back to the [README](../README.md).

* [Agents](#agents)
  * [Syncing](#syncing)
  * [Running an agent](#running-an-agent)
  * [Installing an agent](#installing-an-agent)
  * [The built-in agent](#the-built-in-agent)
  * [Local alerts](#local-alerts)
  * [Publicly reachable agents](#publicly-reachable-agents)
  * [The agents page](#the-agents-page)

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
| `GET /api/agent/v1/identity` | credential | `{"instance_id", "public_key"}`: the instance identity, for agents enrolled before it existed (see [Agents follow the move](data.md#agents-follow-the-move)). The enrollment answer carries it as `identity` |
| `POST /api/instance/challenge` | anyone | `{"challenge"}` (32 random bytes, base64url) → `{"instance_id", "public_key", "signature"}`, signed with the instance key; 30 a second per IP |
| `GET /api/agents` | signed in | `{"agents"}`, by name: each `{"id", "name", "status", "last_seen_at", "host_monitor_id", "host_status"}`, so every user can name the places monitors run from; the last two are the [host check](#publicly-reachable-agents)'s monitor and its status, `null` without one |
| `GET /api/agents/{id}/events` | signed in | `{"events"}`, the agent's history, newest first, at most 50: each `{"id", "kind", "at", "message"}`, `kind` one of `online`, `offline`, `host_reachable`, `host_unreachable`, `host_unknown` (see [Publicly reachable agents](#publicly-reachable-agents)). `404` for an unknown id |
| `GET /api/agents/{id}/containers` | signed in | `{"names", "error"}`: the containers the agent last reported, sorted, for the [docker](monitoring.md#docker-monitors) monitor editor. `names` is `null` until it reports; `error` is `""` unless it couldn't list them. `404` for an unknown id |

An agent is `{"id", "name", "status", "enrolled_at", "last_seen_at", "version", "hostname", "os", "arch", "last_ip", "allow_local_alerts", "local_alert_channel_ids", "enrollment_expires_at", "created_at", "updated_at", "host_check", "host_probe", "moved_told_at", "reconnected"}`. `hostname`, `os` and `arch` are what the agent reported when it enrolled (`""` before); `version` too, kept up to date from the `User-Agent` of its calls. `enrollment_expires_at` is when the open enrollment token expires, or `null` when there is none. An enrollment is `{"token", "expires_at", "master_url"}`. Name: 1 to 100 characters; at most 50 local alert channels. `allow_local_alerts` and `local_alert_channel_ids` (default off and none) say whether the agent may send alerts itself while it can't reach the master, and through which channels (see [Local alerts](#local-alerts)). `host_check` is how the agent's host is checked from outside, or `null`; `host_probe` what that check answered since the agent went offline (see [Publicly reachable agents](#publicly-reachable-agents)). A `PATCH` with `host_check` turns it on or changes it (an object) or off (`null`). `moved_told_at` is when this server, after a move, told the agent the new address (`null` before), and `reconnected` whether the agent called this server since an export was restored on it, for 30 days after the restore (`null` otherwise; see [Agents follow the move](data.md#agents-follow-the-move)).

The table `agents` holds the fields above, with the credential's SHA-256 in `credential_hash` and the open enrollment token's in `enrollment_token_hash` (both unique), `enrollment_expires_at`, `acked_seq`, the newest result batch stored (back to 0 when the agent enrolls again), and `containers` and `containers_error`, the agent's newest container report (`containers` is `NULL` until it reports). Check constraints keep an agent `pending` exactly until it has a credential.

### Syncing

A monitor runs from the master, from agents, or both (its [`locations`](monitoring.md#locations)). The master's check engine claims only `master` locations; an agent pulls the monitors that run on it and sends their results back. Every call goes out from the agent, over HTTPS.

* **Config.** `GET /api/agent/v1/config` answers the agent's running monitors (paused ones are left out; each with `locations`, how many locations it runs from), the maintenance windows that cover them, its [local alerts](#local-alerts), and a `revision`, a hash of all of it, also sent as the `ETag`. An agent long-polls with `?wait=60s` and `If-None-Match`: the answer comes as soon as its monitors or its local alert settings change, else `304` after the wait; any other change (a window, a channel, a setting) reaches it with the next poll, within a minute. Every monitor write, and every change to an agent's local alerts, sends `NOTIFY agent_config_changed` for the agents concerned; one connection per backend listens and wakes the waiting polls, so they hold no database connection while they wait. A monitor whose stored secret no longer decrypts is left out, with a warning in the log; so is such a channel.
* **Results.** `POST /api/agent/v1/results` takes `{"seq", "results"}`: `seq` numbers the agent's batches from 1 up, and each of at most 500 results is `{"monitor_id", "checked_at", "status", "latency_ms", "message", "notified_locally"}` (`status` `up` or `down`, `latency_ms` may be `null`), and for a [server monitor](monitoring.md#server-monitors) also `"metrics"`, the sample. The answer `{"acked_seq"}` is the highest batch stored; the agent can drop every batch up to it. A batch whose `seq` is not above `acked_seq` was stored before: nothing of it is stored again, and it gets the same answer, so a resend after a lost answer is safe. The agent row is locked while a batch is stored, so two copies sent at once can't both pass.
* **Containers.** Before each config poll the agent lists the Docker containers on its server and, when the list or its error changed since the master last took it, sends `PUT /api/agent/v1/containers` with `{"names", "error"}`. The master keeps only the newest report, names sorted with repeats dropped and the error cut to 200 characters. A failed report is tried again before the next poll. An agent without Docker reports why once (`can't reach Docker at /var/run/docker.sock: no such file or directory`) and logs it at `info`.
* **Recording.** A batch is stored in one transaction, its results sorted by `checked_at`, through the same state machine as the master's checks, so results the agent held back while it couldn't reach the master replay as they happened. `check_results.source` is the agent's id. A result for a monitor that doesn't run on this agent, or is paused, is skipped. A `checked_at` in the future counts as now. A status change happens at its result's time, but never before the monitor's previous change, so events stay in order. Results more than a minute old ask the next `build_rollups` run to rebuild from them (`check_rollup_backfill`), so late results count in the rollups too.
* **Alerts the agent sent.** A result with `notified_locally` makes the alerts of the change it causes, if any, as usual, but those for the agent's local alert channels are logged as sent (`sent_by` the agent's id) instead of sent again. The monitor's other channels, which the agent doesn't alert through, get theirs from the master as usual, late.
* **Last seen.** Every call sets `last_seen_at`. The housekeeping job `mark_agents_offline` takes an online agent `offline` once it hasn't called for 3 minutes (three missed polls); the job runs every minute. Its location of each of its monitors becomes `pending` and stops counting toward the monitor's [rule](monitoring.md#locations); a monitor that runs only there becomes `pending` (with a `monitor_events` row, "The agent is offline."), not `down`, so a stopped agent sends no down alerts for it, and `agent_offline` is queued (see [Notifications](alerts.md#notifications)), or held back for the [host check](#publicly-reachable-agents)'s answer. Its next call brings it back `online` with `agent_online`, which says how long it was offline; its locations count again, `pending` until its next results, and its monitors' statuses are derived again.
* **Live.** Going offline and coming back send `NOTIFY agent_state` with `{"agent_id", "name", "from", "to", "at"}`, which [live updates](monitoring.md#live-updates) pass on. Enrolling sends it too (from `pending` or `offline`), without an alert.

### Running an agent

`statusly agent` (`backend/internal/agent`) is the agent: the same binary and image as the backend, without Postgres. It imports no database code; a test on the import graph keeps it that way.

| Command | What it does |
| -- | -- |
| `statusly agent enroll --master <url> --token <token>` | Trades a one-time enrollment token for the agent's credential and stores it in the state directory, replacing any from before. It checks that the directory is writable first, so the token isn't used up on a credential that couldn't be kept. A plain `http` master URL other than localhost gets a warning: the credential and the monitors' secrets would travel unencrypted. |
| `statusly agent set-master <url>` | Points the agent at its master's new address by hand, for when the old master was switched off before the agent [followed the move](data.md#agents-follow-the-move). The new master must prove it is the same instance, as when the agent follows by itself, and take the agent's credential. Restart `agent run` afterwards. |
| `statusly agent run` | Runs the agent until SIGTERM or SIGINT (below). Exits 1 when the master refuses its credential (`401`: revoked, or enrolled again elsewhere), so a restart picks up a credential enrolled meanwhile. |
| `statusly agent healthcheck` | Exits 0 while `agent run` is alive, else 1: it reads the heartbeat file, which the run loop writes every 15 seconds, and fails when it is more than a minute old. It says nothing about the master. The agent never listens on a port, so the Docker health check uses this. |

The state directory is `STATUSLY_AGENT_STATE_DIR` (default `/var/lib/statusly-agent`, created with mode `0700`). It holds `credential.json` (the master's URL, the agent's id and name, the credential, and the instance id and public key the agent checks a move with; mode `0600`), `buffer.db` (mode `0600`; with local alerts on, it holds their channels sealed, see [Local alerts](#local-alerts)) and `heartbeat`. Only one `agent run` can use a state directory at a time.

* **Config.** The agent long-polls `GET /api/agent/v1/config?wait=60s` with the revision it has. Each new config is kept in the buffer, so an agent restarted while the master is down checks from the last config it got.
* **Checks.** Each monitor runs on its own schedule: once at start (or when its settings change), then every `interval_seconds` from the start of the previous check, under its `timeout_seconds`, with the same checkers as the master (`http`, `tcp`, `ping`, `dns`; push monitors only run on the master), and `docker` and `server`, which only agents run (see [Docker monitors](monitoring.md#docker-monitors) and [Server monitors](monitoring.md#server-monitors)). A type the agent doesn't know (the master is newer) is checked as `down`, "this agent can't check … monitors; update the agent". Each result goes through the shared state machine (`backend/internal/check/state`), and a change of state is logged. A check cut off by shutdown or a config change is dropped.
* **Buffer.** Every result goes into `buffer.db` (bbolt, pure Go, so the binary builds with `CGO_ENABLED=0`) before it is sent, and stays there until the master acks it. Results leave oldest first in batches of up to 500, and of at most 512 KiB of results, so a backlog of server samples stays under the master's 1 MiB body limit. A batch keeps its `seq` and its results until it is acked, across restarts too, so a batch whose answer got lost is sent again unchanged and stored once. When the master answers an `acked_seq` above the batch sent (the buffer is newer than the credential), the master stored nothing of it, and the same results go out again after that number.
* **Limits.** While the master is unreachable the buffer keeps at most `STATUSLY_AGENT_BUFFER_DAYS` days (default 7) and `STATUSLY_AGENT_BUFFER_MB` MB (default 200, counting the results themselves; the file is somewhat larger) of results. Past either, the oldest results are dropped, with a warning at most once a minute. A batch the master refuses (`4xx` other than `401`, `408` and `429`) is dropped with an error, so it can't hold up the results after it.
* **Backoff.** While the master doesn't answer, the poller and the sender each retry after 1 second, doubling up to 1 minute, half of each wait random, so the backlog starts going out at most a minute after the master is back. Each logs a warning at its first failure (`"call": "config"` or `"results"`) and that the master answers again at its first success, and the tries in between only at `debug`.
* **Logs.** JSON on stderr, at `LOG_LEVEL` (default `info`); each check is logged at `debug`.

Settings (environment):

| Variable | Default | What it does |
| -- | -- | -- |
| `STATUSLY_AGENT_TOKEN` | | An enrollment token for `agent run`: with `STATUSLY_MASTER_URL`, it enrolls first when it has no credential or the master refuses it. The [Helm chart](kubernetes.md#agents) uses it |
| `STATUSLY_AGENT_STATE_DIR` | `/var/lib/statusly-agent` | Where the credential, buffer and heartbeat live |
| `STATUSLY_MASTER_URL` | | The master's URL for `agent enroll` when `--master` is left out. Once enrolled, the URL in `credential.json` wins, since the agent may have followed a move; `agent run` logs a warning when the two differ |
| `STATUSLY_AGENT_BUFFER_DAYS` | `7` | The oldest results kept while the master is unreachable, in days |
| `STATUSLY_AGENT_BUFFER_MB` | `200` | The most results kept while the master is unreachable, in MB |
| `STATUSLY_AGENT_MASTER_GRACE` | `2m` | How long the master may be unreachable before the agent sends its alerts itself, with [local alerts](#local-alerts) on. A Go duration of at least `90s`: a quiet master answers a poll only after a minute |
| `DOCKER_HOST` | `unix:///var/run/docker.sock` | The Docker that [docker monitors](monitoring.md#docker-monitors) check: `unix:///path/to/docker.sock`, or `tcp://host:port` for a socket proxy |
| `HOST_PROC` | `/proc` | Where [server monitors](monitoring.md#server-monitors) read `/proc`: `/host/proc` with the host's root mounted at `/host` |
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
| `--docker` | Add `statusly-agent` to the `docker` group, for [docker monitors](monitoring.md#docker-monitors). That group is root on the server |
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
| `/:/host:ro,rslave` with `HOST_PROC=/host/proc` and `HOST_ROOT=/host` | The host's root, read-only, so [server monitors](monitoring.md#server-monitors) measure the host and not the container. `rslave` shows the mounts below it, also ones made later |
| `net.ipv4.ping_group_range: "0 2147483647"` (`sysctls`) | Lets the agent, which runs as `nonroot`, open the unprivileged ICMP sockets of [ping monitors](monitoring.md#ping-monitors) |
| `docker-proxy` | The socket proxy for [docker monitors](monitoring.md#docker-monitors): `/var/run/docker.sock` is mounted read-only into the proxy, never into the agent, and the proxy answers only `GET` on `/containers`. It starts with `docker compose up -d`. Older versions of the compose file put it behind the profile `docker`: with one of those, start it with `docker compose --profile docker up -d` or `COMPOSE_PROFILES=docker` in a `.env` next to `compose.yml`, or download the compose file again. Without the proxy, docker monitors are down with a message that says how to start it |
| `healthcheck` | `statusly agent healthcheck`, instead of the image's own, which is serve's |

`IMAGE_TAG` in that `.env` pins a release (default `latest`) and `LOG_LEVEL` sets the log level; add other [settings](#running-an-agent) under `environment`. Update with `docker compose pull && docker compose up -d`. Uninstall with `docker compose down --volumes` (the volume holds the credential), then revoke the agent.

**Kubernetes.** The chart `statusly-agent` installs an agent with one `helm` command; see [`docs/kubernetes.md`](kubernetes.md#agents).

**Release files.** `make agent-binaries VERSION=v1.2.3` builds what a release carries for agents into `dist/`: `statusly-linux-amd64` and `statusly-linux-arm64` (static, `CGO_ENABLED=0`), `install-agent.sh`, `agent-compose.yml` and `SHA256SUMS`. The release workflow attaches them, and the commands above download them from the newest release. GitHub serves them, and the image, only to signed-in users while the repository is private: then point `--download-url` at a copy of `dist/`, and `docker login ghcr.io` with a `read:packages` token.

### The built-in agent

Server and docker monitors check the server they run on, so they always run from an agent. The production stack brings one for the master's own server: the `agent` service, with its own socket proxy `agent-docker-proxy`. Nothing needs installing; `git pull && docker compose up -d` starts it on an existing server too.

The master makes it and enrolls it itself (`backend/internal/agents/builtin.go`, `backend/internal/agent/builtin.go`). The agent's state directory is the `builtin_agent` volume, which the backend mounts too, at `STATUSLY_BUILTIN_AGENT_DIR`. Every 10 seconds the backend checks that the credential there is the built-in agent's; when it isn't, it leaves a one-time enrollment token next to it (`enroll-token`), and the agent (`agent run` with `STATUSLY_AGENT_BUILTIN=true`) enrolls with it, at `http://backend:8080` over the `agent` network, so its traffic never leaves the server. Once the master refuses its credential, the agent waits for a new token, healthy. It reports the host's name (from `/etc/hostname`), not the container's.

* **After setup.** The master makes the agent only once setup is finished, so a [restore](data.md#restore) in the setup wizard still finds an empty database. After a restore or [direct transfer](data.md#direct-transfer), the restored built-in agent's credential is the old server's, so the agent on the new server enrolls in its place within seconds, with its monitors.
* **On the agents page** it is named `Master server` (with a number if that name is taken; it can be renamed) and marked **Built-in**. It has no enrollment tokens and no [local alerts](#local-alerts): it goes down with the master. On the [servers page](monitoring.md#servers), **Monitor this server** adds its server monitor with the default thresholds.
* **Revoking sticks.** Revoking it moves its monitors to the master as for any agent, and the master doesn't make it again (the `builtin_agent_removed` table, which an export carries) until an admin presses **Add it back** on the agents page. The container stays running, idle. To stop it too: `docker compose stop agent agent-docker-proxy`.
* **Moves.** It belongs to its server, not the instance: when the old server [tells agents the new address](data.md#agents-follow-the-move), it isn't told, and gets `503` with `"code": "moving"`. The new server's own built-in agent takes over.

### Local alerts

An agent can send alerts itself while it can't reach the master, for example during a server outage, so its monitors still alert, and the master's outage does too. It is off by default and turned on per agent, because it **copies channel secrets to the agent's server**: webhook URLs and signing secrets, bot tokens, and for email channels the SMTP password, for web push channels the site's VAPID private key and the devices of the channel's users. Turn it on only for agents on servers you trust as much as the master.

* **Turning it on.** An admin sets `allow_local_alerts` and picks `local_alert_channel_ids` (`PATCH /api/admin/agents/{id}`, or **Local alerts** on the [agents page](#the-agents-page)). Both are needed; a channel that is turned off is left out.
* **What the agent gets.** Its config's `local_alerts` is `{"agent", "site", "channels", "smtp", "webpush"}`: `agent` is `{"id", "name"}` (the name as it is now), `site` `{"name", "language", "public_url", "time_zone"}` to render messages as the master does, and each channel `{"id", "name", "type", "config", "monitor_ids"}` with its secrets in the clear and which of the agent's monitors link to it (a webpush channel adds `subscriptions`, its devices as they are now). `smtp` (`{"host", "port", "username", "password", "from", "security"}`) comes only when an email channel is picked, `webpush` (`{"private_key", "subject"}`) only with a webpush channel. Otherwise `local_alerts` is `null`.
* **Over TLS only.** The master sends `local_alerts` only when the call came over TLS: to the backend directly, or through Caddy, which says so in `X-Forwarded-Proto` (also behind a Cloudflare tunnel). A call to `localhost` counts too. Over plain `http` to any other host `local_alerts` is `null` and `local_alerts_withheld` says why; the agent logs it as a warning.
* **Kept encrypted.** The agent keeps `local_alerts` in `buffer.db`, sealed with AES-256-GCM under a key derived with HKDF-SHA256 from its credential, so the buffer alone (a backup, say) doesn't give the secrets away. A config without them replaces the sealed copy, so turning local alerts off removes the secrets from the agent at its next sync, at once when it is connected. Enrolling again makes a new credential, which can't open the old copy; the next config brings them back.
* **When the master is unreachable.** After `STATUSLY_AGENT_MASTER_GRACE` (default 2 minutes) without a successful call, the agent sends `master_unreachable` to every local alert channel. From then on it sends the `monitor_down` and `monitor_up` alerts of its own monitors itself, as the master would (down from up or pending with the reason, up after down with the downtime), each to the local alert channels the monitor links to, and marks the result `notified_locally`. It knows only its own location's state, so the alert of a monitor that also runs from elsewhere says so: "API is down, seen from agent-ams only: timeout". A change it made during the grace period, whose result the master doesn't have yet, is sent then too. When a call succeeds again it sends `master_reachable`, and the master sends the alerts again.
* **No duplicates.** The master records a `notified_locally` result as usual but logs its alert to the agent's local alert channels as sent by the agent (see [Syncing](#syncing)), so each alert goes out once. While the master answers, the agent sends nothing itself.
* **Maintenance.** The config carries every enabled [maintenance window](public-pages.md#maintenance-windows) in effect or still to come that covers the agent's monitors, as `{"id", "title", "recurrence", "starts_at", "duration_minutes", "weekdays", "day_of_month", "time_zone", "ended_occurrence", "monitor_ids"}`. The agent works out when each is in effect with the same code as the master (`internal/maintenance/schedule`); a monitor in one sends no alerts and stays `pending`, so it starts over when the window ends.
* **Sending.** Each channel's alerts go out in order, each tried up to 10 times, from 15 seconds apart doubling up to 5 minutes (longer when the receiver asks, as with a rate limit). The agent has the same channel types as the master. These alerts wait in memory only: those still unsent when the agent stops are lost, and an agent restarted during an outage sends `master_unreachable` again.

### Publicly reachable agents

An agent stopping says nothing about its server: the server may be down, or only the agent process or its outbound network stopped. For an agent marked **publicly reachable**, Statusly checks the host from outside to tell the two apart. The agent still opens no listening port: the check targets the host itself or a service on it (SSH, a website), never the agent.

* **Settings.** `host_check` is `{"method", "address", "port", "url", "expected_status", "locations"}`: `ping` or `tcp` (with `port`) on `address` (a hostname or IP), or `http` on `url`, which must answer `expected_status` (default `200`). `locations` are the places it runs from, `master` by default, plus other agents (never the agent itself). Problems answer `422` under `host_check.<field>`. In answers it also has `monitor_id`, `status` and `status_since`.
* **A monitor of its own.** Turning it on creates a linked monitor ("Host of <agent>") with the [ping](monitoring.md#ping-monitors), [TCP](monitoring.md#tcp-monitors) or [HTTP](monitoring.md#https-monitors) checker, every 5 minutes with 2 retries, rule `all`: the host is down only when every location that counts finds it down, so trouble with the master's own network doesn't blame the host. It runs all the time, so the host has uptime history. `monitors.host_of_agent` links it; the agent's settings own it, so the monitor routes answer `409` with `"code": "host_monitor"` to edits, pauses and deletes. It links no channels and queues no alerts of its own: its answer is part of the agent's alerts. Renaming the agent renames it; turning the check off or revoking the agent deletes it.
* **When the agent goes offline.** `mark_agents_offline` holds the offline alert back (`agents.host_probe` is `pending`), and right after it the housekeeping job `probe_agent_hosts` has the master check the host at once, up to retries + 1 tries a few seconds apart, each recorded as a check of the master location. Any location that reached the host since the agent's last call (the master's probe, or another agent's check) makes it **reachable**; the master's probe failing every try makes it **unreachable**. A check that doesn't run from the master waits until every location that counts has checked, or one interval and 2 minutes, then answers from what it has (`unknown` with nothing at all). The answer sends one alert, `agent_offline_host_reachable` ("Agent X is offline, but its host is still reachable. The agent process or its outbound network failed.") or `agent_offline_host_unreachable` ("Agent X is offline and its host is unreachable: connection refused. The server is probably down."), or the plain `agent_offline` for `unknown`, to the channels the agent's alerts go to.
* **When it comes back,** `agent_online` says how long it was offline and what the check saw ("It was offline for 12 minutes. Its host stayed reachable."). An agent that comes back before the answer gets the plain `agent_offline` first, then `agent_online`.
* **History.** Every status change and every answer is a row in `agent_events`, shown by `GET /api/agents/{id}/events` and the agents page.
* **Without the setting** nothing changes: the offline alert is the plain `agent_offline`, sent at once.

### The agents page

`/admin/agents` in the web app (`app/(app)/admin/agents/`) lists every agent with its status, when it was last seen, its version and host (hostname, OS and architecture). A pending agent shows until when its token is valid, or that it expired; an agent with local alerts on shows a **Local alerts** badge, so it is clear which agents hold channel secrets. **Add agent** asks for a name, then shows the token once with the commands to copy: the install script's for a Linux service (the default), the compose commands for Docker and the Helm command for Kubernetes (see [Installing an agent](#installing-an-agent)). Each row's menu makes a new enrollment token, renames the agent, sets its local alerts, sets whether it is publicly reachable, shows its history, or revokes it after asking (its monitors move to this server). **Publicly reachable** opens a dialog with a switch, the check (ping, TCP port or HTTP URL; the address starts as the one the agent last called from) and the places to check from (this server and other enrolled agents). An agent with the check shows a **Host reachable**, **Host unreachable** or **Checking host** badge next to its status, which follows the check's `monitor_state` events; the [server pages](monitoring.md#servers) show it too, next to an offline agent's status. **History** lists the agent's events with the check's message. **Local alerts** opens a dialog with a warning that the channels' secrets are copied to the agent's server, a switch, and the channels to pick from (a channel that is off is marked so); it can't be turned on without a channel. The status follows `agent_state` events live, and the list is read again on every reconnect of the event stream. The sidebar links to it for admins only.
