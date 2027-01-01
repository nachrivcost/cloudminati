---
title: Find your way around
description: What each menu option holds, what each page shows and how to get to what you need quickly.
section: guides
order: 1
alt: interfaz
---

## How everything is organized

The inventory has four levels, and the interface always follows them in the same order:

```text
Client  ›  Project  ›  Cloud account  ›  Resource
```

You can go down level by level, or jump straight to the resource with search. The second is what you will do most of the time.

## The menu

| Option | What it is for |
|---|---|
| **Search box** | Above the menu, on every page. Press `/` to type in it and `Enter` to search. |
| **Home** | Search and the overview of every client. |
| **Search** | The full search: results, grouping and examples. See [How to search](../search/). |
| **Clients** | The list of clients. Each one leads to its projects and accounts. |
| **Accounts** | Every AWS account and Google Cloud project. **Only with problems** keeps the failing ones. |
| **Certificates** | The TLS certificates of every client, with their expiry and the places they are in. |
| **Unassigned accounts** | Accounts registered or discovered that have no project yet. They are not synced and do not appear in searches. |

Administrators also see:

| Option | What it is for |
|---|---|
| **Connections** | Identities used to access AWS and GCP, account discovery and registry credentials. |
| **Agents** | Registering, status, linking and revoking [agents](../agent/). |
| **Users** | Local users, roles and single sign-on. |
| **Attributes** | Definition of your own fields. |
| **Retention** | How long deleted resources and the history are kept. |

Your user menu, at the bottom left, has the light or dark theme, the language, the password change, the tokens for [AI agents](../ai-agents/) and signing out. On small screens, the menu opens with the button at the top left.

## The overviews

Home, each client, each project and each account show the same overview, limited to their scope: resources by type, sync status, versions of managed services, certificates, cryptography and recent changes.

**The figures are links.** Clicking "K8s clusters", a PostgreSQL version or the expired certificates opens the search with the filter already written. It is also the fastest way to learn the syntax: click a figure and look at the query it put in the box.

"Recent changes" lists modifications and deletions. New resources do not appear in that list.

## The page of an account

Almost everything about access is solved here:

- **Validate access** checks, service by service, that Cloudminati can read the account. If it fails, it shows what is missing and offers the role template.
- **Sync now** queues it ahead of the scheduled ones.
- **Syncs** lists the latest runs, with what failed in each one.
- **Move to another project** takes its resources and history along, and is recorded.
- **Disable** (administrators) stops syncing it without deleting its data.

## The page of a resource

You get here from any search result. It answers five questions:

1. **Where it is:** client, project, account, region and identifier.
2. **What it is like:** status, version, IPs with their kind (public or private), FQDNs, tags and provider attributes.
3. **What it holds:** the internal inventory, if there is an agent or its image has been scanned, with a package filter. Also its certificates and TLS settings.
4. **What your team knows:** custom attributes, notes in Markdown and links.
5. **What has changed:** the history, with the date and the [author](../history/) of each change.

Mind the date of the last sync: the page is a snapshot of that moment, not a live query to the cloud. If you need the data as it is now, sync the account.

## Three common paths

**An alert arrives with an IP.** Press `/`, paste the IP and press `Enter`. The result gives client, project and account. Open the resource and read the history to see who touched it last. If nothing comes up, click **Also search deleted resources**.

**You need to know who a version affects.** Search `postgresql < 15` and group **By client**. Each client appears with its number of databases.

**A new client arrives.** Create the client and its project in **Clients**, deploy the role in their accounts ([AWS](../connect-aws/), [GCP](../connect-gcp/)) and link them from the project or from **Unassigned accounts**.
