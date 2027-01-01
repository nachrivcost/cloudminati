// Package scanner inventories container images from their registry with Syft.
// Each digest is scanned once.
package scanner

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
	"github.com/nachrivcost/cloudminati/internal/imagescan"
	"github.com/nachrivcost/cloudminati/internal/queue"
	"github.com/nachrivcost/cloudminati/internal/registries"
	"github.com/nachrivcost/cloudminati/internal/syftmap"
	"github.com/nachrivcost/cloudminati/internal/syftproc"
)

// Config holds the scan limits.
type Config struct {
	Concurrency  int
	MaxImageSize int64
	// TmpDirLimit bounds the temporary space of one scan; an image needs about three times
	// its compressed size (layers plus extracted files).
	TmpDirLimit int64
	// Memory bounds the process that reads one image; 0 sizes it from the container or the machine.
	Memory   int64
	Timeout  time.Duration
	Platform string
	// AllowedNetworks are internal networks where registries may be reached.
	AllowedNetworks []netip.Prefix
	// AllowHTTP lets the scanner use registries without TLS, credentials included.
	AllowHTTP bool
}

// DefaultConfig suits a small instance.
func DefaultConfig() Config {
	return Config{Concurrency: 1, MaxImageSize: 4 << 30, TmpDirLimit: 10 << 30, Timeout: 10 * time.Minute, Platform: "linux/amd64"}
}

// QueueScan is the River queue of image scans, sized by Config.Concurrency.
const QueueScan = "scan"

// Scan statuses (images.scan_status).
const (
	StatusPending      = "pending"
	StatusScanning     = "scanning"
	StatusScanned      = "scanned"
	StatusFailed       = "scan_failed"
	StatusInaccessible = "inaccessible"
)

// Ref is an image by digest.
type Ref struct {
	Registry, Repository, Digest string
}

func (r Ref) String() string { return r.Registry + "/" + r.Repository + "@" + r.Digest }

// ParseRef reads "repository@sha256:…" with or without registry ("php@sha256:…" is Docker Hub).
func ParseRef(s string) (Ref, error) {
	d, err := name.NewDigest(s)
	if err != nil {
		return Ref{}, fmt.Errorf("image reference %q: %w", s, err)
	}
	return Ref{Registry: d.RegistryStr(), Repository: d.RepositoryStr(), Digest: d.DigestStr()}, nil
}

// ScanArgs is the job that scans one image.
type ScanArgs struct {
	ImageID int64 `json:"image_id" river:"unique"`
}

// Kind implements river.JobArgs.
func (ScanArgs) Kind() string { return "scan_image" }

// InsertOpts implements river.JobArgsWithInsertOpts: own queue, below syncs, one per image.
func (ScanArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueScan, Priority: queue.PriorityLow, UniqueOpts: queue.UniqueWhileActive(), MaxAttempts: 5}
}

// Service requests and runs scans.
type Service struct {
	pool   *pgxpool.Pool
	jobs   *queue.Client
	cfg    Config
	log    *slog.Logger
	engine engine
	// resolve says how to pull from a registry; nil pulls anonymously.
	resolve func(ctx context.Context, host, repository string) (registries.Auth, error)
	now     func() time.Time
}

// New returns a service; jobs may be nil where scans are only run, not requested.
func New(pool *pgxpool.Pool, jobs *queue.Client, cfg Config, log *slog.Logger) *Service {
	e := syftEngine{transport: imagescan.Limited(imagescan.Unstalled(guardedTransport(cfg.AllowedNetworks))), maxUncompressed: cfg.TmpDirLimit, memory: cfg.Memory, allowHTTP: cfg.AllowHTTP}
	if e.memory == 0 {
		e.memory = syftproc.AutoMemory(cfg.Concurrency)
	}
	return &Service{pool: pool, jobs: jobs, cfg: cfg, log: log, engine: e, now: time.Now}
}

// SetResolver sets how registry access is resolved.
func (s *Service) SetResolver(r func(ctx context.Context, host, repository string) (registries.Auth, error)) {
	s.resolve = r
}

// SetJobs gives the queue to a service built before the River client, which needs its workers.
func (s *Service) SetJobs(jobs *queue.Client) { s.jobs = jobs }

// Request records an image seen with tag (may be empty) and queues its scan if it has none yet.
// Any number of resources can request the same digest: there is one row and one scan.
func (s *Service) Request(ctx context.Context, ref Ref, tag string) (int64, error) {
	if ref.Registry == "local" {
		return 0, errors.New(`registry "local" is reserved for images built on a host`)
	}
	id, _, err := s.request(ctx, nil, ref, tag, true)
	return id, err
}

// agentQueue is how many scans per concurrent scan one agent can have waiting. It is small so that
// agents take turns: a slow registry holds each scan for up to Timeout. QueueWaiting adds the rest as
// they end.
const agentQueue = 5

// The agents of one bucket share their turn: a machine that writes in it can pass for thousands.
const scanOwner = "coalesce('account ' || ag.account_id, 'agent ' || ag.id)"

// AgentBudget returns how many more scans a report of the agent may queue.
func (s *Service) AgentBudget(ctx context.Context, agentID int64) (int, error) {
	var waiting int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM agents me JOIN agents ag ON ag.id = me.id OR ag.account_id = me.account_id
		JOIN images i ON i.requested_by = ag.id
		WHERE me.id = $1 AND i.scan_queued_at IS NOT NULL AND i.scan_status IN ('pending', 'scanning')`, agentID).Scan(&waiting)
	return max(agentQueue*max(s.cfg.Concurrency, 1)-waiting, 0), err
}

// QueueWaiting queues the images that were only recorded, up to agentQueue per agent.
func (s *Service) QueueWaiting(ctx context.Context) (int, error) {
	rows, err := s.pool.Query(ctx, `WITH o AS (SELECT i.id, i.scan_status, i.scan_queued_at, ag.revoked_at IS NOT NULL AS revoked, `+scanOwner+` AS owner
			FROM images i LEFT JOIN agents ag ON ag.id = i.requested_by
			WHERE i.scan_status IN ('pending', 'scanning') AND i.agent_id IS NULL AND i.registry <> 'local'),
		w AS (SELECT owner, count(*) AS n FROM o WHERE owner IS NOT NULL AND scan_queued_at IS NOT NULL GROUP BY owner)
		SELECT id FROM (SELECT o.id, coalesce(w.n, 0) + row_number() OVER (PARTITION BY o.owner ORDER BY o.id) AS place
			FROM o LEFT JOIN w ON w.owner = o.owner
			WHERE o.scan_status = 'pending' AND o.scan_queued_at IS NULL AND NOT o.revoked) x
		WHERE place <= $1 ORDER BY place LIMIT 5000`, agentQueue*max(s.cfg.Concurrency, 1))
	if err != nil {
		return 0, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return 0, err
	}
	for i, id := range ids {
		if err := s.enqueue(ctx, id); err != nil {
			return i, err
		}
	}
	return len(ids), nil
}

func (s *Service) enqueue(ctx context.Context, id int64) error {
	if _, err := s.pool.Exec(ctx, "UPDATE images SET scan_queued_at = $2 WHERE id = $1", id, s.now()); err != nil {
		return err
	}
	_, err := queue.Insert(ctx, s.jobs, ScanArgs{ImageID: id}, nil)
	return err
}

// RequestFor is Request for an image in a report of the agent. Without queue, an image that waits
// for no scan yet is only recorded; QueueWaiting queues it. queued tells whether this call did.
func (s *Service) RequestFor(ctx context.Context, agentID int64, ref Ref, tag string, queue bool) (id int64, queued bool, err error) {
	if ref.Registry == "local" {
		return 0, false, errors.New(`registry "local" is reserved for images built on a host`)
	}
	return s.request(ctx, &agentID, ref, tag, queue)
}

func (s *Service) request(ctx context.Context, agentID *int64, ref Ref, tag string, scan bool) (id int64, queued bool, err error) {
	var status string
	var waiting bool
	err = s.pool.QueryRow(ctx, `INSERT INTO images (digest, registry, repository, last_seen_at, requested_by) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (digest) WHERE registry <> 'local' AND agent_id IS NULL DO UPDATE SET last_seen_at = EXCLUDED.last_seen_at,
			requested_by = CASE WHEN $5::bigint IS NULL THEN NULL ELSE coalesce(images.requested_by, $5) END
		RETURNING id, scan_status, scan_queued_at IS NOT NULL`,
		ref.Digest, ref.Registry, ref.Repository, s.now(), agentID).Scan(&id, &status, &waiting)
	if err != nil {
		return 0, false, err
	}
	if tag != "" {
		if _, err := s.pool.Exec(ctx, `INSERT INTO image_refs (image_id, reference, last_seen_at) VALUES ($1, $2, $3)
			ON CONFLICT (image_id, reference) DO UPDATE SET last_seen_at = EXCLUDED.last_seen_at`, id, tag, s.now()); err != nil {
			return 0, false, err
		}
	}
	if status != StatusPending || s.jobs == nil || (!waiting && !scan) {
		return id, false, nil
	}
	return id, !waiting, s.enqueue(ctx, id)
}

// errRetry marks a failure worth retrying later (rate limit, full disk).
type errRetry struct{ error }

// Scan inventories one image. last says it is the job's final attempt: transient errors are
// then recorded as scan_failed instead of retried.
func (s *Service) Scan(ctx context.Context, imageID int64, last bool) error {
	var ref Ref
	var status string
	if err := s.pool.QueryRow(ctx, "SELECT registry, repository, digest, scan_status FROM images WHERE id = $1", imageID).
		Scan(&ref.Registry, &ref.Repository, &ref.Digest, &status); errors.Is(err, pgx.ErrNoRows) {
		return nil // removed with the agent that asked for it
	} else if err != nil {
		return err
	}
	if status == StatusScanned || status == StatusInaccessible || status == StatusFailed {
		return nil // digests are immutable
	}
	if err := s.setStatus(ctx, imageID, StatusScanning, ""); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, s.cfg.Timeout)
	defer cancel()
	err := s.scan(ctx, imageID, ref)
	if err == nil {
		return nil
	}
	var retry errRetry
	if errors.As(err, &retry) && !last {
		s.log.WarnContext(ctx, "image scan will retry", "image", ref.String(), "err", err)
		return errors.Join(err, s.setStatus(context.WithoutCancel(ctx), imageID, StatusPending, scanReason(err)))
	}
	st, reason := StatusFailed, scanReason(err)
	if inaccessible(err) {
		st = StatusInaccessible
	}
	if errors.Is(err, context.DeadlineExceeded) {
		reason = fmt.Sprintf("the scan exceeded the %s limit", s.cfg.Timeout)
	}
	s.log.WarnContext(ctx, "image scan failed", "image", ref.String(), "status", st, "err", err)
	if err := s.setStatus(context.WithoutCancel(ctx), imageID, st, reason); err != nil {
		return err
	}
	return useAgentScans(context.WithoutCancel(ctx), s.pool, imageID)
}

// useAgentScans moves the workloads that run an image the instance cannot read to the scan their
// cluster agent made of the same digest.
func useAgentScans(ctx context.Context, db DB, imageID int64) error {
	_, err := db.Exec(ctx, `UPDATE workload_images wi SET image_id = ai.id
		FROM k8s_workloads w, agents a, images ai, images si
		WHERE wi.image_id = $1 AND si.id = $1 AND w.id = wi.workload_id AND a.resource_id = w.cluster_resource_id
			AND ai.agent_id = a.id AND ai.digest = si.digest AND ai.scan_status = 'scanned'
			AND si.scan_status IN ('inaccessible', 'scan_failed')`, imageID)
	return err
}

// resolveTimeout bounds the manifest and the configuration, a few KB: a registry that never answers
// must not hold a scan slot for the whole Timeout.
const resolveTimeout = time.Minute

// errInaccessible is a registry the instance cannot read, with the reason shown to users.
type errInaccessible struct{ reason string }

func (e errInaccessible) Error() string { return e.reason }

func (s *Service) scan(ctx context.Context, imageID int64, ref Ref) error {
	auth := registries.Auth{Source: "anonymous"}
	if s.resolve != nil {
		a, err := s.resolve(ctx, ref.Registry, ref.Repository)
		if errors.Is(err, registries.ErrNotLinked) {
			return errInaccessible{err.Error()}
		}
		if err != nil {
			return errInaccessible{"no registry credentials: " + err.Error()}
		}
		auth = a
	}
	rctx, cancel := context.WithTimeout(ctx, resolveTimeout)
	img, err := s.engine.Resolve(rctx, ref, s.cfg.Platform, auth)
	cancel()
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return errRetry{fmt.Errorf("the registry did not answer in %s", resolveTimeout)}
	}
	if err != nil {
		return denied(classify(err), ref, auth)
	}
	size := img.Size
	if s.cfg.MaxImageSize > 0 && size > s.cfg.MaxImageSize {
		return fmt.Errorf("the image is %s compressed, over the %s limit", gib(size), gib(s.cfg.MaxImageSize))
	}
	if need := 3 * size; s.cfg.TmpDirLimit > 0 && need > s.cfg.TmpDirLimit {
		return fmt.Errorf("the scan would need about %s of temporary space, over the %s limit", gib(need), gib(s.cfg.TmpDirLimit))
	}
	c, err := s.engine.Catalog(ctx, img.Ref, img.Platform, auth)
	if errors.Is(err, imagescan.ErrStalled) && ctx.Err() == nil {
		return errRetry{err}
	}
	if err != nil {
		return denied(classify(err), ref, auth)
	}
	if c.Dropped > 0 {
		s.log.WarnContext(ctx, "packages over the limits of an inventory were left out", "image", ref.String(), "count", c.Dropped)
	}
	return s.store(ctx, imageID, c)
}

// scanReason is the reason users see: a registry's answer keeps only its status code, since its
// body could come from an internal service; the full error goes to the log.
func scanReason(err error) string {
	var ia errInaccessible
	if errors.As(err, &ia) {
		return ia.Error()
	}
	var te *transport.Error
	if errors.As(err, &te) {
		return fmt.Sprintf("the registry answered HTTP %d", te.StatusCode)
	}
	r := []rune(err.Error())
	if len(r) > 300 {
		return string(r[:300]) + "…"
	}
	return string(r)
}

func gib(n int64) string { return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30)) }

// classify turns registry answers into retries (429, 5xx) or permanent errors.
func classify(err error) error {
	var te *transport.Error
	if errors.As(err, &te) && (te.StatusCode == http.StatusTooManyRequests || te.StatusCode >= 500) {
		return errRetry{err}
	}
	return err
}

// denied explains a refused pull by where the access came from.
func denied(err error, ref Ref, auth registries.Auth) error {
	var ia ErrInternalAddress
	if errors.As(err, &ia) {
		return errInaccessible{ia.Error()}
	}
	if !inaccessible(err) {
		return err
	}
	switch auth.Source {
	case "account":
		return errInaccessible{"the account role cannot read the image: " + scanReason(err)}
	case "credentials":
		return errInaccessible{"the credentials configured for " + registries.NormalizeHost(ref.Registry) + " do not give access to the image"}
	}
	return errInaccessible{"third-party private registry without credentials (" + registries.NormalizeHost(ref.Registry) + ")"}
}

func inaccessible(err error) bool {
	var ia errInaccessible
	if errors.As(err, &ia) {
		return true
	}
	var te *transport.Error
	if errors.As(err, &te) {
		switch te.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
			return true
		}
	}
	s := err.Error()
	return strings.Contains(s, "UNAUTHORIZED") || strings.Contains(s, "DENIED") || strings.Contains(s, "MANIFEST_UNKNOWN")
}

func (s *Service) setStatus(ctx context.Context, id int64, status, reason string) error {
	var r *string
	if reason != "" {
		r = &reason
	}
	if _, err := s.pool.Exec(ctx, "UPDATE images SET scan_status = $2, scan_reason = $3 WHERE id = $1", id, status, r); err != nil {
		return err
	}
	return refreshImage(ctx, s.pool, id)
}

// store replaces the inventory of the image in one transaction.
func (s *Service) store(ctx context.Context, imageID int64, c catalog) error {
	var found []agentapi.Package
	items := make([]Item, 0, len(c.Packages))
	for _, p := range c.Packages {
		if it, ok := toItem(p); ok {
			items = append(items, it)
			found = append(found, agentapi.Package{Name: it.Name, Version: it.Version, Kind: it.Kind, Location: it.Location})
		}
	}
	// Runtimes known only by their OS package.
	for _, m := range syftmap.WithRuntimes(found)[len(found):] {
		if it, ok := Normalize(Item{Ecosystem: m.Ecosystem, Name: m.Name, Display: m.Name, Kind: m.Kind, Version: m.Version, Location: m.Location}); ok {
			items = append(items, it)
		}
	}
	return RetryTx(ctx, s.pool, func(tx pgx.Tx) error {
		return storeItems(ctx, tx, imageID, "registry", items, c.OSName, c.OSVersion, Version(), s.now())
	})
}

// RetryTx runs fn in a transaction, again when it lost a race with another one: a deadlock, a row
// that was there and no longer is, or the other way round. A scan is not repeated, so it must not
// fail for that.
func RetryTx(ctx context.Context, pool *pgxpool.Pool, fn func(pgx.Tx) error) error {
	for try := 1; ; try++ {
		err := pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{}, fn)
		var pg *pgconn.PgError
		if try == 4 || !errors.As(err, &pg) || !slices.Contains([]string{"40P01", "40001", "23503", "23505"}, pg.Code) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(try) * 200 * time.Millisecond):
		}
	}
}

// StoreLocalImage records an image built on a host, scanned there by an agent in privileged mode:
// its id is the image id, the registry "local". The row belongs to the agent, because
// nothing proves the id to anyone else. It returns the image id.
func (s *Service) StoreLocalImage(ctx context.Context, agentID int64, localID, repository string, items []Item) (int64, error) {
	var id int64
	err := RetryTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO images (digest, registry, repository, agent_id) VALUES ($1, 'local', $2, $3)
			ON CONFLICT (agent_id, digest) WHERE agent_id IS NOT NULL DO UPDATE SET repository = EXCLUDED.repository RETURNING id`, localID, repository, agentID).Scan(&id); err != nil {
			return err
		}
		return storeItems(ctx, tx, id, "agent", items, "", "", Version(), s.now())
	})
	return id, err
}

// StoreAgentImage records an image that a cluster agent scanned with the pod's pull secret.
// The row belongs to the agent, so a report never changes what other clusters see of the
// digest; a digest is immutable, so it is written once. It returns the image id.
func (s *Service) StoreAgentImage(ctx context.Context, agentID int64, ref Ref, items []Item, osName, osVersion, agentVersion string) (int64, error) {
	if ref.Registry == "local" {
		return 0, errors.New(`registry "local" is reserved for images built on a host`)
	}
	var id int64
	err := RetryTx(ctx, s.pool, func(tx pgx.Tx) error {
		var status string
		if err := tx.QueryRow(ctx, `INSERT INTO images (digest, registry, repository, agent_id) VALUES ($1, $2, $3, $4)
			ON CONFLICT (agent_id, digest) WHERE agent_id IS NOT NULL DO UPDATE SET digest = EXCLUDED.digest RETURNING id, scan_status`,
			ref.Digest, ref.Registry, ref.Repository, agentID).Scan(&id, &status); err != nil {
			return err
		}
		if status == StatusScanned {
			return nil
		}
		return storeItems(ctx, tx, id, "cluster_agent", items, osName, osVersion, "agent "+agentVersion, s.now())
	})
	return id, err
}

// storeItems replaces the inventory of an image and marks it scanned.
func storeItems(ctx context.Context, tx pgx.Tx, imageID int64, source string, items []Item, osName, osVersion, scannerVersion string, now time.Time) error {
	items = LimitPerPackage(items)
	var inv int64
	if err := tx.QueryRow(ctx, `INSERT INTO inventories (image_id, source, collected_at) VALUES ($1, $2, $3)
		ON CONFLICT (image_id) WHERE image_id IS NOT NULL DO UPDATE SET source = EXCLUDED.source, collected_at = EXCLUDED.collected_at RETURNING id`,
		imageID, source, now).Scan(&inv); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM inventory_items WHERE inventory_id = $1", inv); err != nil {
		return err
	}
	ids, err := PackageIDs(ctx, tx, items)
	if err != nil {
		return err
	}
	rows := make([][]any, len(items))
	for i, it := range items {
		var norm []int32
		for _, n := range it.Norm {
			norm = append(norm, int32(n)) //nolint:gosec // version components are small
		}
		var loc *string
		if it.Location != "" {
			loc = &it.Location
		}
		rows[i] = []any{inv, ids[Key(it)], it.Kind, it.Version, norm, loc}
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"inventory_items"},
		[]string{"inventory_id", "package_id", "kind", "version_raw", "version_norm", "location"}, pgx.CopyFromRows(rows)); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE images SET scan_status = 'scanned', scan_reason = NULL, scanned_at = $2, scanner_version = $3,
		os_name = NULLIF($4, ''), os_version = NULLIF($5, '') WHERE id = $1`, imageID, now, scannerVersion, osName, osVersion)
	if err != nil {
		return err
	}
	return refreshImage(ctx, tx, imageID)
}

// Key identifies the package of an item in the map PackageIDs returns.
func Key(it Item) string { return it.Ecosystem + "\x00" + it.Name }

// PackageIDs inserts the missing package names and returns the id of each one, by Key.
func PackageIDs(ctx context.Context, tx pgx.Tx, items []Item) (map[string]int64, error) {
	byKey := map[string]Item{}
	for _, it := range items {
		if k := Key(it); byKey[k].Name == "" {
			byKey[k] = it
		}
	}
	// In one order, so that two inventories with the same new names never deadlock.
	var ecos, names, displays []string
	for _, k := range slices.Sorted(maps.Keys(byKey)) {
		it := byKey[k]
		ecos, names, displays = append(ecos, it.Ecosystem), append(names, it.Name), append(displays, it.Display)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO software_packages (ecosystem, name, name_display)
		SELECT * FROM unnest($1::text[], $2::text[], $3::text[]) ON CONFLICT (ecosystem, name) DO NOTHING`, ecos, names, displays); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT p.id, p.ecosystem, p.name FROM software_packages p
		JOIN unnest($1::text[], $2::text[]) AS w(e, n) ON p.ecosystem = w.e AND p.name = w.n`, ecos, names)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make(map[string]int64, len(ecos))
	for rows.Next() {
		var id int64
		var e, n string
		if err := rows.Scan(&id, &e, &n); err != nil {
			return nil, err
		}
		ids[e+"\x00"+n] = id
	}
	return ids, rows.Err()
}
