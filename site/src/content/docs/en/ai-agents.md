---
title: AI agents (MCP)
description: Connect Claude Code or any other MCP client to Cloudminati so an AI agent can query the inventory, read-only.
section: guides
order: 6
alt: agentes-ia
---

## What it is for

Cloudminati serves an MCP (Model Context Protocol) endpoint so that an AI agent can answer questions about the inventory, such as "which clients run a PHP version older than 8.1?" or "which account does 10.0.3.15 belong to?". The agent runs the same searches you would run in the search box and reads the resource details, history and internal inventory.

Access is read-only: no tool changes anything in Cloudminati or in the cloud accounts, not even for administrators. The agent sees exactly what the owner of the token sees in the web interface.

## Create a token

1. Open the user menu at the bottom of the sidebar and choose **"AI agents (MCP)"**.
2. Give the token a name that tells you where it is used (for example, "Claude Code on my laptop") and choose how long it lasts: 30, 90 or 365 days.
3. Copy the token. It is shown only once; Cloudminati keeps only its hash.

Each user can have up to 20 tokens. A token only opens the MCP endpoint: it does not give access to the web interface or to the user API.

## Connect Claude Code

The same dialog shows the command with your instance address and the token:

```bash
claude mcp add --transport http cloudminati https://cloudminati.example.com/mcp --header "Authorization: Bearer cmt_..."
```

## Connect another client

Any client that supports the Streamable HTTP transport works. Configure:

| Setting | Value |
|---|---|
| URL | `https://<your instance>/mcp` |
| Header | `Authorization: Bearer <token>` |

The endpoint is served on the same address and port as the web interface, so it needs no extra port or proxy rule.

## Available tools

| Tool | What it returns |
|---|---|
| `search` | The results of a query in the [search syntax](../search-syntax/), with client, project and account, paginated |
| `get_resource` | A resource's details: type, state, version, tags, IPs, FQDNs, custom attributes, notes, links and certificates |
| `resource_history` | The changes of a resource, with date and author, paginated and by date range |
| `resource_inventory` | The software inside a machine, cluster, function or container, filterable by package name |
| `overview` | The summary of the whole instance, a client, a project or an account |
| `list_accounts` | Cloud accounts with their status, last sync and resource count; can return only the ones with problems |
| `list_hierarchy` | Clients and projects, to resolve the names in a question |
| `get_certificate` | A TLS certificate by its SHA-256 fingerprint, with every place it is found |
| `get_cbom` | The [CBOM](../cryptography/) of the instance, a client, a project or an account, in CycloneDX 1.7 |

The data is as current as the last sync of each account, usually less than an hour old.

## Revoke a token

In the same dialog, the list shows each token with its creation date, expiry and last use. The bin icon revokes it: the next request with that token is rejected. Disabling a user, changing their password or signing out their sessions also revokes all their tokens.

## Audit

Each tool call is written to the instance log with the user, the tool and its duration (`mcp tool call`), as are token creation and revocation.
