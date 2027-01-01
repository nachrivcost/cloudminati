// Package retention deletes old deleted resources and change events.
package retention

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nachrivcost/cloudminati/internal/store"
)

const (
	policyKey  = "retention"
	lastRunKey = "retention_last_run"
	// lockKey serializes runs across workers (pg_try_advisory_lock).
	lockKey = 0x636d5f726574 // "cm_ret"
	// Batches keep each DELETE short so searches never wait on it.
	resourceBatch = 1000
	eventBatch    = 10000
	// packageWindow is how many package ids one DELETE looks at.
	packageWindow = 20000
	// lockTimeout bounds the wait for the ACCESS EXCLUSIVE lock that dropping a partition takes
	// on change_events; a busy partition is retried on the next run.
	lockTimeout = "2s"
)

// MaxDays is the longest retention an administrator can set.
const MaxDays = 3650

// DefaultPolicy applies until an administrator sets one.
var DefaultPolicy = Policy{DeletedResourceDays: 90, ChangeEventDays: 365}

// Policy is how many days deleted resources and change events are kept; 0 keeps them forever.
type Policy struct {
	DeletedResourceDays int `json:"deleted_resource_days"`
	ChangeEventDays     int `json:"change_event_days"`
}

// ErrInvalid rejects a policy outside 0..MaxDays.
var ErrInvalid = errors.New("invalid retention policy")

// Validate checks the day counts.
func (p Policy) Validate() error {
	for _, d := range []int{p.DeletedResourceDays, p.ChangeEventDays} {
		if d < 0 || d > MaxDays {
			return fmt.Errorf("%w: days must be between 0 and %d", ErrInvalid, MaxDays)
		}
	}
	return nil
}

// Result is the outcome of one run.
type Result struct {
	At                time.Time `json:"at"`
	Manual            bool      `json:"manual"`
	Policy            Policy    `json:"policy"`
	DeletedResources  int64     `json:"deleted_resources"`
	ChangeEvents      int64     `json:"change_events"`
	DroppedPartitions []string  `json:"dropped_partitions"`
	// Certificates are fingerprints left without any location.
	Certificates int64 `json:"certificates"`
	// Images are those nobody runs or reports any more; Packages, the names in no inventory.
	Images         int64    `json:"images"`
	Packages       int64    `json:"packages"`
	BusyPartitions []string `json:"busy_partitions"`
	Skipped        bool     `json:"skipped,omitempty"`
}

// Service applies the retention policy.
type Service struct {
	pool *pgxpool.Pool
	log  *slog.Logger
	now  func() time.Time
}

// New returns the service.
func New(pool *pgxpool.Pool, log *slog.Logger) *Service {
	return &Service{pool: pool, log: log, now: time.Now}
}

// Policy returns the stored policy, or the default.
func (s *Service) Policy(ctx context.Context) (Policy, error) {
	p := DefaultPolicy
	b, err := store.New(s.pool).GetSetting(ctx, policyKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	return p, json.Unmarshal(b, &p)
}

// SetPolicy stores the policy that the daily run applies.
func (s *Service) SetPolicy(ctx context.Context, p Policy) error {
	if err := p.Validate(); err != nil {
		return err
	}
	b, _ := json.Marshal(p)
	return store.New(s.pool).PutSetting(ctx, store.PutSettingParams{Key: policyKey, Value: b})
}

// LastRun returns the last stored result, nil before the first run.
func (s *Service) LastRun(ctx context.Context) (*Result, error) {
	b, err := store.New(s.pool).GetSetting(ctx, lastRunKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r Result
	return &r, json.Unmarshal(b, &r)
}

// Run applies the stored policy (daily job).
func (s *Service) Run(ctx context.Context) (Result, error) {
	p, err := s.Policy(ctx)
	if err != nil {
		return Result{}, err
	}
	return s.Clean(ctx, p, false)
}

// Clean deletes what p no longer keeps. Only one run works at a time; others return Skipped.
func (s *Service) Clean(ctx context.Context, p Policy, manual bool) (Result, error) {
	if err := p.Validate(); err != nil {
		return Result{}, err
	}
	res := Result{At: s.now().UTC(), Manual: manual, Policy: p, DroppedPartitions: []string{}, BusyPartitions: []string{}}
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return res, err
	}
	defer conn.Release()
	var locked bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", lockKey).Scan(&locked); err != nil {
		return res, err
	}
	if !locked {
		res.Skipped = true
		return res, nil
	}
	defer func() { _, _ = conn.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", lockKey) }()

	q := store.New(conn)
	if d := p.DeletedResourceDays; d > 0 {
		before := res.At.AddDate(0, 0, -d)
		for {
			n, err := q.DeleteExpiredResources(ctx, store.DeleteExpiredResourcesParams{Before: before, Lim: resourceBatch})
			if err != nil {
				return res, err
			}
			res.DeletedResources += n
			if n < resourceBatch {
				break
			}
		}
	}
	if d := p.ChangeEventDays; d > 0 {
		before := res.At.AddDate(0, 0, -d)
		if err := s.dropPartitions(ctx, conn, before, &res); err != nil {
			return res, err
		}
		for {
			n, err := q.DeleteExpiredChangeEvents(ctx, store.DeleteExpiredChangeEventsParams{Before: before, Lim: eventBatch})
			if err != nil {
				return res, err
			}
			res.ChangeEvents += n
			if n < eventBatch {
				break
			}
		}
	}
	// A grace day keeps a certificate that a sync or an agent is about to locate again.
	for {
		n, err := q.DeleteOrphanCertificates(ctx, store.DeleteOrphanCertificatesParams{Before: res.At.AddDate(0, 0, -1), Lim: resourceBatch})
		if err != nil {
			return res, err
		}
		res.Certificates += n
		if n < resourceBatch {
			break
		}
	}
	if err := s.cleanInventory(ctx, conn, &res); err != nil {
		return res, err
	}
	b, _ := json.Marshal(res)
	if err := q.PutSetting(ctx, store.PutSettingParams{Key: lastRunKey, Value: b}); err != nil {
		return res, err
	}
	s.log.InfoContext(ctx, "retention", "manual", manual, "deleted_resources", res.DeletedResources,
		"change_events", res.ChangeEvents, "certificates", res.Certificates, "images", res.Images, "packages", res.Packages, "dropped_partitions", res.DroppedPartitions, "busy_partitions", res.BusyPartitions)
	return res, nil
}

// cleanInventory removes the images without a use that no sync or report has named for a week, and
// the package names left in no inventory: agents can add both without end.
func (s *Service) cleanInventory(ctx context.Context, conn *pgxpool.Conn, res *Result) error {
	for {
		tag, err := conn.Exec(ctx, `DELETE FROM images WHERE id IN (SELECT i.id FROM images i WHERE i.agent_id IS NULL AND i.last_seen_at < $1
			AND NOT EXISTS (SELECT 1 FROM docker_containers d WHERE d.image_id = i.id)
			AND NOT EXISTS (SELECT 1 FROM workload_images w WHERE w.image_id = i.id)
			AND NOT EXISTS (SELECT 1 FROM resource_images r WHERE r.image_id = i.id) LIMIT $2)`, res.At.AddDate(0, 0, -7), resourceBatch)
		if err != nil {
			return err
		}
		res.Images += tag.RowsAffected()
		if tag.RowsAffected() < resourceBatch {
			break
		}
	}
	var last int64
	if err := conn.QueryRow(ctx, "SELECT coalesce(max(id), 0) FROM software_packages").Scan(&last); err != nil {
		return err
	}
	for from := int64(0); from < last; from += packageWindow {
		tag, err := conn.Exec(ctx, `DELETE FROM software_packages p WHERE p.id > $1 AND p.id <= $2
			AND NOT EXISTS (SELECT 1 FROM inventory_items i WHERE i.package_id = p.id)`, from, from+packageWindow)
		if isConflict(err) {
			continue // an inventory has just taken one of them: the next run looks again
		}
		if err != nil {
			return err
		}
		res.Packages += tag.RowsAffected()
	}
	return nil
}

func isConflict(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && (pg.Code == "23503" || pg.Code == "40P01")
}

// monthly matches the partitions of db.EnsureChangeEventPartitions.
var monthly = regexp.MustCompile(`^change_events_(\d{4})(\d{2})$`)

// dropPartitions drops the monthly partitions that end before before.
func (s *Service) dropPartitions(ctx context.Context, conn *pgxpool.Conn, before time.Time, res *Result) error {
	rows, err := conn.Query(ctx, `SELECT c.relname::text FROM pg_inherits i JOIN pg_class c ON c.oid = i.inhrelid
		WHERE i.inhparent = 'change_events'::regclass ORDER BY 1`)
	if err != nil {
		return err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, name := range names {
		end, ok := partitionEnd(name)
		if !ok || end.After(before) {
			continue
		}
		dropped, err := dropPartition(ctx, conn, name)
		if err != nil {
			return err
		}
		if dropped {
			res.DroppedPartitions = append(res.DroppedPartitions, name)
		} else {
			res.BusyPartitions = append(res.BusyPartitions, name)
		}
	}
	return nil
}

// partitionEnd is the exclusive upper bound of a monthly partition.
func partitionEnd(name string) (time.Time, bool) {
	m := monthly.FindStringSubmatch(name)
	if m == nil {
		return time.Time{}, false
	}
	t, err := time.Parse("200601", m[1]+m[2])
	if err != nil {
		return time.Time{}, false
	}
	return t.AddDate(0, 1, 0), true
}

// dropPartition reports false when the lock was not granted within lockTimeout.
func dropPartition(ctx context.Context, conn *pgxpool.Conn, name string) (bool, error) {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '"+lockTimeout+"'"); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, "DROP TABLE "+pgx.Identifier{name}.Sanitize()); err != nil {
		if isLockTimeout(err) {
			return false, nil
		}
		return false, err
	}
	return true, tx.Commit(ctx)
}

func isLockTimeout(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "55P03" // lock_not_available
}

// ErrNotFound means a manual deletion named no resource.
var ErrNotFound = errors.New("resource not found")

// ErrNotDeleted means a manual deletion named a resource that still exists in the cloud.
var ErrNotDeleted = errors.New("only deleted resources can be removed")

// DeleteResource removes a deleted resource with its history.
func (s *Service) DeleteResource(ctx context.Context, id int64) error {
	n, err := store.New(s.pool).DeleteDeletedResource(ctx, id)
	if err != nil {
		return err
	}
	if n == 0 {
		var exists bool
		if err := s.pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM resources WHERE id = $1)", id).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ErrNotFound
		}
		return ErrNotDeleted
	}
	s.log.InfoContext(ctx, "resource removed by an administrator", "resource_id", id)
	return nil
}
