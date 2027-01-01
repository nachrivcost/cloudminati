---
title: Upgrade to a new version
description: How each version is published and how to move the instance, the role of the accounts and the agents to it, in that order.
section: operate
order: 5
alt: actualizar
---

## What has to be upgraded

A Cloudminati version is made of several parts, and all of them carry the same number:

| Part | Where it is | Does it always need upgrading? |
|---|---|---|
| Instance (hub) | Your machine or your cluster | Yes |
| Compose files or Helm chart | Next to the instance | Yes, with the instance |
| Read-only role | Each AWS account and the Google Cloud organization | Only if the notes say so |
| Agents | Machines and clusters | Recommended, no rush |

**The order matters: the instance first, then the role and the agents last.** An instance accepts reports from older agents, but an agent newer than its instance may send fields that the instance rejects.

## Before you start

1. **Read the notes of the version** on the [GitHub releases](https://github.com/nachrivcost/cloudminati/releases) page. They list what is new, what is fixed and whether anything besides the image has to change.
2. **Check the jump.** Upgrades are tested from the two previous versions. If you are on an older one, go through the versions in between, one at a time.
3. **Make a [database backup](../backups/#database-backup)** and check that you have the encryption key. It is the only way back.
4. **Verify the signature** of the new image:

   ```sh
   cosign verify ghcr.io/nachrivcost/cloudminati:<version> \
     --certificate-identity https://github.com/nachrivcost/cloudminati/.github/workflows/ci.yml@refs/tags/v<version> \
     --certificate-oidc-issuer https://token.actions.githubusercontent.com
   ```

   If it fails, do not install it.

Always pin a version number, on the agents too. With `latest`, an upgrade can arrive without you having prepared it.

## 1. The instance

### On Docker Compose

There is a short stop, the time it takes to recreate the container.

1. In the installation directory, replace `compose.yaml` and `compose.tls.yaml` with those of the new version. The command leaves `.env`, `secrets/`, `tls/` and your `compose.override.yaml` untouched:

   ```sh
   curl -fsSL https://github.com/nachrivcost/cloudminati/releases/download/v<version>/cloudminati-compose-<version>.tar.gz | tar -xz --strip-components=1
   ```

2. Change the version in `.env`:

   ```sh
   CLOUDMINATI_IMAGE=ghcr.io/nachrivcost/cloudminati:<version>
   ```

3. Download and recreate. With an external database, leave out `--profile bundled-db`:

   ```sh
   docker compose --profile bundled-db pull
   docker compose --profile bundled-db up -d
   ```

The `migrate` service updates the database schema first. The server only starts if it finishes well.

### On Kubernetes

There is no stop: the old pods keep serving while the new ones start. On Kubernetes 1.29 or earlier, a request in flight can fail when each old pod ends.

```sh
helm upgrade cloudminati oci://ghcr.io/nachrivcost/charts/cloudminati --version <version> -n cloudminati -f values.yaml
kubectl -n cloudminati get pods --watch
```

Use the same `values.yaml` as in the installation. Each pod applies the migrations in an init container, and a lock in the database keeps them from clashing. If a migration fails, the new pods stay in `Init` and the old ones keep serving.

### Check the result

- `docker compose ps` or `kubectl get pods` show everything running.
- In **Connections**, **Hub identity** answers on each connection: the encryption key is the right one.
- **Sync now** on an account finishes without errors.

## 2. The role of the accounts

When a version inventories something new, it may need one more read permission. The notes say so, and so does the interface: the account's page shows "The account's role is outdated" with the missing permissions. Until you update it, everything else keeps syncing and only the new data is missing.

### AWS, a single account

Download the template from **Connections** and repeat the deployment with the same stack name. Parameters you leave out keep their value:

```sh
aws cloudformation deploy --stack-name CloudminatiReadOnly --region us-east-1 --template-file cloudminati-role.yaml --capabilities CAPABILITY_NAMED_IAM
```

### AWS, the whole organization

Publish the new template in your S3 bucket and update the StackSet from the management account, keeping its parameters:

```sh
aws cloudformation update-stack-set --stack-set-name CloudminatiReadOnly --region us-east-1 --template-url <s3-url-of-cloudminati-role.yaml> --capabilities CAPABILITY_NAMED_IAM --parameters ParameterKey=ExternalId,UsePreviousValue=true ParameterKey=TrustedPrincipalArn,UsePreviousValue=true ParameterKey=RoleName,UsePreviousValue=true ParameterKey=AgentMailbox,UsePreviousValue=true ParameterKey=OrgTrailBucket,UsePreviousValue=true ParameterKey=OrgTrailKmsKeyArn,UsePreviousValue=true
aws cloudformation describe-stack-set-operation --stack-set-name CloudminatiReadOnly --region us-east-1 --operation-id <id-returned-by-the-previous-one>
```

The second command has to end in `SUCCEEDED` ([AWS documentation](https://docs.aws.amazon.com/AWSCloudFormation/latest/UserGuide/stacksets-update.html)). Deploying the `CloudminatiStackSet` stack again with the same `RoleTemplateURL` does not work: CloudFormation sees no change in it. The management account is not part of the StackSet, so update its stack as a single account.

### AWS and GCP with Terraform

Update your copy of the `aws-role` and `gcp-role` modules to the new version and apply. In GCP once is enough, because the custom role belongs to the organization.

## 3. The agents

They do not have to be upgraded on the same day or all at once. The **Agents** page shows the version of each one.

### On a machine

Download the new image, remove the container and launch it again with **the same command as in the installation**, changing only the version:

```sh
docker pull ghcr.io/nachrivcost/cloudminati-agent:<version>
docker rm -f cloudminati-agent
```

The token is in a file on the machine, so there is no need to create another. The agent sends a report when it starts, and **Agents** then shows it with the new version.

### On a cluster

```sh
helm upgrade cloudminati-agent oci://ghcr.io/nachrivcost/charts/cloudminati-agent --version <version> -n cloudminati --reset-then-reuse-values
```

`--reset-then-reuse-values` keeps the values you set and takes the chart's new defaults. Not every Helm version has it: if yours does not know it, or you keep the values in a file, use `-f values.yaml` ([Helm documentation](https://helm.sh/docs/helm/helm_upgrade/)).

## Go back to the previous version

Migrations only go forward, and an older version does not start with a newer schema. That is why changing the image back or running `helm rollback` is not enough:

1. Stop the instance.
2. [Restore](../backups/#restoring-an-instance) the backup you made before upgrading, on an empty database.
3. Start with the previous version.

What happened since the backup is lost, except the inventory, which is read again on the next sync.
