---
title: Scaling and performance
description: Measured sizes, metrics to watch and what to grow for each symptom.
section: operate
order: 4
alt: escalado
---

The instance has three roles: `web` (UI and API), `ingest` (agent endpoint) and `worker` (syncs, audit, image scanning and periodic tasks). On Compose all three run in one container; on Kubernetes, each one in its own Deployment.

## Measured profiles

Measured with 200 active and 600 deleted resources per account, 10 machines with an agent per account and users searching at the same time:

| Accounts | Concurrent users | Machine | Search p95 | Oldest sync |
|---|---|---|---|---|
| 100 | 5 | 2 vCPU, 2 GB, PostgreSQL inside | 86 ms | 50 min |
| 1,000 | 10 | 2 vCPU, 4 GB, PostgreSQL inside | 217 ms | 50 min |
| 5,000 | 20 | 4 vCPU, 8 GB for the application and a separate PostgreSQL with 4 vCPU and 16 GB | 680 ms | 50 min |

In every profile, no account went more than an hour without a sync and there were no search errors. With 1,000 accounts the machine used 1.1 GB of memory and the database took about 800 MB. With 5,000, the bottleneck was always the database CPU.

Some practical consequences:

- **Do not go below 2 GB.** With only 10 accounts, the system, the application and PostgreSQL already use about 800 MB, and image scanning needs headroom.
- **The first syncs take as long as the interval.** The scheduler spreads the accounts across the 50-minute interval, so a new instance takes that long to have everything synced, even with plenty of machine to spare.
- **Be careful with burstable instances** (t4g, t3). An initial load with many images to scan uses up the CPU credits: the CPU drops to its baseline and scanning slows down, or the excess is billed if the instance is in unlimited mode. They are fine for a few accounts; with hundreds of different images, prefer a non-burstable instance.
- There is no measurement between 1,000 and 5,000 accounts: the point at which the database should move off the machine has not been determined.

## What to watch

Each process exposes Prometheus metrics on port 9464 (`/metrics`). How to read them is in [Run an instance](../operations/#metrics):

| Metric | What it shows |
|---|---|
| `cloudminati_sync_max_age_seconds` | Age of the oldest data. Above 3,600 s, there is not enough time to sync everything within an hour. |
| `cloudminati_sync_overdue_accounts` | Accounts not synced in the last hour. |
| `cloudminati_queue_lag_seconds` | How long the oldest job in the queue has been waiting. If it grows, you need more workers. |
| `cloudminati_active_accounts` | Accounts that are synced periodically. |

## How to scale

With Compose, the variables in this section are not in `compose.yaml`: add them in `compose.override.yaml`, as [Configuration variables](../configuration/#on-docker-compose) explains.

- **Syncs falling behind with jobs waiting in the queue:** more jobs at once (`CLOUDMINATI_WORKER_CONCURRENCY`, 64 by default; `config.workerConcurrency` in Helm) or more `worker` replicas (`worker.replicas` or `worker.autoscaling`). Replicas share the queue, which lives in the database, and only one acts as scheduler.
- **Syncs falling behind with no queue:** the time between syncs of an account is `CLOUDMINATI_SYNC_INTERVAL` (50 minutes by default). Do not raise it above 60 minutes if you want data less than an hour old.
- **Slow searches:** it is almost always the database CPU. Scale PostgreSQL before `web`.
- **Image scanning:** each process scans one image at a time (`CLOUDMINATI_SCANNER_CONCURRENCY`), and each scan needs up to `CLOUDMINATI_SCANNER_TMP_DIR_LIMIT` of temporary disk (10 GiB by default). Its memory is limited from the container or the machine; `CLOUDMINATI_SCANNER_MEMORY_LIMIT` sets it, for example `2GiB`.
- **Database connections:** each process opens at most 4 connections or as many as it has cores, whichever is greater ([pgxpool](https://pkg.go.dev/github.com/jackc/pgx/v5/pgxpool#ParseConfig)). When you add replicas, check that they fit within PostgreSQL's `max_connections`.
