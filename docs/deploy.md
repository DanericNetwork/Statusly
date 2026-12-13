# Releasing and deploying Statusly

Nothing deploys by itself, and GitHub never connects to the server. A release builds the images and the agent's files. You then pull them on the server by hand.

This guide assumes a server that is already set up as the README's [Server](../README.md#server) section describes: a checkout in `~/statusly`, a filled-in `.env`, and the stack running.

## 1. Release

1. Merge the PRs into `main`.
2. Create the release from `main`, with the next version as its tag:

   ```sh
   gh release create v1.2.3 --target main --generate-notes
   ```

   For a test release, add `--prerelease` and use a tag such as `v1.2.3-rc.1`.

3. Watch the **Release** workflow: `gh run watch`, or **Actions → Release** in GitHub.

The workflow (`.github/workflows/release.yml`) does this:

| Step | What happens |
| -- | -- |
| CI | Runs `ci.yml`: every check. If one fails, the run stops here and nothing is pushed or attached. |
| Images | Builds `statusly-backend` (`linux/amd64` and `linux/arm64`) and `statusly-web` (`linux/amd64`) and pushes them to `ghcr.io/danericnetwork/`. |
| Agent binaries | Runs `make agent-binaries` and attaches `statusly-linux-amd64`, `statusly-linux-arm64`, `install-agent.sh`, `agent-compose.yml` and `SHA256SUMS` to the release. |
| Helm charts | Runs `make helm-charts` and pushes `statusly` and `statusly-agent` to `ghcr.io/danericnetwork/charts/`, with the release as their version (tag `v1.2.3` gives chart `1.2.3`). |

Image tags:

| Release | Tags |
| -- | -- |
| Full release `v1.2.3` | `v1.2.3` and `latest` |
| Pre-release `v1.2.3-rc.1` | `v1.2.3-rc.1` only |

The release tag is stamped into the backend binary (`statusly version`). The images carry OCI labels for the source repo, the commit and the version.

When a check fails, fix it on `main`, delete the release and its tag, and create it again:

```sh
gh release delete v1.2.3 --cleanup-tag --yes
```

A new GHCR package is private. After the first release with charts, make `charts/statusly` and `charts/statusly-agent` public in the package settings, as the images are, or `helm install` asks for a login.

## 2. Deploy

On the server, as `deploy`:

```sh
cd ~/statusly
git pull && docker compose pull && docker compose up -d
```

* `git pull` keeps `docker-compose.yml` and the `Caddyfile` in step with the images.
* `docker compose up -d` recreates only the containers whose image or settings changed.
* The backend applies the migrations when it starts, before it listens. Its health check allows 2 minutes for that.

Then check it:

```sh
docker compose ps            # every service "healthy"
docker compose logs -f backend
docker image prune -f        # removes the old images
```

Open `PUBLIC_URL` and check that the dashboard loads.

## 3. Roll back

Set `IMAGE_TAG=v1.2.2` (the previous release) in `.env`, then pull and start again:

```sh
docker compose pull && docker compose up -d
```

Delete the `IMAGE_TAG` line to follow `latest` again.

`git pull` may have brought compose or Caddy changes that the old images don't expect. If so, check out the same tag as well: `git checkout v1.2.2`. Go back with `git checkout main`.

### Migrations are forward only

A release never runs down migrations, so a rollback runs the old backend against the new schema. That works when the new release only added things. When the old backend can't run on the new schema, don't roll back: fix forward with a new release.

When a release breaks the data itself, restore a dump as the README's [Restoring for real](../README.md#restoring-for-real) describes.

## 4. Update the agents

Update the master first, then the agents. **Admin → Updates** lists every agent's version, marks the ones behind, and has these commands ready to copy.

* **Linux service:** run the install command again, without `--master` and `--token`. It installs the newest full release and restarts the agent:

  ```sh
  curl -fsSL https://github.com/DanericNetwork/Statusly/releases/latest/download/install-agent.sh | sh
  ```

  To install a given release, end the command with `| sh -s -- --version v1.2.3` instead.

* **Docker:** in the agent's directory, `docker compose pull && docker compose up -d`. `IMAGE_TAG` in the `.env` next to `compose.yml` pins a release, as on the master. A `compose.yml` from before the socket proxy always ran keeps `docker-proxy` behind the profile `docker`: download `agent-compose.yml` again, or add `COMPOSE_PROFILES=docker` to that `.env`, so docker monitors keep working.

* **Kubernetes:** `helm upgrade`, for the master too; see [Update](kubernetes.md#update).

`releases/latest` skips pre-releases, so agents only get a pre-release when you ask for it with `--version` or `IMAGE_TAG`.
