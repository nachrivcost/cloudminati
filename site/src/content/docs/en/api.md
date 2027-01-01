---
title: Use the API
description: How to sign in, make your first query, write data, walk through pages and handle the errors of the REST API.
section: api
order: 1
alt: api
---

Everything the interface does goes through a REST API, and you can use the same one from a script. It returns JSON and lives under `/api`, at the same address as the interface.

This page explains how to use it. The complete list of routes is in the [API reference](../api-reference/).

## API or MCP?

| You want… | Use |
|---|---|
| An AI agent to query the inventory | The [MCP server](../ai-agents/), with a personal token |
| A script or an integration of your own | The REST API, with a user and a password |

> **Personal tokens** (`cmt_…`) only open the MCP server. The REST API does not accept them: it uses the same session as the browser.

## 1. Create a user for the script

In **Users → New user**, create a local one with a long password and only for this. Give it the **User** role unless it has to administer the instance. Single sign-on users do not work here, because they have no password in Cloudminati.

The User role can read the inventory of **every client**, and also assign accounts, sync them and edit notes and attributes. Creating clients, projects and accounts takes the **Administrator** role. There is no read-only role.

## 2. Sign in

```sh
export CM=https://cloudminati.example.com
read -rs CM_PASSWORD && export CM_PASSWORD

CSRF=$(jq -n '{email: "reports@example.com", password: env.CM_PASSWORD}' \
  | curl -fsS -c cookies.txt -H 'Content-Type: application/json' --data-binary @- "$CM/api/auth/login" \
  | jq -r .csrf_token)
```

The response leaves you with two things:

- **The session cookie**, stored in `cookies.txt`. It identifies the user on every call. Protect the file like a password.
- **The CSRF token**, in the `CSRF` variable. You only need it to write.

The session expires after 12 hours without use, or after 7 days. The API then answers `401` and you have to sign in again.

## 3. Make your first query

Reads only need the cookie:

```sh
curl -fsS -b cookies.txt "$CM/api/clients"
```

```json
[
  { "id": 1, "name": "ACME Corp", "created_at": "2026-11-03T09:12:44Z" },
  { "id": 2, "name": "Globex", "created_at": "2026-11-03T09:15:02Z" }
]
```

## Search

`GET /api/search` takes the same [syntax](../search-syntax/) as the interface. With `-G` and `--data-urlencode`, curl encodes the spaces and symbols:

```sh
curl -fsS -b cookies.txt -G "$CM/api/search" \
  --data-urlencode 'q=postgresql < 15 client:"ACME Corp"' -d limit=100
```

| Parameter | What it is for |
|---|---|
| `q` | The search. Required |
| `limit` | Results per page, up to 100. 50 by default |
| `cursor` | Next page: the `next_cursor` of the previous response |
| `group_by` | `client`, `project` or `account`: adds how many results each one has |

This is a response, shortened:

```json
{
  "query": { "kind": "ip", "term": "10.4.197.240", "explain": [{ "key": "ip", "args": ["10.4.197.240"] }] },
  "results": [
    {
      "resource_id": 120,
      "name": "prod-app-3",
      "native_id": "i-0abc123def456",
      "provider": "aws",
      "normalized_type": "vm",
      "region": "eu-west-1",
      "state": "running",
      "match": { "value": "10.4.197.240", "ip_kind": "private", "valid_from": "2026-11-03T10:02:11Z", "valid_to": null },
      "client": { "id": 1, "name": "ACME Corp" },
      "project": { "id": 1, "name": "web" },
      "account": { "id": 2, "external_id": "123456789012", "name": "acme-pro" }
    }
  ],
  "total": 1,
  "total_capped": false
}
```

- `query.explain` says how the search was understood. If the result is not what you expected, look there first.
- `total` counts up to 10,000. Beyond that, `total_capped` is `true`.
- `indeterminate` holds the resources whose version has too little detail to know whether they meet the condition.

### Walk through every page

Repeat the call with the `next_cursor` you got until there is none:

```sh
cursor=""
while :; do
  page=$(curl -fsS -b cookies.txt -G "$CM/api/search" \
    --data-urlencode 'q=type:managed_db' -d limit=100 --data-urlencode "cursor=$cursor") || break
  echo "$page" | jq -r '.results[] | [.client.name, .account.external_id, .name, .region] | @csv'
  cursor=$(echo "$page" | jq -r '.next_cursor // empty')
  [ -n "$cursor" ] || break
done > databases.csv
```

## Write

Calls that change something (`POST`, `PUT`, `PATCH`, `DELETE`) also need the CSRF token and the content type:

```sh
curl -fsS -b cookies.txt -X POST "$CM/api/clients" \
  -H "X-CSRF-Token: $CSRF" -H 'Content-Type: application/json' \
  -d '{"name": "Initech"}'
```

If you have lost the token, `GET /api/auth/me` returns it again.

## Common examples

The calls below use these two functions, so as not to repeat the headers:

```sh
cm_get()  { local p=$1; shift; curl -fsS -b cookies.txt -G "$CM/api$p" "$@"; }
cm_send() { curl -fsS -b cookies.txt -X "$1" -H "X-CSRF-Token: $CSRF" -H 'Content-Type: application/json' -d "${3:-{\}}" "$CM/api$2"; }
```

**Accounts with problems**, to notify your alerting system:

```sh
cm_get /account-list -d problems=true | jq -r '.[] | .name'
```

**Register a whole client:** client, project, AWS account and access check. It takes an administrator user, and the role must already exist in the account:

```sh
client=$(cm_send POST /clients '{"name": "Initech"}' | jq .id)
project=$(cm_send POST "/clients/$client/projects" '{"name": "Production"}' | jq .id)
account=$(cm_send POST /accounts "{\"provider\": \"aws\", \"external_id\": \"123456789012\", \"name\": \"initech-pro\", \"project_id\": $project, \"connection_id\": 1}" | jq .id)
cm_send POST "/accounts/$account/validate" | jq '{ok, services}'
```

**Sync an account** and see how it is going:

```sh
run=$(cm_send POST "/accounts/$account/sync" | jq .id)
cm_get "/sync-runs/$run" | jq '{status, error_summary}'
```

**Who changed a resource:**

```sh
cm_get /resources/120/events | jq -r '.events[] | [.occurred_at, .change_kind, .field, .author_id] | @tsv'
```

**Download the CBOM of a client:**

```sh
cm_get /cbom -d client_id=1 > acme.cdx.json
```

**Sign out** when you finish:

```sh
cm_send POST /auth/logout && rm cookies.txt
```

## Errors

An error always carries an HTTP code and a message:

```json
{ "error": "missing or invalid X-CSRF-Token header" }
```

| Code | What it means | What to do |
|---|---|---|
| `400` | The request is malformed, has an unknown field or an invalid search | Read the message: it says what the problem is |
| `401` | There is no session, it has expired or the password is wrong | Sign in again |
| `403` | The CSRF token is missing, or the operation is for administrators only | Send `X-CSRF-Token` or use another user |
| `404` | That item or route does not exist | Check the identifier |
| `409` | It clashes with what is there: a repeated name, a client with projects | Resolve the conflict first |
| `415` | `Content-Type: application/json` is missing | Add the header |
| `429` | Too many sign-in attempts | Wait for the time in `Retry-After` |
| `503` | The server is busy or the query took too long | Retry with a wait, or narrow the query |

Five wrong passwords in a row lock the user for a while, and the answer is the same `401`.

## Good practice

- **Sign in once** and reuse the cookie. Sign-ins are limited per IP.
- **Run heavy queries one after another.** Searches and overviews are shared among users in turns, and several at once from the same user wait for each other.
- **Store identifiers**, not names: `id` does not change when a client or an account is renamed.
- **Ignore the fields you do not know.** A new version may add others.
- **Read the notes of each version** before upgrading if you have integrations. The API has no version number.
