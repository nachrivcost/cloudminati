# Same role as deploy/onboarding/aws/cloudminati-role.yaml; a test keeps both in step.
locals {
  inventory_actions = [
    "ec2:DescribeInstances",
    "ec2:DescribeNetworkInterfaces",
    "ec2:DescribeRegions",
    "ec2:DescribeRouteTables",
    "ec2:DescribeSubnets",
    "ec2:DescribeVpcs",
    "eks:ListClusters",
    "eks:DescribeCluster",
    "rds:DescribeDBInstances",
    "rds:DescribeDBClusters",
    "rds:ListTagsForResource",
    "elasticloadbalancing:DescribeLoadBalancers",
    "elasticloadbalancing:DescribeTags",
    "elasticloadbalancing:DescribeListeners",
    "elasticloadbalancing:DescribeSSLPolicies",
    "cloudfront:ListDistributions",
    "cloudfront:ListTagsForResource",
    "s3:ListAllMyBuckets",
    "s3:GetBucketLocation",
    "s3:GetBucketTagging",
    "lambda:ListFunctions",
    "lambda:GetFunction",
    "lambda:ListTags",
    "acm:ListCertificates",
    "acm:DescribeCertificate",
    "acm:GetCertificate",
    "acm:ListTagsForCertificate",
    "kms:ListKeys",
    "kms:ListAliases",
    "kms:DescribeKey",
    "kms:ListResourceTags",
    "cloudtrail:LookupEvents",
  ]
  image_pull_actions = [
    "ecr:GetAuthorizationToken",
    "ecr:BatchGetImage",
    "ecr:GetDownloadUrlForLayer",
    "ecr:DescribeImages",
  ]
  discovery_actions = [
    "organizations:ListAccounts",
  ]
  mailbox_list_actions   = ["s3:ListBucket"]
  mailbox_read_actions   = ["s3:GetObject"]
  mailbox_writer_actions = ["s3:PutObject"]
  trail_list_actions     = ["s3:ListBucket"]
  trail_read_actions     = ["s3:GetObject"]
  trail_kms_actions      = ["kms:Decrypt"]
}

data "aws_caller_identity" "current" {}

data "aws_partition" "current" {}

resource "aws_iam_role" "this" {
  name                 = var.role_name
  description          = "Cloudminati read-only inventory (metadata only, no data access)."
  max_session_duration = 3600

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { AWS = var.trusted_principal_arn }
      Action    = "sts:AssumeRole"
      Condition = { StringEquals = { "sts:ExternalId" = var.external_id } }
    }]
  })
}

resource "aws_iam_role_policy" "read_only" {
  name = "CloudminatiReadOnly"
  role = aws_iam_role.this.id

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      { Sid = "Inventory", Effect = "Allow", Resource = "*", Action = local.inventory_actions },
      { Sid = "ImagePull", Effect = "Allow", Resource = "*", Action = local.image_pull_actions },
      {
        Sid = "AgentMailboxList", Effect = "Allow", Resource = local.mailbox_arn, Action = local.mailbox_list_actions
        Condition = {
          StringLike   = { "s3:prefix" = "cloudminati/agents/*" }
          StringEquals = { "aws:ResourceAccount" = data.aws_caller_identity.current.account_id }
        }
      },
      {
        Sid       = "AgentMailboxRead", Effect = "Allow", Resource = "${local.mailbox_arn}/cloudminati/agents/*", Action = local.mailbox_read_actions
        Condition = { StringEquals = { "aws:ResourceAccount" = data.aws_caller_identity.current.account_id } }
      },
    ]
  })
}

resource "aws_iam_role_policy" "discovery" {
  count = var.organization_discovery ? 1 : 0

  name = "CloudminatiDiscovery"
  role = aws_iam_role.this.id

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      { Sid = "OrganizationAccounts", Effect = "Allow", Resource = "*", Action = local.discovery_actions },
    ]
  })
}
