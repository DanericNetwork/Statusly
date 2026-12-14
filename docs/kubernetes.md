# Statusly on Kubernetes

Two Helm charts:

| Chart | What it installs |
| -- | -- |
| `oci://ghcr.io/danericnetwork/charts/statusly` | The master: the backend, the web app, Caddy, PostgreSQL 16 and daily database dumps |
| `oci://ghcr.io/danericnetwork/charts/statusly-agent` | One agent |

You need Kubernetes 1.25 or newer, Helm 3.14 or newer and a default storage class (or set `storageClass`). The web image is `linux/amd64` only, so the master needs an amd64 node. Agents also run on arm64.

Each release of Statusly publishes both charts with the same version: chart `1.2.3` runs images `v1.2.3`. Without `--version`, Helm takes the newest full release.

## The master

> [!NOTE]
> The charts are published to GHCR from the first release after `v0.2.0`. Until then, install from a checkout of the repo: in the commands below, use `./deploy/helm/statusly` (or `./deploy/helm/statusly-agent`) in place of the `oci://` address.

1. Make a `values.yaml`:

   ```yaml
   publicUrl: https://status.example.com
   # openssl rand -base64 32
   appSecretKey: "…"
   postgresql:
     # openssl rand -hex 32
     password: "…"
   ingress:
     enabled: true
     className: traefik # your ingress class
     tls:
       enabled: true
       secretName: statusly-tls
   nodeSelector:
     kubernetes.io/arch: amd64
   ```

2. Install it:

   ```sh
   helm install statusly oci://ghcr.io/danericnetwork/charts/statusly \
     --namespace statusly --create-namespace -f values.yaml
   ```

3. Wait for the pods, then get the setup token and open `publicUrl`:

   ```sh
   kubectl get pods -n statusly -w
   kubectl logs -n statusly deploy/statusly-backend -c backend | grep setup_token
   ```

Keep `values.yaml` safe, and keep a copy of `appSecretKey` outside the cluster. A database can't be read without the key it was written with.

To keep the keys out of `values.yaml`, make a Secret yourself and set `existingSecret` to its name. It holds `APP_SECRET_KEY` and `POSTGRES_PASSWORD` (or `DATABASE_PASSWORD` for your own database).

### Settings

Every setting in [`.env.example`](../.env.example) works. Plain ones go into `env`; secret ones come from a Secret of your own:

```yaml
env:
  TIME_ZONE: Europe/Amsterdam
  SMTP_HOST: smtp.example.com
extraEnvFrom:
  - secretRef:
      name: statusly-smtp # has SMTP_PASSWORD
```

The settings for the compose stack only (`SITE_ADDRESS`, `HTTP_PORT`, `IMAGE_TAG`, `BACKUP_*` and `OFFSITE_*`) have chart values instead, or none. [`values.yaml`](../deploy/helm/statusly/values.yaml) lists every value.

### Ingress

The ingress points at Caddy, which routes `/api` to the backend and the rest to the web app. TLS ends at the ingress: set `ingress.tls` and, for instance, cert-manager's annotation in `ingress.annotations`. The ingress must send `X-Forwarded-For` and `X-Forwarded-Proto`, as ingress controllers do, and reach Caddy from a private address.

Restoring an export and importing from Uptime Kuma upload large files, and live updates and agents hold requests open. Traefik v3 cuts an upload off after 60 seconds: for a large one, raise `respondingTimeouts.readTimeout` on its entry point, or use `kubectl port-forward` for that one time. nginx needs annotations:

```yaml
ingress:
  annotations:
    nginx.ingress.kubernetes.io/proxy-body-size: "0"
    nginx.ingress.kubernetes.io/proxy-request-buffering: "off"
    nginx.ingress.kubernetes.io/proxy-buffering: "off"
    nginx.ingress.kubernetes.io/proxy-read-timeout: "3600"
```

Without an ingress, set `caddy.service.type` to `LoadBalancer` and put TLS in front of it, or try it out with `kubectl port-forward -n statusly svc/statusly 8000:80` and `publicUrl: http://localhost:8000`.

### Your own database

```yaml
postgresql:
  enabled: false
externalDatabase:
  url: postgres://statusly@db.example.com:5432/statusly?sslmode=require
  password: "…"
```

It needs PostgreSQL 16. The chart makes no dumps of it.

### The built-in agent

`builtinAgent.enabled: true` runs an agent beside the backend, which shows as **Master server** on the agents page with nothing to enroll. It reports the node the backend runs on, which takes a `hostPath` volume of the node's root, mounted read-only. In a namespace that forbids those, also set `builtinAgent.hostAccess: false`: the agent still runs checks, but its server monitor reports what the container sees.

Docker monitors need Docker, so they don't work on a Kubernetes agent.

## Agents

Add the agent on **Admin → Agents** and copy the command from the **Kubernetes** tab:

```sh
helm upgrade --install statusly-agent oci://ghcr.io/danericnetwork/charts/statusly-agent \
  --namespace statusly-agent --create-namespace --reset-then-reuse-values \
  --set-string masterUrl=https://status.example.com \
  --set-string token=…
```

One release is one agent. For another one in the same cluster, use another release name, such as `statusly-agent-2`.

* The token works once. The agent keeps its credential on its volume, so restarts and upgrades need no new one.
* After revoking an agent, add it again and run the new command with the same release name.
* To keep the token out of Helm, make a Secret with the key `STATUSLY_AGENT_TOKEN` and set `existingSecret`.
* For server monitors of a node, set `hostMetrics=true` (a `hostPath` volume) and pick the node with `nodeSelector`.
* An agent in the master's own cluster can use `masterUrl=http://statusly.statusly.svc`.

## Update

Upgrade the master first, then the agents:

```sh
helm upgrade statusly oci://ghcr.io/danericnetwork/charts/statusly -n statusly --reset-then-reuse-values
helm upgrade statusly-agent oci://ghcr.io/danericnetwork/charts/statusly-agent -n statusly-agent --reset-then-reuse-values
```

The backend applies migrations when it starts. To roll back, add `--version 1.2.2`; [migrations are forward only](deploy.md#migrations-are-forward-only). `helm rollback` also works, with the same limit.

## Backups

The `backup` pod dumps the bundled database when it starts and every day at `backup.time`, keeps `backup.keepDays` days, and is not ready while the last good dump is more than 25 hours old. The dumps are on a volume in the same cluster, so copy them elsewhere, or take volume snapshots. There is no offsite service like the compose stack's.

```sh
kubectl exec -n statusly deploy/statusly-backup -- ls /backups
kubectl cp -n statusly "$(kubectl get pod -n statusly -l app.kubernetes.io/component=backup -o name | cut -d/ -f2)":/backups/statusly-….dump ./statusly.dump
```

[Scheduled exports](data.md#scheduled-exports) work too. They are on the backend's volume.

## Move from docker compose

Make an export on the old server, install the chart, and restore the export in the setup wizard, as in [Moving to a new server](move.md).

## Uninstall

```sh
helm uninstall statusly -n statusly
```

The master's volumes stay, so that installing again with the same keys brings everything back. To remove the data too: `kubectl delete namespace statusly`. Uninstalling an agent removes its volume; revoke it on the agents page.

## For maintainers

The charts are in [`deploy/helm`](../deploy/helm). The master's chart uses the compose stack's `Caddyfile` and `scripts/backup.sh` through symlinks. `make check-charts` lints and renders both.
