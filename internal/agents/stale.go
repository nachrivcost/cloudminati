package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// DefaultStaleHours is how long an agent may go without reporting before its data is marked as
// stale.
const DefaultStaleHours = 24

const staleKey = "agents.stale_hours"

// Agent states shown in the UI, from the last report and the stale threshold.
const (
	StateNever   = "never"
	StateActive  = "active"
	StateStale   = "stale"
	StateRevoked = "revoked"
)

// StaleHours returns the age at which an agent turns stale.
func (s *Service) StaleHours(ctx context.Context) (int, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, "SELECT value FROM settings WHERE key = $1", staleKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return DefaultStaleHours, nil
	}
	if err != nil {
		return 0, err
	}
	var h int
	if err := json.Unmarshal(raw, &h); err != nil || h <= 0 {
		return DefaultStaleHours, nil
	}
	return h, nil
}

// SetStaleHours changes the threshold, from 1 hour to 30 days.
func (s *Service) SetStaleHours(ctx context.Context, hours int) error {
	if hours < 1 || hours > 720 {
		return invalid("the stale threshold must be between 1 and 720 hours")
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO settings (key, value) VALUES ($1, to_jsonb($2::int))
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, staleKey, hours)
	return err
}

func state(a Agent, threshold time.Duration, now time.Time) string {
	switch {
	case a.RevokedAt != nil:
		return StateRevoked
	case a.LastReportAt == nil:
		return StateNever
	case now.Sub(*a.LastReportAt) > threshold:
		return StateStale
	}
	return StateActive
}

// MarkStale flags the inventory of machines whose agent stopped reporting: the data stays, with
// its date, and the resource shows "agent not reporting". The next report sets it back.
func (s *Service) MarkStale(ctx context.Context) (int64, error) {
	hours, err := s.StaleHours(ctx)
	if err != nil {
		return 0, err
	}
	tag, err := s.pool.Exec(ctx, `UPDATE resource_inventory_status st
		SET status = 'agent_stale', updated_at = $2::timestamptz,
			reason = format('El agente %s no informa desde el %s', a.name, to_char(a.last_report_at AT TIME ZONE 'UTC', 'YYYY-MM-DD HH24:MI "UTC"'))
		FROM agents a
		WHERE a.resource_id = st.resource_id AND a.kind = 'host' AND st.status = 'ok'
			AND (a.revoked_at IS NOT NULL OR a.last_report_at < $2::timestamptz - make_interval(hours => $1::int))`, hours, s.now())
	if err != nil {
		return 0, fmt.Errorf("mark stale agents: %w", err)
	}
	return tag.RowsAffected(), nil
}
