---
title: Search syntax
description: Complete reference of everything the search box understands, with every filter, its values and its limits.
section: guides
order: 3
alt: sintaxis-busqueda
---

This page is the reference: it has everything you can type in the search box. If you are starting out, read [How to search](../search/) first, with examples by situation and the most common mistakes.

## Summary

A search has **one term** at most and as many `key:value` **filters** as you need, in any order:

```text
postgresql < 15 client:"ACME Corp" region:eu-west-1
└─── term ────┘ └──────────── filters ────────────┘
```

| To search by… | Type | Details |
|---|---|---|
| Address or range | `10.0.3.15`, `10.0.0.0/16` | [IPs and ranges](#ips-and-ranges) |
| Domain | `api.example.com`, `*.example.com` | [FQDNs](#fqdns) |
| Name or identifier | `checkout`, `i-0abc123` | [Name](#name-or-identifier) |
| Version of a service | `postgresql < 15` | [Versions](#managed-service-and-runtime-versions) |
| Installed software | `php 7.4`, `software:openssl` | [Software](#installed-software) |
| Type, account, region, tag… | `type:vm`, `tag:env=prod` | [Filters](#filters) |
| Certificates | `cert:expiring` | [Certificates](#tls-certificates) |
| Keys and TLS | `key:quantum-vulnerable`, `tls:<1.2` | [Keys and TLS](#keys-and-tls) |
| Your own fields | `attr:CMS=true` | [Attributes](#custom-attributes) |
| Everything | `*` | [Every resource](#every-resource) |
| Deleted resources too | add `deleted:true` | [Deleted](#deleted-resources) |

## What is detected automatically

| You type | It is read as |
|---|---|
| `10.0.3.15`, `2001:db8::1` | Exact IP (IPv4 or IPv6) |
| `10.0.0.0/16` | Resources with an IP inside the range |
| `api.example.com` | Exact FQDN; if there is none, FQDNs containing it |
| `*.rds.amazonaws.com` | FQDNs ending in that domain |
| `kubernetes 1.35`, `postgresql < 15` | Catalog product and version |
| `php 7.4`, `symfony/http-kernel < 6` | Installed software and version |
| `*` | Every resource |
| Any other text | Resource name or identifier |

### IPs and ranges

An IP returns **every** match, even when it repeats across clients or accounts, which is common with private IPs. Each result says whether the IP is public or private. A CIDR range returns the resources with an IP inside it.

### FQDNs

A name with at least one dot and a final label made of letters (`api.example.com`) is searched as an exact FQDN, case-insensitive and with or without a trailing dot. If there is no exact match, the search reruns on its own looking for FQDNs that contain that text, and the badge says so with "no exact match".

With a leading `*.`, the search returns FQDNs ending in that domain: `*.example.com` finds `api.example.com` and `web.eu.example.com`.

### Name or identifier

Any other text is searched in the resource's name and native identifier (instance ID, bucket name…), case-insensitive. With 3 or more characters it finds resources that **contain** the text; with fewer, those that **start** with it.

The text is searched as it is, spaces included: `web prod` finds "web prod", but not "web-prod-01" or "prod-web". There are no wildcards inside a name either: type `web-prod` instead of `web-prod*`.

### Every resource

`*` returns every resource. It is useful together with filters, for example `* client:"ACME Corp" type:managed_db`. The figures in the overview on the home page and on each client, project and account open searches like this.

## Filters

Filters look like `key:value` and can go in any order, alone or next to a search term.

| Filter | What it does | Example |
|---|---|---|
| `type:` | Normalized type or the provider's native type | `type:k8s_cluster`, `type:aws.ec2.instance` |
| `provider:` | Provider | `provider:gcp` |
| `region:` | Region, exact value | `region:eu-west-1` |
| `client:` | Client name, exact and case-insensitive | `client:"ACME Corp"` |
| `project:` | Project name, same as `client:` | `project:web` |
| `account:` | Account name or identifier (AWS account ID or GCP project ID) | `account:123456789012` |
| `product:` | Product of the resource's version | `product:postgresql` |
| `version:` | Version exactly as the provider reports it | `version:8.0.35` |
| `tag:` | Tag or label with a given value, or with any value if `=value` is left out. Case-sensitive | `tag:env=prod`, `tag:owner` |
| `attr:` | Custom attribute (see below) | `attr:CMS=true` |
| `software:` or `sw:` | Installed software (see below) | `software:openssl` |
| `cert:` or `certificate:` | TLS certificates (see below) | `cert:expires<30d` |
| `key:` | KMS and Cloud KMS keys (see below) | `key:quantum-vulnerable` |
| `tls:` | TLS of load balancers and CDNs (see below) | `tls:<1.2` |
| `deleted:` | Includes deleted resources with `true`, `yes` or `1`. It does not work alone: it needs a term or another filter | `* deleted:true` |

The normalized types are `vm`, `k8s_cluster`, `managed_db`, `load_balancer`, `cdn`, `vpc`, `subnet`, `routes`, `object_storage`, `serverless_function`, `serverless_container`, `certificate` and `crypto_key`. Native types follow the `provider.service.resource` form, for example `aws.rds.cluster`, `aws.elbv2.alb`, `gcp.container.cluster` or `gcp.run.service`.

### How they combine

- Filters with different keys are ANDed: `type:vm region:eu-west-1` is the machines in that region.
- Several values of the same key are ORed: `provider:aws provider:gcp`.
- A term and filters are ANDed: `web type:load_balancer` is the load balancers whose name contains "web".
- There are no `AND`, `OR` or `NOT` operators, and a filter cannot be negated. The exception is `!=`, which exists for versions and in `attr:`.
- Leave no space after the colon: `type: vm` is searched as text.
- Quotes keep a value with spaces together, also after a key: `client:"ACME Corp"`, `tag:"Cost Center=IT"`.
- A word with a colon whose key is not a known filter stays in the search text. That way an IPv6 address or a `host:port` is not mistaken for a filter.

## Managed service and runtime versions

To search by version, type the product followed by a version or a condition. Versions are compared component by component, never as text, so `8.1` does not match `8.10`.

Products the search understands, with their aliases:

| Product | Aliases | What it covers |
|---|---|---|
| `kubernetes` | `k8s`, `eks`, `gke` | EKS and GKE clusters |
| `mysql` | `aurora-mysql` | RDS for MySQL, Aurora MySQL and Cloud SQL for MySQL |
| `postgresql` | `postgres`, `aurora-postgresql` | RDS for PostgreSQL, Aurora PostgreSQL and Cloud SQL for PostgreSQL |
| `mariadb` | | RDS for MariaDB |
| `oracle` | | RDS for Oracle |
| `sqlserver` | `mssql` | RDS for SQL Server and Cloud SQL for SQL Server |
| `python`, `nodejs` (`node`), `java`, `dotnet` (`.net`), `ruby`, `go` (`golang`), `php` | | Serverless function runtimes and, with internal inventory, installed runtimes |

Condition forms:

| You type | It matches |
|---|---|
| `kubernetes 1.35` | 1.35 and any 1.35.x |
| `mysql 8.0` | 8.0 and any 8.0.x, but not 8.01 |
| `postgresql < 15` | Versions before 15 (any 14.x or lower) |
| `postgresql <= 15` | Up to any 15.x |
| `kubernetes > 1.33` | 1.34 or later |
| `kubernetes >= 1.33` | 1.33.x or later |
| `mysql != 5.7` | Anything that is not 5.7.x |
| `postgresql >= 13 < 15` | Both conditions at once (a comma also works) |

The operators are `=`, `!=`, `<`, `<=`, `>` and `>=`, with or without a space before the version.

**Less precise versions.** Some providers report an incomplete version: the Lambda runtime `python3.12` does not include the patch. If the condition cannot be decided from what is known, the resource is not mixed with the results: it is listed separately under **Indeterminate**. For example, `python < 3.13` includes `python3.12`, while `python >= 3.12.4` lists it as indeterminate. OS-only runtimes such as `provided.al2023` have no language or version and do not appear in these searches.

With `php 7.4`, `python 3.12` and the other runtimes, the search looks at both the version reported by the provider (for example, the runtime of a .zip Lambda) and the runtimes in the internal inventory of machines and images.

## Installed software

If you have internal inventory (from the agent or from image scanning), you can search any package or library by name:

- `software:openssl` or `sw:openssl`: any version.
- `software:openssl 3.0`, `sw:openssl < 3`: with a condition after it.
- `symfony/http-kernel < 6`, `django >=5,<6`: package name followed by a condition, without `software:`.

The condition follows the rules of each package's ecosystem: epoch and revision for Debian and RPM, PEP 440 specifiers for Python, npm and Composer ranges (`^6.4`, `~2.0`), and operators (`=`, `!=`, `<`, `<=`, `>`, `>=`) for the rest. A bare version is a prefix, as with managed services.

If you type "name number" and no package has that name, it is searched as plain text. The other way round: if you search a single word that is also an installed package, the UI tells you and offers **Search as software**.

Each result shows up to five matches with their version and origin: the machine's agent, an image (with its digest) and how the resource uses it (container, workload or serverless), or the runtime only.

**Not found is not the same as not inventoried.** Next to the results, a notice counts the resources in scope that lack a complete internal inventory, grouped by reason (no agent, registry not reachable, runtime only…). A resource missing from the results does not mean it lacks that software if it could not be inventoried.

## TLS certificates

`cert:` finds certificates from AWS Certificate Manager, Google Cloud Certificate Manager, Compute Engine SSL certificates and the ones agents report from machines and clusters. Each result is the resource that holds the certificate (the provider certificate, or the machine or cluster of the agent) with the certificates that match.

| You type | It matches |
|---|---|
| `cert:all` or `cert:*` | Every certificate |
| `cert:expired` | Already expired |
| `cert:expiring` | Expiring within the policy threshold (30 days by default) |
| `cert:expires<30d` | Expiring within that number of days, expired ones included |
| `cert:weak` | Weak by the policy: RSA key under 2048 bits or an MD2, MD5 or SHA-1 signature by default |
| `cert:domain:shop.example.com` | Valid for that name, also through a wildcard such as `*.example.com` |
| `cert:domain:*.example.com` | For that domain or any name under it |
| `cert:issuer:"Let's Encrypt"` | Issuer containing the text |
| `cert:alg:rsa-1024`, `cert:alg:ecdsa`, `cert:alg:sha1` | Key algorithm, with or without its size, or signature hash |
| `cert:sha256:<fingerprint>` | One certificate by its SHA-256 fingerprint, with or without colons |

`cert:alg:` takes `rsa`, `ecdsa` and `ed25519`, and the hashes `md2`, `md5`, `sha1`, `sha256`, `sha384` and `sha512`. Plain text next to `cert:`, `key:` or `tls:` filters by name.

Several `cert:` filters are ANDed, and they combine with the rest: `cert:expiring client:ACME` or `cert:weak type:vm`. If a certificate matches on an agent that is not linked to a machine or cluster, the results count it apart and it is listed on the **Certificates** page. When you search a bare name such as `shop.example.com`, the UI tells you if certificates are valid for it.

The **Certificates** page lists each certificate once, by fingerprint, with every place it is in: the same certificate imported in ACM and installed on three machines is one row with four locations. Its detail also shows the load balancers and CDNs that use it. The overview figures for expired, expiring and weak certificates open that page with the same scope. An administrator changes the thresholds with **Policy** on that page; they apply when you read, without notifications.

## Keys and TLS

`key:` and `tls:` search the [cryptographic inventory](../cryptography/). Each result is the key, or the load balancer or CDN, with the key or listeners that match.

| You type | It matches |
|---|---|
| `key:*` | Every KMS and Cloud KMS key |
| `key:quantum-vulnerable` | Keys a quantum computer could break: RSA and elliptic curves |
| `key:quantum-safe` | Symmetric keys (AES, HMAC) and post-quantum ones (ML-DSA, ML-KEM, SLH-DSA) |
| `key:alg:rsa-2048`, `key:alg:ec-p256`, `key:alg:ml-dsa-65` | Algorithm, with or without size, curve or parameter set |
| `key:usage:sign` | Usage: `encrypt`, `sign`, `mac`, `key_agreement`, `kem` or `wrap` |
| `key:managed:customer` | Customer managed keys, or `provider` for those the cloud creates for its services |
| `tls:*` | Every HTTPS or TLS listener and every CDN |
| `tls:weak` | Weak by the TLS policy: TLS 1.0 or 1.1 accepted, or a weak cipher suite (RC4, DES, 3DES, NULL, EXPORT, anonymous) by default |
| `tls:<1.2` | Accepts some version older than TLS 1.2 |
| `tls:1.0`, `tls:ssl3` | Accepts that version |
| `tls:no-pq`, `tls:pq` | Without or with post-quantum key exchange in TLS 1.3 |
| `tls:policy:2016-08` | Security policy whose name contains the text |
| `tls:cipher:CBC` | Accepts a cipher suite whose name contains the text. Names are the IANA ones (`TLS_RSA_WITH_AES_128_CBC_SHA`), not OpenSSL's (`AES128-SHA`) |

They combine with the rest of filters (`tls:weak client:ACME`, `key:quantum-vulnerable type:crypto_key provider:gcp`), but `key:`, `tls:` and `cert:` search different things, so use one of them per search.

## Custom attributes

`attr:` filters by the attributes an administrator defines:

| You type | It matches |
|---|---|
| `attr:CMS` | Items with any value for the attribute |
| `attr:CMS=true` | Equal value (yes/no attributes take `true`, `false`, `sí` and `no`) |
| `attr:Platform!=WordPress` | Different value; items without a value do not count |
| `attr:"Support level=Gold"` | Quotes when the name or value has spaces |
| `attr:Hours>=10` | Numbers and dates also take `<`, `<=`, `>` and `>=` |
| `attr:Renewal<2027-01-01` | Dates as `YYYY-MM-DD` or `DD/MM/YYYY` |

Text and lists are case-insensitive. For multiple choice lists, `=` matches when the item has that option among its values. An attribute that does not exist, or a value that does not fit its type, returns an error that explains why.

Attributes are not inherited: a resource only matches on its own value, not its client's. If the search only has attribute and hierarchy filters (`client:`, `project:`, `account:`), besides the resources you also get, in a separate block, the clients, projects and accounts that have that value, up to 50 per level.

## Deleted resources

By default only active resources are searched. Add `deleted:true` to include deleted ones: each carries a badge with its deletion date and, in IP or FQDN searches, the period during which it held that address. If an IP moved from one resource to another, you see both with their dates.

If a search returns nothing, the UI offers **Also search deleted resources**, which reruns the query with `deleted:true`.

## Grouping and paging

Results can be grouped **By client**, **By project** or **By account** to see how many matches each one has, for example to find which clients run clusters below a given version.

Pages hold 50 results and **Load more** fetches the next one. The total is counted up to 10,000; above that the UI shows "more than 10,000". If a version search spans too many resources of one product, you are asked to narrow it with a client or type filter.

## Limits

| Limit | Value |
|---|---|
| Length of the search | 2,000 bytes |
| Filters | 50 |
| Version conditions | 10, and 100 characters in all |
| Time | 15 seconds |
| Counted total | 10,000 results |

## From the API and AI agents

The same syntax works in `GET /api/search` ([API](../api/#search)) and in the `search` tool of the [MCP server](../ai-agents/).
