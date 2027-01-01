package scanner

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"
)

// DB is a pool or a transaction.
type DB interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// statusSQL sets the inventory status of resources that run images to the worst state among
// them; %s selects the resources.
const statusSQL = `INSERT INTO resource_inventory_status (resource_id, status, reason, updated_at)
SELECT ri.resource_id,
       CASE WHEN bool_or(i.scan_status = 'scan_failed') THEN 'scan_failed'
            WHEN bool_or(i.scan_status = 'inaccessible') THEN 'registry_inaccessible'
            WHEN bool_or(i.scan_status IN ('pending', 'scanning')) THEN 'pending_scan'
            ELSE 'ok' END,
       string_agg(DISTINCT i.scan_reason, '; ') FILTER (WHERE i.scan_status IN ('scan_failed', 'inaccessible')),
       now()
FROM resource_images ri JOIN images i ON i.id = ri.image_id
WHERE ri.resource_id IN (%s)
GROUP BY ri.resource_id
ON CONFLICT (resource_id) DO UPDATE SET status = EXCLUDED.status, reason = EXCLUDED.reason, updated_at = EXCLUDED.updated_at
WHERE (resource_inventory_status.status, resource_inventory_status.reason) IS DISTINCT FROM (EXCLUDED.status, EXCLUDED.reason)`

var (
	statusByResources = fmt.Sprintf(statusSQL, "SELECT unnest($1::bigint[])")
	statusByImage     = fmt.Sprintf(statusSQL, "SELECT resource_id FROM resource_images WHERE image_id = $1")
)

// RefreshStatus recomputes the inventory status of resources from the scans of their images.
func RefreshStatus(ctx context.Context, db DB, resourceIDs []int64) error {
	_, err := db.Exec(ctx, statusByResources, resourceIDs)
	return err
}

func refreshImage(ctx context.Context, db DB, imageID int64) error {
	_, err := db.Exec(ctx, statusByImage, imageID)
	return err
}
