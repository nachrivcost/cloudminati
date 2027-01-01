---
title: Install with Docker Compose
description: Install Cloudminati on a single machine with Docker Compose, with the bundled PostgreSQL or an external database.
section: install
order: 1
alt: instalar-compose
---

Docker Compose is the simplest way to install Cloudminati: one machine running three services. `migrate` applies the schema and exits, `cloudminati` runs the UI, the API, the agent endpoint and the sync jobs, and `postgres` is the bundled database (optional, with the `bundled-db` profile). If you prefer Kubernetes, follow [Install on Kubernetes](../install-kubernetes/).

## Requirements

- Linux with Docker Engine and the Compose v2 plugin (`docker compose version` shows it).
- Outbound HTTPS to the AWS and GCP APIs and to `ghcr.io`.
- With an external database: PostgreSQL 16 or later, with the `pg_trgm` extension available and a user with the `CREATE` privilege on the database.

Images are published for amd64 and arm64.

### Machine size

Measured with 200 active resources per account:

| Accounts | Machine | Disk | Database |
|---|---|---|---|
| Up to 100 | 2 vCPU, 2 GB | 30 GB | On the same machine (`bundled-db`) |
| Up to 1,000 | 2 vCPU, 4 GB | 30 GB | On the same machine (`bundled-db`) |
| Up to 5,000 | 4 vCPU, 8 GB | 20 GB | External, with 4 vCPU, 16 GB and 60 GB |

There is no measurement between 1,000 and 5,000 accounts. Avoid burstable instances (t4g, t3) if you will scan many images at once: scanning uses up the CPU credits. More detail in [Scaling and performance](../scaling/).

### Verify the signature

Images and charts are signed with [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) (v3) without a project key: the signature proves that GitHub Actions built them in this repository from the tag of that version, and it is recorded in Sigstore's public log. Check it before installing or upgrading:

```sh
cosign verify ghcr.io/nachrivcost/cloudminati:<version> \
  --certificate-identity https://github.com/nachrivcost/cloudminati/.github/workflows/ci.yml@refs/tags/v<version> \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

If it fails, do not install it.

## Installation

1. Create a directory on the machine and download the Compose files of the version into it. They come from the [GitHub release](https://github.com/nachrivcost/cloudminati/releases), whose notes explain how to check their signature:

   ```sh
   mkdir cloudminati && cd cloudminati
   curl -fsSL https://github.com/nachrivcost/cloudminati/releases/download/v<version>/cloudminati-compose-<version>.tar.gz | tar -xz --strip-components=1
   ```

2. Create the `.env` file. The one in each release already pins its image, so no upgrade arrives before you have prepared for it:

   ```sh
   cp .env.example .env
   ```

3. Generate the key-encryption key (KEK) and the database password:

   ```sh
   mkdir -p secrets && chmod 700 secrets
   docker run --rm ghcr.io/nachrivcost/cloudminati:<version> keys generate > secrets/kek
   openssl rand -base64 24 | tr -d '\n' > secrets/db_password
   chmod 644 secrets/*
   ```

   The containers run as UID 65532 and read the mounted secrets, so the files must be world-readable (`644`). The directory with mode `700` is what protects them on the machine.

   **Keep a copy of `secrets/kek` off the machine.** The KEK encrypts the cloud credentials stored in the database: without it, a database backup is useless. See [The encryption key](../encryption-key/).

4. Start the services and look for the setup token in the log:

   ```sh
   docker compose --profile bundled-db up -d
   docker compose logs cloudminati | grep setup_token
   ```

   If it prints nothing, the server is still starting: repeat the second command after a few seconds.

5. Open the UI, paste the `setup_token` (valid for 24 hours) and create the first administrator.

By default both ports listen only on `127.0.0.1`. To reach the UI from another machine, use an SSH tunnel or expose the ports with TLS as described in the next section:

```sh
ssh -L 8080:127.0.0.1:8080 <machine>
```

With the tunnel open, the UI is at `http://localhost:8080`.

## Exposing the UI and the agent endpoint

The UI (port 8080) and the agent endpoint (port 8081) are published separately, so you can keep one private and open the other. The interface and port of each one are set in `.env`:

| Variable | Default |
|---|---|
| `CLOUDMINATI_UI_BIND` | `127.0.0.1` |
| `CLOUDMINATI_UI_PORT` | `8080` |
| `CLOUDMINATI_AGENT_BIND` | `127.0.0.1` |
| `CLOUDMINATI_AGENT_PORT` | `8081` |

Beyond `localhost` you need HTTPS: agents only send over HTTPS, and session cookies carry the `Secure` attribute, which browsers only send over HTTPS (or to `localhost`). There are two ways to provide it: built-in TLS or a reverse proxy.

### Built-in TLS

Cloudminati serves TLS on both endpoints with a PEM certificate and key. Put the certificate with its chain in `tls/cert.pem` and the key in `tls/key.pem`, add `compose.tls.yaml` and open the interfaces:

```sh
mkdir -p tls && chmod 700 tls
cp <certificate with chain> tls/cert.pem
cp <key> tls/key.pem
chmod 644 tls/*
cat >> .env <<'EOF'
COMPOSE_FILE=compose.yaml:compose.tls.yaml
CLOUDMINATI_UI_BIND=0.0.0.0
CLOUDMINATI_AGENT_BIND=0.0.0.0
EOF
docker compose --profile bundled-db up -d
```

The certificate is read at startup: after renewing it, restart the service.

```sh
docker compose restart cloudminati
```

With `COMPOSE_FILE` in `.env`, Compose no longer loads `compose.override.yaml` on its own. If you use one, add it to the list.

### Reverse proxy

The other option is to keep the ports on `127.0.0.1` and put a proxy in front that terminates TLS and sends the `X-Forwarded-Proto` header. For example, Caddy on the same machine, with automatic certificates:

```text
cloudminati.example.com {
	reverse_proxy 127.0.0.1:8080
}

agents.example.com {
	reverse_proxy /agent/v1/* 127.0.0.1:8081
}
```

Caddy adds `X-Forwarded-Proto` and `X-Forwarded-For` by default ([Caddy documentation](https://caddyserver.com/docs/caddyfile/directives/reverse_proxy#defaults)). The agent endpoint only needs the `/agent/v1/` path.

Cloudminati only honours those headers when the connection comes from a trusted proxy. With the proxy on the same machine, connections arrive from the gateway of the Docker network, so add to `.env`:

```sh
CLOUDMINATI_TRUSTED_PROXIES=172.16.0.0/12
```

Without that line, the sign-in rate limit (10 attempts in a row, then one every 6 seconds per address) counts every user as a single address, and the HSTS header is not sent. If your Docker networks use another range, put that one instead (`docker network inspect` shows it). Do not set it unless the ports listen only on `127.0.0.1`: anyone reaching them directly could spoof their address.

## External database

To use a managed database (RDS, Cloud SQL) or your own server, do not enable the `bundled-db` profile. Put the URL without the password in `.env` and the password in `secrets/db_password`:

```sh
echo 'CLOUDMINATI_DATABASE_URL=postgres://cloudminati@db.example.internal:5432/cloudminati?sslmode=verify-full' >> .env
docker compose up -d
```

The password never goes in the URL: Cloudminati adds it from the file when it connects.

With `sslmode=verify-full`, the database certificate must validate against the public CAs shipped in the image. If the service uses a private CA (as RDS and Cloud SQL do), mount its CA certificate in the `migrate` and `cloudminati` services with a `compose.override.yaml` and add `sslrootcert=<path>` to the URL. `sslmode=require` encrypts the connection but does not check who answers: use it only on a network you trust.

`migrate` creates the extensions it needs the first time it runs.

## Other variables

Every variable in `.env` is optional. Besides the ones above, `.env.example` includes:

| Variable | Purpose |
|---|---|
| `CLOUDMINATI_COOKIE_SECURE` | `true` by default. Set it to `false` only to reach the UI over plain HTTP from another machine. |
| `CLOUDMINATI_AWS_ROLE_TEMPLATE_URL` | S3 URL of the AWS role template, for the CloudFormation quick-create links. See [Connect AWS](../connect-aws/). |
| `CLOUDMINATI_SYNTHETIC_PROVIDER` | With `true`, enables a test provider with 50 fake accounts (`syn-000001` to `syn-000050`), about 60 resources each in two regions. Use it to try the instance without a cloud. |

## Backups

Restoring an instance takes three things: the database, the KEK (`secrets/kek`) and the configuration (`.env`, `compose.override.yaml` if you use one, and `tls/`). For a quick backup with the bundled database, from the installation directory:

```sh
(umask 077; docker compose exec -T postgres pg_dump -U cloudminati -Fc cloudminati > /path/to/backups/cloudminati-$(date +%F).dump)
```

The full restore procedure is in [Backup and restore](../backups/).

## Upgrading

Upgrades are tested from the two previous versions. If you are on an older one, upgrade one version at a time.

1. Back up the database and check that you have the KEK: without it the backup is useless.
2. Change the version in `CLOUDMINATI_IMAGE` in `.env`.
3. Pull the image and recreate the containers:

   ```sh
   docker compose --profile bundled-db pull
   docker compose --profile bundled-db up -d
   ```

`migrate` runs first, and the server does not start if the schema is not up to date. The data lives in the `pgdata` volume and survives recreating the containers. The previous version does not start with the new schema: to roll back, restore the backup with the previous image. The full procedure, with the role of the accounts and the agents, is in [Upgrade](../upgrade/).

## Next steps

- [Initial setup](../initial-setup/) for users, SSO and policies.
- [Connect AWS](../connect-aws/) and [Connect GCP](../connect-gcp/) to add accounts and projects.
- [The agent](../agent/) to inventory the software on machines and clusters.
- [Run an instance](../operations/) for backups, the encryption key and maintenance.
