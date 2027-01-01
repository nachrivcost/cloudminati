---
title: API reference
description: Every route of the REST API, with its parameters, the body it expects and who can call it.
section: api
order: 2
alt: referencia-api
---

Every route goes after `/api`. If this is your first time, start with [Use the API](../api/).

The **Access** column says who can call it: **public** (no session), **user** (anyone signed in) or **admin** (administrators only). Writes need `X-CSRF-Token` and `Content-Type: application/json`. An unknown field in the body returns `400`, and the body can be up to 1 MiB.

## Session and users

| Route | Access | What it does |
|---|---|---|
| `GET /auth/status` | public | Whether the first setup is pending and whether there is single sign-on |
| `POST /auth/setup` | public | Registers the first administrator, with the setup token |
| `POST /auth/login` | public | Signs in: `email`, `password` |
| `POST /auth/logout` | user | Signs out |
| `GET /auth/me` | user | Current user and CSRF token |
| `POST /auth/password` | user | Changes your password: `current_password`, `new_password` |
| `GET /auth/tokens` | user | Your tokens for MCP |
| `POST /auth/tokens` | user | Creates one: `name`, `expires_in_days`. The token is only returned here |
| `DELETE /auth/tokens/{id}` | user | Revokes it |
| `GET /auth/oidc/start` | public | Starts single sign-on, in the browser |
| `GET /auth/oidc/callback` | public | Return from the identity provider |
| `GET /users` | admin | List of users |
| `POST /users` | admin | Creates one: `email`, `display_name`, `role` (`admin` or `user`), `password` |
| `GET /users/{id}` | admin | One user |
| `PATCH /users/{id}` | admin | Changes `display_name`, `role`, `disabled` or `password` |
| `DELETE /users/{id}/sessions` | admin | Closes all their sessions |

## Clients and projects

| Route | Access | What it does |
|---|---|---|
| `GET /clients` | user | List of clients |
| `POST /clients` | admin | Creates one: `name` |
| `GET /clients/{id}` | user | One client |
| `PATCH /clients/{id}` | admin | Changes `name` |
| `DELETE /clients/{id}` | admin | Deletes it. `409` if it has projects |
| `GET /clients/{id}/projects` | user | Its projects |
| `POST /clients/{id}/projects` | admin | Creates a project: `name` |
| `GET /clients/{id}/summary` | user | Projects and accounts with resources by type |
| `GET /projects` | user | Every project, with its client |
| `GET /projects/{id}` | user | One project |
| `PATCH /projects/{id}` | admin | Changes `name` |
| `DELETE /projects/{id}` | admin | Deletes it. `409` if it has accounts |

## Accounts

| Route | Access | What it does |
|---|---|---|
| `GET /accounts` | user | Accounts. Filters: `project_id`, `status`, `provider` |
| `GET /account-list` | user | Accounts with client and status. Filters: `client_id`, `project_id`, `provider`, `problems=true` |
| `POST /accounts` | admin | Registers one: `provider`, `external_id`, `name`, `project_id`, `role_arn`, `connection_id` |
| `POST /accounts/assign` | user | Assigns several to a project: `account_ids`, `project_id` |
| `GET /accounts/{id}` | user | One account |
| `PATCH /accounts/{id}` | admin | Changes `name`, `role_arn`, `connection_id` or `enabled` |
| `DELETE /accounts/{id}` | admin | Deletes it with all its data |
| `POST /accounts/{id}/assign` | user | Moves it to another project: `project_id` |
| `GET /accounts/{id}/moves` | user | Project history |
| `POST /accounts/{id}/validate` | user | Checks the access, service by service |
| `POST /accounts/{id}/sync` | user | Queues a sync. `202` if it is new, `200` if there was one already, `409` if the account is not active |
| `GET /accounts/{id}/syncs` | user | Last 20 syncs |
| `GET /sync-runs/{id}` | user | One sync, with the result of each part |
| `GET /accounts/{id}/resources` | user | Resources, 100 at a time. Filters: `type`, `after`. Repeat with the `after` you get until it is `0` |
| `PUT /accounts/{id}/agent-bucket` | admin | Bucket of the agent mailbox: `bucket` |

## Search and resources

| Route | Access | What it does |
|---|---|---|
| `GET /search` | user | [Searches](../api/#search): `q`, `limit`, `cursor`, `group_by` |
| `GET /resources/{id}` | user | One resource, with IPs, FQDNs, tags and provider attributes |
| `GET /resources/{id}/events` | user | Changes, newest first, with their author, and the `total`. Filters: `from` (inclusive) and `to` (exclusive) in RFC 3339, `limit` (up to 200), `offset` |
| `GET /resources/{id}/inventory` | user | Software it holds, up to 5,000 items |
| `GET /resources/{id}/certificates` | user | Certificates it uses |
| `GET /resources/{id}/crypto` | user | Keys and TLS settings |
| `DELETE /resources/{id}` | admin | Permanently deletes a resource that is already deleted. `409` if it is still active |
| `GET /providers` | user | Available providers |
| `GET /types` | user | Resource types and their equivalent in each provider |

## Overviews

| Route | Access | What it does |
|---|---|---|
| `GET /overview` | user | Overview of every client |
| `GET /clients/{id}/overview` | user | Overview of a client |
| `GET /projects/{id}/overview` | user | Overview of a project |
| `GET /accounts/{id}/overview` | user | Overview of an account |

## Certificates and cryptography

| Route | Access | What it does |
|---|---|---|
| `GET /certificates` | user | Certificates. Filters: `client_id`, `project_id`, `account_id`, `status`, `q`, `limit`, `offset` |
| `GET /certificates/{key}` | user | One certificate and where it is |
| `GET /certificate-policy` | user | What counts as weak and when expiry is flagged |
| `PUT /certificate-policy` | admin | Changes it: `min_rsa_bits`, `weak_hashes`, `expiring_days` |
| `GET /crypto-policy` | user | Minimum TLS version and weak ciphers |
| `PUT /crypto-policy` | admin | Changes it: `min_tls`, `weak_ciphers` |
| `GET /cbom` | user | CBOM in CycloneDX 1.7. Filters: `client_id`, `project_id`, `account_id` |

## Attributes, notes and links

They exist at four levels. Replace `{level}` with `clients`, `projects`, `accounts` or `resources`:

| Route | Access | What it does |
|---|---|---|
| `GET /{level}/{id}/attributes` | user | Attribute values |
| `PUT /{level}/{id}/attributes/{def}` | user | Sets a value: `value`. `null` removes it |
| `GET /{level}/{id}/notes` | user | Notes |
| `POST /{level}/{id}/notes` | user | Adds one, in Markdown: `body` |
| `GET /{level}/{id}/links` | user | Links |
| `POST /{level}/{id}/links` | user | Adds one: `title`, `url` |
| `PATCH /notes/{id}` | user | Edits a note: `body` |
| `DELETE /notes/{id}` | user | Deletes a note |
| `DELETE /links/{id}` | user | Deletes a link |
| `GET /attributes` | user | Defined attributes |
| `POST /attributes` | admin | Defines one: `name`, `type` (`bool`, `text`, `number`, `date`, `enum`, `multi_enum`), `levels` (`client`, `project`, `account`, `resource`), `options` |
| `PATCH /attributes/{id}` | admin | Changes it. The type cannot be modified |
| `DELETE /attributes/{id}` | admin | Deletes it with its values |

## Connections and discovery

| Route | Access | What it does |
|---|---|---|
| `GET /connections` | admin | Connections, without their credentials |
| `POST /connections` | admin | Creates one: `provider`, `name`, `credential_mode` (`ambient`, `access_key`, `sa_key` or `wif_config`), `credential`, `default_role_name` |
| `GET /connections/{id}` | admin | One connection |
| `PATCH /connections/{id}` | admin | Changes the name, the role or the credential |
| `DELETE /connections/{id}` | admin | Deletes it. `409` if any account uses it |
| `GET /connections/{id}/identity` | admin | Identity it accesses with |
| `GET /aws/external-id` | admin | ExternalId of the instance |
| `GET /aws/role-template` | admin | CloudFormation template of the role |
| `GET /aws/stackset-template` | admin | Template for the whole organization |
| `GET /aws/onboarding` | admin | Data and links to deploy the role: `connection_id` |
| `GET /discovery-sources` | admin | Discovery sources |
| `POST /discovery-sources` | admin | Creates one: `kind` (`aws_org`), `external_id`, `name`, `connection_id`, `role_arn` |
| `PUT /discovery-sources/{id}/trail` | admin | Organization trail: `trail_uri`, `trail_account_id` |
| `POST /discovery-sources/{id}/run` | admin | Runs it now |
| `DELETE /discovery-sources/{id}` | admin | Deletes it |
| `GET /registry-credentials` | admin | Registry credentials, without the password |
| `POST /registry-credentials` | admin | Adds one: `host`, `username`, `password` |
| `DELETE /registry-credentials/{id}` | admin | Deletes it |

## Agents

| Route | Access | What it does |
|---|---|---|
| `GET /agents` | admin | Agents and their status |
| `POST /agents` | admin | Registers one: `kind` (`host` or `cluster`), `name`, `client_id`. The token is only returned here |
| `POST /agents/{id}/revoke` | admin | Revokes it |
| `PUT /agents/{id}/resource` | admin | Links it by hand: `resource_id`, or `null` to remove the link |
| `POST /agents/{id}/auto-link` | admin | Goes back to automatic linking |
| `GET /agent-settings` | admin | Hours without reports until it is stale |
| `PUT /agent-settings` | admin | Changes them: `stale_hours` |

## Settings

| Route | Access | What it does |
|---|---|---|
| `GET /retention` | admin | Retention periods and last cleanup |
| `PUT /retention` | admin | Changes them: `deleted_resource_days`, `change_event_days` |
| `POST /retention/run` | admin | Runs the cleanup now |
| `GET /settings/oidc` | admin | Single sign-on settings |
| `PUT /settings/oidc` | admin | Changes them |
| `POST /settings/oidc/test` | admin | Checks an issuer: `issuer` |
