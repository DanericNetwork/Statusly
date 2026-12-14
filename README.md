# Statusly

Self-hosted uptime monitoring and status pages. Statusly checks your websites and servers, alerts you when something breaks, and shows the result on a public status page or a wall screen. It runs as a Go backend, a Next.js web app, Caddy and PostgreSQL.

**[Install](#install)** · **[Documentation](#documentation)** · **[Development](#development)**

## Contents

* [Features](#features)
* [Install](#install)
  * [Try it on your computer](#try-it-on-your-computer)
  * [Install on a server](#install-on-a-server)
  * [Install on Kubernetes](#install-on-kubernetes)
  * [Add an agent](#add-an-agent)
* [Update](#update)
* [Configuration](#configuration)
* [Troubleshooting](#troubleshooting)
* [Documentation](#documentation)
* [Development](#development)

## Features

* **[Monitors](docs/monitoring.md#monitors):** HTTP(S), TCP, ping, DNS, Docker containers, push (for cron jobs) and server metrics.
* **[Agents](docs/agents.md):** check from other locations and from inside private networks.
* **[Alerts](docs/alerts.md):** email, webhooks, Discord, Slack, Telegram, ntfy, Gotify and web push.
* **[Status pages](docs/public-pages.md#status-pages):** public pages with your own logo, CSS and HTML.
* **[Wall displays](docs/public-pages.md#displays):** full-screen views for a TV in the office.
* **[Incidents and maintenance](docs/public-pages.md#incidents):** tell visitors what is going on.
* **[Moving data](docs/data.md):** encrypted exports, a config file and an import from Uptime Kuma.
* **Languages:** Dutch, English and German.

## Install

| You want to | Follow |
| -- | -- |
| Look around first | [Try it on your computer](#try-it-on-your-computer) |
| Run it for real on one server | [Install on a server](#install-on-a-server) |
| Run it in a cluster | [Install on Kubernetes](#install-on-kubernetes) |
| Check from a second location | [Add an agent](#add-an-agent) |

### Try it on your computer

You need git and Docker with the compose plugin. This builds Statusly from source, so it works on both Intel/AMD and ARM (including Apple Silicon). The first build takes a few minutes.

```sh
git clone https://github.com/DanericNetwork/Statusly.git
cd Statusly
cp .env.example .env
cat >> .env <<END
POSTGRES_PASSWORD=$(openssl rand -hex 24)
APP_SECRET_KEY=$(openssl rand -base64 32)
PUBLIC_URL=http://localhost:8080
HTTP_PORT=127.0.0.1:8080
HTTPS_PORT=127.0.0.1:8443
END
docker compose build
docker compose up -d
```

Get the setup token, then open <http://localhost:8080/setup> and follow the wizard:

```sh
docker compose logs backend | grep setup_token
```

To remove it again, data included:

```sh
docker compose down --volumes
```

### Install on a server

You need:

* A server with Debian 12 or an Ubuntu LTS, on **amd64** (the released web image has no ARM build). Statusly is built to run on one small EU VPS.
* Root access over SSH, with your SSH key already in `/root/.ssh/authorized_keys`.
* A domain name, such as `status.example.com`.

#### 1. Prepare the server

This installs Docker, creates a `deploy` user, turns on the firewall (ports 22, 80 and 443) and automatic security updates. It also **turns off SSH password sign-in**, so it refuses to run until root has an SSH key. [What it changes](docs/server.md#server).

```sh
ssh root@server
curl -fsSLO https://raw.githubusercontent.com/DanericNetwork/Statusly/main/scripts/bootstrap-server.sh
sh bootstrap-server.sh
```

Skip this step if you manage the server yourself and Docker with the compose plugin is already there.

#### 2. Get the code and fill in `.env`

```sh
ssh deploy@server
git clone https://github.com/DanericNetwork/Statusly.git ~/statusly
cd ~/statusly
cp .env.example .env && chmod 600 .env
openssl rand -hex 24      # use as POSTGRES_PASSWORD
openssl rand -base64 32   # use as APP_SECRET_KEY
nano .env
```

Fill in the three required values:

| Setting | What it is |
| -- | -- |
| `POSTGRES_PASSWORD` | The database password |
| `APP_SECRET_KEY` | Encrypts the secrets stored in the database |
| `PUBLIC_URL` | The address people open, such as `https://status.example.com` |

> [!IMPORTANT]
> Save a copy of `.env` in your password manager (`scripts/env-backup.sh` prints it). Without `APP_SECRET_KEY`, a backup can't be fully restored.

#### 3. Choose how people reach it

Add one of these to `.env`.

**Directly.** Point the domain's DNS at the server. Caddy gets a Let's Encrypt certificate by itself. Ports 80 and 443 must be open.

```sh
SITE_ADDRESS=status.example.com
```

**Behind a Cloudflare tunnel.** Leave `SITE_ADDRESS` unset, keep the ports local, and point the tunnel at `http://localhost:80`.

```sh
HTTP_PORT=127.0.0.1:80
HTTPS_PORT=127.0.0.1:443
```

#### 4. Start

```sh
docker compose pull && docker compose up -d
docker compose ps
```

Every service should become `healthy`.

#### 5. Finish the setup

Get the setup token, then open your `PUBLIC_URL` and follow the [setup wizard](docs/users-and-settings.md#the-setup-wizard):

```sh
docker compose logs backend | grep setup_token
```

The wizard creates the first admin. It can also set up email, or restore an export from another Statusly server.

#### 6. Set up backups

The server makes a database dump at start and every night, and keeps it in `~/statusly/backups`. That doesn't help if the server is lost, so add an [offsite copy](docs/server.md#offsite-copy) (the `OFFSITE_BUCKET` settings in `.env`), and check that a dump restores:

```sh
scripts/restore-drill.sh
```

### Install on Kubernetes

Helm charts are available for the server and for agents. See [Statusly on Kubernetes](docs/kubernetes.md).

### Add an agent

An agent runs checks from another server and only needs outgoing HTTPS to Statusly. The server you installed already has a [built-in agent](docs/agents.md#the-built-in-agent).

In Statusly, go to **Admin → Agents → Add agent**. It shows a command with the token filled in. On a Linux server with systemd (amd64 or arm64) it looks like this:

```sh
curl -fsSL https://github.com/DanericNetwork/Statusly/releases/latest/download/install-agent.sh \
  | sh -s -- --master https://status.example.com --token <token>
```

For Docker, options and uninstalling, see [Installing an agent](docs/agents.md#installing-an-agent).

## Update

**Admin → Updates** shows when a new release is out. On the server:

```sh
cd ~/statusly
git pull && docker compose pull && docker compose up -d
```

If you built from source, use `docker compose build` instead of `docker compose pull`. The database is migrated on start. To pin a release, set `IMAGE_TAG=v1.2.3` in `.env`. Read [Deploys](docs/deploy.md) before rolling back, and for updating agents.

## Configuration

Most settings can be changed in the web app under **Admin → Settings**. A setting that is in `.env` is locked there. [`.env.example`](.env.example) lists every option, and [Settings](docs/users-and-settings.md#settings) explains them.

After changing `.env`, run `docker compose up -d`.

## Troubleshooting

| Problem | What to do |
| -- | -- |
| `no matching manifest for linux/arm64` | The released web image is amd64 only. Run `docker compose build` instead of `pull` |
| `required variable … is missing a value` | Fill in that setting in `.env` |
| Port already in use | Set `HTTP_PORT` and `HTTPS_PORT` in `.env`, and change `PUBLIC_URL` to match |
| No certificate | Check that the domain's DNS points at the server, that ports 80 and 443 are open, and see `docker compose logs caddy` |
| A service isn't healthy | `docker compose ps`, then `docker compose logs <service>` |
| No setup token in the logs | Setup is already done, or you set `SETUP_TOKEN` in `.env` |

More in [Logs and health](docs/server.md#logs-and-health).

## Documentation

| Page | What is in it |
| -- | -- |
| [Running a server](docs/server.md) | Server setup, the production stack, backups, restore and logs |
| [Deploys and rollback](docs/deploy.md) | Releasing, updating and rolling back |
| [Kubernetes](docs/kubernetes.md) | The Helm charts |
| [Moving to a new server](docs/move.md) | Step by step |
| [Users and settings](docs/users-and-settings.md) | Settings, accounts, sign-in, setup and user management |
| [Monitoring](docs/monitoring.md) | Every monitor type, locations, the check engine and stats |
| [Alerts](docs/alerts.md) | Email and notification channels |
| [Status pages, displays and incidents](docs/public-pages.md) | Status pages, wall screens, incidents and maintenance |
| [Status page CSS](docs/status-page-css.md) | Styling a status page |
| [Agents](docs/agents.md) | Installing and running agents |
| [Export, restore and import](docs/data.md) | Exports, the config file and the Uptime Kuma import |
| [Development](docs/development.md) | Repo layout, tooling, dev stack and CI |

## Development

With only Docker installed:

```sh
make dev
```

`make check` runs what CI runs. See [Developing Statusly](docs/development.md) for the requirements and the other tasks.
