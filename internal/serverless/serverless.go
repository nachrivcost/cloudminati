// Package serverless keeps the internal inventory of serverless resources: the images they run,
// scanned by digest, or only their runtime.
package serverless

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/hierarchy"
	"github.com/nachrivcost/cloudminati/internal/scanner"
	"github.com/nachrivcost/cloudminati/internal/store"
)

// Inventory statuses set here (resource_inventory_status); image-based ones come from the scanner.
const (
	StatusRuntimeOnly  = "runtime_only"
	StatusNotSupported = "not_supported"
)

// Requester records an image and queues its scan (scanner.Service.Request).
type Requester interface {
	Request(ctx context.Context, ref scanner.Ref, tag string) (int64, error)
}

// Service links the serverless resources of an account to their inventory.
type Service struct {
	pool     *pgxpool.Pool
	registry *provider.Registry
	scans    Requester
	now      func() time.Time
}

// New returns a Service.
func New(pool *pgxpool.Pool, registry *provider.Registry, scans Requester) *Service {
	return &Service{pool: pool, registry: registry, scans: scans, now: time.Now}
}

// Result counts the resources of a run by outcome.
type Result struct {
	Images, RuntimeOnly, NotSupported int
}

type link struct {
	container string
	imageID   int64
}

type entry struct {
	id      int64
	links   []link
	runtime *provider.Version
	reason  string
}

// Run links every active serverless resource of the account. Deleted ones lose their links, so
// that an image is only shown where it runs now.
func (s *Service) Run(ctx context.Context, accountID int64) (Result, error) {
	acc, err := store.New(s.pool).GetAccount(ctx, accountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Result{}, nil
	}
	if err != nil {
		return Result{}, err
	}
	if acc.Status != hierarchy.StatusActive {
		return Result{}, nil // disabled accounts download nothing
	}
	p, _ := s.registry.Provider(acc.Provider)
	w, ok := p.(provider.Workloads)
	if !ok {
		return Result{}, nil
	}
	types := w.WorkloadTypes()
	entries, err := s.describe(ctx, w, accountID, types)
	if err != nil {
		return Result{}, err
	}
	var res Result
	var imageResources []int64
	for _, e := range entries {
		switch {
		case len(e.links) > 0:
			res.Images++
			imageResources = append(imageResources, e.id)
		case e.runtime != nil:
			res.RuntimeOnly++
		default:
			res.NotSupported++
		}
	}
	if err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		return s.store(ctx, tx, accountID, types, entries)
	}); err != nil {
		return Result{}, err
	}
	// After the commit, so that a scan finishing meanwhile sees the links (READ COMMITTED).
	return res, scanner.RefreshStatus(ctx, s.pool, imageResources)
}

func (s *Service) describe(ctx context.Context, w provider.Workloads, accountID int64, types []string) ([]entry, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, provider_type, attributes, version_product, version_raw, version_ecosystem,
		version_precision, version_norm FROM resources WHERE account_id = $1 AND deleted_at IS NULL AND provider_type = ANY($2)`,
		accountID, types)
	if err != nil {
		return nil, err
	}
	type row struct {
		id    int64
		typ   string
		attrs []byte
		ver   *provider.Version
	}
	var list []row
	for rows.Next() {
		var r row
		var product, raw, eco *string
		var precision *int32
		var norm []int32
		if err := rows.Scan(&r.id, &r.typ, &r.attrs, &product, &raw, &eco, &precision, &norm); err != nil {
			rows.Close()
			return nil, err
		}
		if raw != nil {
			r.ver = &provider.Version{Raw: *raw}
			if product != nil {
				r.ver.Product = *product
			}
			if eco != nil {
				r.ver.Ecosystem = *eco
			}
			if precision != nil {
				r.ver.Precision = int(*precision)
			}
			for _, n := range norm {
				r.ver.Norm = append(r.ver.Norm, int(n))
			}
		}
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]entry, 0, len(list))
	for _, r := range list {
		var attrs map[string]any
		if err := json.Unmarshal(r.attrs, &attrs); err != nil {
			return nil, err
		}
		wl := w.Workload(provider.Resource{ProviderType: r.typ, Attributes: attrs, Version: r.ver})
		e := entry{id: r.id, runtime: wl.Runtime, reason: wl.Reason}
		for _, im := range wl.Images {
			ref, err := scanner.ParseRef(im.Ref)
			if err != nil {
				continue
			}
			id, err := s.scans.Request(ctx, ref, im.Tag)
			if err != nil {
				return nil, err
			}
			e.links = append(e.links, link{container: im.Container, imageID: id})
		}
		if len(e.links) == 0 && len(wl.Images) > 0 && e.reason == "" {
			e.reason = "invalid image reference: " + wl.Images[0].Ref
		}
		out = append(out, e)
	}
	return out, nil
}

// store replaces the links, runtime inventories and statuses of the account's serverless
// resources in one transaction.
func (s *Service) store(ctx context.Context, tx pgx.Tx, accountID int64, types []string, entries []entry) error {
	const ofAccount = `SELECT id FROM resources WHERE account_id = $1 AND provider_type = ANY($2)`
	for _, q := range []string{
		`DELETE FROM resource_images WHERE resource_id IN (` + ofAccount + `)`,
		`DELETE FROM inventories WHERE source = 'runtime' AND host_resource_id IN (` + ofAccount + `)`,
		`DELETE FROM resource_inventory_status WHERE resource_id IN (` + ofAccount + ` AND deleted_at IS NOT NULL)`,
	} {
		if _, err := tx.Exec(ctx, q, accountID, types); err != nil {
			return err
		}
	}
	now := s.now()
	for _, e := range entries {
		for _, l := range e.links {
			if _, err := tx.Exec(ctx, `INSERT INTO resource_images (resource_id, container_name, image_id) VALUES ($1, $2, $3)`,
				e.id, l.container, l.imageID); err != nil {
				return err
			}
		}
		if len(e.links) > 0 {
			continue
		}
		status := StatusNotSupported
		if e.runtime != nil {
			status = StatusRuntimeOnly
			if err := storeRuntime(ctx, tx, e.id, e.runtime, now); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO resource_inventory_status (resource_id, status, reason, updated_at) VALUES ($1, $2, $3, $4)
			ON CONFLICT (resource_id) DO UPDATE SET status = EXCLUDED.status, reason = EXCLUDED.reason, updated_at = EXCLUDED.updated_at
			WHERE (resource_inventory_status.status, resource_inventory_status.reason) IS DISTINCT FROM (EXCLUDED.status, EXCLUDED.reason)`,
			e.id, status, e.reason, now); err != nil {
			return err
		}
	}
	return nil
}

// storeRuntime writes the one-item inventory of a runtime-only resource, so that software
// searches find it.
func storeRuntime(ctx context.Context, tx pgx.Tx, resourceID int64, v *provider.Version, now time.Time) error {
	var inv, pkg int64
	if err := tx.QueryRow(ctx, `INSERT INTO inventories (host_resource_id, source, collected_at) VALUES ($1, 'runtime', $2) RETURNING id`,
		resourceID, now).Scan(&inv); err != nil {
		return err
	}
	if err := tx.QueryRow(ctx, `INSERT INTO software_packages (ecosystem, name, name_display) VALUES ($1, $1, $1)
		ON CONFLICT (ecosystem, name) DO UPDATE SET name = EXCLUDED.name RETURNING id`, v.Product).Scan(&pkg); err != nil {
		return err
	}
	norm := make([]int32, 0, len(v.Norm))
	parts := make([]string, 0, len(v.Norm))
	for _, n := range v.Norm {
		norm = append(norm, int32(n)) //nolint:gosec // version components are small
		parts = append(parts, strconv.Itoa(n))
	}
	// The version as scanned runtimes have it ("3.12"); the runtime id goes in location.
	_, err := tx.Exec(ctx, `INSERT INTO inventory_items (inventory_id, package_id, kind, version_raw, version_norm, location)
		VALUES ($1, $2, 'runtime', $3, $4, $5)`, inv, pkg, strings.Join(parts, "."), norm, v.Raw)
	return err
}
