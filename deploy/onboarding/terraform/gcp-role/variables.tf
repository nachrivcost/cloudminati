variable "org_id" {
  description = "Numeric id of the organization where the custom role is created."
  type        = string
}

variable "member" {
  description = "Hub identity of the Cloudminati instance, e.g. serviceAccount:hub@project.iam.gserviceaccount.com or a principal:// of Workload Identity Federation."
  type        = string
}

variable "folder_ids" {
  description = "Folders (numeric ids) to grant the role on. Empty grants it on the whole organization."
  type        = list(string)
  default     = []
}

variable "role_id" {
  description = "Id of the custom role."
  type        = string
  default     = "cloudminatiReadOnly"
}
