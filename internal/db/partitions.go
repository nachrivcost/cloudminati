package db

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// EnsureChangeEventPartitions creates the monthly partitions of change_events from the current
// month to monthsAhead months later. Rows outside them land in the default partition.
func EnsureChangeEventPartitions(ctx context.Context, pool *pgxpool.Pool, now time.Time, monthsAhead int) error {
	start := time.Date(now.UTC().Year(), now.UTC().Month(), 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i <= monthsAhead; i++ {
		from := start.AddDate(0, i, 0)
		to := from.AddDate(0, 1, 0)
		name := fmt.Sprintf("change_events_%04d%02d", from.Year(), from.Month())
		sql := fmt.Sprintf("CREATE TABLE IF NOT EXISTS %s PARTITION OF change_events FOR VALUES FROM ('%s') TO ('%s')",
			name, from.Format(time.RFC3339), to.Format(time.RFC3339))
		if _, err := pool.Exec(ctx, sql); err != nil {
			return fmt.Errorf("create partition %s: %w", name, err)
		}
	}
	return nil
}
