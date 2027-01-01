---
title: Quickstart
description: From zero to your first search with Docker Compose and one AWS account or Google Cloud project.
section: start
order: 2
alt: inicio-rapido
---

This guide installs Cloudminati on a single machine with Docker Compose, connects one AWS account and ends with your first search. It summarizes [Install with Docker Compose](../install-compose/) and [Connect AWS](../connect-aws/); for production (TLS, reverse proxy, external database, backups) follow those full guides.

If you are starting with **Google Cloud**, follow steps 1 to 4, replace 5 and 6 with [Connect GCP](../connect-gcp/) and carry on at 7. If you only want to see the tool, do steps 1 to 4 and go to [Try it without a cloud](#try-it-without-a-cloud).

## Requirements

- A Linux machine with Docker Engine and the Compose v2 plugin (`docker compose version`). Up to 100 accounts, 2 vCPUs, 2 GB of memory and 30 GB of disk are enough.
- Outbound HTTPS to the AWS and GCP APIs and to `ghcr.io`.
- An AWS account where you can create an IAM role, and another one (or the same) for the hub identity.

## 1. Prepare the directory

Create a directory on the machine, download the Compose files of the version you are installing into it and create `.env`:

```sh
mkdir cloudminati && cd cloudminati
curl -fsSL https://github.com/nachrivcost/cloudminati/releases/download/v<version>/cloudminati-compose-<version>.tar.gz | tar -xz --strip-components=1
cp .env.example .env
```

The `.env.example` of each version already pins its image.

## 2. Generate the secrets

The KEK is the key that encrypts cloud credentials in the database. The database password is for the bundled PostgreSQL.

```sh
mkdir -p secrets && chmod 700 secrets
docker run --rm ghcr.io/nachrivcost/cloudminati:<version> keys generate > secrets/kek
openssl rand -base64 24 | tr -d '\n' > secrets/db_password
chmod 644 secrets/*
```

The containers run as an unprivileged user and need to read these files, hence `644`; the `700` directory protects them on the machine.

Keep a copy of `secrets/kek` off the machine. Without it, a database backup cannot recover the credentials.

## 3. Start

```sh
docker compose --profile bundled-db up -d
docker compose logs cloudminati | grep setup_token
```

The `bundled-db` profile starts PostgreSQL in a container. A `migrate` container runs before the server and creates the schema. The log shows a `setup_token`, valid for 24 hours, to create the first administrator. If the second command prints nothing, the server is still starting: repeat it after a few seconds.

## 4. Create the first administrator

By default the ports only listen on `127.0.0.1`, and session cookies require HTTPS except on `localhost`. For this walkthrough, open a tunnel from your computer:

```sh
ssh -L 8080:127.0.0.1:8080 <machine>
```

Open `http://localhost:8080`, paste the `setup_token` and create the administrator with your email and a password. The UI is available in English and Spanish; the language is chosen on the sign-in page or from the user menu, and the browser remembers it. To make the UI permanently reachable, set up TLS or a reverse proxy as described in [Install with Docker Compose](../install-compose/).

## 5. Create the AWS hub identity

Cloudminati enters each account by assuming a read-only role with a hub identity. Outside AWS, the simplest option is an IAM user in a consultancy account whose only policy is assuming that role:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": "sts:AssumeRole",
      "Resource": "arn:aws:iam::*:role/CloudminatiReadOnly"
    }
  ]
}
```

Create an access key for that user. In Cloudminati, go to **Connections**, click **New AWS connection**, choose **Access key of a hub IAM user** and paste the key. It is stored encrypted and never shown again.

The same page shows your instance's **ExternalId** and, on the connection, the **trusted principal** (the hub user's ARN). You need both in the next step.

## 6. Create the read-only role in the account

Download the CloudFormation template from the **CloudFormation template for the role** link in **Connections** (or use `deploy/onboarding/aws/cloudminati-role.yaml` from the repository) and deploy it in the account you want to inventory:

```sh
aws cloudformation deploy --stack-name CloudminatiReadOnly --region us-east-1 --template-file cloudminati-role.yaml --capabilities CAPABILITY_NAMED_IAM --parameter-overrides ExternalId=<external-id> TrustedPrincipalArn=<hub-arn>
```

The template creates the `CloudminatiReadOnly` role, with read-only permissions on the inventoried services and `cloudtrail:LookupEvents` for the change history. To deploy it across an organization there is a StackSet: see [Connect AWS](../connect-aws/).

## 7. Create the client and project, and link the account

1. In **Clients**, click **New client**.
2. Inside the client, click **New project**.
3. Inside the project, click **Link account**, choose AWS and enter the 12-digit account ID.

When you link it, Cloudminati validates access and queues the first sync. The account page shows the result for each service and, under **Syncs**, the status of each run. If validation fails, the same page shows the ExternalId, the trusted principal and the template to create the role.

## 8. Your first search

Once the first sync finishes, go to **Search** and try:

```text
*
type:vm
10.0.0.0/16
*.amazonaws.com
```

`*` returns every active resource; `type:vm`, the virtual machines; a CIDR, the resources with an IP in that range; and `*.amazonaws.com`, the resources with an FQDN ending in that domain. Every result shows its client, project, account, provider and region. Every other way to search is in [How to search](../search/).

## Try it without a cloud

If you only want to look at the UI, add `CLOUDMINATI_SYNTHETIC_PROVIDER=true` to `.env` and recreate the container with `docker compose --profile bundled-db up -d`. A **Synthetic** provider appears: link accounts with IDs `syn-000001` to `syn-000050` and each one gets about 60 fake resources in two regions, with no credentials needed.

## Next steps

- [Connect AWS](../connect-aws/) and [Connect GCP](../connect-gcp/): organization discovery, StackSet and Terraform.
- [Agent](../agent/): internal inventory of machines and clusters.
- [Find your way around](../interface/) and [How to search](../search/): the menu and the search, with examples.
- [Initial setup](../initial-setup/): users, SSO and policies.
- [Run an instance](../operations/): backups, encryption key and maintenance.
