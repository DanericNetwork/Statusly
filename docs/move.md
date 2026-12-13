# Moving Statusly to a new server

This guide moves a running Statusly master to a new server: every user, monitor, status page, channel, incident, setting and agent, with history. The agents keep working without enrolling again.

It assumes both servers are set up as the README's [Server](../README.md#server) section describes. It says what to do and in what order. The README explains how each part works: [Export](../README.md#export), [Move mode](../README.md#move-mode), [Agents follow the move](../README.md#agents-follow-the-move), [Restore](../README.md#restore) and [Direct transfer](../README.md#direct-transfer).

## Pick a way

You make two choices.

**How the data travels:**

| | By file | By direct transfer |
| -- | -- | -- |
| How | Download a final export from the old server, then restore it on the new one. | The new server pulls everything from the old one with a one-time transfer code. |
| Use it when | The servers can't reach each other, you want a copy of the file, or the instance is too big for one long stream. | The old server is reachable over HTTPS. You handle no file. |
| The new server needs | Its setup wizard (upload up to 100 MB behind Cloudflare), or the command line. | Its setup wizard. |

**What happens to the address:**

| | Same domain | New domain |
| -- | -- | -- |
| What changes | Only the DNS: `status.example.com` points to the new server. | `PUBLIC_URL`: the new server runs at, say, `status.example.org`. |
| Agents | Reconnect by themselves once the DNS points to the new server. | You tell the old server the new address, and the agents follow it. |
| Push monitors | Their URLs stay the same. | Their URLs change. Update every job that sends pushes. |
| Status page links | Stay the same. | Change. Redirect the old domain once the old server is off (step 9). |

Every combination works. The steps below cover all four. Steps marked **same domain** or **new domain** apply to that variant only.

## What the move costs

* **The old server freezes when the move starts.** From then on it takes no changes and sends no notifications. The web app and the public status pages stay up, read-only.
* **Monitors that the master checks itself have a gap.** Nothing checks them from the start of the move until the restore finishes on the new server, and push monitors can't take pushes. If a monitor matters, run it from an agent too.
* **Agent monitors have no gap.** Agents keep checking and buffer their results until they reach the new server. Then they upload the buffer, none missing and none twice.
* **Everyone signs in again** on the new server, with their old account. Sessions are not moved.

In the rehearsal, the freeze lasted under a minute (see [Rehearsal](#rehearsal)). Most of a real freeze is the time you need to type, plus the DNS change in the same-domain variant.

## 1. Prepare

A day or more ahead:

1. **Update the old server** to the newest release ([`docs/deploy.md`](deploy.md)). The new server must run the same release or a newer one: a server refuses an export from a newer release.
2. **New domain: update every agent** ([Update the agents](deploy.md#4-update-the-agents)). An agent older than the release that added the move hand-over can't follow it. It keeps its results and keeps trying the old address.
3. **Same domain: lower the DNS TTL** of the domain to 5 minutes or less, so the switch in step 5 spreads quickly. Do it at least one old TTL before the move.
4. **Check the agents page** of the old server: every agent you want to move should be online. An agent that is offline during the move must be pointed at the new server by hand later (step 8).
5. **Check the passphrase of the scheduled exports** is in your password manager, if you use them. It moves with the export, and the new server keeps writing exports with it.
6. **Tell your users** when the move happens. They sign in again afterwards, and nothing can be changed while it runs.

## 2. Install the new server

Do this before you freeze the old server, so the freeze stays short.

1. Set up the new server as the README's [Server](../README.md#server) section describes, steps 1 to 5: bootstrap, deploy key, checkout, `.env`, `docker compose pull && docker compose up -d`.
2. **Don't run the setup wizard yet.** The restore replaces it.
3. Write a **new `.env`**. Don't copy the old one:
   * `APP_SECRET_KEY`: a new key (`openssl rand -base64 32`). The restore encrypts every secret under the new key.
   * `POSTGRES_PASSWORD`: a new password.
   * `PUBLIC_URL`: the address the server will have after the move. Same domain: the old one. New domain: the new one.
   * The rest, such as `OFFSITE_*`, `EXPORT_*`, `SMTP_*` and `BACKUP_*`: copy them from the old `.env`. A setting in `.env` wins over the restored value.
4. Back up the new `.env` with `scripts/env-backup.sh` (see [.env](../README.md#env)).
5. Make the new server reachable for setup:
   * **New domain:** point the new domain's DNS at the new server, with `SITE_ADDRESS` set as usual. Open `https://<new domain>/setup` and check that it loads.
   * **Same domain, direct Caddy (`SITE_ADDRESS` set):** the new server can't get a certificate for the domain until the DNS points to it. Until then, leave `SITE_ADDRESS` out and set `HTTP_PORT=127.0.0.1:8080` in `.env`, so nothing is open to the internet. Run `docker compose up -d caddy`, then open the wizard through an SSH tunnel:

     ```sh
     ssh -L 8080:127.0.0.1:8080 deploy@<new server>
     # then open http://localhost:8080/setup in your browser
     ```

   * **Same domain, behind a Cloudflare tunnel:** Caddy already listens on `127.0.0.1:80` only. Don't start a tunnel on the new server yet, and open the wizard through an SSH tunnel: `ssh -L 8080:127.0.0.1:80 deploy@<new server>`, then http://localhost:8080/setup.
6. Get the setup token: `docker compose logs backend | grep setup_token`.

## 3. Move the data

Pick one of the two ways.

### By file

On the **old server**:

1. Sign in as an admin, go to `/admin/transfer`, press **Start move** and confirm. The old server freezes now.
2. Take the final export. The export card asks for a passphrase (at least 12 characters) and downloads the file. Leave **Include history** on. For a big instance, use the command line instead:

   ```sh
   cd ~/statusly
   docker compose exec backend statusly export --out /tmp/statusly.statusly   # asks for the passphrase twice
   docker compose cp backend:/tmp/statusly.statusly .
   docker compose exec backend rm /tmp/statusly.statusly
   ```

3. Copy the file to the new server, for example `scp statusly.statusly deploy@<new server>:statusly/`.

On the **new server**, restore it, in the wizard or on the command line:

* **Wizard:** open `/setup`, enter the setup token, press **Restore from an export**, upload the file, enter the passphrase. Check the summary: it should say **Final export of a move** and **History included**, and name the old server. Press **Restore** and wait for the sign-in page.
* **Command line**, for a file over 100 MB behind Cloudflare, or when you'd rather not open the wizard:

  ```sh
  cd ~/statusly
  docker compose cp statusly.statusly backend:/var/lib/statusly/transfer/
  docker compose exec backend statusly import /var/lib/statusly/transfer/statusly.statusly   # asks for the passphrase
  docker compose exec backend rm /var/lib/statusly/transfer/statusly.statusly
  rm statusly.statusly
  ```

Then delete every other copy of the file. It holds every secret of the instance, readable with the passphrase.

### By direct transfer

1. On the **old server**, at `/admin/transfer`, press **Create transfer code** and copy the code. It works once, for one hour. Nothing freezes yet.
2. On the **new server**, open `/setup`, enter the setup token, press **Transfer from another Statusly server**, paste the code and press **Connect**. Check the name, address and version it shows.
3. Press **Start transfer**. The old server freezes now and streams everything. The new server checks it, restores it and ends on the sign-in page.
4. The old server's transfer page now names the new server's `PUBLIC_URL`, however you opened its wizard.
   * **Same domain:** it says the new server kept this address, and to switch the DNS. Skip step 6.
   * **New domain:** it says **Moved to &lt;new domain&gt;**. Step 6 uses it.

If the transfer fails, the new server's database is empty again and the old server leaves move mode by itself. Create a new code and try again.

## 4. Check the new server

Sign in to the new server, through the SSH tunnel for the same-domain variant, and check:

* The dashboard lists every monitor, and **Notifications** lists every channel.
* **Status pages** lists every page, and each opens.
* **Incidents** lists the open and the resolved ones.
* **Admin → Users** lists every user.
* **Admin → Agents** lists every agent.
* **Admin → Settings** shows the right site name, public URL and email settings.
* `docker compose exec backend statusly check-db` passes.

If something is wrong, go back to the old server and press **Cancel move**: it takes changes again, its checks resume and the agents upload their buffers to it. Then fix the problem and start over from step 3, after emptying the new server's database (`docker compose down -v && docker compose up -d`).

## 5. Same domain: switch the address

1. Point the domain's DNS at the new server. Behind a Cloudflare tunnel, move the tunnel to the new server and stop it on the old one instead.
2. With direct Caddy: put `SITE_ADDRESS` back in the new server's `.env`, remove `HTTP_PORT`, and run `docker compose up -d caddy`. Caddy gets its certificate once the DNS points to the server, usually within a minute.
3. Open `https://<domain>` and check that it is the new server: the move banner is gone, and you have to sign in again.

The agents reconnect by themselves as soon as their DNS lookups reach the new server. Until then they get `503` with `moving` from the old server, and keep buffering.

## 6. New domain: hand over the agents

On the **old server**, at `/admin/transfer`, under **Tell agents the new address**, enter the new server's URL (a direct transfer fills it in) and press **Check and tell agents**. The old server checks that the server at that URL is the same instance, then tells every agent to follow it.

Each agent learns the new address on its next call, within a minute, checks the new server itself, switches to it and uploads its buffer. It needs no new enrollment.

If it says the server **didn't prove it is this instance**, check the URL, and that the old server can reach the new one.

## 7. Watch the agents come over

On the **new server**, go to **Admin → Agents**. Every agent shows **Reconnected** once it has called the new server since the restore. In the rehearsal, this took under 40 seconds after step 6, and under 10 seconds after the DNS switch.

On a monitor run by an agent, the response time chart should show no gap over the move.

The **built-in agent** (marked **Built-in**) doesn't follow: it belongs to the old server. The new server's own built-in agent enrolls in its place within seconds after the restore, so it shows **Reconnected** too, and its server and docker monitors now check the new server. Its history from before the move is the old server's. If you revoked it on the old server, it stays off here as well.

## 8. Keep the old server running for a few days

Leave the old server running, in move mode, for a few days:

* **New domain:** agents that were offline during the move learn the new address when they come back. The old server's agents page shows which agents it told.
* **Same domain:** clients with a stale DNS entry get a clear `moving` answer instead of an error.

Stop its backups, so the bucket only gets dumps of the new server:

```sh
docker compose stop backup offsite
```

An agent that never reached the old server before you switch it off can't follow by itself. Point it at the new server by hand, on the agent's host. The new server must prove it is the same instance, as when the agent follows by itself.

* **Linux service:**

  ```sh
  sudo -u statusly-agent STATUSLY_AGENT_STATE_DIR=/var/lib/statusly-agent statusly agent set-master https://<new domain>
  sudo systemctl restart statusly-agent
  ```

* **Docker**, in the agent's directory:

  ```sh
  docker compose stop statusly-agent
  docker compose run --rm statusly-agent agent set-master https://<new domain>
  docker compose up -d
  ```

## 9. Switch the old server off

Once the new server's agents page shows every agent reconnected:

1. On the old server: `docker compose down -v`. This deletes its database, which holds every secret.
2. Delete its `BACKUP_DIR`, then the server itself at your provider.
3. **Keep the old `.env` in the password manager** as long as the bucket holds dumps of the old server: those dumps are encrypted with the old `APP_SECRET_KEY`.
4. **New domain:** redirect the old domain to the new one, so old links to status pages and bookmarks keep working. Update every job that sends to a push monitor: its URL now starts with the new domain.
5. Same domain: put the DNS TTL back to what it was.
6. On the new server, run the [restore drill](../README.md#restore-drill) once its first dump exists: `scripts/restore-drill.sh`.

## Rehearsal

Both ways were rehearsed on 12 December 2026, with release images built from `main` at AAL-356 (`a346987`). Three production stacks (`docker-compose.yml`, each with its own project name, port, `APP_SECRET_KEY` and database) ran on one machine, playing the old and new servers, with two agents running `statusly agent run` on the host. The instance had 5 monitors (master, agent and push monitors, one on both agents), 2 status pages with a layout, 2 channels with secrets, 2 incidents with updates, 2 users and about 6 minutes of history.

Both rehearsals ended with every monitor, status page, channel (secrets included), incident, user and agent on the new server, both agents reconnected, and no gap in the history of any agent monitor. Members signed in with their old passwords, and the public status page served the restored layout and incident.

**By file, new domain** (old `:8081` → new `:8082`):

| Step | Took |
| -- | -- |
| Install the new server (images already pulled) | 9 s |
| Start move | 1 s |
| Final export on the command line, and copy it out (90 KB) | under 1 s |
| Upload, check and restore in the wizard | 2 s |
| Tell agents the new address | under 1 s |
| Until both agents reconnected | 38 s |

**By direct transfer, same domain** (old `:8082` → new server that took over `:8082`):

| Step | Took |
| -- | -- |
| Install the new server (images already pulled) | 9 s |
| Create a code and connect | a few seconds |
| Transfer and restore | 1 s |
| Switch the address to the new server | 3 s |
| Until both agents reconnected | 9 s |

A small instance moves in seconds. On real servers, expect longer for pulling the images (a minute or two), the export and restore of a big history (they stream, so time grows with size), and the DNS change. What the rehearsal didn't cover: real DNS, Let's Encrypt and Cloudflare. Do one rehearsal on two test servers before a real move.

Rough edges found, filed as issues and since fixed: the old server couldn't check the new one with **Tell agents the new address** when both were local dev stacks (AAL-363), and after a same-domain transfer it showed the address the wizard was opened at as **Moved to** and offered to tell the agents (AAL-364).
