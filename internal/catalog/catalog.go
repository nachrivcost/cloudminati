// Package catalog keeps the normalized type catalog in the database in step with the providers.
package catalog

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/store"
)

// Sync writes every normalized type of the registry. Types no longer declared are kept, because
// stored resources may still reference them.
func Sync(ctx context.Context, pool *pgxpool.Pool, r *provider.Registry) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		for _, nt := range r.NormalizedTypes() {
			var by *string
			if p := r.RegisteredBy(nt.ID); p != "" {
				by = &p
			}
			if err := q.UpsertNormalizedType(ctx, store.UpsertNormalizedTypeParams{ID: nt.ID, LabelEs: nt.LabelES, RegisteredByProvider: by}); err != nil {
				return err
			}
		}
		return nil
	})
}
