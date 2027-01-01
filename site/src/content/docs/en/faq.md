---
title: Frequently asked questions
description: Short answers about what Cloudminati does, security, data, deployment, license and limits.
section: help
order: 1
alt: preguntas-frecuentes
---

Looking for an error message? It is in [Troubleshooting](../troubleshooting/).

## About the product

### What is Cloudminati in one sentence?

An inventory of the cloud resources of all your clients, on AWS and Google Cloud, with a search that says who each thing belongs to and a history that says who changed it.

### Who is it for?

Teams that manage many accounts of many clients: consultancies, managed service providers and platform teams. Engineers use it, not the end clients.

### Does it replace monitoring?

No. It collects no metrics and sends no alerts. You use it when an alert has already arrived and you need to know which client that IP belongs to, what is on that machine or what changed.

### Which clouds and resources does it support?

AWS and Google Cloud. The list of types is in [What Cloudminati is](../introduction/#providers-and-resource-types). You can [add providers](../providers/) by writing Go code.

### Is the data live?

No. Each account is read every 50 minutes by default. Every page gives the date of its last sync, and **Sync now** brings the next one forward.

## Security and data

### Can it change anything in my clients' accounts?

No. The role it uses only has read permissions, and you can review them one by one in the template before you deploy it: [AWS](../connect-aws/#the-read-only-role), [GCP](../connect-gcp/#the-custom-role).

### Where is the data stored?

In your PostgreSQL database, on your infrastructure. There is no central Cloudminati service that receives it.

### Does it read the contents of buckets or databases?

No. It stores what exists and how it is configured: name, region, version, IPs and tags. For load balancers, for example, also their TLS settings. The only exception is the agent mailbox, a dedicated, optional bucket.

### Does it store credentials for each client?

No. It uses a single identity, the hub identity, which assumes the role of each AWS account or inherits the permission in Google Cloud. If that identity needs a key, it is stored encrypted.

### Can a user be limited to certain clients?

No. Every user sees every client. There are two roles, User and Administrator, that differ in what they can change.

### Is the agent required? Does it open any port?

It is optional, and only needed to see the software inside machines and clusters. It opens no ports: it always starts the connection.

### What happens if I lose the encryption key?

The inventory is still in the database, but the stored credentials cannot be recovered and the instance does not start with them. Always keep a [copy of the key](../encryption-key/) off the machine.

## Deployment

### Docker Compose or Kubernetes?

Compose, if one machine is enough: it is simpler and has been measured with up to 1,000 accounts on 2 vCPU and 4 GB. Kubernetes, if you need several replicas or upgrades without a stop. The database has the same format on both.

### Can it run in one cloud and read another?

Yes. The instance can be on AWS, on Google Cloud or in your own data center. It only needs outbound HTTPS to the APIs it reads. From AWS, Google Cloud is accessed [without keys](../connect-gcp/#create-the-hub-identity), with Workload Identity Federation.

### Does it have to be exposed to the internet?

Not the interface: it can stay on your VPN. The agent endpoint has to be reachable from the machines that report. If it cannot be, use the [bucket transport](../agent/).

### Can I use my own PostgreSQL or a managed one?

Yes, PostgreSQL 16 or later with the `pg_trgm` extension. It has been tested with RDS and Cloud SQL.

### How do I add many accounts at once?

On AWS, the StackSet takes the role to the whole organization, and with discovery the accounts show up on their own in **Unassigned accounts**. On Google Cloud, the role is granted once on the organization or on a folder, and each project is registered by hand or through the [API](../api/).

### How do I know there is a new version?

On the [GitHub releases](https://github.com/nachrivcost/cloudminati/releases) page. Cloudminati does not upgrade itself or notify you. The procedure is in [Upgrade](../upgrade/).

## Use

### Why does a resource I just created not appear?

Because the account has not been synced since then. Click **Sync now** on its page.

### Can I find out who an IP belonged to a month ago?

Yes, if the account was already inventoried then and the retention period has not passed. Search the IP with `deleted:true`: each result shows the period it held it.

### Why do some changes have no author?

The author comes from CloudTrail or Cloud Audit Logs, and not everything is recorded there. The page gives the reason in each case, and [Change history](../history/#when-the-author-is-unknown) explains them.

### Can the data be exported?

With the [API](../api/), as JSON. Cryptography can also be downloaded as a CycloneDX CBOM from any overview.

## License

### Is it open source?

It is source-available, under the Business Source License 1.1. You can read it, modify it and use it in production. Each version moves to the Apache 2.0 license four years after it is published.

### Can I use it to serve my clients?

Yes, even if you charge for that service: managing their accounts, installing it for them or operating it. What is not allowed is offering Cloudminati to third parties as a product or service. This summary does not replace the text of the license.
