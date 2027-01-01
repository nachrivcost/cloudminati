---
title: Connect GCP projects
description: How Cloudminati reads your Google Cloud projects with a custom read-only role granted on the organization or on folders.
section: connect
order: 2
alt: conectar-gcp
---

## How it works

On GCP you do not need to touch each project. Cloudminati uses a single **hub identity** (a service account or a federated identity), and you grant it a **custom read-only role** on your clients' organization or folders. Projects inherit the permission, including those created later.

Onboarding has three parts:

1. A **connection** in Cloudminati, which defines the hub identity.
2. The **custom role** and its grant, with the Terraform module.
3. Each **project** registered in Cloudminati and assigned to a client and a Cloudminati project.

## Connection modes

Create the connection in **Connections** → **New GCP connection**:

| Mode | Credential | When to use it |
|---|---|---|
| **Environment identity** | Nothing stored. It uses Google's default credentials: the VM's service account, Workload Identity on GKE, or the `GOOGLE_APPLICATION_CREDENTIALS` file of the container. | Instances that run on GCP. |
| **Service account key** | The key JSON, encrypted in the database and never shown again. | Instances outside GCP without federation. |
| **Workload Identity Federation** | The credential configuration file (`external_account`), encrypted. | Instances on AWS or another environment with its own identity, without long-lived keys. |

Cloudminati validates the credential before storing it:

- **Service account key:** only the `service_account` type, with `client_email` and `private_key`. If it has a `token_uri`, it must be `https://oauth2.googleapis.com/token`.
- **Workload Identity Federation:** the `external_account` type, a Workload Identity pool audience, `token_url` equal to `https://sts.googleapis.com/v1/token` and, if it impersonates a service account, the standard `iamcredentials.googleapis.com` URL. The token source can be a file, a URL or the AWS metadata service. Executable sources are rejected.

The connection's **Hub identity** button gets a token and shows which identity it authenticated as: the service account email (also the one impersonated through federation) or the federated principal. That is the identity you grant the role to. Connections with a stored credential offer **Replace credential** to rotate it.

## Create the hub identity

Skip this step if the instance already runs on Google Cloud with its own service account: use the **Environment identity** mode with it.

Create a service account in one of your own projects and enable the APIs that [charge their quota](#quota-project) there:

```sh
gcloud iam service-accounts create cloudminati-hub --project <hub-project> --display-name "Cloudminati hub"
gcloud services enable logging.googleapis.com sqladmin.googleapis.com --project <hub-project>
```

Do not give it any role yet. Then choose how the instance authenticates with it.

### From AWS, without keys

With Workload Identity Federation, Google Cloud accepts the AWS identity of the instance, and there is no key to store or rotate.

1. Enable the APIs and create the pool and the provider. The condition limits its use to a single role of your AWS account:

   ```sh
   gcloud services enable iam.googleapis.com cloudresourcemanager.googleapis.com iamcredentials.googleapis.com sts.googleapis.com --project <hub-project>
   gcloud iam workload-identity-pools create cloudminati --location=global --project <hub-project>
   gcloud iam workload-identity-pools providers create-aws aws --location=global --workload-identity-pool=cloudminati --project <hub-project> --account-id=<aws-account-id> --attribute-condition="assertion.arn.startsWith('arn:aws:sts::<aws-account-id>:assumed-role/<instance-role>/')"
   ```

2. Let that role act as the service account:

   ```sh
   gcloud iam service-accounts add-iam-policy-binding cloudminati-hub@<hub-project>.iam.gserviceaccount.com --project <hub-project> --role=roles/iam.workloadIdentityUser --member="principalSet://iam.googleapis.com/projects/<project-number>/locations/global/workloadIdentityPools/cloudminati/attribute.aws_role/arn:aws:sts::<aws-account-id>:assumed-role/<instance-role>"
   ```

3. Generate the configuration file. It holds no secret:

   ```sh
   gcloud iam workload-identity-pools create-cred-config projects/<project-number>/locations/global/workloadIdentityPools/cloudminati/providers/aws --service-account=cloudminati-hub@<hub-project>.iam.gserviceaccount.com --aws --enable-imdsv2 --output-file=cloudminati-wif.json
   ```

4. In **Connections → New GCP connection**, choose **Workload Identity Federation** and paste the contents of the file.

The steps follow [Google's guide for AWS](https://docs.cloud.google.com/iam/docs/workload-identity-federation-with-other-clouds).

### From outside AWS and Google Cloud, with a key

```sh
gcloud iam service-accounts keys create cloudminati-hub.json --iam-account=cloudminati-hub@<hub-project>.iam.gserviceaccount.com
```

In **Connections → New GCP connection**, choose **Service account key**, paste the JSON and delete the file. The key does not expire, so rotate it from time to time with **Replace credential**. Many organizations prevent creating keys: those created since May 2024 have the `iam.disableServiceAccountKeyCreation` constraint on by default ([documentation](https://docs.cloud.google.com/iam/docs/keys-create-delete)).

### Check the identity

Click **Hub identity** on the connection. It has to show `cloudminati-hub@<hub-project>.iam.gserviceaccount.com`. That is the `member` you grant the role to in the next step.

## The custom role

The `deploy/onboarding/terraform/gcp-role` module creates the `cloudminatiReadOnly` role ("Cloudminati read-only") in the organization, with these read-only permissions:

- **Projects and folders:** `resourcemanager.projects.get`, `resourcemanager.folders.get`, `resourcemanager.folders.list`.
- **Compute, network and load balancers:** `compute.projects.get`, `compute.instances.list`, `compute.networks.list`, `compute.subnetworks.list`, `compute.routes.list`, `compute.forwardingRules.list`, `compute.globalForwardingRules.list`, `compute.targetHttpProxies.list`, `compute.targetHttpsProxies.list`, `compute.targetTcpProxies.list`, `compute.targetSslProxies.list`, `compute.urlMaps.list`, `compute.backendServices.list`, `compute.backendBuckets.list`, `compute.targetPools.list`, `compute.sslCertificates.list`, `compute.sslPolicies.list`, `compute.regionSslPolicies.list`.
- **TLS certificates:** `certificatemanager.certs.list`, `certificatemanager.locations.list`.
- **Cloud KMS keys (metadata only):** `cloudkms.locations.list`, `cloudkms.keyRings.list`, `cloudkms.cryptoKeys.list`.
- **Managed services:** `container.clusters.list`, `cloudsql.instances.list`, `storage.buckets.list`, `run.services.list`, `run.revisions.get`, `cloudfunctions.functions.list`.
- **Audit:** `logging.logEntries.list`, to read the Admin Activity logs and know who made each change (see [history](../history/)). Cloudminati only asks for those, but the permission itself also covers the other logs of the project, including application logs, except Data Access logs. Protect the hub identity accordingly.
- **Images:** `artifactregistry.repositories.downloadArtifacts`, to inventory the software in the images your workloads run.

With this, Cloudminati inventories Compute Engine instances, networks, subnets, routes, GKE clusters, Cloud SQL instances, Cloud Storage buckets, Cloud Run services, Cloud Functions and load balancers (with their CDN). It does not read bucket contents or any application data.

## Grant the role on the organization or on folders

Without folders, the module grants the role on the whole organization. With `folder_ids`, only on those folders:

```hcl
module "cloudminati" {
  source     = "./deploy/onboarding/terraform/gcp-role"
  org_id     = "<organization-id>"
  member     = "serviceAccount:cloudminati-hub@<hub-project>.iam.gserviceaccount.com"
  folder_ids = [] # empty: the whole organization
}
```

| Variable | Default | Purpose |
|---|---|---|
| `org_id` | | Numeric id of the organization where the role is created. |
| `member` | | Hub identity: `serviceAccount:…` or a Workload Identity Federation `principal://`. |
| `folder_ids` | `[]` | Folders (numeric ids) to grant the role on. Empty: the whole organization. |
| `role_id` | `cloudminatiReadOnly` | Id of the custom role. |

Apply it with an identity that can create roles in the organization and grant permissions on it:

```sh
terraform init && terraform apply
```

It needs Terraform 1.5 or later and the `hashicorp/google` provider 6.0 or later. The `role_name` output gives the role's full name.

## Register and validate the projects

The role grants access, but each project is registered in Cloudminati: from a Cloudminati project with **Link account**, or in **Unassigned accounts** with **Register account without a project**, entering the project id (for example, `my-project-123`). If there are several GCP connections, choose which one it uses.

On the account page, **Validate access** gets the hub identity and makes one cheap read each of Compute, GKE, Cloud SQL Admin, Cloud Storage, Cloud Functions and Cloud Run. Accounts in **Unassigned accounts** are not synced and do not appear in searches until you assign them to a project.

## Quota project

Google APIs charge their quotas to a project, and not all to the same one:

- **To the hub identity's quota project:** Cloud Logging (audit) and Cloud SQL Admin, which are client-based APIs.
- **To the client's project:** Compute Engine, GKE, Cloud Run and Cloud Functions.

The quota project is the hub service account's project (also when federation impersonates a service account) or, with user credentials, the `quota_project_id` of those credentials. Both `logging.googleapis.com` and `sqladmin.googleapis.com` must be enabled in that project:

```sh
gcloud services enable logging.googleapis.com sqladmin.googleapis.com --project <quota-project>
```

Your clients' projects do not need `sqladmin` enabled.

## Disabled APIs

A project with a service's API disabled cannot have resources of that service, so Cloudminati treats it as empty and validation passes. It only does so when Google's error (`SERVICE_DISABLED`) refers to the project being read.

If the disabled API is the quota project's (for example, Cloud SQL Admin in the hub project), the problem is the instance's, not the client's: collecting that service fails with Google's message, nothing is taken as deleted, and validation marks `sqladmin` in red.

## Agent mailbox (optional)

If a client's machines cannot reach the internet, each [agent](../agent/) can leave its report in a bucket of the project itself, and Cloudminati reads it on every sync:

1. Create the `cloudminati-agents-<project-id>` bucket in that project. Cloudminati only reads it if it belongs to the project.
2. Give the hub identity `roles/storage.objectViewer` on that bucket only. Never on the organization: it would read every object.
3. Give the VMs' service account `roles/storage.objectUser` on the bucket. Overwriting an object needs `storage.objects.create` and `storage.objects.delete`, so `roles/storage.objectCreator` is not enough; if you want only those two permissions, use a custom role.
4. Run the agent with `CLOUDMINATI_BUCKET=gs://cloudminati-agents-<project-id>`. The token comes from the VM's metadata server.

## Network

The instance needs outbound HTTPS to the Google APIs (`*.googleapis.com`). Besides the inventory ones, audit uses `logging.googleapis.com`: some DNS filters block it (answering `0.0.0.0`) because it is on telemetry lists.
