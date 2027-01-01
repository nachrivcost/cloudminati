package gcp

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"

	compute "cloud.google.com/go/compute/apiv1"
	"cloud.google.com/go/compute/apiv1/computepb"
	certificatemanager "google.golang.org/api/certificatemanager/v1"
	"google.golang.org/api/googleapi"

	"github.com/nachrivcost/cloudminati/internal/certs"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// leafDER returns the end-entity certificate of a PEM chain, or nil if there is none (a managed
// certificate still provisioning).
func leafDER(chain string) []byte {
	if !strings.Contains(chain, "-----BEGIN") {
		return nil
	}
	b, err := certs.LeafPEM([]byte(chain))
	if err != nil {
		return nil
	}
	return b.DER
}

// collectCertManager lists Certificate Manager certificates of every location. The wildcard
// location is tried first; if the API rejects it, the locations are listed one by one.
func collectCertManager(ctx context.Context, c *clients, project string, emit func(provider.Resource) error) error {
	err := certManagerList(ctx, c, "projects/"+project+"/locations/-", emit)
	if !wildcardRejected(err) {
		return ignoreDisabled(project, "certificates.list", err)
	}
	var locations []string
	err = c.certmgr.Projects.Locations.List("projects/"+project).Pages(ctx, func(page *certificatemanager.ListLocationsResponse) error {
		for _, l := range page.Locations {
			locations = append(locations, l.Name)
		}
		return nil
	})
	if err != nil {
		return ignoreDisabled(project, "locations.list", err)
	}
	for _, l := range locations {
		if err := certManagerList(ctx, c, l, emit); err != nil {
			return ignoreDisabled(project, "certificates.list", err)
		}
	}
	return nil
}

func wildcardRejected(err error) bool {
	var ge *googleapi.Error
	return errors.As(err, &ge) && (ge.Code == http.StatusBadRequest || ge.Code == http.StatusNotFound)
}

func certManagerList(ctx context.Context, c *clients, parent string, emit func(provider.Resource) error) error {
	return c.certmgr.Projects.Locations.Certificates.List(parent).Pages(ctx, func(page *certificatemanager.ListCertificatesResponse) error {
		for _, x := range page.Certificates {
			if err := emit(certManagerResource(x)); err != nil {
				return err
			}
		}
		return nil
	})
}

func certManagerResource(x *certificatemanager.Certificate) provider.Resource {
	// projects/<p>/locations/<l>/certificates/<name>
	parts := strings.Split(x.Name, "/")
	location := ""
	if len(parts) >= 4 {
		location = parts[3]
	}
	var usedBy []string
	for _, u := range x.UsedBy {
		usedBy = append(usedBy, u.Name)
	}
	sort.Strings(usedBy)
	attrs := map[string]any{"location": location, "scope": x.Scope, "used_by": usedBy, "sans": x.SanDnsnames}
	state := "ACTIVE"
	switch {
	case x.Managed != nil:
		attrs["type"] = "MANAGED"
		state = x.Managed.State
	case x.ManagedIdentity != nil:
		attrs["type"] = "MANAGED_IDENTITY"
	default:
		attrs["type"] = "SELF_MANAGED"
	}
	typ, region := typeCertManagerRegionCert, location
	if region == "" || region == "global" {
		typ, region = typeCertManagerCert, provider.Global
	}
	return provider.Resource{
		ProviderType: typ, NativeID: x.Name, ARNOrSelfLink: "//certificatemanager.googleapis.com/" + x.Name,
		Name: parts[len(parts)-1], Region: region, State: lower(state), Tags: x.Labels, Attributes: attrs,
		CreatedAt: created(x.CreateTime), Certificate: leafDER(x.PemCertificate),
	}
}

// collectSSLCertificates lists the classic Compute Engine certificates, global and regional.
func collectSSLCertificates(ctx context.Context, c *clients, project string, emit func(provider.Resource) error) error {
	sc, err := compute.NewSslCertificatesRESTClient(ctx, c.opts...)
	if err != nil {
		return err
	}
	defer func() { _ = sc.Close() }()
	it := sc.AggregatedList(ctx, &computepb.AggregatedListSslCertificatesRequest{Project: project})
	return pages(ctx, "sslCertificates.aggregatedList", it.Next, func(v compute.SslCertificatesScopedListPair) error {
		for _, x := range v.Value.GetSslCertificates() {
			if err := emit(sslCertificate(x)); err != nil {
				return err
			}
		}
		return nil
	})
}

func sslCertificate(x *computepb.SslCertificate) provider.Resource {
	typ, region := typeRegionSSLCert, regionOf(x.GetSelfLink())
	if region == "" {
		typ, region = typeSSLCert, provider.Global
	}
	attrs := map[string]any{"type": x.GetType()}
	state := "ACTIVE"
	if m := x.GetManaged(); m != nil {
		state = m.GetStatus()
		attrs["managed_domains"] = m.GetDomains()
	}
	return provider.Resource{
		ProviderType: typ, NativeID: id(x.GetId()), ARNOrSelfLink: x.GetSelfLink(), Name: x.GetName(),
		Region: region, State: lower(state), Attributes: attrs, CreatedAt: created(x.GetCreationTimestamp()),
		Certificate: leafDER(x.GetCertificate()),
	}
}
