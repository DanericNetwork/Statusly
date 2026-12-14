# Alerts

Email and every notification channel. Back to the [README](../README.md).

* [Email](#email)
  * [The outbox](#the-outbox)
* [Notifications](#notifications)
  * [The notification outbox](#the-notification-outbox)
  * [The notifications page](#the-notifications-page)
  * [Webhooks](#webhooks)
  * [Discord](#discord)
  * [Slack](#slack)
  * [Telegram](#telegram)
  * [ntfy](#ntfy)
  * [Gotify](#gotify)
  * [Email alerts](#email-alerts)
  * [Web push](#web-push)

## Email

`backend/internal/mail` sends email over SMTP with the standard library's `net/smtp`: sign-in links, password resets and [email alerts](#email-alerts). Rendering and sending live in `backend/internal/mail/smtpmail`, which takes the SMTP settings it is given and imports no database code, so an [agent](agents.md#local-alerts) can send email alerts too; `internal/mail` adds the outbox and reads the settings. Email is **set up** once `smtp_host` and `smtp_from` are filled in; until then nothing is sent and `GET /api/auth/options` answers `"email_links": false`.

* **Settings.** The setup wizard's `email` step and the Email tab of `/admin/settings` hold the `smtp_*` settings (see [Settings](users-and-settings.md#settings)). They are read for every mail, so a change applies at once. `smtp_tls` is `starttls` (upgrade a plain connection, usually port 587; refused when the server doesn't offer it), `tls` (encrypted from the start, usually port 465) or `none`. The server's certificate must be valid for `smtp_host`. Without encryption the password is only sent to `localhost`. Sign-in uses `PLAIN`, or `LOGIN` when the server offers only that.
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
* **Events.** A monitor going down (from `up`, `degraded` or `pending`) sends `monitor_down` with the reason of the failed check, and for a monitor with several [locations](monitoring.md#locations) the ones that are down. A monitor coming back from `down` (to `up`, or to `degraded`: no longer down by its rule) sends `monitor_up` with how long it was down. The first success after `pending` sends nothing, and neither does `degraded` from `up`. There is no separate flapping protection: a monitor's `retries` decide when it goes down. A monitor in maintenance sends nothing; a [maintenance window](public-pages.md#maintenance-windows) that asks for it sends `maintenance_started` and `maintenance_ended` once each, to every enabled channel of the monitors it covers. An [agent](agents.md#agents) that goes offline sends `agent_offline` (for a [publicly reachable](agents.md#publicly-reachable-agents) one `agent_offline_host_reachable` or `agent_offline_host_unreachable` instead), and `agent_online` when it calls again, once to every enabled channel of the monitors that run on it. An agent with [local alerts](agents.md#local-alerts) sends `master_unreachable` and `master_reachable` itself, to its local alert channels. A failed [scheduled export](data.md#scheduled-exports) sends `export_failed`, with the reason, to every enabled default channel.
* **Server alerts.** A [server monitor](monitoring.md#server-monitors) whose alert for a metric is `notify` sends `server_alert` once a value has been past its threshold for the alert's minutes ("web-1: disk /data is 93% full (threshold 90%)."), and `server_alert_resolved` with how long it lasted when it is back under ("web-1: CPU is back under its threshold of 90%. It was over for 12 minutes."). With `notify_reboot` on, a restart of the server sends `server_rebooted` ("web-1: the server restarted. It has been up for 3 minutes."). They go to the monitor's enabled channels; the monitor's status doesn't change.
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
* **The delivery log.** Sent and given-up rows stay, so they show what was delivered. The housekeeping job `prune_notifications` deletes them after `retention_raw_days`. The monitor page reads them with `GET /api/monitors/{id}/notifications` (see [Monitors](monitoring.md#monitors)).
* **Live.** After each try the worker sends `NOTIFY notification_result` with `{"id", "monitor_id", "channel_id", "status"}`, `status` being `sent`, `retrying` or `failed`; [`GET /api/events`](monitoring.md#live-updates) passes it on. The outcome is stored first, so a failed `NOTIFY` is only logged.

### The notifications page

`/notifications` in the web app (`app/(app)/notifications/`) lists every channel by name, with its type icon, its target (the webhook's host, a Discord or Slack channel's masked URL, a Telegram chat ID, an ntfy channel's host and topic, or a Gotify server's host), a "Default" badge and a switch that turns it on or off at once. Each row's menu edits it, sends it a test as stored (`POST /api/notifications/channels/{id}/test`) or deletes it after asking. A new install shows an empty state with an "Add channel" button. The sidebar links to it for every signed-in user.

**The channel dialog** (`components/notifications/channel-dialog.tsx`) has a type picker (new channels only), the name, the type's own fields, and the on and default switches. The picker reads `GET /api/notifications/types` and turns off a type that isn't available, with the reason in place of its description (for email: an admin fills in the SMTP settings on the Email tab of `/admin/settings`). "Send test" checks the type's fields, then sends them with `POST /api/notifications/test` (with `channel_id` on an edit, so a saved secret left empty is used). A failed test shows the backend's error in a toast, and `fields` land on the matching fields. A saved secret is shown only as its mask: leave the field empty to keep it, or turn on "Remove the saved secret".

**Channel types** are a registry in `components/notifications/types/`, like [monitor types](monitoring.md#the-dashboard): one file per type exports a `ChannelTypeDef` (`registry.ts`) with its icon, the zod schema and defaults of its config form, the conversions between the API's config and the form's, the config settings the backend reports errors for, its fields component and a short target for the list. To add a type, add its notifier in `backend/internal/notify`, its file here, list it in `CHANNEL_TYPES` (`types/index.ts`) and add its name and description under `ChannelTypes` in the message files, plus an `unavailable` message if it can need setting up first. The first type in `CHANNEL_TYPES` is picked for a new channel, so it must need nothing set up.

### Webhooks

The `webhook` type sends every message as a `POST` with a JSON body.

| Setting | What it is |
| -- | -- |
| `url` | Required. An `http://` or `https://` URL, at most 2048 characters, without credentials in it. |
| `headers` | Optional. Extra request headers. They are stored and shown as entered, so they are not secret. |
| `secret` | Optional, at most 256 characters. Signs the body. Stored encrypted and shown masked. |

The body is `{"event", "monitor", "maintenance", "agent", "breach", "status", "message", "reason", "downtime_seconds", "time", "url"}`; the locations a monitor is down from, and an agent's "seen from … only", are in `message`:

* `event` is `monitor_down`, `monitor_up`, `server_alert`, `server_alert_resolved`, `server_rebooted`, `maintenance_started`, `maintenance_ended`, `agent_offline`, `agent_online`, `master_unreachable`, `master_reachable`, `export_failed` or `test`.
* `monitor` is `{"id", "name"}`, or `null` for a test, a maintenance window, an agent or a scheduled export.
* `maintenance` is `{"id", "title"}` of the window for `maintenance_started` and `maintenance_ended`, and left out otherwise; `agent` is `{"id", "name"}` for `agent_offline`, `agent_online`, `master_unreachable` and `master_reachable`, and left out otherwise.
* `breach` is `{"metric", "mount", "value", "threshold"}` for `server_alert` and `server_alert_resolved`, and left out otherwise: `metric` is `cpu`, `memory`, `swap`, `disk` or `load`, `mount` names a disk (left out for the others), `value` is the percentage (the 1-minute load average for `load`) at the alert, or once back under, and `threshold` the threshold.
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

The routes need a session; writes need the CSRF token. They share the `/api/push/` prefix with the [push monitors](monitoring.md#push-monitors)' `/api/push/{token}`; these literal paths win, and a push token can't be one of them.

| Route | Who | What it does |
| -- | -- | -- |
| `GET /api/push/vapid-key` | signed in | `{"public_key"}`: the VAPID public key, base64url, for `applicationServerKey` |
| `GET /api/push/subscriptions` | signed in | `{"subscriptions"}`: the user's own devices, newest first, each `{"id", "endpoint", "user_agent", "created_at"}` |
| `POST /api/push/subscriptions` | signed in, CSRF | `PushSubscription.toJSON()`: `{"endpoint", "keys": {"p256dh", "auth"}}` → `201 {"subscription"}`. The endpoint must be `https`, at most 2048 characters; `p256dh` a P-256 public key and `auth` 16 bytes, both base64url. `422` with `fields`. An endpoint that is already stored moves to this user with the new keys (one browser, one row), with the request's `User-Agent` |
| `DELETE /api/push/subscriptions/{id}` | signed in, CSRF | Removes one of the user's devices → `204`; `404` for an unknown id or another user's |
| `GET /api/push/recipients` | signed in | `{"users"}`: every active user for the channel form, by email, each `{"id", "email", "role", "devices"}` |

The table `push_subscriptions` holds one row per device: `user_id`, the unique `endpoint`, the browser's keys `p256dh` and `auth` (they only let the server encrypt for that browser, so they are stored as is), `user_agent` and `created_at`. A user's devices go with the user.
