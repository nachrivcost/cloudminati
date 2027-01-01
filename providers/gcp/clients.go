package gcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	compute "cloud.google.com/go/compute/apiv1"
	"github.com/googleapis/gax-go/v2/apierror"
	"golang.org/x/oauth2"
	certificatemanager "google.golang.org/api/certificatemanager/v1"
	cloudfunctions "google.golang.org/api/cloudfunctions/v2"
	cloudkms "google.golang.org/api/cloudkms/v1"
	"google.golang.org/api/container/v1"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"
	run "google.golang.org/api/run/v2"
	sqladmin "google.golang.org/api/sqladmin/v1"
	"google.golang.org/api/storage/v1"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// clients are the API clients for one connection: Compute Engine with the Cloud client library,
// the rest with the Google APIs client, the only Go client of Cloud SQL Admin.
type clients struct {
	projects    *compute.ProjectsClient
	instances   *compute.InstancesClient
	networks    *compute.NetworksClient
	subnetworks *compute.SubnetworksClient
	routes      *compute.RoutesClient
	container   *container.Service
	sql         *sqladmin.Service
	storage     *storage.Service
	functions   *cloudfunctions.Service
	run         *run.Service
	certmgr     *certificatemanager.Service
	kms         *cloudkms.Service
	// opts create the clients only the load balancer collector needs.
	opts []option.ClientOption
	// raw reads fields the generated clients drop, such as Revision.containerStatuses.
	raw     *http.Client
	runBase string
}

func (c *clients) Close() {
	for _, cl := range []interface{ Close() error }{c.projects, c.instances, c.networks, c.subnetworks, c.routes} {
		if cl != nil {
			_ = cl.Close()
		}
	}
}

func (p *Provider) options(ctx context.Context, a provider.Account) ([]option.ClientOption, error) {
	if p.cfg.Endpoint != "" {
		return []option.ClientOption{option.WithEndpoint(p.cfg.Endpoint), option.WithoutAuthentication(), option.WithHTTPClient(http.DefaultClient)}, nil
	}
	ts, err := p.tokenSource(ctx, a)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", provider.ErrNoAccess, err)
	}
	return []option.ClientOption{option.WithTokenSource(ts)}, nil
}

func (p *Provider) clientsFor(ctx context.Context, a provider.Account) (*clients, error) {
	opts, err := p.options(ctx, a)
	if err != nil {
		return nil, err
	}
	c := &clients{opts: opts, raw: http.DefaultClient, runBase: "https://run.googleapis.com/"}
	if p.cfg.Endpoint != "" {
		c.runBase = p.cfg.Endpoint + "/"
	} else {
		ts, err := p.tokenSource(ctx, a)
		if err != nil {
			return nil, err
		}
		c.raw = oauth2.NewClient(context.WithoutCancel(ctx), ts)
	}
	var errs []error
	var e error
	c.projects, e = compute.NewProjectsRESTClient(ctx, opts...)
	errs = append(errs, e)
	c.instances, e = compute.NewInstancesRESTClient(ctx, opts...)
	errs = append(errs, e)
	c.networks, e = compute.NewNetworksRESTClient(ctx, opts...)
	errs = append(errs, e)
	c.subnetworks, e = compute.NewSubnetworksRESTClient(ctx, opts...)
	errs = append(errs, e)
	c.routes, e = compute.NewRoutesRESTClient(ctx, opts...)
	errs = append(errs, e)
	apiOpts := opts
	if p.cfg.Endpoint != "" {
		apiOpts = append(append([]option.ClientOption{}, opts...), option.WithEndpoint(p.cfg.Endpoint+"/"))
	}
	c.container, e = container.NewService(ctx, apiOpts...)
	errs = append(errs, e)
	c.sql, e = sqladmin.NewService(ctx, apiOpts...)
	errs = append(errs, e)
	c.storage, e = storage.NewService(ctx, apiOpts...)
	errs = append(errs, e)
	c.functions, e = cloudfunctions.NewService(ctx, apiOpts...)
	errs = append(errs, e)
	c.run, e = run.NewService(ctx, apiOpts...)
	errs = append(errs, e)
	c.certmgr, e = certificatemanager.NewService(ctx, apiOpts...)
	errs = append(errs, e)
	c.kms, e = cloudkms.NewService(ctx, apiOpts...)
	errs = append(errs, e)
	if err := errors.Join(errs...); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// getJSON reads a REST resource into out with the connection's credentials.
func (c *clients) getJSON(ctx context.Context, op, url string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := c.raw.Do(req)
	if err != nil {
		return wrap(op, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if err := googleapi.CheckResponse(resp); err != nil {
		return wrap(op, err)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// ErrorInfo reasons handled by the collectors.
const (
	// reasonServiceDisabled: the API is not enabled in the project.
	reasonServiceDisabled = "SERVICE_DISABLED"
	// reasonLocationPolicy: the organization policy gcp.resourceLocations forbids the location.
	reasonLocationPolicy = "LOCATION_POLICY_VIOLATED"
)

// errorInfo returns the ErrorInfo reason and metadata of a Google API error. apierror does not
// parse every HTTP error body (such as Cloud Run with the API disabled), so the raw details are read too.
func errorInfo(err error) (string, map[string]string) {
	var ae *apierror.APIError
	if errors.As(err, &ae) && ae.Reason() != "" {
		return ae.Reason(), ae.Metadata()
	}
	var ge *googleapi.Error
	if !errors.As(err, &ge) {
		return "", nil
	}
	for _, d := range ge.Details {
		m, ok := d.(map[string]any)
		if ok && m["@type"] == "type.googleapis.com/google.rpc.ErrorInfo" {
			r, _ := m["reason"].(string)
			md := map[string]string{}
			raw, _ := m["metadata"].(map[string]any)
			for k, v := range raw {
				md[k], _ = v.(string)
			}
			return r, md
		}
	}
	return "", nil
}

func reason(err error) string {
	r, _ := errorInfo(err)
	return r
}

// serviceDisabled reports whether the API of the call is not enabled in some project.
func serviceDisabled(err error) bool { return reason(err) == reasonServiceDisabled }

// disabledIn reports whether the API is not enabled in the project itself. Client-based APIs
// such as Cloud SQL Admin check the quota project instead: that is a broken hub, not an
// empty project.
func disabledIn(err error, project string) bool {
	r, md := errorInfo(err)
	return r == reasonServiceDisabled && md["consumer"] == "projects/"+project
}

// wrap marks rate limiting with provider.ErrThrottled and rejected credentials or permissions
// with provider.ErrNoAccess, and adds the operation.
func wrap(op string, err error) error {
	if err == nil {
		return nil
	}
	var ae *apierror.APIError
	var re *oauth2.RetrieveError
	switch {
	case errors.As(err, &ae) && ae.HTTPCode() == http.StatusTooManyRequests:
		return fmt.Errorf("%s: %w: %w", op, provider.ErrThrottled, err)
	case errors.As(err, &ae) && (ae.HTTPCode() == http.StatusUnauthorized || ae.HTTPCode() == http.StatusForbidden) && !serviceDisabled(err),
		errors.As(err, &re):
		return fmt.Errorf("%s: %w: %w", op, provider.ErrNoAccess, err)
	}
	return fmt.Errorf("%s: %w", op, err)
}
