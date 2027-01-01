---
title: Run an instance
description: What you take care of and what Cloudminati does, what to check and how often, how to tell whether it is healthy and how to maintain PostgreSQL.
section: operate
order: 1
alt: operacion
---

This page sums up the work of whoever maintains the instance and links to the detail of each task.

## Who does what

| Cloudminati does it on its own | It is up to you |
|---|---|
| Syncing each account, every 50 minutes by default | [Database backups](../backups/) |
| Discovering new accounts of an AWS organization, every 6 hours | Keeping the [encryption key](../encryption-key/) outside the instance |
| Deleting every day what is past the retention periods | Assigning new accounts to a project |
| Creating the history partitions in advance | [Upgrading](../upgrade/) the instance and the agents |
| Retrying the jobs that fail | Renewing TLS certificates and rotating the credentials of the connections |

## Recommended routine

| How often | What to check | Where |
|---|---|---|
| Daily | That last night's backup finished and has the expected size | Your backup system |
| Daily | Accounts with access or sync problems | **Accounts → Only with problems** |
| Weekly | New accounts without a project | **Unassigned accounts** |
| Weekly | Agents that are stale, rejected or not linked | **Agents** |
| Monthly | Users who should no longer have access | **Users** |
| Quarterly | Restoring a backup on another machine, to know it works | [Backup and restore](../backups/) |
| When a version comes out | Reading its notes and planning the change | [Upgrade](../upgrade/) |

## Check that it is healthy

**Process status.** All three ports answer on `/healthz`:

```sh
curl -fsS http://127.0.0.1:8080/healthz
docker compose ps
```

On Kubernetes, `kubectl -n cloudminati get pods` has to show every pod as `Running`.

**Data freshness.** The home page gives the oldest sync. Above one hour, something is falling behind: see [Scaling and performance](../scaling/).

**Logs.** On Compose, `docker compose logs --since 1h cloudminati`. On Kubernetes, one per role:

```sh
kubectl -n cloudminati logs -l app.kubernetes.io/instance=cloudminati,app.kubernetes.io/component=worker -c worker --since=1h
```

Secrets do not appear in the logs. For more detail, raise the level with [`CLOUDMINATI_LOG_LEVEL`](../configuration/).

## Metrics

Each process serves Prometheus metrics on port 9464, at `/metrics`. `compose.yaml` does not publish that port. For a Prometheus on the same machine to read it, add this to `compose.override.yaml`:

```yaml
services:
  cloudminati:
    ports:
      - "127.0.0.1:9464:9464"
```

On Kubernetes, if you turn on `networkPolicy.enabled`, set in `networkPolicy.metricsFrom` where they can be read from. What each metric means is in [Scaling and performance](../scaling/#what-to-watch).

Alert at least on these situations:

| Condition | Meaning |
|---|---|
| `cloudminati_sync_max_age_seconds > 3600` for 15 minutes | Some data is more than an hour old |
| `cloudminati_queue_lag_seconds > 600` for 15 minutes | The queue is not moving: workers are missing or stopped |
| `/healthz` does not answer | The process is down |

The queue thresholds are a starting point: adjust them to your instance.

## PostgreSQL maintenance

Cloudminati cleans up after itself:

- The change history is partitioned by month. The server creates the partitions for the next two months in advance, and the daily retention task drops the ones past the retention period with `DROP TABLE`, which leaves no dead rows. The periods are set on the **Retention** page: by default, 365 days of change history and 90 days of deleted resources.
- Deleted resources past their period and audit events older than 7 days are deleted in batches, and the queue removes finished jobs on its own. Those deletes leave dead rows that **autovacuum** cleans up: do not disable it.

What you need to provide:

- PostgreSQL 16 or later with the `pg_trgm` extension available. `migrate` creates the extensions.
- Autovacuum enabled with its default settings. If a table piles up dead rows, this query shows it:

  ```sql
  SELECT relname, n_live_tup, n_dead_tup, last_autovacuum FROM pg_stat_user_tables ORDER BY n_dead_tup DESC LIMIT 10;
  ```

  An `n_dead_tup` far above `n_live_tup` that does not go down from one day to the next means autovacuum is not keeping up. In that case, run `VACUUM (ANALYZE) <table>;` by hand. Do not use `VACUUM FULL` while the instance is running: it locks the table and stops syncs and searches.
- To move to a new PostgreSQL major version, use the managed service's procedure or `pg_dump` and `pg_restore` as in the [restore](../backups/). Cloudminati needs nothing else.

## Agents: modes and risks

Agents inventory the software on machines and clusters. Each mode needs a different level of access, so choose it knowing what it grants:

| Mode | What it inventories | Risk |
|---|---|---|
| Host (default) | System packages and Docker containers, by reading the disk without the Docker socket | No root and no writes, but with the `CAP_DAC_READ_SEARCH` capability: it can read any file on the host. |
| Privileged host (`CLOUDMINATI_PRIVILEGED=true`) | Also images built on the machine or from registries the instance cannot reach | Mounts the Docker socket: **equivalent to root on the host**. The **Agents** page flags these agents as "Privileged". |
| Cluster (`cloudminati-agent` chart) | Workloads and images of a Kubernetes cluster | Read-only access to the Kubernetes API: pods, nodes, replicasets, jobs and cert-manager `Certificate` resources. Listing pods shows the `env` values of their containers. The optional modes add secrets. |

Each agent sends its report over HTTPS to the agent endpoint (`https` transport) or drops it in a bucket in its own account, which the instance reads during the sync (`bucket` transport), for machines with no route to the instance. A token revoked on the **Agents** page stops working on the next send. Full details in [The agent](../agent/).
