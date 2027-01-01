---
title: Backups and restore
description: What to back up, how to take the backup and how to restore a whole instance on Compose and Kubernetes.
section: operate
order: 2
alt: copias
---

## What to back up

All state lives in PostgreSQL: inventory, history, users, sessions, the job queue and encrypted credentials. The containers store nothing, so recreating them loses no data. Cloudminati does not take backups on its own: they are the responsibility of whoever runs the database.

Restoring an instance takes three things, and none is useful without the others:

| What | Where it is | Why |
|---|---|---|
| The database | `pgdata` volume (Compose), volume of `<release>-postgresql` (Helm) or the managed service | All the state. |
| The KEK, plus the retired one if the backup was taken in the middle of a rotation | `secrets/kek` (Compose) or the Secret in `kek.existingSecret` (Helm) | Decrypts the cloud credentials, the registry credentials and the OIDC secret. It is never stored in the database. |
| The deployment configuration | `.env`, `compose.override.yaml` and the files in `COMPOSE_FILE`, and `tls/` (Compose); `values.yaml` and the Secrets it names (Helm) | Version, endpoints, certificates and trusted proxies. |

The database password is only needed with an external database: the bundled one is created empty with a new password when you restore.

Keep the KEK off the machine and apart from the database backups (for example, in your team's secrets manager): whoever holds both can decrypt the cloud credentials. **Without the KEK, a database backup does not recover the credentials and the instance does not start with it.** There is no other way to recover them.

## Database backup

`pg_dump` takes a consistent snapshot without stopping the instance. Use the custom format (`-Fc`), which is what the restore below expects, and keep the backup outside the installation directory, which is where the KEK lives.

Compose with the bundled database, from the installation directory (so Compose reads its `.env`):

```sh
(umask 077; docker compose exec -T postgres pg_dump -U cloudminati -Fc cloudminati > /path/to/backups/cloudminati-$(date +%F).dump)
```

Kubernetes with the bundled database (release `cloudminati` in the `cloudminati` namespace):

```sh
(umask 077; kubectl -n cloudminati exec cloudminati-postgresql-0 -- pg_dump -U cloudminati -Fc cloudminati > /path/to/backups/cloudminati-$(date +%F).dump)
```

With a managed database (RDS, Cloud SQL), use the service's automated backups and point-in-time recovery, or `pg_dump` from a machine with access. The restored database is connected as an external one.

Take a backup before every [upgrade](../upgrade/): the previous version does not start with the new schema, so going back means restoring.

## Restoring an instance

You restore onto an empty database, with the same KEK and the saved configuration. The application must not start before the restore: if it does, it creates an empty schema and `pg_restore` clashes with it.

`pg_restore` carries on after an error unless told otherwise, and a half-restored database can look fine. That is why the commands below use `--single-transaction --exit-on-error`: either everything goes in or nothing does. Check that they finish without error (`echo $?` returns `0`).

### Docker Compose

1. On the new machine, prepare the directory as in [the installation](../install-compose/), with these differences:
   - Copy `compose.yaml`, `compose.tls.yaml` and `.env.example`, plus your `compose.override.yaml` if you had one.
   - Instead of creating `.env`, copy the saved one. `CLOUDMINATI_IMAGE` must be the backup's version or a later one.
   - Create `secrets/` with the same permissions, but copy the saved `kek` into it instead of generating a new one. `db_password` can be new. Also copy `tls/` if you used it.
   - Do not start the services or create the administrator yet: the administrator and the users come with the backup.
2. Start only PostgreSQL, wait until it is ready and restore:

   ```sh
   docker compose --profile bundled-db up -d --wait postgres
   docker compose exec -T postgres pg_restore -U cloudminati -d cloudminati --no-owner --single-transaction --exit-on-error < /path/to/backups/cloudminati-<date>.dump
   ```

3. Start the rest. If the image is newer than the backup, `migrate` applies the missing migrations.

   ```sh
   docker compose --profile bundled-db up -d
   ```

With an external database, restore from a machine with access before the first `docker compose up -d`:

```sh
pg_restore --no-owner --single-transaction --exit-on-error -d <URL> /path/to/backups/cloudminati-<date>.dump
```

If the backup was taken in the middle of a KEK rotation, the instance also needs the retired key: run the Compose rotation ([encryption key](../encryption-key/#rotation)) with that key in `secrets/kek-retired` before step 3.

### Kubernetes

1. Create the namespace and the KEK Secret with the saved key:

   ```sh
   kubectl create namespace cloudminati
   kubectl -n cloudminati create secret generic cloudminati-kek --from-file=kek=./kek
   ```

2. Install the chart with your `values.yaml` but without application pods, so nothing creates the schema too early:

   ```sh
   helm install cloudminati oci://ghcr.io/nachrivcost/charts/cloudminati --version <version> -n cloudminati -f values.yaml --set web.replicas=0 --set ingest.replicas=0 --set worker.replicas=0 --set worker.autoscaling.enabled=false
   ```

3. Wait until the database is ready and restore:

   ```sh
   kubectl -n cloudminati wait --for=condition=Ready pod/cloudminati-postgresql-0 --timeout=5m
   kubectl -n cloudminati exec -i cloudminati-postgresql-0 -- pg_restore -U cloudminati -d cloudminati --no-owner --single-transaction --exit-on-error < /path/to/backups/cloudminati-<date>.dump
   ```

4. Deploy the pods:

   ```sh
   helm upgrade cloudminati oci://ghcr.io/nachrivcost/charts/cloudminati --version <version> -n cloudminati -f values.yaml
   ```

With an external database, step 2 is not needed: restore into the empty database and then install. If the backup was taken in the middle of a rotation, also put the retired key under `kek-retired` in the Secret and add `--set kek.retired=true`.

### Checking the restore

- **The server starts.** `docker compose ps` shows it running (on Kubernetes, the pods reach `Running`). If the KEK is missing or is not the backup's, it restarts over and over and its log says `the database holds credentials encrypted with keys that are not loaded`, with the fingerprint of the key it expects.
- **You can sign in with the same users.** Sessions that were open when the backup was taken become valid again. If you are restoring after an incident, close them all before starting the application with `DELETE FROM sessions;` in the database, or user by user in **Users**. The personal tokens for AI agents come back too, even the revoked ones: `DELETE FROM api_tokens;`. In that case, also review what changed after the backup: disabled users, roles, changed passwords and revoked agents return to their earlier state.
- **Credentials decrypt.** In **Connections**, each connection with stored credentials shows its **Hub identity**. An error coming from AWS or GCP (for example, `InvalidClientTokenId` if the key has expired) also proves that the credential was decrypted: a decryption failure never gets as far as calling the cloud.
- **Everything resumes on its own.** Accounts sync on their next turn, and agents keep sending with their token, which is stored as a hash in the database. If the new instance has a different address, update the DNS or the agents' `CLOUDMINATI_INGEST_URL` variable.
