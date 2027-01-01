output "role_arn" {
  description = "ARN to enter in Cloudminati when the role name is not the default."
  value       = aws_iam_role.this.arn
}

output "agent_bucket" {
  description = "Bucket where agents leave their reports, when agent_mailbox is set."
  value       = one(aws_s3_bucket.agents[*].bucket)
}

output "agent_writer_policy_arn" {
  description = "Policy to attach to the instance roles of the machines that run the agent."
  value       = one(aws_iam_policy.agent_writer[*].arn)
}
