---
title: Change history
description: Which changes Cloudminati records, how it finds the author in CloudTrail and Cloud Audit Logs, and how long it keeps them.
section: guides
order: 4
alt: historial
---

## What it is for

When something breaks, the first question is usually "what changed, and who changed it?". Cloudminati keeps, for every resource, a timeline of its changes with date and author, also for resources that no longer exist. You find it in the **History** panel of each resource page, and the latest changes also appear in the overview of each account, project and client.

The panel shows ten changes per page, newest first. **Oldest** and **Newest** jump to either end, and **From** and **To** limit the list to a range of dates, both included. The arrow next to the title collapses the panel, and the browser remembers it.

## What is recorded

Every sync compares what the provider returns with what is stored and records one event per tracked field that changed, with its previous and new value.

| Change | What triggers it |
|---|---|
| **Created** | A resource that did not exist in the previous sync |
| **Deleted** | A resource that is gone. It is marked as deleted with its date, not removed |
| **Renamed** | The name |
| **Tags** | Tags or labels added, removed or changed |
| **Status** | Start, stop and the provider's other states |
| **Size** | Instance type or database class |
| **Version** | Kubernetes, database engine or runtime version, or a function's image |
| **Network** | IPs, FQDNs, subnets, CIDR ranges and routes |
| **Change** | Other tracked fields, such as a machine's image or a CloudFront distribution's origins |

The tracked fields are the name, state, tags, IPs, FQDNs and version, plus a few specific to each resource type. A change in a field that is not tracked produces no event.

Moves of the account between projects also show up in the history of its resources, with the date and the Cloudminati user who made the move.

Cloudminati does not keep history for what runs inside machines and containers: for the internal inventory it only stores the current state.

## How the author is found

Comparing two syncs tells you what changed, but not who did it. For that, Cloudminati reads each account's audit log after every sync and looks for the event that explains each change.

| Provider | Source | What is read |
|---|---|---|
| AWS | CloudTrail `LookupEvents`, by default | Write management events of the inventoried services, in every enabled region of the account plus `us-east-1` |
| AWS | Organization trail in S3, optional | The same events, read from the trail's files instead of `LookupEvents` |
| GCP | Cloud Audit Logs | Admin Activity audit logs of the inventoried services |

In every case, failed calls are dropped because they changed nothing, and so are events from services Cloudminati does not inventory. The permissions are already in the read-only role: `cloudtrail:LookupEvents` on AWS and `logging.logEntries.list` on GCP.

An event matches a change when:

- it names the same resource, by its identifier, its ARN or its name in the same region;
- it is of a kind that can cause that change (for example, `StopInstances` for a state change of an EC2 instance);
- it happened between the start of the previous sync and the detection of the change.

On a match, the change takes the event's author and also its timestamp, which is more precise than the sync's.

### AWS: CloudTrail

`LookupEvents` needs no setup: the read-only role is enough. Cloudminati stays within its per-account, per-region request limit, reads regions in parallel and overlaps each read by 15 minutes with the previous one so it does not miss events CloudTrail delivers late. Duplicates are discarded.

If your organization already centralizes CloudTrail in an **organization trail** (for example, the AWS Control Tower one), the accounts in that organization can read their audit events from the trail files:

1. Deploy the role in the account that owns the bucket with the `OrgTrailBucket=<bucket>` parameter and, if the logs use SSE-KMS, `OrgTrailKmsKeyArn=<key>`. If the KMS key has its own policy, it must allow `kms:Decrypt` to that role.
2. In **Connections**, on the organization's discovery source, click **Trail** and enter the path up to the organization ID and the bucket's account.

The path looks like this:

```text
s3://<bucket>/<prefix>/AWSLogs/o-xxxxxxxxxx
```

From the next read on, the accounts of that source stop calling `LookupEvents`. If the role cannot read the bucket, the account's audit is marked as unavailable with the reason. Details in [Connect AWS](../connect-aws/).

### GCP: Cloud Audit Logs

Admin Activity audit logs are always written and cannot be turned off, so there is nothing to enable in your clients' projects. Cloudminati requests them in batches of up to 100 projects per call and paces its requests so it does not exhaust the Cloud Logging API quota.

That quota is charged to the hub identity's quota project, not to the client projects, and that project needs the `logging.googleapis.com` API enabled. See [Connect GCP](../connect-gcp/).

## Author types

The first thing shown is the name of whoever made the change: the user, the role with its session, the service account or the service. The type goes below it:

| Type | Examples |
|---|---|
| **Person** | IAM user, root, IAM Identity Center user (also when signing in through its `AWSReservedSSO_*` roles), federated user; a user email on GCP |
| **Role or machine identity** | Any other assumed role, another AWS account, a GCP service account |
| **Provider service** | An AWS service acting on its own (for example, `autoscaling.amazonaws.com`), Google service agents |
| **Unknown** | See the next table |

When the author comes in through an assumed role, as with AWS SSO, both the role and the session identity are shown. On GCP, when a service account acts on behalf of another identity, both are shown.

### When the author is Unknown

An unknown author always comes with a reason:

| Reason | What it means |
|---|---|
| The provider does not identify the author | The event exists, but the provider gives no identity |
| No access to the account's audit log | The role cannot read the audit log, or the source is not configured |
| Outside the audit window | The change is older than what the log keeps (90 days in CloudTrail), for example after a long period without access to the account |
| No audit event explains it | The audit log is readable, but no event matches the change after the waiting period |

## How long it takes

- **The change** shows up at the account's next sync, by default within 50 minutes, or right away with **Sync now**.
- **The author** is looked up right after that sync. If the event has not reached the audit log yet, the change is shown as "Pending attribution" and is retried on the following syncs.
- After **2 hours** without an event, the author becomes "Unknown" with the reason "no audit event explains it".

Some audit events do not match any detected change, for example a tag changed and set back between two syncs. After 2 hours, those events are added to the resource's history marked "audit only".

## Resources created and deleted between two syncs

An autoscaled node can live for ten minutes and never coincide with a sync. So it does not vanish without a trace, Cloudminati rebuilds it from the audit log: when it sees a deletion event for a resource no sync ever saw, it looks for the creation event and records the resource as deleted, with its creation, its deletion and the author of each.

- Every AWS resource type is reconstructed, and almost every GCP one. Some GCP load balancers and backends with Cloud CDN are left out, because their deletion event is not enough to tell what they were.
- Only what the events carry is known: identifier, name, type, region, tags and, when the event includes it, the private IP (EC2 instances carry it; Compute Engine instances do not). These resources are marked "reconstructed · partial data".
- Their IPs and FQDNs are stored as closed periods, so a search with `deleted:true` finds them.
- The creation event is searched among the audit events of the last 7 days. Without an available audit log there is no reconstruction.

## When history starts

Cloudminati records changes from each account's first sync onward. It does not rebuild the past from the audit log. That is why the history panel says "Changes tracked since …" with the date of the account's first sync.

- Resources that already existed at that first sync have no creation event: their first entry is "Present in the first sync" and, if the provider API gives it, the creation date at the provider.
- Changes detected before the account's first audit read appear as "No author".
- The first audit read starts at that moment; earlier events are not loaded.

## Retention and deletion

History does not grow forever. A daily job applies the retention policy, which an administrator sets on the **Retention** page:

| Data | Default period |
|---|---|
| Deleted resources, with all their history | 90 days after deletion |
| Change events of every resource | 365 days |

Each period accepts 0 to 3,650 days; 0 means keep forever. On the same page, **Clean up now** removes right away whatever is older than the days you enter, without changing the policy, and the result of the last run is shown.

An administrator can also click **Delete permanently** on a deleted resource's page: the resource and all its history are removed, and this cannot be undone.

The raw audit events read from CloudTrail or Cloud Audit Logs are only used to attribute and reconstruct changes, and they are purged after 7 days. What remains is the author already assigned to each change.
