# Read only: no object or secret access. Each permission is the one its API reference names.
locals {
  permissions = [
    # Discovery of projects and folders.
    "resourcemanager.projects.get",
    "resourcemanager.folders.get",
    "resourcemanager.folders.list",
    # Compute, network and load balancers.
    "compute.projects.get",
    "compute.instances.list",
    "compute.networks.list",
    "compute.subnetworks.list",
    "compute.routes.list",
    "compute.forwardingRules.list",
    "compute.globalForwardingRules.list",
    "compute.targetHttpProxies.list",
    "compute.targetHttpsProxies.list",
    "compute.targetTcpProxies.list",
    "compute.targetSslProxies.list",
    "compute.urlMaps.list",
    "compute.backendServices.list",
    "compute.backendBuckets.list",
    "compute.targetPools.list",
    "compute.sslCertificates.list",
    "compute.sslPolicies.list",
    "compute.regionSslPolicies.list",
    # Managed services.
    "container.clusters.list",
    "cloudsql.instances.list",
    "storage.buckets.list",
    "run.services.list",
    "run.revisions.get",
    "cloudfunctions.functions.list",
    # TLS certificates.
    "certificatemanager.certs.list",
    "certificatemanager.locations.list",
    # Cloud KMS key metadata; never key material.
    "cloudkms.locations.list",
    "cloudkms.keyRings.list",
    "cloudkms.cryptoKeys.list",
    # Admin Activity audit logs. The permission also reaches _Default (application logs), not Data Access.
    "logging.logEntries.list",
    # Pull images of linked projects to inventory them (Artifact Registry Reader).
    "artifactregistry.repositories.downloadArtifacts",
  ]
}

resource "google_organization_iam_custom_role" "this" {
  org_id      = var.org_id
  role_id     = var.role_id
  title       = "Cloudminati read-only"
  description = "Cloudminati inventory: resource metadata only."
  permissions = local.permissions
}

resource "google_organization_iam_member" "this" {
  count = length(var.folder_ids) == 0 ? 1 : 0

  org_id = var.org_id
  role   = google_organization_iam_custom_role.this.name
  member = var.member
}

resource "google_folder_iam_member" "this" {
  for_each = toset(var.folder_ids)

  folder = "folders/${each.value}"
  role   = google_organization_iam_custom_role.this.name
  member = var.member
}
