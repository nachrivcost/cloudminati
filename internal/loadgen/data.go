package loadgen

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"math/rand/v2"
	"net/netip"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// base is the fixed "now" of the generated data, so runs do not depend on the clock.
var base = time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)

// Independent random streams, so changing one table does not shift the others.
const (
	streamHierarchy = iota + 1
	streamResources
	streamImages
	streamInventories
)

type kind struct {
	normalized string
	aws, gcp   string
	global     bool
}

var kinds = map[string]kind{
	"vm":                   {"vm", "aws.ec2.instance", "gcp.compute.instance", false},
	"vpc":                  {"vpc", "aws.ec2.vpc", "gcp.compute.network", false},
	"subnet":               {"subnet", "aws.ec2.subnet", "gcp.compute.subnetwork", false},
	"routes":               {"routes", "aws.ec2.route_table", "gcp.compute.route", false},
	"object_storage":       {"object_storage", "aws.s3.bucket", "gcp.storage.bucket", false},
	"managed_db":           {"managed_db", "aws.rds.instance", "gcp.sql.instance", false},
	"load_balancer":        {"load_balancer", "aws.elbv2.alb", "gcp.lb", false},
	"cdn":                  {"cdn", "aws.cloudfront.distribution", "gcp.compute.backend_service", true},
	"k8s_cluster":          {"k8s_cluster", "aws.eks.cluster", "gcp.container.cluster", false},
	"serverless_function":  {"serverless_function", "aws.lambda.function", "gcp.run.function", false},
	"serverless_container": {"serverless_container", "aws.lambda.function", "gcp.run.service", false},
}

type share struct {
	kind string
	p    float64
}

var activeMix = []share{
	{"vm", .35}, {"vpc", .03}, {"subnet", .12}, {"routes", .08}, {"object_storage", .10}, {"managed_db", .05},
	{"load_balancer", .04}, {"cdn", .01}, {"k8s_cluster", .01}, {"serverless_function", .18}, {"serverless_container", .03},
}

// Deleted resources are mostly ephemeral machines and functions.
var deletedMix = []share{
	{"vm", .70}, {"serverless_function", .20}, {"serverless_container", .03}, {"load_balancer", .02},
	{"managed_db", .02}, {"object_storage", .03},
}

var (
	awsRegions = []string{"eu-west-1", "eu-central-1", "us-east-1", "eu-south-2"}
	gcpRegions = []string{"europe-west1", "europe-southwest1", "us-central1"}
	envs       = []string{"prod", "prod", "staging", "dev"}
	roles      = []string{"web", "api", "worker", "batch", "cache", "front", "auth", "etl"}
)

type account struct {
	id         int64
	clientIdx  int
	projectID  int64 // 0 = pending
	provider   string
	externalID string
	regions    []string
	active     int
	deleted    int
}

type generator struct {
	opts      Options
	clients   int
	projects  []projectRow
	accounts  []account
	activeVMs []int64

	nextPrivate, nextPublic uint32
}

type projectRow struct {
	id        int64
	clientIdx int
	name      string
}

func (g *generator) rng(stream uint64) *rand.Rand {
	return rand.New(rand.NewPCG(g.opts.Seed, stream))
}

func newGenerator(opts Options) *generator {
	g := &generator{opts: opts, clients: scaled(RefClients, opts.Scale)}
	rng := g.rng(streamHierarchy)

	// Accounts per client: mean about 10, at least 3 and some with 30.
	target := max(g.clients, scaled(RefAccounts, opts.Scale))
	perClient := make([]int, g.clients)
	sum := 0
	for i := range perClient {
		switch r := rng.Float64(); {
		case r < .6:
			perClient[i] = 3 + rng.IntN(6)
		case r < .9:
			perClient[i] = 9 + rng.IntN(7)
		default:
			perClient[i] = 20 + rng.IntN(11)
		}
		sum += perClient[i]
	}
	for sum != target {
		i := rng.IntN(g.clients)
		switch {
		case sum > target && perClient[i] > 1:
			perClient[i]--
			sum--
		case sum < target && perClient[i] < 30:
			perClient[i]++
			sum++
		}
	}

	var projectID, accountID int64
	for c, n := range perClient {
		nProjects := 1 + rng.IntN(4)
		first := projectID + 1
		for p := range nProjects {
			projectID++
			g.projects = append(g.projects, projectRow{id: projectID, clientIdx: c, name: fmt.Sprintf("project-%d", p+1)})
		}
		for a := range n {
			accountID++
			acc := account{id: accountID, clientIdx: c, projectID: first + int64(a%nProjects)}
			if rng.IntN(100) == 0 {
				acc.projectID = 0
			}
			if rng.IntN(10) < 7 {
				acc.provider = "aws"
				acc.externalID = fmt.Sprintf("%012d", 100000000000+accountID*7919)
				acc.regions = awsRegions[:1+rng.IntN(len(awsRegions))]
			} else {
				acc.provider = "gcp"
				acc.externalID = fmt.Sprintf("client%03d-proj-%05d", c, accountID)
				acc.regions = gcpRegions[:1+rng.IntN(len(gcpRegions))]
			}
			g.accounts = append(g.accounts, acc)
		}
	}

	// Resources per account follow a skewed distribution; pending accounts have none.
	weights := make([]float64, len(g.accounts))
	var total float64
	for i, a := range g.accounts {
		if a.projectID != 0 {
			weights[i] = math.Exp(0.9 * rng.NormFloat64())
			total += weights[i]
		}
	}
	g.allocate(weights, total, scaled(RefActiveResources, opts.Scale), func(a *account, n int) { a.active += n })
	g.allocate(weights, total, scaled(RefDeletedResources, opts.Scale), func(a *account, n int) { a.deleted += n })
	return g
}

// allocate splits n over the accounts by weight, exactly.
func (g *generator) allocate(weights []float64, total float64, n int, add func(*account, int)) {
	if total == 0 {
		return
	}
	given := 0
	for i := range g.accounts {
		if weights[i] == 0 {
			continue
		}
		k := int(float64(n) * weights[i] / total)
		add(&g.accounts[i], k)
		given += k
	}
	for i := 0; given < n; i = (i + 1) % len(g.accounts) {
		if weights[i] > 0 {
			add(&g.accounts[i], 1)
			given++
		}
	}
}

func (g *generator) copyHierarchy(ctx context.Context, pool *pgxpool.Pool) error {
	nt := newStream("normalized_types", "id", "label_es", "registered_by_provider")
	cl := newStream("clients", "id", "name", "created_at")
	pr := newStream("projects", "id", "client_id", "name", "created_at")
	ac := newStream("cloud_accounts", "id", "provider", "external_id", "name", "project_id", "status", "last_sync_at", "next_sync_at", "enabled_regions")
	return g.copyStreams(ctx, pool, func(send func(*stream, ...any) error) error {
		for _, t := range provider.BuiltinNormalizedTypes {
			if err := send(nt, t.ID, t.LabelES, nil); err != nil {
				return err
			}
		}
		for c := range g.clients {
			if err := send(cl, int64(c+1), fmt.Sprintf("Cliente %04d", c+1), base.AddDate(-2, 0, c%700)); err != nil {
				return err
			}
		}
		for _, p := range g.projects {
			if err := send(pr, p.id, int64(p.clientIdx+1), p.name, base.AddDate(-1, 0, 0)); err != nil {
				return err
			}
		}
		for _, a := range g.accounts {
			var project any
			status, lastSync, nextSync := "pending", any(nil), any(nil)
			if a.projectID != 0 {
				project, status = a.projectID, "active"
				lastSync = base.Add(-time.Duration(a.id%50) * time.Minute)
				nextSync = base.Add(time.Duration(50-a.id%50) * time.Minute)
			}
			if err := send(ac, a.id, a.provider, a.externalID, "account-"+a.externalID, project, status, lastSync, nextSync, a.regions); err != nil {
				return err
			}
		}
		return nil
	}, nt, cl, pr, ac)
}

func pick(rng *rand.Rand, mix []share) string {
	r := rng.Float64()
	for _, s := range mix {
		if r < s.p {
			return s.kind
		}
		r -= s.p
	}
	return mix[len(mix)-1].kind
}

func (g *generator) copyResources(ctx context.Context, pool *pgxpool.Pool) error {
	res := newStream("resources", "id", "account_id", "provider", "provider_type", "normalized_type", "native_id",
		"arn_or_self_link", "name", "region", "state", "version_product", "version_raw", "version_ecosystem",
		"version_precision", "version_norm", "tags", "attributes", "content_hash", "first_seen_at",
		"created_at_provider", "deleted_at", "reconstructed", "last_changed_at")
	ips := newStream("resource_ips", "id", "resource_id", "ip", "kind", "valid_from", "valid_to", "active")
	fqdns := newStream("resource_fqdns", "id", "resource_id", "fqdn", "valid_from", "valid_to", "active")
	rng := g.rng(streamResources)

	return g.copyStreams(ctx, pool, func(send func(*stream, ...any) error) error {
		var resID, ipID, fqdnID int64
		for _, a := range g.accounts {
			for i := range a.active + a.deleted {
				deleted := i >= a.active
				mix := activeMix
				if deleted {
					mix = deletedMix
				}
				k := kinds[pick(rng, mix)]
				resID++
				r := g.resourceRow(rng, a, k, resID, deleted)
				if err := send(res, r.values()...); err != nil {
					return err
				}
				if !deleted && k.normalized == "vm" {
					g.activeVMs = append(g.activeVMs, resID)
				}
				for _, ip := range g.ipsFor(rng, k, deleted) {
					ipID++
					if err := send(ips, ipID, resID, ip.addr, ip.kind, r.firstSeen, r.deletedAt, !deleted); err != nil {
						return err
					}
				}
				if f := fqdnFor(k, r); f != "" {
					fqdnID++
					if err := send(fqdns, fqdnID, resID, f, r.firstSeen, r.deletedAt, !deleted); err != nil {
						return err
					}
				}
			}
		}
		return nil
	}, res, ips, fqdns)
}

type resourceRow struct {
	id, accountID                       int64
	provider, providerType, normalized  string
	nativeID, link, name, region, state string
	version                             *provider.Version
	versionNorm                         []int32
	tags, attributes                    map[string]any
	hash                                []byte
	firstSeen, createdAt, lastChanged   time.Time
	deletedAt                           *time.Time
	reconstructed                       bool
}

func (r resourceRow) values() []any {
	var vp, vr, ve, vprec, vnorm any
	if r.version != nil {
		vp, vr, ve, vprec, vnorm = r.version.Product, r.version.Raw, r.version.Ecosystem, r.version.Precision, r.versionNorm
	}
	var deleted any
	if r.deletedAt != nil {
		deleted = *r.deletedAt
	}
	return []any{r.id, r.accountID, r.provider, r.providerType, r.normalized, r.nativeID, r.link, r.name,
		r.region, r.state, vp, vr, ve, vprec, vnorm, r.tags, r.attributes, r.hash, r.firstSeen,
		r.createdAt, deleted, r.reconstructed, r.lastChanged}
}

func (g *generator) resourceRow(rng *rand.Rand, a account, k kind, id int64, deleted bool) resourceRow {
	pt := k.aws
	if a.provider == "gcp" {
		pt = k.gcp
	}
	region := a.regions[rng.IntN(len(a.regions))]
	if k.global {
		region = provider.Global
	}
	env, role := envs[rng.IntN(len(envs))], roles[rng.IntN(len(roles))]
	name := fmt.Sprintf("%s-%s-%d", env, role, rng.IntN(500))
	nativeID := fmt.Sprintf("%s-%010x", k.normalized[:2], uint64(id)*2654435761%(1<<40))
	link := fmt.Sprintf("%s:%s:%s:%s/%s", a.provider, region, a.externalID, pt, nativeID)

	r := resourceRow{
		id: id, accountID: a.id, provider: a.provider, providerType: pt, normalized: k.normalized,
		nativeID: nativeID, link: link, name: name, region: region,
		tags:       map[string]any{"env": env, "team": "team-" + strconv.Itoa(rng.IntN(40)), "cost-center": "cc-" + strconv.Itoa(1000+rng.IntN(200))},
		attributes: map[string]any{"size": []string{"small", "medium", "large", "xlarge"}[rng.IntN(4)]},
		hash:       make([]byte, 16),
	}
	binary.LittleEndian.PutUint64(r.hash, rng.Uint64())
	binary.LittleEndian.PutUint64(r.hash[8:], rng.Uint64())

	if deleted {
		d := base.Add(-time.Duration(rng.IntN(400*24)) * time.Hour)
		r.deletedAt = &d
		r.createdAt = d.Add(-time.Duration(1+rng.IntN(60*24)) * time.Hour)
		r.firstSeen, r.lastChanged = r.createdAt, d
		r.reconstructed = rng.IntN(10) < 3
		r.state = "deleted"
	} else {
		r.createdAt = base.Add(-time.Duration(30*24+rng.IntN(1000*24)) * time.Hour)
		r.firstSeen = r.createdAt.Add(time.Duration(rng.IntN(30*24)) * time.Hour)
		r.lastChanged = r.firstSeen.Add(time.Duration(rng.IntN(int(base.Sub(r.firstSeen).Hours())+1)) * time.Hour)
		r.state = []string{"running", "running", "running", "stopped", "available"}[rng.IntN(5)]
	}
	r.version, r.versionNorm = versionFor(rng, k)
	return r
}

func versionFor(rng *rand.Rand, k kind) (*provider.Version, []int32) {
	switch k.normalized {
	case "managed_db":
		if rng.IntN(2) == 0 {
			v := []int32{8, 0, int32(rng.IntN(42))}
			return &provider.Version{Product: "mysql", Raw: fmt.Sprintf("8.0.%d", v[2]), Ecosystem: "mysql", Precision: 3}, v
		}
		v := []int32{int32(13 + rng.IntN(5)), int32(rng.IntN(12))}
		return &provider.Version{Product: "postgresql", Raw: fmt.Sprintf("%d.%d", v[0], v[1]), Ecosystem: "postgresql", Precision: 2}, v
	case "k8s_cluster":
		v := []int32{1, int32(28 + rng.IntN(6))}
		return &provider.Version{Product: "kubernetes", Raw: fmt.Sprintf("1.%d", v[1]), Ecosystem: "k8s", Precision: 2}, v
	case "serverless_function":
		rt := []struct {
			product string
			v       []int32
		}{{"python", []int32{3, int32(9 + rng.IntN(5))}}, {"node", []int32{int32(18 + 2*rng.IntN(3))}}, {"java", []int32{int32([]int{11, 17, 21}[rng.IntN(3)])}}}[rng.IntN(3)]
		raw := rt.product + strconv.Itoa(int(rt.v[0]))
		if len(rt.v) > 1 {
			raw += "." + strconv.Itoa(int(rt.v[1]))
		}
		return &provider.Version{Product: rt.product, Raw: raw, Ecosystem: rt.product, Precision: len(rt.v)}, rt.v
	}
	return nil, nil
}

type ipRow struct {
	addr netip.Addr
	kind string
}

// refSharedPool private addresses are reused across clients: 5 % of private IPs come from it,
// so the same IP shows up in several clients.
const refSharedPool = 10_000

func (g *generator) ipsFor(rng *rand.Rand, k kind, deleted bool) []ipRow {
	var out []ipRow
	private := func() {
		if rng.IntN(100) < 5 {
			n := uint32(rng.IntN(min(1<<16, scaled(refSharedPool, g.opts.Scale))))
			out = append(out, ipRow{netip.AddrFrom4([4]byte{192, 168, byte(n >> 8), byte(n)}), "private"})
			return
		}
		out = append(out, ipRow{g.uniquePrivate(), "private"})
	}
	public := func() { out = append(out, ipRow{g.uniquePublic(), "public"}) }

	switch k.normalized {
	case "vm":
		if !deleted || rng.IntN(100) < 65 {
			private()
		}
		if rng.IntN(10) < 3 && !deleted {
			public()
		}
	case "load_balancer":
		public()
		if !deleted {
			public()
		}
	case "managed_db":
		private()
	case "k8s_cluster":
		public()
	}
	return out
}

// uniquePrivate walks 10.0.0.0/8 and then 172.16.0.0/12 without repeating.
func (g *generator) uniquePrivate() netip.Addr {
	n := g.nextPrivate
	g.nextPrivate++
	if n < 1<<24 {
		return netip.AddrFrom4([4]byte{10, byte(n >> 16), byte(n >> 8), byte(n)})
	}
	n -= 1 << 24
	return netip.AddrFrom4([4]byte{172, 16 | byte(n>>16&0x0f), byte(n >> 8), byte(n)})
}

// uniquePublic walks 100.64.0.0/10, which stands in for public space.
func (g *generator) uniquePublic() netip.Addr {
	n := g.nextPublic
	g.nextPublic++
	return netip.AddrFrom4([4]byte{100, 64 | byte(n>>16&0x3f), byte(n >> 8), byte(n)})
}

func fqdnFor(k kind, r resourceRow) string {
	switch k.normalized {
	case "load_balancer":
		return fmt.Sprintf("%s-%s.%s.lb.example.com", r.name, r.nativeID, r.region)
	case "managed_db":
		return fmt.Sprintf("%s.%s.%s.db.example.com", r.name, r.nativeID, r.region)
	case "cdn":
		return fmt.Sprintf("%s.cdn.example.net", r.nativeID)
	case "k8s_cluster":
		return fmt.Sprintf("%s.%s.k8s.example.com", r.nativeID, r.region)
	}
	return ""
}

type pkg struct {
	ecosystem, name, kind string
}

var popular = []pkg{
	{"deb", "openssl", "os_package"}, {"rpm", "openssl", "os_package"}, {"apk", "openssl", "os_package"},
	{"deb", "libc6", "os_package"}, {"deb", "nginx", "os_package"}, {"rpm", "glibc", "os_package"},
	{"php", "php", "runtime"}, {"python", "python", "runtime"}, {"node", "node", "runtime"},
	{"java", "openjdk", "runtime"}, {"go", "go", "runtime"},
	{"maven", "org.apache.logging.log4j:log4j-core", "library"}, {"composer", "symfony/http-kernel", "library"},
	{"npm", "lodash", "library"}, {"pypi", "requests", "library"}, {"golang", "golang.org/x/net", "library"},
}

var ecosystems = []pkg{
	{"deb", "", "os_package"}, {"rpm", "", "os_package"}, {"apk", "", "os_package"},
	{"npm", "", "library"}, {"pypi", "", "library"}, {"maven", "", "library"}, {"composer", "", "library"}, {"golang", "", "library"},
}

func (g *generator) packages() []pkg {
	n := max(len(popular)+len(ecosystems), scaled(RefPackages, g.opts.Scale))
	out := append([]pkg(nil), popular...)
	for i := 0; len(out) < n; i++ {
		e := ecosystems[i%len(ecosystems)]
		out = append(out, pkg{e.ecosystem, fmt.Sprintf("%s-pkg-%05d", e.ecosystem, i), e.kind})
	}
	return out
}

func (g *generator) copyCatalogs(ctx context.Context, pool *pgxpool.Pool) error {
	im := newStream("images", "id", "digest", "registry", "repository", "os_name", "os_version", "scan_status", "scanned_at")
	sp := newStream("software_packages", "id", "ecosystem", "name", "name_display")
	irng := g.rng(streamImages)
	return g.copyStreams(ctx, pool, func(send func(*stream, ...any) error) error {
		registries := []string{"123456789012.dkr.ecr.eu-west-1.amazonaws.com", "europe-docker.pkg.dev", "docker.io"}
		oses := []struct{ name, version string }{{"debian", "12"}, {"alpine", "3.20"}, {"ubuntu", "24.04"}, {"debian", "11"}}
		for i := range scaled(RefImages, g.opts.Scale) {
			d := make([]byte, 32)
			for j := 0; j < 32; j += 8 {
				binary.LittleEndian.PutUint64(d[j:], irng.Uint64())
			}
			o := oses[irng.IntN(len(oses))]
			if err := send(im, int64(i+1), "sha256:"+hex.EncodeToString(d), registries[irng.IntN(len(registries))],
				fmt.Sprintf("team-%d/app-%d", irng.IntN(40), irng.IntN(300)), o.name, o.version, "scanned", base); err != nil {
				return err
			}
		}
		for i, p := range g.packages() {
			if err := send(sp, int64(i+1), p.ecosystem, p.name, p.name); err != nil {
				return err
			}
		}
		return nil
	}, im, sp)
}

func (g *generator) copyInventories(ctx context.Context, pool *pgxpool.Pool) error {
	inv := newStream("inventories", "id", "host_resource_id", "image_id", "source", "collected_at")
	items := newStream("inventory_items", "inventory_id", "package_id", "kind", "version_raw", "version_norm", "location")
	rng := g.rng(streamInventories)
	pkgs := g.packages()
	zipf := rand.NewZipf(rng, 1.1, 8, uint64(len(pkgs)-1))

	hosts := min(scaled(RefHostInventories, g.opts.Scale), len(g.activeVMs))
	vms := append([]int64(nil), g.activeVMs...)
	rng.Shuffle(len(vms), func(i, j int) { vms[i], vms[j] = vms[j], vms[i] })
	images := scaled(RefImages, g.opts.Scale)

	return g.copyStreams(ctx, pool, func(send func(*stream, ...any) error) error {
		var id int64
		emit := func(host, image any, source string) error {
			id++
			if err := send(inv, id, host, image, source, base); err != nil {
				return err
			}
			for range 100 + rng.IntN(451) {
				pi := int(zipf.Uint64())
				p := pkgs[pi]
				v := []int32{int32(rng.IntN(4)), int32(rng.IntN(20)), int32(rng.IntN(30))}
				raw := fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2])
				var location any
				if p.kind == "library" {
					location = "/app/" + p.ecosystem + "/" + p.name
				} else if p.ecosystem == "deb" {
					raw += "-" + strconv.Itoa(1+rng.IntN(3))
				}
				if err := send(items, id, int64(pi+1), p.kind, raw, v, location); err != nil {
					return err
				}
			}
			return nil
		}
		for _, h := range vms[:hosts] {
			if err := emit(h, nil, "agent"); err != nil {
				return err
			}
		}
		for i := range images {
			if err := emit(nil, int64(i+1), "registry"); err != nil {
				return err
			}
		}
		return nil
	}, inv, items)
}
