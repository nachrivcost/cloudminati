---
title: How to search
description: What to type for each thing you want to find, how to narrow a search, how to read the results and what to check if something is missing.
section: guides
order: 2
alt: busqueda
---

## The essentials

1. Press `/` on any page, or go to **Search**.
2. **Type what you have**: an IP, a domain, a name or a product with its version. There is no need to say which kind it is.
3. **Add filters** as `key:value` if there are too many results, for example `type:vm` or `client:"ACME Corp"`.
4. **Read the badges** above the results: they say how the search was understood. If it is not what you meant, they show why.

A search always covers every client, and only active resources. This page has what you need day to day. The complete list is in [Search syntax](../search-syntax/).

## What to type in each case

### I have an address or a domain

| I want to know… | Type |
|---|---|
| Who an IP belongs to | `203.0.113.92` |
| Who an IP that is no longer in use **belonged** to | `203.0.113.92 deleted:true` |
| What is in a range | `10.40.0.0/16` |
| What is in that range for a single client | `10.40.0.0/16 client:"ACME Corp"` |
| Which resource answers for a domain | `api.example.com` |
| Every name under a domain | `*.example.com` |

### I have a name or an identifier

| I want to find… | Type |
|---|---|
| A machine by its id | `i-0abc123def456` |
| Whatever has "checkout" in its name | `checkout` |
| Only the load balancers with that name | `checkout type:load_balancer` |
| Whatever carries a tag | `tag:env=prod` |
| Whatever has the tag, with any value | `tag:owner` |

### I want a list

| I want to see… | Type |
|---|---|
| Every database | `type:managed_db` |
| Every machine of a client in one region | `type:vm client:"ACME Corp" region:eu-west-1` |
| The functions of AWS and GCP | `type:serverless_function` |
| Everything in an account | `account:123456789012` |
| Every PostgreSQL, in any version | `product:postgresql` |
| Absolutely everything | `*` |

### I am worried about a version

| I want to know… | Type |
|---|---|
| Which PostgreSQL are older than 15 | `postgresql < 15` |
| Which clusters run Kubernetes 1.33 | `kubernetes 1.33` |
| Which MySQL are between two versions | `mysql >= 5.7 < 8.0` |
| Where PHP 7.4 is still in use | `php 7.4` |
| Where a package is installed | `software:openssl` |
| Where it is in a vulnerable version | `software:openssl < 3.0.7` |

Software installed inside machines and clusters is only known with the [agent](../agent/). Lambda and Cloud Run images are scanned without it.

### Certificates, keys and TLS

| I want to know… | Type |
|---|---|
| Which certificates expire this month | `cert:expires<30d` |
| Which have already expired | `cert:expired` |
| Which certificates are valid for a domain | `cert:domain:shop.example.com` |
| Which endpoints accept old TLS | `tls:<1.2` |
| Which keys are vulnerable to quantum computers | `key:quantum-vulnerable` |

### Your own data

| I want to know… | Type |
|---|---|
| Which resources are marked as CMS | `attr:CMS=true` |
| Which contracts end before a date | `attr:Renewal<2027-06-30` |

The names depend on the attributes an administrator has defined.

## Narrow a search step by step

Say you have to warn the clients that run old PostgreSQL databases in production:

| Step | Search | What it does |
|---|---|---|
| 1 | `postgresql` | Nothing useful: without a version, it looks for that text in names |
| 2 | `product:postgresql` | Every PostgreSQL |
| 3 | `postgresql < 15` | Only the old ones |
| 4 | `postgresql < 15 tag:env=prod` | Only those in production |
| 5 | The same, with **By client** | How many each client has |

To share it, copy the browser's address: the search is in it.

### How filters combine

- **Different** filters add up: `type:vm region:eu-west-1` is machines **and** in that region.
- The **same** filter repeated widens the search: `region:eu-west-1 region:eu-west-3` is one region **or** the other.
- Values with spaces go in quotes: `client:"ACME Corp"`.

## Read the results

- **Match:** the IP, domain or version that brought the resource up. IPs say whether they are public or private.
- **The same IP in several clients** is normal with private addresses. Tell them apart by client and account.
- **Indeterminate:** resources whose version has less detail than you asked for. They may or may not meet the condition, so check them by hand.
- **Without internal inventory:** in software searches, how many resources could not be looked into. A resource missing from the results does not prove it lacks the package.
- **Deleted:** with `deleted:true`, the date it disappeared and the period it held that IP.

## If you do not get what you expect

| You typed | What happens | Type |
|---|---|---|
| `client:ACME Corp` | Without quotes, the client is "ACME" and "Corp" becomes text | `client:"ACME Corp"` |
| `client:acme` | Clients, projects and accounts are compared by their whole name, not a part of it | `client:"ACME Corp"` |
| `type:ec2` | It is not a known type, and there is no error: it finds nothing | `type:vm` |
| `region:eu` | The region is exact | `region:eu-west-1` |
| `type: vm` | With a space after the colon it is searched as text | `type:vm` |
| `tag:env:prod` | The value goes after `=` | `tag:env=prod` |
| `tag:Env=Prod` | Tags are case-sensitive | Write it as it is in the cloud |
| `web prod` | It looks for that text in a row, space included | `web-prod`, or just the rarer word |
| `web*` | Names have no wildcards. Any name that contains the text is already found | `web` |
| `10.0.0.*` | Ranges use CIDR notation | `10.0.0.0/24` |
| `https://api.example.com/login` | Only the domain is searched | `api.example.com` |
| `10.0.3.15:443` | The port is not needed | `10.0.3.15` |
| `postgresql` | Without a version, it looks in names | `product:postgresql` |
| `version:15` | It is the exact text the provider reports | `postgresql 15` |
| `deleted:true` | There is nothing to search for | `* deleted:true` |
| `web OR api`, `-type:vm` | There is no `OR`, `NOT` or negated filter | Run two searches |

If the search is well written and a resource is still missing, check three things:

1. **That its account is assigned.** Those in **Unassigned accounts** are not searched.
2. **That the account is synced.** Its page shows the date and the errors. A resource created a few minutes ago does not appear until the next sync.
3. **That Cloudminati inventories that type.** The list is in [What Cloudminati is](../introduction/#providers-and-resource-types).
