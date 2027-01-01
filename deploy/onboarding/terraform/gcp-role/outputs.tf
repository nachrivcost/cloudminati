output "role_name" {
  description = "Full name of the custom role."
  value       = google_organization_iam_custom_role.this.name
}
