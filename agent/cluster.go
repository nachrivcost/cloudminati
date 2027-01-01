package agent

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
)

// serviceAccountDir is where Kubernetes mounts the pod's token and the cluster CA.
const serviceAccountDir = "/var/run/secrets/kubernetes.io/serviceaccount/"

// KubeCluster lists the workloads of the cluster the agent runs in, and the digests of their
// images, from the Kubernetes API with the read-only ClusterRole of the Helm chart.
type KubeCluster struct {
	// API is the API server URL; empty uses the in-cluster service.
	API       string
	TokenFile string
	CAFile    string
	// ID (ARN or self-link) and Name come from the chart values and help link the cluster.
	ID, Name string
	// Metadata reads Compute Engine metadata keys; nil uses the metadata server.
	Metadata func(ctx context.Context, key string) string
	// PullSecrets, when set, scans in the cluster the images that need an imagePullSecret.
	PullSecrets *PullSecretScans
	// TLSSecrets reads tls.crt of the kubernetes.io/tls secrets (certificates.readTLSSecrets).
	TLSSecrets bool
	Log        *slog.Logger

	client *http.Client
}

func (k *KubeCluster) log() *slog.Logger {
	if k.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return k.Log
}

type objectMeta struct {
	Namespace       string `json:"namespace"`
	Name            string `json:"name"`
	UID             string `json:"uid"`
	OwnerReferences []struct {
		Kind       string `json:"kind"`
		Name       string `json:"name"`
		Controller *bool  `json:"controller"`
	} `json:"ownerReferences"`
}

// controller returns the owner that manages the object.
func (m objectMeta) controller() (kind, name string) {
	for _, o := range m.OwnerReferences {
		if o.Controller != nil && *o.Controller {
			return o.Kind, o.Name
		}
	}
	return "", ""
}

type owned struct {
	Metadata objectMeta `json:"metadata"`
}

type containerStatus struct {
	Name    string `json:"name"`
	ImageID string `json:"imageID"`
}

type pod struct {
	Metadata objectMeta `json:"metadata"`
	Spec     struct {
		NodeName         string                         `json:"nodeName"`
		Containers       []struct{ Name, Image string } `json:"containers"`
		InitContainers   []struct{ Name, Image string } `json:"initContainers"`
		ImagePullSecrets []struct{ Name string }        `json:"imagePullSecrets"`
	} `json:"spec"`
	Status struct {
		Phase                 string            `json:"phase"`
		ContainerStatuses     []containerStatus `json:"containerStatuses"`
		InitContainerStatuses []containerStatus `json:"initContainerStatuses"`
	} `json:"status"`
}

type node struct {
	Metadata struct {
		Name   string            `json:"name"`
		Labels map[string]string `json:"labels"`
	} `json:"metadata"`
	Spec struct {
		ProviderID string `json:"providerID"`
	} `json:"spec"`
}

// Collect implements Collector.
func (k *KubeCluster) Collect(ctx context.Context, r *agentapi.Report) error {
	var ns owned
	if err := k.get(ctx, "/api/v1/namespaces/kube-system", &ns); err != nil {
		return err
	}
	var ver struct {
		GitVersion string `json:"gitVersion"`
	}
	if err := k.get(ctx, "/version", &ver); err != nil {
		return err
	}
	c := &agentapi.Cluster{UID: ns.Metadata.UID, ID: k.ID, Name: k.Name, KubernetesVersion: ver.GitVersion}
	platforms, err := k.nodes(ctx, c)
	if err != nil {
		return err
	}
	if c.CloudProvider == "gcp" {
		k.gke(ctx, c)
	}
	r.Cluster = c
	deployments := map[string]string{}
	if err := list(ctx, k, "/apis/apps/v1/replicasets", func(o owned) {
		if kind, name := o.Metadata.controller(); kind == "Deployment" {
			deployments[o.Metadata.Namespace+"/"+o.Metadata.Name] = name
		}
	}); err != nil {
		return err
	}
	cronJobs := map[string]string{}
	if err := list(ctx, k, "/apis/batch/v1/jobs", func(o owned) {
		if kind, name := o.Metadata.controller(); kind == "CronJob" {
			cronJobs[o.Metadata.Namespace+"/"+o.Metadata.Name] = name
		}
	}); err != nil {
		return err
	}
	w := workloads{}
	pulls := imagePulls{}
	if err := list(ctx, k, "/api/v1/pods", func(p pod) {
		if p.Status.Phase == "Failed" {
			return
		}
		kind, name := workloadOf(p.Metadata, deployments, cronJobs)
		refs := w.add(p, kind, name)
		if k.PullSecrets == nil {
			return
		}
		secrets := make([]string, 0, maxPodSecrets)
		for _, s := range p.Spec.ImagePullSecrets[:min(len(p.Spec.ImagePullSecrets), maxPodSecrets)] {
			secrets = append(secrets, s.Name)
		}
		for _, ref := range refs {
			pulls.add(ref, p.Metadata.Namespace, secrets, platforms[p.Spec.NodeName])
		}
	}); err != nil {
		return err
	}
	r.Workloads = w.list()
	if k.PullSecrets != nil {
		r.PullSecrets = true
		r.ImageScans = k.PullSecrets.scan(ctx, k, r.Workloads, pulls)
	}
	return k.certificates(ctx, r)
}

// maxPodSecrets bounds the pull secrets read for one pod, which Kubernetes does not.
const maxPodSecrets = 20

// workloadOf names the workload that owns a pod: the Deployment of its ReplicaSet, the CronJob of
// its Job, its StatefulSet or DaemonSet, or the pod itself (static pods, owners of other kinds).
func workloadOf(m objectMeta, deployments, cronJobs map[string]string) (kind, name string) {
	kind, name = m.controller()
	switch kind {
	case "ReplicaSet":
		if d, ok := deployments[m.Namespace+"/"+name]; ok {
			return "Deployment", d
		}
	case "Job":
		if cj, ok := cronJobs[m.Namespace+"/"+name]; ok {
			return "CronJob", cj
		}
	case "StatefulSet", "DaemonSet":
	default:
		return "Pod", m.Name
	}
	return kind, name
}

// imageRef turns a container's status.imageID into repository@sha256:digest; an image without a
// repository digest (built on the node, or a Docker image id) has nothing to scan.
func imageRef(imageID, spec string) (ref, tag string, ok bool) {
	id := strings.TrimPrefix(strings.TrimPrefix(imageID, "docker-pullable://"), "docker://")
	repo, digest, found := strings.Cut(id, "@")
	if !found || !strings.HasPrefix(digest, "sha256:") || repo == "" {
		return "", "", false
	}
	name, _ := splitReference(repo)
	if !strings.Contains(spec, "@") {
		_, tag = splitReference(spec)
	}
	ref = name + "@" + digest
	return ref, tag, okImage(ref, tag)
}

type imageCount struct {
	tag   string
	count int
}

// workloads groups the containers of the pods by workload; when a rollout runs two images for one
// container, the one in more pods wins.
type workloads map[[3]string]map[string]map[string]*imageCount

// add records the containers of a pod and returns the images it runs.
func (w workloads) add(p pod, kind, name string) []string {
	key := [3]string{p.Metadata.Namespace, kind, name}
	var refs []string
	specs := map[string]string{}
	for _, c := range append(p.Spec.InitContainers, p.Spec.Containers...) {
		specs[c.Name] = c.Image
	}
	for _, st := range append(p.Status.InitContainerStatuses, p.Status.ContainerStatuses...) {
		ref, tag, ok := imageRef(st.ImageID, specs[st.Name])
		if !ok {
			continue
		}
		if w[key] == nil {
			w[key] = map[string]map[string]*imageCount{}
		}
		if w[key][st.Name] == nil {
			w[key][st.Name] = map[string]*imageCount{}
		}
		if w[key][st.Name][ref] == nil {
			w[key][st.Name][ref] = &imageCount{tag: tag}
		}
		w[key][st.Name][ref].count++
		refs = append(refs, ref)
	}
	return refs
}

func (w workloads) list() []agentapi.Workload {
	out := make([]agentapi.Workload, 0, len(w))
	for key, containers := range w {
		wl := agentapi.Workload{Namespace: key[0], Kind: key[1], Name: key[2]}
		for name, refs := range containers {
			best, bestRef := (*imageCount)(nil), ""
			for ref, c := range refs {
				if best == nil || c.count > best.count || (c.count == best.count && ref < bestRef) {
					best, bestRef = c, ref
				}
			}
			wl.Containers = append(wl.Containers, agentapi.PodContainer{Name: name, Image: bestRef, Tag: best.tag})
		}
		sort.Slice(wl.Containers, func(i, j int) bool { return wl.Containers[i].Name < wl.Containers[j].Name })
		out = append(out, wl)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		return a.Namespace+"\x00"+a.Kind+"\x00"+a.Name < b.Namespace+"\x00"+b.Kind+"\x00"+b.Name
	})
	return out
}

// awsZone is an availability zone such as eu-west-1a; local and wavelength zones are left out.
var awsZone = regexp.MustCompile(`^([a-z]{2}(-[a-z]+)+-\d+)[a-z]$`)

// nodes reads the cloud of the nodes from their providerID: aws:///<zone>/<instance> on EKS and
// gce://<project>/<zone>/<name> on GKE. It returns the platform of each node, by name.
func (k *KubeCluster) nodes(ctx context.Context, c *agentapi.Cluster) (map[string]string, error) {
	regions := map[string]bool{}
	platforms := map[string]string{}
	err := list(ctx, k, "/api/v1/nodes", func(n node) {
		if os, arch := n.Metadata.Labels["kubernetes.io/os"], n.Metadata.Labels["kubernetes.io/arch"]; os != "" && arch != "" {
			platforms[n.Metadata.Name] = os + "/" + arch
		}
		id := n.Spec.ProviderID
		switch {
		case strings.HasPrefix(id, "aws://"):
			c.CloudProvider = "aws"
			parts := strings.Split(strings.TrimPrefix(id, "aws://"), "/")
			if i := parts[len(parts)-1]; ec2Instance.MatchString(i) && len(c.NodeInstanceIDs) < 5000 {
				c.NodeInstanceIDs = append(c.NodeInstanceIDs, i)
			}
			if len(parts) >= 2 {
				if m := awsZone.FindStringSubmatch(parts[len(parts)-2]); m != nil {
					regions[m[1]] = true
				}
			}
		case strings.HasPrefix(id, "gce://"):
			c.CloudProvider = "gcp"
			if project, _, _ := strings.Cut(strings.TrimPrefix(id, "gce://"), "/"); project != "" {
				c.CloudAccount = project
			}
		}
	})
	if len(regions) == 1 {
		for r := range regions {
			c.Location = r
		}
	}
	sort.Strings(c.NodeInstanceIDs)
	return platforms, err
}

var ec2Instance = regexp.MustCompile(`^i-[0-9a-f]{8,17}$`)

// gke reads the cluster's name, location and project from the GKE metadata server, which serves
// them also with Workload Identity (https://docs.cloud.google.com/kubernetes-engine/docs/concepts/workload-identity).
func (k *KubeCluster) gke(ctx context.Context, c *agentapi.Cluster) {
	get := k.Metadata
	if get == nil {
		get = gceGet
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if c.Name == "" {
		c.Name = get(ctx, "instance/attributes/cluster-name")
	}
	if loc := get(ctx, "instance/attributes/cluster-location"); loc != "" {
		c.Location = loc
	}
	if p := get(ctx, "project/project-id"); p != "" {
		c.CloudAccount = p
	}
}

// list reads every page of a collection (limit and continue), decoding each item as T. Items are
// decoded one by one: users of the cluster choose their size, and a page of large ones would not
// fit in the agent's memory.
func list[T any](ctx context.Context, k *KubeCluster, path string, each func(T)) error {
	cont := ""
	path, query, _ := strings.Cut(path, "?")
	for {
		q, _ := url.ParseQuery(query)
		if !q.Has("limit") {
			q.Set("limit", "500")
		}
		if cont != "" {
			q.Set("continue", cont)
		}
		body, err := k.open(ctx, path+"?"+q.Encode())
		if err != nil {
			return err
		}
		cont, err = decodeList(body, each)
		_ = body.Close()
		if err != nil || cont == "" {
			return err
		}
	}
}

// decodeList reads one page of a Kubernetes list and returns its continue token.
func decodeList[T any](r io.Reader, each func(T)) (string, error) {
	dec := json.NewDecoder(r)
	if t, err := dec.Token(); err != nil {
		return "", err
	} else if t != json.Delim('{') {
		return "", errors.New("the Kubernetes API did not answer with a list")
	}
	var meta struct {
		Continue string `json:"continue"`
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return "", err
		}
		switch key {
		case "metadata":
			err = dec.Decode(&meta)
		case "items":
			err = decodeItems(dec, each)
		default:
			var skip json.RawMessage
			err = dec.Decode(&skip)
		}
		if err != nil {
			return "", err
		}
	}
	_, err := dec.Token() // the end of the list: a cut answer is an error
	return meta.Continue, err
}

func decodeItems[T any](dec *json.Decoder, each func(T)) error {
	t, err := dec.Token()
	if err != nil || t == nil {
		return err
	}
	if t != json.Delim('[') {
		return errors.New("the items of a Kubernetes list are not an array")
	}
	for dec.More() {
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return err
		}
		// The API stores values that Go does not read, such as a leap second: that item is left out.
		var it T
		if json.Unmarshal(raw, &it) == nil {
			each(it)
		}
	}
	_, err = dec.Token()
	return err
}

func (k *KubeCluster) get(ctx context.Context, path string, out any) error {
	body, err := k.open(ctx, path)
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()
	return json.NewDecoder(body).Decode(out)
}

// open starts a GET and returns the body of its 200 answer.
func (k *KubeCluster) open(ctx context.Context, path string) (io.ReadCloser, error) {
	base, err := k.base()
	if err != nil {
		return nil, err
	}
	token, err := os.ReadFile(k.tokenFile()) // projected tokens rotate: read it on every call
	if err != nil {
		return nil, fmt.Errorf("read the service account token: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "cloudminati-agent/"+Version)
	resp, err := k.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		_ = resp.Body.Close()
		return nil, &apiError{Path: path, Status: resp.StatusCode, Msg: strings.TrimSpace(string(msg))}
	}
	return resp.Body, nil
}

func (k *KubeCluster) tokenFile() string {
	if k.TokenFile != "" {
		return k.TokenFile
	}
	return serviceAccountDir + "token"
}

// base returns the API server URL and prepares a client that trusts the cluster CA.
func (k *KubeCluster) base() (string, error) {
	api := k.API
	if api == "" {
		host, port := os.Getenv("KUBERNETES_SERVICE_HOST"), os.Getenv("KUBERNETES_SERVICE_PORT")
		if host == "" || port == "" {
			return "", errors.New("not running in a Kubernetes pod (KUBERNETES_SERVICE_HOST is not set)")
		}
		api = "https://" + net.JoinHostPort(host, port)
	}
	if k.client == nil {
		ca := k.CAFile
		if ca == "" {
			ca = serviceAccountDir + "ca.crt"
		}
		pem, err := os.ReadFile(ca) //nolint:gosec // the cluster CA path
		if err != nil {
			return "", fmt.Errorf("read the cluster CA: %w", err)
		}
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(pem) {
			return "", fmt.Errorf("%s has no PEM certificate", ca)
		}
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
		k.client = &http.Client{Transport: tr, Timeout: time.Minute}
	}
	return strings.TrimSuffix(api, "/"), nil
}

// apiError is a Kubernetes API answer other than 200.
type apiError struct {
	Path   string
	Status int
	Msg    string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("GET %s: status %d: %s", e.Path, e.Status, e.Msg)
}
