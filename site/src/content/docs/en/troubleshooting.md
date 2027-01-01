---
title: Troubleshooting
description: Common error messages and failures, by the place where they appear, with their cause and how to fix them.
section: help
order: 2
alt: problemas
---

Look here for the message you see, or go to the section of the place that fails.

## Where to start

| What fails | Where to look first |
|---|---|
| The instance does not start or respond | `docker compose logs cloudminati migrate`, or `kubectl logs` of the pod |
| An account does not sync | Its page: **Validate access** and **Syncs** |
| An agent does not show up | **Agents**, and `docker logs cloudminati-agent` on the machine |
| A search does not return what you expect | The badges above the results, and [How to search](../search/#if-you-do-not-get-what-you-expect) |

## The instance does not start

### `database schema has pending migrations`

The database is from an earlier version and nobody has applied the migrations. On Compose the `migrate` service does it: see why it failed with `docker compose logs migrate` and run `docker compose up -d` again.

### `database schema is newer than this binary`

You started an older version than the one that created the schema. Go back to the new version, or [restore the backup](../upgrade/#go-back-to-the-previous-version) from before the upgrade.

### Error about the `pg_trgm` extension

The database does not have it available or the user cannot create it. On an external PostgreSQL, create it as an administrator: `CREATE EXTENSION pg_trgm;`.

### `the database holds credentials encrypted with keys that are not loaded`

The encryption key is not the one that encrypted the data. The message includes the fingerprint of the missing one. Put the original key in `secrets/kek` or in the Kubernetes Secret. It usually happens when a backup is restored with a newly generated key.

### `the database holds encrypted credentials but no key-encryption key configured`

No key is configured. Check that the file exists and that `CLOUDMINATI_KEK_FILE` points to it.

### `a key must be 32 random bytes in base64`

The key file is empty or has another format. Generate it with `keys generate`, as in the [installation](../install-compose/). If the instance already had data, recover the original: it will not start with a new one.

### `permission denied` when reading a secret

The container runs as user 65532 and cannot read the file. On Compose, the files in `secrets/` have `644` permissions inside a `700` directory.

### `set either X or X_FILE, not both`

A variable is set both with its value and with its file. Keep only one.

## I cannot sign in

### I cannot find the setup token

It is printed in the log at startup and lasts 24 hours: `docker compose logs cloudminati | grep setup_token`. If it has expired, restart the container and it generates another. On Kubernetes it is in the `web` pods.

### `the instance already has users`

The first administrator already exists. Ask whoever created it to add you in **Users**.

### The password is right, but the sign-in page comes back

The session cookie only travels over HTTPS, except on `localhost`. Set up [TLS or a reverse proxy](../install-compose/#exposing-the-ui-and-the-agent-endpoint), or go through an SSH tunnel to `localhost`.

### `invalid email or password; after several failed attempts, wait a few minutes`

If the password is right, the user is locked after several failures in a row. Wait up to 30 minutes, or ask an administrator to set a new one.

### Everyone gets `429` when signing in

Behind a proxy, Cloudminati sees everyone with the same IP and they share the limit. Set the proxy's IP in [`CLOUDMINATI_TRUSTED_PROXIES`](../configuration/#server-and-network).

### Single sign-on rejects a user

| Cause | Fix |
|---|---|
| Their email already belongs to a local user | They have to sign in with their password: the two users are not merged |
| They are in none of the configured groups | Add them to the group, or allow users without a group |
| The provider says their email is not verified | Verify it in the provider |
| The groups do not arrive in the token | Check the groups claim and the scopes |
| The redirect URI does not match | Register it exactly as the settings show it |

## An AWS account does not work

### Validation returns `AccessDenied` when assuming the role

This is the most common failure when connecting an account. Check, in this order:

1. That the role exists in **that** account and has the name set in the connection.
2. That its `ExternalId` is the one in **Connections**. Each instance has its own.
3. That the role trusts the **trusted principal** the connection shows, copied as it is.
4. That the hub identity has `sts:AssumeRole` permission on that role.
5. That no organization policy (SCP) prevents it.

### "The account's role is outdated"

The role lacks a permission that was added after it was deployed. Everything else keeps syncing. [Update the role](../upgrade/#2-the-role-of-the-accounts).

### The connection with the environment identity gets no credentials on EC2

From a container there is one more network hop to the metadata service. Raise the instance's hop limit to 2:

```sh
aws ec2 modify-instance-metadata-options --instance-id <id> --http-put-response-hop-limit 2 --http-tokens required
```

### `the role belongs to account X, not Y`

The role ARN is from another account. Correct it, or leave it empty and Cloudminati builds it from the account number.

### `account X is already registered` or `already linked to project`

An account can only exist once. If discovery found it, assign it from **Unassigned accounts**.

## A Google Cloud project does not work

### `SERVICE_DISABLED`

Read which project the message names. If it is the **quota project**, enable the APIs there:

```sh
gcloud services enable logging.googleapis.com sqladmin.googleapis.com --project <quota-project>
```

If it is the client's project, there is nothing to fix: Cloudminati treats it as a service without resources.

### `PERMISSION_DENIED` on every service

The hub identity does not have the role on that project. Check with **Hub identity** that it is the one you expect, and that the role is granted on the organization or on a folder that **contains** the project. A permission you have just granted takes a few minutes to spread.

### The inventory works, but there are no authors

Only Cloud Logging is failing. Check that `logging.googleapis.com` is enabled in the quota project and that your DNS does not block it: some filters have it in their telemetry lists.

## A sync fails

| Status or message | What it means | What to do |
|---|---|---|
| Partial, `N of M scopes failed` | Some regions or services failed. The rest is up to date, and nothing is deleted from the part that failed | Open the sync and read the error of each part |
| Error, `every scope failed` | Everything failed. It is usually the network or the credential | Click **Validate access** |
| No access, `every scope was denied` | The role no longer lets it in. Earlier data is kept | Check the role and click **Validate access** |
| `the account is …; only active accounts are synced` | The account is unassigned, disabled or without access | Assign it, enable it or validate the access |
| Throttling error | The cloud is limiting the calls | Nothing: it is retried on its own |

If **every** account is behind, it is a capacity problem: see [Scaling and performance](../scaling/).

## An agent does not report

The agent's own messages are in [its guide](../agent/#troubleshooting). These are the ones the instance returns:

| Response | Cause | Fix |
|---|---|---|
| `401` | The token is wrong or the agent is revoked | Register another agent and change the token file |
| `413` | The report is too large | Check that the agent's version is the instance's |
| `429` | It reports too often, or two agents share a token | Use one token per machine and raise the interval |
| `503` | The instance is busy | Nothing: the agent retries |
| `404` or an HTML page | The URL points to the interface | Use the agent endpoint, port 8081 by default |
| Certificate error | The agent does not trust your CA | Set the file in `CLOUDMINATI_CA_FILE` |

### The agent reports, but it is not linked

The **Agents** page gives the reason. Most of the time the machine is not in the inventory yet, because its account is unassigned or has not been synced. If several machines match, use **Link** to choose the right one.

## A resource's software is missing

Its page gives the status of the internal inventory:

| Status | What to do |
|---|---|
| No agent | [Install the agent](../agent/) |
| Agent not reporting | Look at its logs: it has been silent for more than 24 hours |
| Pending scan | Wait: the image is in the queue |
| Registry inaccessible | Add its credential in **Connections**, or check the role's permissions on the registry |
| Scan failed | Read the reason on the page. If it is size or time, raise the [limits](../configuration/#image-scanning) |
| Runtime only | Not a failure: only the language of that function is known |
| Type not supported | Not a failure: it cannot be looked into |

### `the registry X does not answer over HTTPS`

Cloudminati does not send credentials or download images over HTTP. The best fix is to add TLS to the registry. If that is not possible, [`CLOUDMINATI_SCANNER_ALLOW_HTTP=true`](../configuration/#image-scanning) allows it, and its credentials then travel unencrypted.

## Search errors

| Message | What to do |
|---|---|
| `type an IP, CIDR, FQDN or name, or add a filter such as type:vm` | There is nothing to search for. `deleted:true` is not enough: use `* deleted:true` |
| `key:, tls: and cert: search different things` | Run one search for each |
| `invalid version constraint` | Write the version with numbers: `software:openssl < 3`. Without `software:`, a condition that is not understood is searched as a name |
| `unknown certificate filter` | The message lists the ones that exist |
| `there is no attribute named "X"` | Check the name in **Attributes** |
| `the search took too long` | Add a client, type or account filter |
| `too many resources of this product` | Add a client or type filter |

## `the server is busy, try again in a moment`

There are too many heavy queries at once, or one took more than 15 seconds. If it keeps happening with little use, look at PostgreSQL's CPU.

## Get help

Open an [issue on GitHub](https://github.com/nachrivcost/cloudminati/issues) with the version, how it is deployed, the full message and the logs from that moment. **Remove client names, account numbers and IPs first.** For a vulnerability, use the [private report](https://github.com/nachrivcost/cloudminati/security/advisories/new), not an issue.
