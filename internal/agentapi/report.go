// Package agentapi is the report schema shared by the agent and the instance. It has no
// dependencies, so that the agent binary only carries what it sends.
package agentapi

import "time"

// SchemaVersion is the report schema version. Version 2 adds Certificates; an instance
// accepts every version up to its own.
const SchemaVersion = 2

// MinSchemaVersion is the oldest version an instance still accepts.
const MinSchemaVersion = 1

// Agent kinds.
const (
	KindHost    = "host"
	KindCluster = "cluster"
)

// Package kinds (inventory_items.kind).
const (
	KindOSPackage = "os_package"
	KindRuntime   = "runtime"
	KindLibrary   = "library"
)

// Report is the closed schema of an agent report: a full snapshot of the current state.
// Unknown fields are rejected, so that nothing but metadata reaches the instance.
type Report struct {
	Schema       int       `json:"schema"`
	ReportID     string    `json:"report_id"`
	AgentVersion string    `json:"agent_version"`
	Kind         string    `json:"kind"`
	CollectedAt  time.Time `json:"collected_at"`
	Privileged   bool      `json:"privileged"`
	// Restricted means the agent could not read private paths (no CAP_DAC_READ_SEARCH).
	Restricted bool `json:"restricted"`
	// PullSecrets means the cluster agent reads imagePullSecrets to scan images in the cluster.
	PullSecrets bool        `json:"pull_secrets,omitempty"`
	Host        *Host       `json:"host,omitempty"`
	Cluster     *Cluster    `json:"cluster,omitempty"`
	Packages    []Package   `json:"packages,omitempty"`
	Containers  []Container `json:"containers,omitempty"`
	Workloads   []Workload  `json:"workloads,omitempty"`
	ImageScans  []ImageScan `json:"image_scans,omitempty"`
	// Certificates are the TLS certificates found on the host or in the cluster (schema 2).
	Certificates []Certificate `json:"certificates,omitempty"`
}

// Certificate sources.
const (
	CertHostFile    = "host_file"
	CertK8sSecret   = "k8s_secret"
	CertCertManager = "cert_manager"
)

// Certificate is where a certificate was found and what it is; never its content or its key.
// A cert-manager Certificate read without its secret has no SHA256.
type Certificate struct {
	Source             string    `json:"source"`
	Path               string    `json:"path,omitempty"`
	Namespace          string    `json:"namespace,omitempty"`
	Name               string    `json:"name,omitempty"`
	SHA256             string    `json:"sha256,omitempty"`
	Subject            string    `json:"subject,omitempty"`
	Issuer             string    `json:"issuer,omitempty"`
	Serial             string    `json:"serial,omitempty"`
	SANs               []string  `json:"sans,omitempty"`
	NotBefore          time.Time `json:"not_before,omitzero"`
	NotAfter           time.Time `json:"not_after,omitzero"`
	KeyAlgorithm       string    `json:"key_algorithm,omitempty"`
	KeyBits            int       `json:"key_bits,omitempty"`
	KeyCurve           string    `json:"key_curve,omitempty"`
	SignatureAlgorithm string    `json:"signature_algorithm,omitempty"`
	SelfSigned         bool      `json:"self_signed,omitempty"`
}

// Host holds the identity hints of a machine, used to link it to its resource.
type Host struct {
	Hostname      string `json:"hostname"`
	OSName        string `json:"os_name,omitempty"`
	OSVersion     string `json:"os_version,omitempty"`
	CloudProvider string `json:"cloud_provider,omitempty"`
	InstanceID    string `json:"instance_id,omitempty"`
	// CloudAccount is the project of a Compute Engine VM; AWS does not expose the account in DMI.
	CloudAccount string   `json:"cloud_account,omitempty"`
	IPs          []string `json:"ips,omitempty"`
}

// Cluster holds the identity hints of a Kubernetes cluster, used to link it to its EKS or GKE
// resource.
type Cluster struct {
	// UID is the uid of the kube-system namespace: stable for the life of the cluster.
	UID           string `json:"uid"`
	CloudProvider string `json:"cloud_provider,omitempty"`
	// ID is the ARN or self-link given at install time.
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
	// Location is the region or zone of the cluster, and CloudAccount its project on GKE.
	Location          string `json:"location,omitempty"`
	CloudAccount      string `json:"cloud_account,omitempty"`
	KubernetesVersion string `json:"kubernetes_version,omitempty"`
	// NodeInstanceIDs are the EC2 instances of the nodes, from their providerID.
	NodeInstanceIDs []string `json:"node_instance_ids,omitempty"`
}

// Package is one inventory item.
type Package struct {
	Ecosystem string `json:"ecosystem"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	Kind      string `json:"kind"`
	Location  string `json:"location,omitempty"`
}

// Container is a Docker container running on the host.
type Container struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Image is repository@sha256:…, or empty for an image built on the host, known by Tag only.
	Image string `json:"image,omitempty"`
	Tag   string `json:"tag,omitempty"`
	State string `json:"state"`
	// LocalImageID and Packages describe an image built on the host, scanned there by an agent in
	// privileged mode.
	LocalImageID string    `json:"local_image_id,omitempty"`
	Packages     []Package `json:"packages,omitempty"`
}

// Workload is a Kubernetes workload and the images of its containers.
type Workload struct {
	Namespace  string         `json:"namespace"`
	Kind       string         `json:"kind"`
	Name       string         `json:"name"`
	Containers []PodContainer `json:"containers"`
}

// PodContainer is one container of a workload.
type PodContainer struct {
	Name  string `json:"name"`
	Image string `json:"image"`
	Tag   string `json:"tag,omitempty"`
}

// ImageScan is the inventory of a workload image that needs a pull secret, scanned in the cluster
// with it. The secret itself never leaves the cluster.
type ImageScan struct {
	// Image is repository@sha256:…, as in the workloads.
	Image     string    `json:"image"`
	Platform  string    `json:"platform"`
	OSName    string    `json:"os_name,omitempty"`
	OSVersion string    `json:"os_version,omitempty"`
	Packages  []Package `json:"packages"`
}
