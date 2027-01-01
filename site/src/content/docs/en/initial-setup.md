---
title: Initial setup
description: What to set up after installing Cloudminati and before connecting accounts, in order, from users and SSO to retention.
section: install
order: 3
alt: configuracion-inicial
---

This guide starts where [Install with Docker Compose](../install-compose/) and [Install on Kubernetes](../install-kubernetes/) end: the instance is running and the first administrator exists. Everything is done in the interface, as an administrator.

Only steps 1 and 5 are needed to get started. The rest can wait.

## 1. Give your team access

In **Users → New user**, enter the email, the name, the role and an initial password of at least 12 characters. There are two roles:

| Action | User | Administrator |
|---|---|---|
| See the inventory, search and read the history | Yes | Yes |
| Validate the access to an account and sync it | Yes | Yes |
| Assign accounts to a project and move them between projects | Yes | Yes |
| Set attribute values, notes and links | Yes | Yes |
| Create clients, projects, accounts and connections | | Yes |
| Register and revoke agents | | Yes |
| Manage users, SSO, attributes, policies and retention | | Yes |

Every user sees every client: there are no permissions per client.

Each person changes their password in their own menu, at the bottom left. To remove someone's access, disable their user. **Sign out sessions** closes the ones they have open and revokes their tokens for AI agents. There must always be at least one enabled administrator.

## 2. Turn on single sign-on (optional)

Cloudminati works with any identity provider that supports OpenID Connect.

1. In the provider, register a web application with this redirect URI, using the public address of your instance:

   ```text
   https://cloudminati.example.com/api/auth/oidc/callback
   ```

2. In **Users → Single sign-on (OIDC) → Configure**, fill in:

   | Field | What to enter |
   |---|---|
   | Issuer | The provider's URL. **Test** checks that it responds and that its configuration is valid. It must be HTTPS. |
   | Client ID and client secret | Those of the registered application. The secret is stored encrypted. Leave it empty if the client is public, with PKCE only. |
   | Cloudminati public URL | The address browsers use, without a path. |
   | Scopes | The ones your provider needs to send the email and the groups. `openid` is always added. |
   | Groups claim | The token field that holds the groups. `groups` by default. |
   | Groups with the Administrator role and with the User role | The names or identifiers exactly as the provider sends them. |
   | Users in none of those groups | Whether they cannot sign in or sign in as User. |

3. Save, and sign in with the SSO button from another window, without closing your administrator session.

The role is recalculated from the groups at every sign-in. A new user is created the first time they sign in. If their email already belongs to a local user, the sign-in is rejected. It is also rejected if the provider says the email is not verified.

Keep one local administrator: they can still sign in if the identity provider does not respond.

### Google

1. In the Google Cloud console, open **Google Auth Platform** and configure the application. Under **Audience**, choose **Internal** if your organization uses Google Workspace: only its accounts can sign in. With personal accounts only **External** is available, and while the application is in testing each account has to be added to the test users.
2. Under **Clients**, create one of type **Web application** with the redirect URI of the first step.
3. In Cloudminati, use the issuer `https://accounts.google.com` and keep the default scopes.

Google does not send the user's groups, so another token field decides the role:

| What you need | Groups claim | Groups |
|---|---|---|
| Choose who signs in and who administers | `email` | The email addresses with the Administrator role and with the User role, in lowercase |
| Let a whole Workspace domain in, as User | `hd` | The domain, for example `example.com`, with the User role |

If the application is external, choose that users in none of the groups **cannot sign in**. With the other option, any Google account could sign in. To assign roles from Google groups, use Dex with its Google connector.

### Dex

1. Add a client to `staticClients` with the redirect URI of the first step in `redirectURIs`.
2. In Cloudminati, use the `issuer` value of the Dex configuration as the issuer, written exactly the same.
3. Add `groups` to the scopes. Without it, Dex does not send the groups and anyone who needs them to sign in is rejected.

## 3. Add third-party image registries (optional)

Cloudminati scans the container images your resources use to know what software they carry. Those in the ECR and Artifact Registry of linked accounts are read with each account's role and need nothing else.

For images in a private registry (Harbor, GitLab and similar), or to avoid Docker Hub's download limits, go to **Connections → Image registries → Add credential** and enter the host name, the user and a read-only password or token. It is stored encrypted and never shown again.

If the registry is on an internal network or only answers over HTTP, it also has to be allowed with a [variable](../configuration/#image-scanning).

## 4. Review the policies (optional)

| Where | What it decides | Default |
|---|---|---|
| **Retention** | How many days deleted resources and change events are kept | 90 and 365 days |
| **Certificates → Policy** | What a weak certificate is and when one is about to expire | RSA under 2048 bits, MD2, MD5 or SHA-1 signatures, and 30 days |
| **Certificates → TLS policy** | Which TLS settings of load balancers and CDNs are weak | Below TLS 1.2 or with a weak cipher suite |
| **Agents** | How many hours without reports make an agent's data stale | 24 hours |

The certificate and TLS policies apply when you read: changing them recalculates nothing.

## 5. Create the clients and projects

Every cloud account belongs to a project, and every project to a client:

1. In **Clients → New client**, create the client.
2. Inside the client, **New project**. It is a business project ("Online store", "Data"), not a Google Cloud project.

Short, stable names make searching easier, because the `client:` and `project:` filters compare the whole name.

## 6. Define your attributes (optional)

Attributes hold what the cloud does not know: a client's support level, whether a resource is a CMS, a contract's renewal date. In **Attributes** you choose the name, the type (yes/no, text, number, date, single choice or multiple choice list) and the levels it applies to.

The value is then set on the page of each client, project, account or resource, and searched with `attr:`. The type cannot be changed once the attribute exists, and values are not inherited from one level to another.

## Next step

Connect the accounts: [AWS](../connect-aws/) or [Google Cloud](../connect-gcp/). Before you consider the instance finished, schedule the [backup](../backups/) and store the [encryption key](../encryption-key/) off the machine.
