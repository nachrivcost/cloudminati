package gcp

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"

	cloudfunctions "google.golang.org/api/cloudfunctions/v2"
	run "google.golang.org/api/run/v2"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/version"
)

// collectServerless reads Cloud Functions and Cloud Run together: every 2nd gen function is also a
// Run service, inventoried once as the function with the digest and URLs of its service.
func collectServerless(ctx context.Context, c *clients, project string, emit func(provider.Resource) error) error {
	var functions []*cloudfunctions.Function
	err := everyLocation(project, "functions.list", func(parent string, unreachable *[]string) error {
		return c.functions.Projects.Locations.Functions.List(parent).Pages(ctx, func(page *cloudfunctions.ListFunctionsResponse) error {
			*unreachable = append(*unreachable, page.Unreachable...)
			functions = append(functions, page.Functions...)
			return nil
		})
	})
	if err != nil {
		return err
	}
	services := map[string]*run.GoogleCloudRunV2Service{}
	err = everyLocation(project, "run.services.list", func(parent string, unreachable *[]string) error {
		return c.run.Projects.Locations.Services.List(parent).Pages(ctx, func(page *run.GoogleCloudRunV2ListServicesResponse) error {
			*unreachable = append(*unreachable, page.Unreachable...)
			for _, s := range page.Services {
				services[s.Name] = s
			}
			return nil
		})
	})
	if err != nil {
		return err
	}

	owned := map[string]bool{}
	for _, f := range functions {
		var svc *run.GoogleCloudRunV2Service
		if f.ServiceConfig != nil {
			svc = services[f.ServiceConfig.Service]
			owned[f.ServiceConfig.Service] = true
		}
		var images []map[string]string
		if svc != nil {
			if images, err = serviceImages(ctx, c, svc); err != nil {
				return err
			}
		}
		if err := emit(function(f, svc, images)); err != nil {
			return err
		}
	}
	names := make([]string, 0, len(services))
	for n := range services {
		if !owned[n] {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		images, err := serviceImages(ctx, c, services[n])
		if err != nil {
			return err
		}
		if err := emit(runService(services[n], images)); err != nil {
			return err
		}
	}
	return nil
}

// everyLocation lists location "-" and then each location it reports unreachable. A location the
// organization policy forbids holds nothing; any other
// unreachable location fails the scope, so its resources are not taken as deleted.
func everyLocation(project, op string, list func(parent string, unreachable *[]string) error) error {
	var unreachable []string
	if err := list("projects/"+project+"/locations/-", &unreachable); err != nil {
		return ignoreDisabled(project, op, err)
	}
	for _, loc := range unreachable {
		var again []string
		err := list("projects/"+project+"/locations/"+lastSegment(loc), &again)
		switch {
		case err != nil && reason(err) == reasonLocationPolicy:
		case err != nil:
			return wrap(op+" "+loc, err)
		case len(again) > 0:
			return fmt.Errorf("%s: location unreachable: %s", op, loc)
		}
	}
	return nil
}

// location is the location segment of projects/P/locations/L/...
func location(name string) string {
	parts := strings.Split(name, "/")
	if len(parts) > 3 {
		return parts[3]
	}
	return ""
}

func hosts(urls ...string) []string {
	var out []string
	for _, raw := range urls {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			continue
		}
		if h := lower(u.Hostname()); !contains(out, h) {
			out = append(out, h)
		}
	}
	return out
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// serviceImages reads the revisions that receive traffic and returns their images with the digest
// resolved when the revision was created, whether it was deployed by tag or by digest.
func serviceImages(ctx context.Context, c *clients, s *run.GoogleCloudRunV2Service) ([]map[string]string, error) {
	var revisions []string
	for _, t := range s.TrafficStatuses {
		rev := t.Revision
		if rev == "" && strings.HasSuffix(t.Type, "LATEST") {
			rev = lastSegment(s.LatestReadyRevision)
		}
		if t.Percent > 0 && rev != "" && !contains(revisions, rev) {
			revisions = append(revisions, rev)
		}
	}
	if len(revisions) == 0 && s.LatestReadyRevision != "" {
		revisions = append(revisions, lastSegment(s.LatestReadyRevision))
	}
	var images []map[string]string
	for _, rev := range revisions {
		// The generated client lacks Revision.containerStatuses, so the revision is read as JSON.
		var r struct {
			Containers []struct {
				Name  string `json:"name"`
				Image string `json:"image"`
			} `json:"containers"`
			ContainerStatuses []struct {
				Name        string `json:"name"`
				ImageDigest string `json:"imageDigest"`
			} `json:"containerStatuses"`
		}
		if err := c.getJSON(ctx, "run.revisions.get", c.runBase+"v2/"+s.Name+"/revisions/"+rev, &r); err != nil {
			return nil, err
		}
		for i, ct := range r.Containers {
			ref := ""
			if i < len(r.ContainerStatuses) {
				ref = r.ContainerStatuses[i].ImageDigest
			}
			if ref == "" && strings.Contains(ct.Image, "@sha256:") {
				ref = ct.Image
			}
			_, digest, _ := strings.Cut(ref, "@")
			images = append(images, map[string]string{"revision": rev, "container": ct.Name, "image": ct.Image, "image_digest": ref, "digest": digest})
		}
	}
	return images, nil
}

func digests(images []map[string]string) []string {
	var out []string
	for _, im := range images {
		if d := im["image_digest"]; d != "" && !contains(out, d) {
			out = append(out, d)
		}
	}
	sort.Strings(out)
	return out
}

func runState(s *run.GoogleCloudRunV2Service) string {
	switch {
	case s.Reconciling:
		return "reconciling"
	case s.TerminalCondition == nil:
		return ""
	case s.TerminalCondition.State == "CONDITION_SUCCEEDED":
		return "ready"
	case s.TerminalCondition.State == "CONDITION_FAILED":
		return "failed"
	}
	return lower(strings.TrimPrefix(s.TerminalCondition.State, "CONDITION_"))
}

func runService(s *run.GoogleCloudRunV2Service, images []map[string]string) provider.Resource {
	attrs := map[string]any{
		"images": images, "image_digests": digests(images), "ingress": s.Ingress, "launch_stage": s.LaunchStage,
		"latest_ready_revision": lastSegment(s.LatestReadyRevision),
	}
	if t := s.Template; t != nil {
		attrs["service_account"] = t.ServiceAccount
	}
	return provider.Resource{
		ProviderType: typeRunService, NativeID: s.Uid, ARNOrSelfLink: s.Name, Name: lastSegment(s.Name),
		Region: location(s.Name), State: runState(s), FQDNs: hosts(append([]string{s.Uri}, s.Urls...)...),
		Tags: s.Labels, Attributes: attrs, CreatedAt: created(s.CreateTime),
	}
}

// function is a Cloud Function: a 2nd gen one with the images and URLs of its Run service, a
// 1st gen one with only its runtime.
func function(f *cloudfunctions.Function, svc *run.GoogleCloudRunV2Service, images []map[string]string) provider.Resource {
	attrs := map[string]any{"environment": f.Environment}
	runtime := ""
	if b := f.BuildConfig; b != nil {
		runtime = b.Runtime
		attrs["runtime"], attrs["entry_point"] = b.Runtime, b.EntryPoint
	}
	urls := []string{f.Url}
	if sc := f.ServiceConfig; sc != nil {
		attrs["service_account"], attrs["ingress"], attrs["memory"] = sc.ServiceAccountEmail, sc.IngressSettings, sc.AvailableMemory
		urls = append(urls, sc.Uri)
	}
	if f.EventTrigger != nil {
		attrs["event_type"] = f.EventTrigger.EventType
	}
	typ := typeFunctionGen1
	if f.Environment == "GEN_2" {
		typ = typeRunFunction
		attrs["images"], attrs["image_digests"] = images, digests(images)
		if svc != nil {
			attrs["run_service"] = lastSegment(svc.Name)
			urls = append(append(urls, svc.Uri), svc.Urls...)
		}
	}
	r := provider.Resource{
		ProviderType: typ, NativeID: f.Name, ARNOrSelfLink: f.Name, Name: lastSegment(f.Name), Region: location(f.Name),
		State: lower(f.State), FQDNs: hosts(urls...), Tags: f.Labels, Attributes: attrs, CreatedAt: created(f.CreateTime),
	}
	r.Version = version.Runtime(runtime)
	return r
}
