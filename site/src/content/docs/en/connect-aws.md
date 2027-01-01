---
title: Connect AWS accounts
description: How Cloudminati reaches your AWS accounts through a read-only role, one account at a time or across a whole organization.
section: connect
order: 1
alt: conectar-aws
---

## How it works

Cloudminati never creates anything in your clients' accounts. Each account has a read-only IAM role, `CloudminatiReadOnly` by default, and your instance assumes it with a single identity of its own, the **hub identity**. The role trusts only that identity, and only when the request carries your instance's **ExternalId**.

Onboarding has three parts:

1. A **connection** in Cloudminati, which defines the hub identity.
2. The **read-only role** in each account, deployed with the CloudFormation template, the StackSet or the Terraform module.
3. The **account** registered in Cloudminati (by hand or discovered in the organization) and assigned to a client and a project.

## Hub identity and connection modes

Create the connection in **Connections** → **New AWS connection**. There are two modes:

| Mode | Credential | When to use it |
|---|---|---|
| **Environment identity** | Nothing stored. It uses the standard SDK chain: EC2 instance role, ECS task role, IRSA or Pod Identity on EKS, or the container's `AWS_*` variables. | Recommended when the instance runs on AWS. |
| **Access key of a hub IAM user** | Access key id and secret access key, encrypted in the database. | Instances outside AWS. The key can be rotated from the connection itself (**Rotate key**). |

The hub identity only needs permission to assume the role in your clients' accounts, for example `sts:AssumeRole` on `arn:aws:iam::*:role/CloudminatiReadOnly`. Give it nothing else.

The same connection sets the **role name in each account** (`CloudminatiReadOnly` by default). Cloudminati builds the role ARN as `arn:aws:iam::<account-id>:role/<role-name>`. If an account uses a different ARN (another AWS partition, or a role with a path), enter it when you register the account.

The connection's **Hub identity** button shows the **trusted principal**: the ARN of the hub identity as the role must name it. If the identity is a role session, the role is shown. If that role has a path, the path is not part of the session ARN and you have to type the full ARN by hand.

## ExternalId

Each instance generates its own ExternalId the first time it is needed, in the form `cloudminati-<random>`. You see it on the **Connections** page and it is the same for every account. It is AWS's usual safeguard for roles assumed by a third party: the role can only be assumed when the request includes it.

## The read-only role

The template creates the role with a maximum session of one hour and these read-only permissions:

- **Inventory:** `ec2:DescribeInstances`, `ec2:DescribeNetworkInterfaces`, `ec2:DescribeRegions`, `ec2:DescribeRouteTables`, `ec2:DescribeSubnets`, `ec2:DescribeVpcs`, `eks:ListClusters`, `eks:DescribeCluster`, `rds:DescribeDBInstances`, `rds:DescribeDBClusters`, `rds:ListTagsForResource`, `elasticloadbalancing:DescribeLoadBalancers`, `elasticloadbalancing:DescribeTags`, `elasticloadbalancing:DescribeListeners`, `elasticloadbalancing:DescribeSSLPolicies`, `cloudfront:ListDistributions`, `cloudfront:ListTagsForResource`, `s3:ListAllMyBuckets`, `s3:GetBucketLocation`, `s3:GetBucketTagging`, `lambda:ListFunctions`, `lambda:GetFunction`, `lambda:ListTags`, `acm:ListCertificates`, `acm:DescribeCertificate`, `acm:GetCertificate`, `acm:ListTagsForCertificate`, `kms:ListKeys`, `kms:ListAliases`, `kms:DescribeKey`, `kms:ListResourceTags`.
- **Audit:** `cloudtrail:LookupEvents`, to know who made each change (see [history](../history/)).
- **ECR images:** `ecr:GetAuthorizationToken`, `ecr:BatchGetImage`, `ecr:GetDownloadUrlForLayer`, `ecr:DescribeImages`, to inventory the software in the images your workloads run.
- **Agent mailbox:** list and read only `cloudminati/agents/*` in the bucket `cloudminati-agents-<account-id>`, and only if that bucket belongs to the account itself. If you do not use the mailbox, the bucket does not exist and the permission reaches nothing.

With this, Cloudminati inventories EC2 instances, VPCs, subnets, route tables, EKS clusters, RDS instances and clusters, load balancers, Lambda functions, CloudFront distributions, S3 buckets, ACM certificates and KMS keys. It does not read bucket contents or any application data.

Two Lambda permissions reach further than what Cloudminati keeps: the answer of `lambda:ListFunctions` includes the environment variables of each function, and that of `lambda:GetFunction` a temporary link to its code. Cloudminati discards both, but whoever obtained the hub identity and the ExternalId could read them. Keep secrets out of those variables and protect the hub identity.

Parameters of the `cloudminati-role.yaml` template:

| Parameter | Default | Purpose |
|---|---|---|
| `ExternalId` | | Your instance's ExternalId. |
| `TrustedPrincipalArn` | | ARN of the hub identity (IAM user or role). |
| `RoleName` | `CloudminatiReadOnly` | Role name. |
| `OrganizationDiscovery` | `false` | Only in the management account or a delegated administrator: adds `organizations:ListAccounts` to discover the accounts. |
| `AgentMailbox` | `false` | Creates the agent mailbox bucket and the policy to write to it. |
| `OrgTrailBucket` | empty | Only in the account that owns the organization trail bucket: lets the role read its CloudTrail logs. |
| `OrgTrailKmsKeyArn` | empty | KMS key of those logs, if they are encrypted with SSE-KMS. |

## A single account

1. Register the account: from a project with **Link account**, or in **Unassigned accounts** with **Register account without a project**. Enter the account id (12 digits), an optional name, the role ARN if it is not the default one, and the connection if there is more than one.
2. On the account page, click **Validate access**. Cloudminati assumes the role, checks that it belongs to that account and makes one cheap read per service (EC2, EKS, RDS, load balancers, CloudFront, S3, Lambda and CloudTrail).
3. If it fails, the page shows the ExternalId, the trusted principal and the role name, with two options: **Create the role with CloudFormation**, which opens the console with everything filled in, or **Download template**.

The quick-create link only appears if the instance knows where the template is published: copy `cloudminati-role.yaml` to an S3 bucket and set its URL in `CLOUDMINATI_AWS_ROLE_TEMPLATE_URL`. The template can also be downloaded from **Connections**.

With the CLI, in the client's account:

```sh
aws cloudformation deploy --stack-name CloudminatiReadOnly --region us-east-1 \
  --template-file cloudminati-role.yaml --capabilities CAPABILITY_NAMED_IAM \
  --parameter-overrides ExternalId=<external-id> TrustedPrincipalArn=<hub-arn>
```

IAM is global, so the stack's Region does not matter; quick-create uses `us-east-1`.

## A whole organization

For an AWS Organizations organization, the role is deployed to every account with a **StackSet** with service-managed permissions, launched from the management account. Accounts that later join the given organizational units receive the role on their own, and accounts that leave lose it.

1. **Management account.** The StackSet never deploys to it, and it is the one that lists the others. Deploy the standalone role there, with discovery:

   ```sh
   aws cloudformation deploy --stack-name CloudminatiReadOnly --region us-east-1 \
     --template-file cloudminati-role.yaml --capabilities CAPABILITY_NAMED_IAM \
     --parameter-overrides ExternalId=<external-id> TrustedPrincipalArn=<hub-arn> OrganizationDiscovery=true
   ```

2. **StackSet.** It needs trusted access for StackSets enabled in the organization. `OrganizationalUnitIds` is the root id (`r-xxxx`, from `aws organizations list-roots`) or a list of OUs. `RoleTemplateURL` is the S3 URL where you published `cloudminati-role.yaml`:

   ```sh
   aws cloudformation deploy --stack-name CloudminatiStackSet --region us-east-1 \
     --template-file cloudminati-stackset.yaml \
     --parameter-overrides ExternalId=<external-id> TrustedPrincipalArn=<hub-arn> \
       OrganizationalUnitIds=r-xxxx RoleTemplateURL=<s3-url-of-cloudminati-role.yaml>
   ```

   If `cloudminati-stackset.yaml` is published next to the role template, Cloudminati also offers a quick-create link in **Connections** → **Account discovery**, where the template can be downloaded too.

   - It deploys to a single Region, the stack's, because IAM is global.
   - A failure in one account does not stop the others. If an account already had the role from another stack, its instance fails: delete the standalone stack first.
   - It also accepts `RoleName`, `AgentMailbox`, `OrgTrailBucket` and `OrgTrailKmsKeyArn`, with the same meaning as in the role template.

3. Check the StackSet instances (the StackSet is named after the role):

   ```sh
   aws cloudformation list-stack-instances --stack-set-name CloudminatiReadOnly --region us-east-1 \
     --query 'Summaries[].[Account,Status,StackInstanceStatus.DetailedStatus]' --output text
   ```

## Discover new accounts

In **Connections** → **Account discovery** → **New source**, choose the connection and enter the id of the management account (or a delegated administrator) whose role has `OrganizationDiscovery=true`.

Every 6 hours Cloudminati reads the active accounts of the organization; **Discover now** runs it on the spot. New accounts show up in **Unassigned accounts**. Accounts that leave the organization, or stop being active, are flagged without deleting their data.

## Assign accounts to a client and a project

An account in **Unassigned accounts** is not synced and does not appear in searches. Select one or more, choose the project in **Assign the selected ones to** and confirm. The first sync of each one is queued and starts by checking access: if the role is not deployed yet, the account is marked without access and nothing is collected. Once the role exists, click **Sync now** on the account page.

## Read audit events from the organization trail (optional)

By default, each account reads its audit events with `LookupEvents`. If the organization has an organization trail (the Control Tower one, for example), the accounts of a discovery source can read them from the trail files in S3 instead:

1. Deploy the role in the account that owns the bucket (usually log archive) with `OrgTrailBucket=<bucket>` and, if the logs are encrypted with SSE-KMS, `OrgTrailKmsKeyArn=<key-arn>`. With the StackSet, pass the same parameters: the permission only works in the account that owns the bucket. If the KMS key has its own policy, it must allow `kms:Decrypt` to that role.
2. In **Connections** → **Account discovery**, click **Trail** on the source and enter the log path up to the organization id, and the bucket's account:

   ```text
   s3://<bucket>/<prefix>/AWSLogs/o-xxxxxxxxxx
   ```

From the next audit run, the accounts of that source stop calling `LookupEvents`. If the role cannot read the bucket, the account's audit is marked unavailable with the reason. **Back to LookupEvents** undoes the change.

## Agent mailbox (optional)

If a client's machines cannot reach the internet, or you do not want to expose the agent endpoint, each [agent](../agent/) can leave its report in a bucket in its own account, and Cloudminati reads it on every sync with the account's role.

1. Deploy the role with `AgentMailbox=true` (also in the StackSet, or `agent_mailbox = true` in Terraform). This creates `cloudminati-agents-<account-id>` in the stack's Region: encrypted, with no public access, no ACLs, TLS only, and 30-day expiry for reports of machines that no longer exist.
2. Attach the `CloudminatiAgentWriter` policy (output `AgentWriterPolicyArn`) to the instance roles of the machines that run the agent. It only allows `s3:PutObject` on `cloudminati/agents/*`.
3. Run the agent with `CLOUDMINATI_BUCKET=s3://cloudminati-agents-<account-id>` instead of the endpoint and token. If the machine is in a different Region from the bucket, add `CLOUDMINATI_BUCKET_REGION`.

The agent container gets the instance credentials through IMDSv2, which needs a hop limit of 2 or more. Amazon Linux 2023 already ships that way; on other AMIs:

```sh
aws ec2 modify-instance-metadata-options --instance-id <instance-id> --http-put-response-hop-limit 2
```

With that limit, any container on the machine can get the credentials of the instance role: give the role only what the machine needs.

Cloudminati only reads the mailbox if the bucket belongs to the account itself.

## Without CloudFormation: Terraform

The `deploy/onboarding/terraform/aws-role` module creates the same role as the template, with the same options:

```hcl
module "cloudminati" {
  source                = "./deploy/onboarding/terraform/aws-role"
  external_id           = "<external-id>"
  trusted_principal_arn = "<hub-arn>"
  # role_name              = "CloudminatiReadOnly"
  # organization_discovery = false
  # agent_mailbox          = false
  # org_trail_bucket       = ""
  # org_trail_kms_key_arn  = ""
}
```

It needs Terraform 1.5 or later and the `hashicorp/aws` provider 6.0 or later. Its outputs are `role_arn`, `agent_bucket` and `agent_writer_policy_arn`.

## Network

The instance needs outbound HTTPS to the AWS APIs: STS and the inventoried services in every enabled Region of the accounts. If you use the agent mailbox, machines with the agent need to reach S3, which can be through a VPC endpoint.
