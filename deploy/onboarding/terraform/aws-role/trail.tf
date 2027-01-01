# Organization trail: same policy as the OrgTrailBucket parameter of the CloudFormation template.
locals {
  trail_arn = "arn:${data.aws_partition.current.partition}:s3:::${var.org_trail_bucket}"
  trail_statements = concat([
    {
      Sid = "OrgTrailList", Effect = "Allow", Resource = local.trail_arn, Action = local.trail_list_actions
      Condition = {
        StringLike   = { "s3:prefix" = "*AWSLogs/o-*/CloudTrail/*" }
        StringEquals = { "aws:ResourceAccount" = data.aws_caller_identity.current.account_id }
      }
    },
    {
      Sid       = "OrgTrailRead", Effect = "Allow", Resource = "${local.trail_arn}/*AWSLogs/o-*/CloudTrail/*", Action = local.trail_read_actions
      Condition = { StringEquals = { "aws:ResourceAccount" = data.aws_caller_identity.current.account_id } }
    },
    ], var.org_trail_kms_key_arn == "" ? [] : [
    { Sid = "OrgTrailDecrypt", Effect = "Allow", Resource = var.org_trail_kms_key_arn, Action = local.trail_kms_actions },
  ])
}

resource "aws_iam_role_policy" "org_trail" {
  count = var.org_trail_bucket == "" ? 0 : 1

  name   = "CloudminatiOrgTrail"
  role   = aws_iam_role.this.id
  policy = jsonencode({ Version = "2012-10-17", Statement = local.trail_statements })
}
