---
title: What Cloudminati is
description: A self-hosted, read-only multi-cloud CMDB for consultancies that manage the AWS and GCP accounts of many clients.
section: start
order: 1
alt: introduccion
---

## The problem

A cloud consultancy runs infrastructure for many clients, spread across many AWS accounts and GCP projects. When an alert arrives with an IP or a name, or a vulnerability is published for a specific version, the question is always the same: which client does this belong to, and where is it? Without a unified view, the answer means going through the accounts one by one.

Cloudminati inventories the resources of all those accounts, organizes them by client and project, keeps the change history with its author, and lets you search everything from a single search box.

## What it does and what it does not

Cloudminati is **read-only**: it never creates, modifies or deletes resources in your clients' clouds. It does not monitor or raise alerts either; it is built for investigating when an alert arrives from somewhere else.

It is **self-hosted**: each consultancy deploys its own instance on its own infrastructure. One instance serves one consultancy, and it is used by the consultancy's engineers, not by end clients. The UI is available in English and Spanish, and each user chooses the language from the user menu or the sign-in page.

## The hierarchy

The whole inventory is organized in four levels:

1. **Client**: a client of the consultancy.
2. **Project**: a business project of that client (not to be confused with a GCP project).
3. **Cloud account**: an AWS account or a GCP project. Each account belongs to exactly one project, and a project can hold accounts from several providers.
4. **Resource**: a machine, a cluster, a database, a load balancer and the rest of the inventoried types.

Accounts are linked to projects by hand, one at a time or in bulk, and can be moved between projects: their resources and history move with them, and the move is recorded.

## Providers and resource types

Every resource is classified into a provider-independent normalized type, so that a search such as "Kubernetes 1.35 clusters" finds EKS and GKE at once.

| Normalized type | AWS | GCP |
|---|---|---|
| Virtual machine | EC2 | Compute Engine |
| Kubernetes cluster | EKS | GKE |
| Managed database | RDS (instances and clusters) | Cloud SQL |
| Load balancer | ALB, NLB | Cloud Load Balancing |
| CDN | CloudFront | Cloud CDN |
| Virtual network | VPC | VPC |
| Subnet | Subnet | Subnet |
| Routes | Route table | VPC routes |
| Object storage | S3 | Cloud Storage |
| Serverless function | Lambda | Cloud Run functions and 1st gen Cloud Functions |
| Serverless container | | Cloud Run (services) |
| Certificate | ACM | Certificate Manager and Compute Engine SSL certificates |
| Encryption key | KMS | Cloud KMS |

For each resource Cloudminati stores, where they apply, its public and private IPs, its FQDNs, the engine or platform version (Kubernetes, MySQL, PostgreSQL, Lambda runtime…) and its tags or labels.

## Read-only access

Cloudminati does not store credentials for each client account. It uses a **hub identity** owned by the consultancy and, in each account, a read-only role that this identity can assume.

- **AWS**: each account gets the `CloudminatiReadOnly` role (the name is configurable) with a purpose-built policy that excludes data reads such as S3 objects. Its trust policy only admits the hub identity and requires an ExternalId unique to your instance. The hub identity can be the ambient one (for example, the instance or pod role when Cloudminati runs on AWS) or an IAM user whose only policy is `sts:AssumeRole` on that role.
- **GCP**: a custom role with the required read permissions is granted to the hub identity on the organization or on folders, and projects inherit it. The identity can be the ambient one, a service account key or Workload Identity Federation.

The credentials the instance stores are encrypted in the database with a key-encryption key (KEK) kept outside it, and they are never shown again after they are entered. The steps are in [Connect AWS](../connect-aws/) and [Connect GCP](../connect-gcp/).

## Adding accounts and discovery

You can link accounts by hand or discover them from an **AWS Organization**: with the role deployed in the management account (or a delegated administrator), Cloudminati lists the organization's accounts every 6 hours. New accounts appear under **Unassigned accounts** and are neither synced nor searchable until someone assigns them to a project, one at a time or in bulk. Accounts that leave the organization are flagged as such without deleting their data.

To deploy the role to every account in an organization, including the ones created later, there is a CloudFormation StackSet. There are also Terraform modules for AWS and GCP.

## Sync and freshness

Every account is synced automatically, every 50 minutes by default, so data is never more than an hour old under normal conditions. Syncs are spread across the interval rather than all started at once. Any user can also press **Sync now** on an account, and that sync jumps ahead of the scheduled ones.

A sync only writes what changed. If part of it fails (a region without permissions, for example), the sync ends as partial, the UI shows what failed, and nothing in that part is marked as deleted. If access to an account is lost, the account is flagged as having no access and its data is kept with the date of the last sync.

## Search

A single search box understands IPs, CIDR ranges, FQDNs (wildcards included), names and identifiers, managed service versions (`postgresql < 15`), installed software (`php 7.4`) and filters such as `type:`, `tag:` or `attr:`. Every result shows its client, project, account, provider and region. By default only active resources are searched, and you can include deleted ones. It is explained in [How to search](../search/).

## Change history with author

Cloudminati detects changes by comparing each sync with the previous one, and looks up who made them in CloudTrail or Cloud Audit Logs. It records creations, deletions, renames, tags, state, size, version and network changes. It also reconstructs resources that were created and deleted between two syncs. See [Change history](../history/).

## Optional agent

Without an agent, Cloudminati inventories everything the provider API exposes. To see what runs inside (operating system packages, runtimes such as PHP, Java, Node.js, Go or Python, and their libraries) there is an optional agent:

- On machines with Docker, a container that reads the host system and its running containers, read-only.
- On Kubernetes clusters, a Helm chart that reports the workloads and the images they run.

The agent always opens the connection: the instance never connects to it. It can send its report over HTTPS or drop it in a bucket in the client's own account, which Cloudminati reads on every sync. Lambda functions deployed as images and Cloud Run are inventoried without an agent, by scanning their image in the registry. See [Agent](../agent/).

## Users, roles and SSO

There are two roles:

| Role | What it can do |
|---|---|
| User | Browse the inventory, search, view history, start syncs, set attribute values, edit notes, assign pending accounts to projects and move accounts between projects. |
| Administrator | All of the above, plus managing users, cloud connections, clients, projects and accounts, defining attributes, configuring retention and managing agents. |

Users sign in with a username and password or with OIDC single sign-on. With OIDC, the role is assigned on every sign-in from the groups the identity provider sends.

## Attributes and notes

Provider data does not tell the whole story. An administrator can define custom **attributes** (yes/no, text, number, date, single choice or multiple choice list) and choose the levels they apply to: client, project, account or resource. Values are not inherited between levels. Attributes can be used in search with `attr:`.

Every client, project, account and resource also accepts several Markdown **notes**, each with its author and date, and links to documentation.

## Retention

Deleted resources and change events are not purged right away: a retention policy cleans them up daily. By default, deleted resources are kept for 90 days and change events for 365 days. An administrator can change those periods, run a manual cleanup or permanently delete a deleted resource.

## Architecture

The instance is a single binary, `cloudminati`, that runs one or more roles:

| Role | What it does | Default port |
|---|---|---|
| `web` | Serves the web UI and the user REST API. | 8080 |
| `ingest` | Receives agent reports, on an endpoint separate from the UI. | 8081 |
| `worker` | Runs the queued jobs: syncs, discovery, audit log reads, image scans and retention. | |

No role keeps state: everything lives in **PostgreSQL** (16 or later, with the `pg_trgm` extension), the job queue included. There is no Redis and no cloud-specific service to depend on. Periodic job scheduling runs inside the workers, and only one of them runs it at a time thanks to a database lock. Prometheus metrics are served on port 9464.

Where things run:

- **Docker Compose**: one container with all three roles, a one-shot container that applies migrations, and PostgreSQL in a container or an external database. See [Install with Docker Compose](../install-compose/).
- **Kubernetes**: one Deployment per role, each scaled on its own, with migrations in an init container. See [Install on Kubernetes](../install-kubernetes/).
- **Database**: in a container or managed (RDS, Cloud SQL or another).
- **Agents**: on the clients' machines and clusters, talking only to the agent endpoint.

Besides the database, back up the KEK separately: without it, a database backup cannot recover the cloud credentials. See [Backup and restore](../backups/).
