# Monitoring

Monitor types, locations, the check engine, stats and live updates. Back to the [README](../README.md).

* [Monitors](#monitors)
  * [Locations](#locations)
  * [The dashboard](#the-dashboard)
  * [The monitor page](#the-monitor-page)
  * [The check engine](#the-check-engine)
  * [HTTP(S) monitors](#https-monitors)
  * [TCP monitors](#tcp-monitors)
  * [Ping monitors](#ping-monitors)
  * [DNS monitors](#dns-monitors)
  * [Docker monitors](#docker-monitors)
  * [Push monitors](#push-monitors)
  * [Server monitors](#server-monitors)
  * [Servers](#servers)
  * [Uptime stats](#uptime-stats)
* [Live updates](#live-updates)

## Monitors

A monitor says what to check, how often and from where. The routes live in `backend/internal/monitor`. One instance is shared, so every signed-in user sees and changes every monitor; the routes need a session, writes need the CSRF token, and the gate answers `503` until setup is finished.

* **Types are Go code.** A monitor's `type` names a checker in `backend/internal/check`, registered by name in a `check.Registry` in `serve`; there is no table of types. `config` is a JSON object with that type's own settings, which its checker's `Validate` checks before anything is stored, and its `Check` uses to check the target (see [The check engine](#the-check-engine)). A problem with one setting comes back under `fields` as `config.<setting>`, a problem with the whole config as `config`. An unknown type answers `422` with `fields.type`. The package imports no database code, so the agent can reuse the checkers.
* **Secrets in a config**, such as a password, are the settings the type's checker names in `Secrets()` (`check.SecretHolder`). They are stored encrypted with `crypt.Box` (context `monitor_config:<setting>`), the API shows them masked (`crypt.Mask`), and the check engine decrypts them right before a check. To keep a secret when editing a config, leave it out; send `""` or `null`, or drop the object that holds it, to remove it. Sending the mask back answers `422` under `config.<setting>`. A secret that no longer decrypts (another `APP_SECRET_KEY`) shows as `…`, and its checks are down ("the stored secret …: can't decrypt with this APP_SECRET_KEY").
* **Limits.** `interval_seconds` is 20 to 86400 (default 60), `timeout_seconds` is at least 1 and shorter than the interval (default 10), `retries` is 0 to 10 (default 0): the failed checks in a row a monitor tolerates before it goes down. A `name` has 1 to 100 characters. `tags` are trimmed, with empty ones and repeats dropped; at most 20, of at most 40 characters each.
* **Public URL.** `public_url` is the address [status pages](public-pages.md#status-pages) show for the monitor when a page turns `show_url` on, in place of the one it checks: a website for a `tcp`, `ping` or other monitor that checks no web address, or a homepage for an `http` monitor that checks a health endpoint. It is shown as typed, so it must be an `http` or `https` URL with a host and without a user or password, at most 2048 characters, else `422` under `fields.public_url`. It is trimmed; `""` removes it, and a PATCH without it keeps it. Stored in `monitors.public_url` (`NULL` for none).
* **Status** is `pending` (not checked yet), `up`, `down`, `degraded` (some of its [locations](#locations) are down, but not enough for its rule), `paused` or `maintenance` (in a [maintenance window](public-pages.md#maintenance-windows)); `status_since` says since when. A new monitor is `pending`.
* **Pausing** sets the status to `paused`; the check engine claims no paused monitor. **Resuming** sets it to `pending` and starts over: due at once, with no failed checks counted. Both are recorded in `monitor_events` and sent as `monitor_state`, like a change the check engine makes. Pausing a paused monitor, or resuming a running one, changes nothing.
* **Testing a draft.** `POST /api/monitors/test` runs a draft's check once before it is saved, so a mistake in its settings never counts against its uptime. Nothing is stored: no monitor, no result, no status change, no alert. Only the settings the check uses are validated (`type`, `config`, `timeout_seconds`), so a draft without a name can be tested. The timeout is capped at 30 seconds (`MaxTestTimeout`). `POST /api/monitors/{id}/test` tests an edit of a stored monitor: the draft is applied like a `PATCH`, so a field or secret left out is the stored one, and the monitor itself doesn't change. A push monitor waits for pushes, and a docker or server monitor checks the server its agent runs on and keeps what it saw between checks there, so neither can be tested (`422` under `fields.type`).
* **Where a test runs.** `?location=` picks it, whatever locations the monitor itself runs from: `master` (this server, also when it is left out) or an agent's id. An agent must be online (`422` under `fields.location` for an unknown, pending or offline agent, or anything else). A test on an agent goes through the `agent_tests` table, since the agent may poll another backend: the request queues the test with its config sealed like a monitor's and sends `NOTIFY agent_tests_queued`, the agent takes it from its [test poll](agents.md#syncing), runs it and posts the result, and the request, which reads the row every 200 ms, answers that and deletes the row. An agent that doesn't take the test within 10 seconds (`AgentTestPickup`: it is reconnecting, or older than tests), or doesn't answer within the timeout plus 5 seconds after, gets `422` under `fields.location` instead. A row left by a backend that stopped meanwhile is deleted by the next test queued, once it is 10 minutes old. Exports leave the table out.
* **Changes wake the check engine.** Every write sends `NOTIFY monitors_changed` (payload: the monitor's id) in its transaction, so listeners hear it on commit and a refused write sends nothing. A shorter interval applies from now, not only once the old one ends.

| Route | Who | What it does |
| -- | -- | -- |
| `GET /api/monitors` | signed in | `{"monitors"}`, by name |
| `POST /api/monitors` | signed in, CSRF | `{"name", "type", "config", "interval_seconds", "timeout_seconds", "retries", "tags", "channel_ids", "locations", "confirmation", "public_url"}`; `name` and `type` are required; without `channel_ids` the monitor gets the default channels, without `locations` it runs on the master, without `confirmation` it is `quorum` → `201 {"monitor"}`; `422` with `fields` (`channel_ids` for an unknown channel; `locations` for none, more than 10, an unknown agent, a push monitor on an agent, a docker or server monitor on the master or on more than one agent, or a second server monitor on one agent; `confirmation` for another rule; `public_url` for an address that isn't [one](#monitors)) |
| `POST /api/monitors/test` | signed in, CSRF | The body of `POST /api/monitors`, with `?location=` (`master` by default, or an online agent's id); runs its check once there without saving anything (see [Testing a draft](#monitors)) → `{"result": {"status", "latency_ms", "message"}}`; `422` with `fields` (`type`, `config`, `config.<setting>`, `timeout_seconds` or `location`) |
| `GET /api/monitors/{id}` | signed in | `{"monitor"}`; `404` for an unknown id |
| `PATCH /api/monitors/{id}` | signed in, CSRF | The same fields as `POST`; a missing one stays as it is, and `channel_ids` and `locations` replace the monitor's. The result is checked as a whole, so a new `type` needs a `config` that fits it. A location added starts over there: pending, due at once; a location removed stops being checked, and its results stay. The other locations keep their state, and the status is derived again → `{"monitor"}`; `400` without any field, `422` with `fields`, `404` for an unknown id |
| `POST /api/monitors/{id}/test` | signed in, CSRF | The body of `PATCH`, applied to the stored monitor without changing it, with `?location=` as above; runs the check once → `{"result"}` as above; `422` with `fields`, `409` (`"code": "host_monitor"`) for an agent's host monitor, `404` for an unknown id |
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
| `GET /api/monitors/summary` | signed in | `{"monitors"}`, by name: each `{"id", "name", "url", "status", "status_since", "uptime_24h", "uptime_30d", "last_check", "uptime_bar"}` (`url` is the address a status page may show: the monitor's `public_url`, or else an `http` monitor's address, else `null`), read in two queries for the dashboard (see [Uptime stats](#uptime-stats)) |

A monitor is `{"id", "name", "type", "config", "interval_seconds", "timeout_seconds", "retries", "paused", "tags", "channel_ids", "locations", "confirmation", "public_url", "status", "status_since", "created_at", "updated_at"}`, and for a push monitor also `"push_token"` and `"push_url"` (`PUBLIC_URL` + `/api/push/` + the token). `public_url` is `null` without one. `channel_ids` are the ids of the notification channels its alerts go to (see [Notifications](alerts.md#notifications)). `locations` are where it runs from, master first, then the agents by id: `"master"` (this backend) and [agents](agents.md#agents)' ids, such as `"7"`. `confirmation` is the rule that derives its status from theirs (see [Locations](#locations)). Push monitors always run on the master alone, which receives the pushes. Docker and server monitors always run from one agent, since they check the server they run on (`check.AgentOnly`); an agent runs at most one server monitor, since one says all there is about its server (`check.OnePerAgent`).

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
| `server_breaches` | The [breaches](#server-monitors) going on at a server monitor's location: `metric`, `mount` (a disk's, else `''`), `since` and `alerted_at` (when its `server_alert` went out). Keyed by monitor, location, metric and mount; deleted with the location. |
| `server_boots` | When the server at a server monitor's location last booted (`booted_at`), to notice a restart. Keyed by monitor and location; deleted with the location. |
| `monitor_events` | Every change of status: `from_status`, `to_status`, `at` and a `message`. Indexed like `check_results`. |

Deleting a monitor deletes its locations, results, rollups, server metrics, events and channel links with it, and removes it from every [status page](public-pages.md#status-pages), [display](public-pages.md#displays) and [incident](public-pages.md#incidents).

### The dashboard

`/monitors` in the web app (`app/(app)/monitors/`) is the home page: `/` redirects there (`redirects()` in `next.config.ts`).

* **What it shows.** Every monitor, grouped by tag (a monitor shows under each of its tags, untagged ones last; without any tags it is one list), with its status dot, name (a link to [its page](#the-monitor-page)), target, type, last latency and the last 24 hours as one bar per hour with the share of checks that were up. A monitor in a [maintenance window](public-pages.md#maintenance-windows) has a blue dot and a "Maintenance" badge; a `degraded` one an amber dot and a "Degraded" badge. A monitor that runs from anywhere but this server alone says where ("from This server and Amsterdam"). Search matches the name, the target and the tags; the status chips, the tag and the type filter narrow the list. A new install shows an empty state with an "Add monitor" button.
* **How it loads.** `GET /api/monitors` and `GET /api/monitors/summary` together, again on every (re)connect of the event stream, and again when an event names a monitor the page doesn't know (one added in another tab).
* **Live.** `check_result` sets the last latency and counts the check in its hour of the bar (as up unless `monitor_down`, as the rollups count it), so the bar and its percentage move with every check instead of trailing by the rollups' 5 minutes. `monitor_state` sets the status, a pause or resume in another tab included. A load that answers after a newer event keeps the event's check.
* **Actions.** Edit opens the editor; pause and resume apply at once; delete asks first.

**The editor** (`components/monitors/monitor-editor.tsx`) is a sheet with a type picker (new monitors only), name, tags, **Public URL** (optional: the [address status pages show](#monitors)), the type's own fields, the check settings (interval, timeout, retries; a push monitor has no timeout), **Run from** (a checkbox per location: this server and the online agents, from `GET /api/agents`, plus any offline or not-yet-enrolled agent the monitor already runs from, marked; hidden for push monitors, which run on this server), **Confirm down when** (the [rule](#locations), shown once two or more locations are picked, with a line on what the chosen one means) and the notification channels. An agent-only type (docker, server) runs from one agent, picked from a select; it can only be picked once there is an agent; picking it moves **Run from** to an agent (an online one first), and **Run from** leaves this server out, unless the monitor is there now because its agent was revoked. The form checks the backend's limits before sending, and the backend's `422` `fields` land on the matching fields, `config.<setting>` included; a problem without a field of its own, such as `config`, shows in a toast. A saved secret is never shown: leave its field empty to keep it.

**Test** in the editor's footer runs the check once with the settings in the form, through `POST /api/monitors/test` (or `/{id}/test` for an edit, so an empty secret field tests with the saved secret). It first checks the type's fields and the timeout, not the name. Once an agent is online, a **Test from** select beside the button picks where the test runs: this server (the default) or an online agent. The result shows above the footer: the status dot, up or down, the response time and the check's message, with a note on where it ran once and that it counts toward no uptime, and, for a test from this server, that agents can see another result when the monitor runs from agents only. Why an agent couldn't run it shows as a toast. Changing the type, its fields or the timeout clears the result, and a test still running is dropped. Push, docker and server monitors have no Test button.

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
* **Outages.** From `GET /api/monitors/{id}/outages`, newest first: each event that took the monitor `down` is an outage, and the next event of the monitor ends it, whatever it changed to (`up`, `paused`, …). Each row has its start, end ("Ongoing" while it lasts), duration, the check's message and "Create incident" (see [Incidents](public-pages.md#the-incidents-pages)). "Show more" reads the next page.
* **Notifications.** From `GET /api/monitors/{id}/notifications`, newest first: when each alert was queued, its event (down, back up, or for a server monitor a server alert, back to normal or a restart), the channel, how its delivery went (queued, retrying with the next try, sent with the number of tries, or failed) and the last error. "Show more" reads the next page.
* **Latest checks.** From `GET /api/monitors/{id}/results`, 25 a page, with "Newer" and "Older". Each check shows where it ran from ("This server" or the agent's name). A location filter (all locations, or one of the monitor's) reads `?location=` and goes back to the first page. A check taken during maintenance has a "Maintenance" badge.
* **Live.** `monitor_state` sets the status and reads the first page of outages and notifications again, so a new outage and its alerts appear at the top. `notification_result` for this monitor reads the first page of notifications again, so a send shows as it ends. `check_result` adds the check to the 24-hour chart and, while the first page of checks is shown, reads it again. A later page stays as it is. Every (re)connect of the event stream reads everything again.

### The check engine

`statusly serve` runs the check engine (`Worker` in `backend/internal/monitor`) on every backend. It checks each monitor's `master` location; an agent checks the monitors that run on it and sends the results back (see [Agents](agents.md#agents)), and they are recorded the same way.

* **Checkers.** A `check.Checker` has `Validate(config)` and `Check(ctx, config) Result`. A `Result` is `up` or `down`, a latency and a short message. `check.Run` runs one check under the monitor's `timeout_seconds` and cleans up the result: a panic is logged with its stack and becomes `down` ("the check crashed: …"), a result without a valid status is `down`, the message is cut to 200 characters (only a short reason is kept, never a response body), and a checker that doesn't measure its latency gets how long `Check` took. A monitor whose type is no longer registered is `down` ("unknown monitor type"). A monitor of an agent-only type (`check.AgentOnly`, such as docker) is never checked on the master: one that lands there because its agent was revoked is `down` ("this monitor type runs from an agent; choose one in its settings") until it moves to an agent. Checkers share a few helpers, so every type reads its config and words its failures the same way: `check.Decode` reads a config, refuses unknown settings and turns a setting of the wrong kind into a field error; `check.TimeoutReason` and `check.NetReason` give the messages for a timeout and for DNS and connection failures.
* **Claiming.** The engine claims due `monitor_locations` rows of location `master`, as many as it has free slots (`check_concurrency`, read before every claim, so a change applies at once). The claim takes the rows with `FOR UPDATE SKIP LOCKED` and moves each `next_run_at` to the claim time plus the interval in the same statement. Two backends therefore never check a monitor twice, and a backend that dies mid-check delays that monitor by at most one interval. Paused monitors are never claimed.
* **Waking.** The engine `LISTEN`s on `monitors_changed`, so a new, edited or resumed monitor is checked right after the commit. Otherwise it sleeps until the next location is due, at most a minute.
* **Recording.** Each result is written in one transaction: a `check_results` row, the location's new state, and the monitor's status, derived from its locations with its rule (see [Locations](#locations); with one location the two are equal). A status change also writes a `monitor_events` row with the result's message. A monitor paused or deleted while it was checked keeps nothing from that check. A monitor in maintenance keeps its status: the result is written with `maintenance` set and the location's state moves on, but there is no status change, event or alert (see [Maintenance windows](public-pages.md#maintenance-windows)).
* **State machine.** `backend/internal/check/state` turns a location's state and its failed checks in a row into the next state for each result, with no database code, so the agent applies the same rules. One success makes a location `up` and clears its failures. A failure counts; on failure `retries + 1` in a row the location goes `down`. Until then it keeps its state, so a new monitor with `retries = 2` stays `pending` through two failures and goes down on the third.
* **Notifications.** In the result's transaction, so listeners hear them on commit; pausing and resuming send `monitor_state` too. Browsers get them through [live updates](#live-updates):

  | Channel | When | Payload |
  | -- | -- | -- |
  | `check_result` | Every result | `{"monitor_id", "location", "checked_at", "status", "latency_ms", "message", "maintenance", "monitor_down"}`; `latency_ms` is `null` when the result measured none (a push without `ping`, a missed push); `maintenance` is `true` for a check during maintenance; `monitor_down` says whether the monitor as a whole counted as down by its [rule](#locations) at this check, which is what uptime counts |
  | `monitor_state` | The monitor's status changes | `{"monitor_id", "from", "to", "at", "message"}` |

* **Move mode.** During a [move](data.md#move-mode) the engine claims nothing; a cancel wakes it at once.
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

Type `docker` (`backend/internal/check/dockercheck`) checks that a container on an agent's server is running, and when asked, healthy. It runs only from one [agent](agents.md#agents): it checks the server it runs on, so the master refuses it at its own location or at several (`422` with `fields.locations`). Only `container` is required:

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
* **Containers in the editor.** Before each config poll the agent lists the server's containers (`GET /containers/json?all=1`) and sends their names to `PUT /api/agent/v1/containers` when they changed (see [Syncing](agents.md#syncing)). The editor reads them from `GET /api/agents/{id}/containers` for the agent under **Run from** and offers them as suggestions in the container field; it also says when the agent can't list them, and why. Any other name can still be typed.
* **Tests** run the checker against saved Docker Engine 29.8 answers in `testdata/` (`dockercheck_test.go`): running, healthy, unhealthy, health starting, exited, paused, restarting, created and an unknown container, over the unix socket and TCP.

> [!WARNING]
> Access to the Docker socket is root on that server: whoever can use it can start a privileged container. Don't mount `/var/run/docker.sock` into the agent. The [agent's compose file](agents.md#installing-an-agent) runs [`tecnativa/docker-socket-proxy`](https://github.com/Tecnativa/docker-socket-proxy) for it, with only `CONTAINERS=1` (read-only `GET` on `/containers`), on an `internal` network that only the agent reaches, and points the agent at it with `DOCKER_HOST=tcp://docker-proxy:2375`. An agent installed as a [Linux service](agents.md#installing-an-agent) uses the socket itself: `--docker` adds its user to the `docker` group.

### Push monitors

Type `push` (`backend/internal/check/pushcheck`) is a heartbeat, for cron jobs, backups and services behind a firewall: they call a URL, and the monitor goes down when the calls stop. Its one setting:

| Setting | Default | What it does |
| -- | -- | -- |
| `grace_seconds` | `60` | 0 to 86400: how late a push may be, after the interval, before it counts as missed |

* **The push URL** is `PUBLIC_URL/api/push/{token}`. Each push monitor gets a random token (`rand.Text`, 26 characters) when it is created or becomes a push monitor; it loses it when it changes to another type. `POST /api/monitors/{id}/push-token` makes a new one, and the old URL answers `404` at once.
* **A push** is `GET` or `POST /api/push/{token}` with an optional query: `status` (`up`, the default, or `down`), `msg` (the result's message, cut to 200 characters; a down push without one says "The push reported down.") and `ping` (a latency in milliseconds, 0 or more). The body is ignored. It needs no session or CSRF token, and the [setup gate](users-and-settings.md#first-run-setup) keeps it closed until setup is finished. An unknown token answers `404`, a bad `status` or `ping` `400`. A paused monitor keeps nothing, but the push still answers `200`, so a job doesn't fail while its monitor is paused.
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

Type `server` (`backend/internal/check/servercheck`) runs only on an [agent](agents.md#agents), one per agent: at each check the agent samples the server it runs on and sends the sample with the result. A value past its threshold for long enough either sends a server alert or takes the monitor down, as its alert says. It needs Linux; on another OS the check is down, "Server monitors need Linux; this agent runs on …". Its settings, all optional:

| Setting | Default | What it does |
| -- | -- | -- |
| `cpu_percent` | `90` | 0 to 100: CPU use above it is a breach; `0` turns it off |
| `memory_percent` | `90` | 0 to 100: memory use above it is a breach; `0` turns it off |
| `swap_percent` | `0` (off) | 0 to 100: swap use above it is a breach; a server without swap never breaches it |
| `disk_percent` | `90` | 0 to 100: a disk fuller than it is a breach; `0` turns it off. Applies to every mount without an entry in `disks` |
| `disks` | none | Up to 32 `{"mount", "percent"}`: a threshold of its own for one mount point (an absolute path, each once); `percent` `0` ignores that mount |
| `load` | `0` (off) | 0 to 1000: a 1-minute load average above it is a breach |
| `alerts` | see below | Per metric (`cpu`, `memory`, `swap`, `disk`, `load`) `{"action", "for_minutes"}`: what a breach does once it has lasted `for_minutes` (0 to 1440). `action` is `notify` (default), `down` or `off`. `for_minutes` defaults to 5, and to 0 for `disk`. One `disk` alert covers every mount |
| `notify_reboot` | `true` | Sends `server_rebooted` when the server restarted |

* **Alert actions.** `notify` keeps the monitor up and sends the server alert `server_alert` to the monitor's notification channels once a breach has lasted `for_minutes`, then `server_alert_resolved` with how long it lasted when it ends (see [Notifications](alerts.md#notifications)). `down` takes the monitor down once a breach has lasted `for_minutes`, with the usual `monitor_down` and `monitor_up` alerts. `off` doesn't watch the metric at all: no breach, nothing red on the server pages, whatever its threshold. Monitors made before migration 39 got `down` after 0 minutes for every metric and `notify_reboot` off, so they kept going down at the first breach; a new monitor notifies.
* **How long a breach lasted** is counted from the first sample past the threshold to the current one; a sample back under it ends the breach, and the next one past it starts over. The master keeps the breaches going on in `server_breaches`, per monitor and location, and works each result's status out again from them with `servercheck.Assess`, the code the agent runs too. So an agent that restarts, and forgets when its breaches started, doesn't move the time. The agent's own count only matters for its [local alerts](agents.md#local-alerts) while it can't reach the master; server alerts aren't sent locally.
* **Restarts.** The master keeps when each server booted (the sample's time minus its uptime) in `server_boots`. A boot more than 2 minutes later than the one before is a restart; the first sample is none.
* **Maintenance.** A monitor in maintenance keeps track of its breaches but sends no `server_alert` or `server_rebooted`. A breach still going on after the maintenance sends its alert at the next sample; the end of an alert sent before the maintenance is still sent.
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
* **Messages.** A result's message has a sentence per breach, such as "Disk /data is 96% full (threshold 95%).", also while the monitor stays up; the reason of `monitor_down` is that message. With `down`, the monitor goes down after `retries` + 1 such checks in a row once the breach has lasted its time, and comes back up at the first check without a breach that acts. A message without breaches sums up the sample, such as "CPU 12%, memory 40%, load 0.52, fullest disk / at 71%."
* **In a container.** The agent then reads the container's `/proc` and file systems. Mount the host's root read-only with `rslave`, so mounts below it (`/boot`, `/data`) show too, also ones made later, and point `HOST_PROC` and `HOST_ROOT` at it, so it reads the host's view: `/proc/1/…` is then the host's first process, so its mounts and network are the host's, and each mount point is read under `HOST_ROOT`. The [agent's compose file](agents.md#installing-an-agent) does this: `/:/host:ro,rslave` with `HOST_PROC=/host/proc` and `HOST_ROOT=/host`.
* **Storing.** The master stores each sample with its result, in the same transaction, in `server_metrics`. A sample that isn't sane (a negative or infinite number, CPU above 100%, more than 32 disks or interfaces) is logged and skipped; the result still counts. `build_rollups` sums the samples up into `server_metric_rollups` with the check rollups, and each mount and interface per hour into `server_disk_rollups` and `server_interface_rollups` for the [server pages](#servers); `prune_check_results` and `prune_check_rollups` prune them with the results and rollups (`retention_raw_days`, `retention_rollup_days`).
* **Revoking the agent** moves its server monitor to the master like its other monitors; there it is `down` ("this monitor type runs from an agent; choose one in its settings") until it is moved to another agent. Its metrics stay.

The answer of `GET /api/monitors/{id}/server-metrics`:

| Field | What it is |
| -- | -- |
| `range`, `from`, `to`, `resolution` | As in the [stats](#uptime-stats): `raw` for `24h`, `hour` for `7d`, `day` for `30d` and `90d`. For `24h`, `from` is exactly 24 hours ago |
| `latest` | The newest sample, whatever the range, or `null` before the first: `{"checked_at", "cpu_percent", "load1", "load5", "load15", "memory_used_bytes", "memory_total_bytes", "swap_used_bytes", "swap_total_bytes", "uptime_seconds", "os", "kernel", "disks", "interfaces"}`; each disk `{"mount", "fs_type", "used_bytes", "available_bytes", "total_bytes", "used_percent"}`, each interface `{"name", "rx_bytes_per_second", "tx_bytes_per_second"}` |
| `series` | Oldest first: `{"at", "samples", "cpu_percent", "cpu_percent_max", "load1", "load5", "load15", "memory_used_bytes", "memory_total_bytes", "swap_used_bytes", "swap_total_bytes", "disk_used_percent", "net_rx_bytes_per_second", "net_tx_bytes_per_second"}`. A raw point is one sample; a bucket has the averages, the highest CPU and the fullest disk's highest percentage. `disk_used_percent` is `null` without disks; `load5` and `load15` are `null` in a bucket rolled up before they were kept (before migration 22) whose samples were pruned |

### Servers

Every [agent](agents.md#agents) runs on a server, and its [server monitor](#server-monitors) reports that server's health, so the server pages show each agent as a server. An agent without a server monitor is a server without metrics. A server monitor whose agent was revoked runs on the master and belongs to no server; its [monitor page](#the-monitor-page) still shows its metrics. The routes live in `backend/internal/monitor/servers.go`; they need a session, like the monitor routes.

* **Thresholds and breaches.** A server carries its monitor's thresholds with the defaults filled in, an off one (`0`, or its alert's action `off`) as `null`, and `breaches`: the thresholds its newest sample is past, worked out by `servercheck.Breaches`, the same code the check uses. A value is past its threshold when it is above it.
* **Ranges.** `1h` and `24h` are every sample; `7d` and `30d` are the hourly rollups, so 30 days of a sample a minute is 720 points rather than 43,200, read from the rollups' primary keys. The rollups trail the samples by up to 5 minutes, like the [stats](#uptime-stats); buckets without samples are left out.
* **Mounts and interfaces.** Each gets a series of its own: in a raw range read from the samples' `disks` and `interfaces`, else from `server_disk_rollups` (how full on average and at its fullest per hour) and `server_interface_rollups` (the average rates per hour). A mount or interface shows from its first point in the range on, so one added later starts there.
* **Live.** There is no event of its own: each sample arrives with its monitor's `check_result`, a change of status with `monitor_state`, and an agent going offline or online with `agent_state`.

| Route | Who | What it does |
| -- | -- | -- |
| `GET /api/servers` | signed in | `{"servers"}`, by agent name |
| `GET /api/servers/{id}` | signed in | `{"server"}` for the agent `id`; `404` for an unknown id |
| `GET /api/servers/{id}/metrics` | signed in | `?range=1h`, `24h`, `7d` or `30d` (default `24h`) → the history; `400` with `fields.range` for another range, `404` for an unknown id and with `"code": "no_monitor"` for an agent without a server monitor |

A server is `{"id", "name", "status", "last_seen_at", "hostname", "os", "arch", "version", "host_monitor_id", "host_status", "host_probe", "monitor", "thresholds", "latest", "breaches"}`: the agent's id, name, status (`pending`, `online`, `offline`), last call and what it reported about its host; the [host check](agents.md#publicly-reachable-agents)'s monitor and status (`null` without one) and its answer since the agent went offline; `monitor` its server monitor `{"id", "name", "status", "status_since", "interval_seconds"}` or `null`; `thresholds` `{"cpu_percent", "memory_percent", "disk_percent", "load", "disks"}` (each mount of its own `{"mount", "percent"}`, `null` when the mount is ignored; `disk_percent` is for every other mount) or `null` without a monitor; `latest` the newest sample as in `server-metrics`, or `null`; and `breaches`, each `{"metric", "mount", "value", "threshold"}` (`metric` `cpu`, `memory`, `load` or `disk`; `mount` only for a disk). The history is `{"range", "from", "to", "resolution", "series", "disks", "interfaces"}`: `resolution` `raw` or `hour`, `from` exactly the range ago for raw and the start of the first hour else, `series` as in `server-metrics`, `disks` each `{"mount", "points"}` with points `{"at", "used_percent", "used_percent_max"}`, and `interfaces` each `{"name", "points"}` with points `{"at", "rx_bytes_per_second", "tx_bytes_per_second"}`, by name, oldest first.

**The server pages** in the web app (`app/(app)/servers/`, **Servers** in the sidebar):

* **`/servers`** lists every agent by name with its status (the agent's while it is pending or offline, else its server monitor's), CPU (with the 1-minute load), memory, the fullest disk, uptime and when it was last seen. A breached value (swap too, under memory) is red with a warning sign and the row counts the breaches. An agent without a server monitor shows dashes and says so, with **Monitor this server**, which adds its server monitor with the defaults in one click: 90% CPU, memory and disks, swap and load off; CPU and memory notify after 5 minutes, disks at once; restarts notify. Each `check_result` of a listed server monitor (or from an agent without one, which may be a new one), each `monitor_state` of one, each `agent_state` and every reconnect reads the list again, one read at a time (`useCoalesced`).
* **`/servers/[id]`** shows the agent's status and server monitor (a link to its monitor page), the host (hostname, OS, kernel, architecture, agent version, uptime, interval), the newest sample with its breaches in red, and charts over `1h`, `24h`, `7d` or `30d`: CPU, load (1, 5 and 15 minutes), memory and swap, one per mount and one per interface. Each chart with a threshold draws it as a dashed red line; when the chart goes above it, the band above the line is shaded, each point above it gets a red dot and the title an "Above threshold" badge. In hourly ranges the busiest sample and the fullest the disk got are held against the threshold, since the check counts any sample above it. Lines break where no sample was taken, as on the monitor page. Each sample of its monitor reads the server and the chosen range again.
* **The monitor page** of a server monitor that runs on an agent links to its server page ("Open server page"). Both use the charts and the sample view in `components/servers/`.

### Uptime stats

Uptime is the share of checks at which the monitor as a whole was not down by its [rule](#locations): with several locations, a check of a location that fails alone counts as up. A paused monitor has no checks, so paused time counts as neither up nor down. Checks during a [maintenance window](public-pages.md#maintenance-windows) are kept but left out of the rollups, so maintenance counts as neither too, for latency as well. A failed check counts as down even while retries keep the monitor from going down.

* **Rollups.** The `build_rollups` [housekeeping](development.md#housekeeping) job sums up `check_results` into `check_rollups` (per monitor) and `check_location_rollups` (response times per location) every 5 minutes, per hour and per UTC day, the current hour and day included. It rebuilds each bucket it touches from all of its results, so building one again is safe. Each run rebuilds every bucket from the newest hourly bucket on, and from as far back as the longest monitor timeout plus a few minutes, because a result is written up to its monitor's timeout after its `checked_at`.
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

`GET /api/events` pushes changes to the browser over Server-Sent Events, so the dashboard updates the moment a check finishes, without polling. The route lives in `backend/internal/events`; the web app reads it with [`useLiveEvents()`](development.md#web-app).

* **One listener per backend.** `statusly serve` runs a hub that holds one Postgres connection and `LISTEN`s on `check_result`, `monitor_state`, `notification_result` (see [the notification outbox](alerts.md#the-notification-outbox)) and `agent_state` (see [Agents](agents.md#agents)). It fans every notification out to the streams open on that backend. Postgres delivers a notification on commit, so a rolled-back change sends nothing, and every backend hears the changes made through the others.
* **Messages.** Each event is named after its channel and carries the channel's payload as `data` (see [the check engine](#the-check-engine)): `event: check_result` then `data: {"monitor_id": 7, ...}`. The stream opens with a `: connected` comment and gets a `: keep-alive` comment every 25 seconds, so Caddy, a Cloudflare tunnel (which drops a connection silent for 100 seconds) and the browser keep it open.
* **No history.** A stream only carries what happens while it is open: read the current state when it opens. When the hub loses its listener, for example while Postgres restarts, it ends every stream, because they would miss events; it refuses new ones with `503` until it listens again (every 5 seconds). A stream more than 64 events behind is ended too, so one slow browser never holds up the others. In each case the browser reconnects and reads the state again.
* **Ending.** A stream ends when the browser closes it, on shutdown, or at the next keep-alive once the session is gone (signed out, expired or disabled).

| Route | Who | What it does |
| -- | -- | -- |
| `GET /api/events` | signed in | `200` with `Content-Type: text/event-stream`, open until one of the above; `401` when signed out, `503` while the hub isn't listening |
