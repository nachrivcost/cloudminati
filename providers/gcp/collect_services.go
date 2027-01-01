package gcp

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"google.golang.org/api/container/v1"
	sqladmin "google.golang.org/api/sqladmin/v1"
	"google.golang.org/api/storage/v1"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/version"
)

// ignoreDisabled treats an API that is not enabled in the project as an empty project.
func ignoreDisabled(project, op string, err error) error {
	if err == nil || disabledIn(err, project) {
		return nil
	}
	return wrap(op, err)
}

func collectClusters(ctx context.Context, c *clients, project string, emit func(provider.Resource) error) error {
	out, err := c.container.Projects.Locations.Clusters.List("projects/" + project + "/locations/-").Context(ctx).Do()
	if err != nil {
		return ignoreDisabled(project, "clusters.list", err)
	}
	// Clusters of an unreachable zone are missing, not deleted.
	if len(out.MissingZones) > 0 {
		return fmt.Errorf("clusters.list: zones unreachable: %s", strings.Join(out.MissingZones, ", "))
	}
	for _, cl := range out.Clusters {
		if err := emit(cluster(cl)); err != nil {
			return err
		}
	}
	return nil
}

func cluster(cl *container.Cluster) provider.Resource {
	var ips ipSet
	var fqdns []string
	ips.add(cl.Endpoint, kindOf(cl.Endpoint))
	if pc := cl.PrivateClusterConfig; pc != nil {
		ips.add(pc.PrivateEndpoint, provider.IPPrivate)
		ips.add(pc.PublicEndpoint, provider.IPPublic)
	}
	if ep := cl.ControlPlaneEndpointsConfig; ep != nil {
		if ip := ep.IpEndpointsConfig; ip != nil {
			ips.add(ip.PrivateEndpoint, provider.IPPrivate)
			ips.add(ip.PublicEndpoint, provider.IPPublic)
		}
		if dns := ep.DnsEndpointConfig; dns != nil && dns.Endpoint != "" {
			fqdns = append(fqdns, lower(dns.Endpoint))
		}
	}
	location := cl.Location
	region := location
	if strings.Count(location, "-") == 2 {
		region = regionOfZone(location)
	}
	attrs := map[string]any{
		"location": location, "network": cl.Network, "subnetwork": cl.Subnetwork,
		"autopilot": cl.Autopilot != nil && cl.Autopilot.Enabled, "node_count": cl.CurrentNodeCount,
		"node_version": cl.CurrentNodeVersion, "private_nodes": cl.PrivateClusterConfig != nil && cl.PrivateClusterConfig.EnablePrivateNodes,
	}
	if rc := cl.ReleaseChannel; rc != nil {
		attrs["release_channel"] = rc.Channel
	}
	r := provider.Resource{
		ProviderType: typeCluster, NativeID: cl.Id, ARNOrSelfLink: cl.SelfLink, Name: cl.Name, Region: region,
		State: lower(cl.Status), IPs: ips.ips, FQDNs: fqdns, Tags: cl.ResourceLabels, Attributes: attrs, CreatedAt: created(cl.CreateTime),
	}
	if v := cl.CurrentMasterVersion; v != "" {
		r.Version = version.Managed("kubernetes", v)
	}
	return r
}

func kindOf(raw string) provider.IPKind {
	var s ipSet
	s.add(raw, provider.IPPrivate)
	if len(s.ips) == 1 && !s.ips[0].Addr.IsPrivate() {
		return provider.IPPublic
	}
	return provider.IPPrivate
}

func collectSQLInstances(ctx context.Context, c *clients, project string, emit func(provider.Resource) error) error {
	err := c.sql.Instances.List(project).Pages(ctx, func(page *sqladmin.InstancesListResponse) error {
		for _, in := range page.Items {
			// The external primary of a migration is not a Cloud SQL instance.
			if in.InstanceType == "ON_PREMISES_INSTANCE" {
				continue
			}
			if err := emit(sqlInstance(project, in)); err != nil {
				return err
			}
		}
		return nil
	})
	return ignoreDisabled(project, "sql.instances.list", err)
}

func sqlInstance(project string, in *sqladmin.DatabaseInstance) provider.Resource {
	var ips ipSet
	for _, a := range in.IpAddresses {
		kind := provider.IPPublic
		if a.Type == "PRIVATE" {
			kind = provider.IPPrivate
		}
		ips.add(a.IpAddress, kind)
	}
	var fqdns []string
	if d := strings.TrimSuffix(lower(in.DnsName), "."); d != "" {
		fqdns = append(fqdns, d)
	}
	attrs := map[string]any{
		"database_version": in.DatabaseVersion, "connection_name": in.ConnectionName, "instance_type": in.InstanceType,
		"zone": in.GceZone, "primary_instance": in.MasterInstanceName,
	}
	var tags map[string]string
	state := lower(in.State)
	if st := in.Settings; st != nil {
		tags = st.UserLabels
		attrs["activation_policy"] = st.ActivationPolicy
		// A stopped instance stays RUNNABLE with activation policy NEVER; gcloud shows it as STOPPED.
		if st.ActivationPolicy == "NEVER" && in.State == "RUNNABLE" {
			state = "stopped"
		}
		attrs["tier"] = st.Tier
		attrs["availability_type"] = st.AvailabilityType
		attrs["edition"] = st.Edition
	}
	r := provider.Resource{
		// Instances have no numeric id; the name is unique in the project.
		ProviderType: typeSQLInstance, NativeID: project + ":" + in.Name, ARNOrSelfLink: in.SelfLink, Name: in.Name,
		Region: in.Region, State: state, IPs: ips.ips, FQDNs: fqdns, Tags: tags, Attributes: attrs,
		CreatedAt: created(in.CreateTime),
	}
	r.Version = sqlVersion(in.DatabaseVersion, in.DatabaseInstalledVersion)
	return r
}

// sqlVersion turns MYSQL_8_0 (or the installed MYSQL_8_0_31) into mysql 8.0.31; SQL Server keeps the
// edition out of the version: SQLSERVER_2019_STANDARD → sqlserver 2019.
func sqlVersion(declared, installed string) *provider.Version {
	raw := installed
	if raw == "" {
		raw = declared
	}
	engine, rest, ok := strings.Cut(raw, "_")
	if !ok {
		return nil
	}
	var parts []string
	for p := range strings.SplitSeq(rest, "_") {
		if _, err := strconv.Atoi(p); err != nil {
			break
		}
		parts = append(parts, p)
	}
	if len(parts) == 0 {
		return nil
	}
	product := map[string]string{"MYSQL": "mysql", "POSTGRES": "postgresql", "SQLSERVER": "sqlserver"}[engine]
	if product == "" {
		product = lower(engine)
	}
	return version.Managed(product, strings.Join(parts, "."))
}

func collectBuckets(ctx context.Context, c *clients, project string, emit func(provider.Resource) error) error {
	err := c.storage.Buckets.List(project).Projection("noAcl").Pages(ctx, func(page *storage.Buckets) error {
		for _, b := range page.Items {
			if err := emit(bucket(b)); err != nil {
				return err
			}
		}
		return nil
	})
	return ignoreDisabled(project, "storage.buckets.list", err)
}

// bucket reads only bucket metadata; objects are never listed.
func bucket(b *storage.Bucket) provider.Resource {
	location := lower(b.Location)
	r := provider.Resource{
		ProviderType: typeBucket, NativeID: b.Name, ARNOrSelfLink: b.SelfLink, Name: b.Name, Region: provider.Global,
		Tags: b.Labels, CreatedAt: created(b.TimeCreated),
		Attributes: map[string]any{
			"location": location, "location_type": b.LocationType, "storage_class": b.StorageClass,
		},
	}
	// Virtual-hosted endpoints do not serve buckets named like domains.
	if !strings.Contains(b.Name, ".") {
		r.FQDNs = []string{b.Name + ".storage.googleapis.com"}
	}
	if b.IamConfiguration != nil && b.IamConfiguration.UniformBucketLevelAccess != nil {
		attrs := r.Attributes
		attrs["uniform_access"] = b.IamConfiguration.UniformBucketLevelAccess.Enabled
		attrs["public_access_prevention"] = b.IamConfiguration.PublicAccessPrevention
	}
	return r
}
