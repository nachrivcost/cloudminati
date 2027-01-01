---
title: Configuration variables
description: Every variable of the instance, its default value and how to apply it on Docker Compose and on Kubernetes.
section: install
order: 4
alt: variables
---

There are two kinds of settings. **Usage** settings (users, connections, policies, retention) are changed in the interface and live in the database: see [Initial setup](../initial-setup/). **Deployment** settings, the ones on this page, are read at startup: after changing one you have to recreate the containers.

## How to apply them

### On Docker Compose

`compose.yaml` passes these variables from `.env` to the container:

`CLOUDMINATI_LOG_FORMAT`, `CLOUDMINATI_COOKIE_SECURE`, `CLOUDMINATI_TRUSTED_PROXIES`, `CLOUDMINATI_SCANNER_ALLOWED_NETWORKS`, `CLOUDMINATI_SCANNER_ALLOW_HTTP`, `CLOUDMINATI_AWS_ROLE_TEMPLATE_URL`, `CLOUDMINATI_SYNTHETIC_PROVIDER`, `CLOUDMINATI_DATABASE_URL`, `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_REGION` and `HTTPS_PROXY`.

**Any other variable set in `.env` does not reach the container.** For the rest, create a `compose.override.yaml` in the same directory:

```yaml
services:
  cloudminati:
    environment:
      CLOUDMINATI_LOG_LEVEL: debug
      CLOUDMINATI_WORKER_CONCURRENCY: "96"
```

Apply the change and check that it arrived:

```sh
docker compose --profile bundled-db up -d
docker compose config cloudminati | grep CLOUDMINATI_
```

If your `.env` defines `COMPOSE_FILE` (to use TLS, for example), Compose stops loading the override on its own. Add it to the list:

```sh
COMPOSE_FILE=compose.yaml:compose.tls.yaml:compose.override.yaml
```

### On Kubernetes

The usual settings have their own chart value, under `config`: `logLevel`, `logFormat`, `cookieSecure`, `trustedProxies`, `scannerAllowedNetworks`, `scannerAllowHTTP`, `awsRoleTemplateURL`, `syncInterval` and `workerConcurrency`. For the other variables use `env`, which reaches every pod:

```yaml
config:
  logLevel: debug
  workerConcurrency: 96
env:
  - name: CLOUDMINATI_SCANNER_TIMEOUT
    value: 20m
```

Do not put cloud credentials in `env`: they would also reach the `ingest` pods, which serve the agents.

## Server and network

| Variable | Default | Purpose |
|---|---|---|
| `CLOUDMINATI_ROLES` | all three | Roles of the process, separated by commas: `web`, `ingest`, `worker`. |
| `CLOUDMINATI_WEB_ADDR` | `:8080` | Address of the interface and the API. |
| `CLOUDMINATI_INGEST_ADDR` | `:8081` | Address of the agent endpoint. |
| `CLOUDMINATI_METRICS_ADDR` | `:9464` | Address of the metrics. |
| `CLOUDMINATI_TLS_CERT_FILE`, `CLOUDMINATI_TLS_KEY_FILE` | | PEM certificate and key to serve HTTPS. Set both or neither. |
| `CLOUDMINATI_TRUSTED_PROXIES` | | Addresses or CIDR ranges of the proxies whose `X-Forwarded-For` and `X-Forwarded-Proto` headers are accepted. |
| `CLOUDMINATI_COOKIE_SECURE` | `true` | With `false`, sessions work over plain HTTP. Use it only for tests. |
| `CLOUDMINATI_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error`. |
| `CLOUDMINATI_LOG_FORMAT` | `json` | `json` or `text`. `compose.yaml` sets it to `text`. |
| `HTTPS_PROXY`, `NO_PROXY` | | Outbound proxy. |

## Database and encryption key

| Variable | Default | Purpose |
|---|---|---|
| `CLOUDMINATI_DATABASE_URL` | | PostgreSQL URL, without the password. |
| `CLOUDMINATI_DATABASE_PASSWORD` | | Database password. |
| `CLOUDMINATI_KEK` | file `/run/secrets/cloudminati-kek` | [Encryption key](../encryption-key/) of the stored credentials. |
| `CLOUDMINATI_KEK_RETIRED` | | Previous key, only while rotating. |

These four and `CLOUDMINATI_BOOTSTRAP_ADMIN_PASSWORD` accept the form `<variable>_FILE`, with the path of a file that holds the value. It is the recommended form for secrets. If you set both forms of the same variable, the server does not start.

## First administrator

| Variable | Purpose |
|---|---|
| `CLOUDMINATI_BOOTSTRAP_ADMIN_EMAIL` | Creates this administrator on the first start, without the setup token. |
| `CLOUDMINATI_BOOTSTRAP_ADMIN_PASSWORD` | Their password. |

They only take effect if the instance has no users.

## Sync

| Variable | Default | Purpose |
|---|---|---|
| `CLOUDMINATI_SYNC_INTERVAL` | `50m` | Time between two syncs of an account. Minimum, `1m`. |
| `CLOUDMINATI_WORKER_CONCURRENCY` | `64` | Jobs at once per process. |
| `CLOUDMINATI_AWS_ROLE_TEMPLATE_URL` | | S3 URL of the role template, for the CloudFormation quick-create links. |
| `CLOUDMINATI_SYNTHETIC_PROVIDER` | `false` | Turns on a test provider with made-up accounts. |

## Image scanning

| Variable | Default | Purpose |
|---|---|---|
| `CLOUDMINATI_SCANNER_CONCURRENCY` | `1` | Images scanned at once per process. |
| `CLOUDMINATI_SCANNER_MAX_IMAGE_SIZE` | `4GiB` | Maximum compressed size. Larger ones are not scanned. |
| `CLOUDMINATI_SCANNER_TMP_DIR_LIMIT` | `10GiB` | Maximum temporary disk per scan. |
| `CLOUDMINATI_SCANNER_MEMORY_LIMIT` | automatic | Maximum memory of a scan, for example `2GiB`. |
| `CLOUDMINATI_SCANNER_TIMEOUT` | `10m` | Maximum time per image. |
| `CLOUDMINATI_SCANNER_DIR` | the system's temporary one | Working directory. |
| `CLOUDMINATI_SCANNER_PLATFORM` | `linux/amd64` | Platform scanned in a multi-architecture image. |
| `CLOUDMINATI_SCANNER_ALLOWED_NETWORKS` | | Internal CIDR ranges images can be downloaded from. Other internal networks are rejected. |
| `CLOUDMINATI_SCANNER_ALLOW_HTTP` | `false` | Accepts registries that only answer over HTTP. Their credentials then travel unencrypted. |

## Configuration file and precedence

Instead of variables you can use a YAML file, given with `--config` or `CLOUDMINATI_CONFIG`. If a setting is in several places, the order is: command-line option, environment variable, file and default value.

## Commands of the binary

In the image the binary is `/cloudminati`, and it is already the container's entry point:

| Command | What it does |
|---|---|
| `server` | Starts the server. `--roles` chooses the roles. |
| `migrate` | Applies the pending database migrations and exits. |
| `keys generate` | Writes a new encryption key. |
| `keys rotate` | Encrypts the stored secrets again with the new key. |
| `scan <image@digest>` | Scans an image and prints the result, to diagnose a scan. |

The agent has its own variables, listed in [the agent's guide](../agent/#agent-variables).
