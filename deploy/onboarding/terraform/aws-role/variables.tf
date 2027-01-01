variable "external_id" {
  description = "ExternalId of the Cloudminati instance (shown in its UI)."
  type        = string

  validation {
    condition     = can(regex("^[\\w+=,.@:/-]+$", var.external_id)) && length(var.external_id) >= 2 && length(var.external_id) <= 1224
    error_message = "external_id must have 2 to 1224 characters: letters, digits and +=,.@:/-_"
  }
}

variable "trusted_principal_arn" {
  description = "ARN of the hub identity of the Cloudminati instance (IAM user or role)."
  type        = string

  validation {
    condition     = can(regex("^arn:aws[a-z-]*:iam::[0-9]{12}:(user|role)/[\\w+=,.@/-]+$", var.trusted_principal_arn))
    error_message = "trusted_principal_arn must be the ARN of one IAM user or role."
  }
}

variable "role_name" {
  description = "Name of the read-only role."
  type        = string
  default     = "CloudminatiReadOnly"
}

variable "organization_discovery" {
  description = "Only in the management account or a delegated administrator, to list the accounts of the organization."
  type        = bool
  default     = false
}

variable "agent_mailbox" {
  description = "Create the bucket where agents leave their reports (cloudminati-agents-<account>) and the policy that lets machine roles write them."
  type        = bool
  default     = false
}

variable "org_trail_bucket" {
  description = "Only in the log archive account, to read the organization trail instead of LookupEvents: bucket of the trail."
  type        = string
  default     = ""
}

variable "org_trail_kms_key_arn" {
  description = "KMS key of the trail logs, if they are encrypted with SSE-KMS."
  type        = string
  default     = ""
}
