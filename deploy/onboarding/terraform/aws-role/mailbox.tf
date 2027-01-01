# Agent mailbox: same resources as the AgentMailbox parameter of the CloudFormation template.
locals {
  mailbox_bucket = "cloudminati-agents-${data.aws_caller_identity.current.account_id}"
  mailbox_arn    = "arn:${data.aws_partition.current.partition}:s3:::${local.mailbox_bucket}"
}

resource "aws_s3_bucket" "agents" {
  count = var.agent_mailbox ? 1 : 0

  bucket = local.mailbox_bucket
}

resource "aws_s3_bucket_server_side_encryption_configuration" "agents" {
  count = var.agent_mailbox ? 1 : 0

  bucket = aws_s3_bucket.agents[0].id

  rule {
    apply_server_side_encryption_by_default {
      sse_algorithm = "AES256"
    }
  }
}

resource "aws_s3_bucket_public_access_block" "agents" {
  count = var.agent_mailbox ? 1 : 0

  bucket                  = aws_s3_bucket.agents[0].id
  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

resource "aws_s3_bucket_ownership_controls" "agents" {
  count = var.agent_mailbox ? 1 : 0

  bucket = aws_s3_bucket.agents[0].id

  rule {
    object_ownership = "BucketOwnerEnforced"
  }
}

resource "aws_s3_bucket_lifecycle_configuration" "agents" {
  count = var.agent_mailbox ? 1 : 0

  bucket = aws_s3_bucket.agents[0].id

  rule {
    id     = "ExpireGoneAgents"
    status = "Enabled"

    filter {
      prefix = "cloudminati/agents/"
    }

    expiration {
      days = 30
    }
  }
}

resource "aws_s3_bucket_policy" "agents" {
  count = var.agent_mailbox ? 1 : 0

  bucket = aws_s3_bucket.agents[0].id

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Sid       = "DenyInsecureTransport"
      Effect    = "Deny"
      Principal = "*"
      Action    = "s3:*"
      Resource  = [aws_s3_bucket.agents[0].arn, "${aws_s3_bucket.agents[0].arn}/*"]
      Condition = { Bool = { "aws:SecureTransport" = "false" } }
    }]
  })
}

# Attach to the instance roles of the machines that run the agent with CLOUDMINATI_BUCKET.
resource "aws_iam_policy" "agent_writer" {
  count = var.agent_mailbox ? 1 : 0

  name        = "CloudminatiAgentWriter"
  description = "Lets a Cloudminati agent leave its report in the account's agents bucket."

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      { Sid = "AgentReport", Effect = "Allow", Resource = "${aws_s3_bucket.agents[0].arn}/cloudminati/agents/*", Action = local.mailbox_writer_actions },
    ]
  })
}
