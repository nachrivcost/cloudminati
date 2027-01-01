package agents

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"path"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// MailboxSource gives the provider and the access of a cloud account (connections.Service and the
// provider registry in production).
type MailboxSource interface {
	Mailbox(ctx context.Context, accountID int64) (provider.Mailbox, provider.Account, string, error)
}

// MailboxResult counts what a mailbox read did.
type MailboxResult struct {
	Objects, Read, Rejected int
}

const (
	// maxMailboxAgents bounds the agents one account can register by writing objects.
	maxMailboxAgents = 10_000
	// maxMailboxBytes bounds the reports of one read, decompressed. Of them, maxMailboxNew agents
	// with maxMailboxNewBytes may be new: any machine that writes in the bucket can choose names.
	// The next read goes on.
	maxMailboxBytes    = 4 << 30
	maxMailboxNew      = 200
	maxMailboxNewBytes = 512 << 20
	// maxMailboxErrors bounds the errors of one read that are told apart.
	maxMailboxErrors = 10
)

// mailboxAgent is an agent already registered from the bucket.
type mailboxAgent struct {
	id      int64
	etag    string
	revoked bool
}

// mailboxRead is one pass over the bucket of an account.
type mailboxRead struct {
	mb        provider.Mailbox
	acc       provider.Account
	bucket    string
	accountID int64
	// agents and rejects are by key; a reject is an object that never became an agent, by ETag.
	agents  map[string]mailboxAgent
	rejects map[string]string
	// active counts the agents that are not revoked.
	active int
	// added counts the objects without an agent read now; bytes and addedBytes, what was read.
	added             int
	bytes, addedBytes int64
	res               MailboxResult
}

// ReadMailbox reads the agent reports in the account's bucket and ingests the new ones.
// Each object is an agent: the first report registers it; a revoked one is skipped. A report is
// downloaded only when its ETag changed since the last read.
func (s *Service) ReadMailbox(ctx context.Context, src MailboxSource, accountID int64) (MailboxResult, error) {
	mb, acc, bucket, err := src.Mailbox(ctx, accountID)
	if err != nil || mb == nil {
		return MailboxResult{}, err
	}
	objs, err := mb.MailboxObjects(ctx, acc, bucket)
	if errors.Is(err, provider.ErrNoMailbox) {
		return MailboxResult{}, nil
	}
	var errs []error
	switch {
	case errors.Is(err, provider.ErrMailboxFull):
		errs = append(errs, err)
	case err != nil:
		return MailboxResult{}, err
	}
	m := &mailboxRead{mb: mb, acc: acc, bucket: bucket, accountID: accountID, res: MailboxResult{Objects: len(objs)}}
	if err := s.loadMailbox(ctx, m, objs, len(errs) == 0); err != nil {
		return m.res, err
	}
	// The machines already known go first, so that junk objects never hold them back. In no fixed
	// order, so that the same ones are not always left for the next read.
	rand.Shuffle(len(objs), func(i, j int) { objs[i], objs[j] = objs[j], objs[i] }) //nolint:gosec // G404: only an order
	key := func(o provider.MailboxObject) string { k, _ := provider.MailboxAgent(o.Key); return k }
	slices.SortStableFunc(objs, func(a, b provider.MailboxObject) int {
		return cmp.Compare(min(m.agents[key(b)].id, 1), min(m.agents[key(a)].id, 1))
	})
	// One object that fails does not hold back the reports of the other machines.
	failed := 0
	for _, o := range objs {
		if err := s.readMailboxObject(ctx, m, key(o), o); err != nil {
			if ctx.Err() != nil {
				return m.res, ctx.Err()
			}
			if failed++; failed <= maxMailboxErrors {
				errs = append(errs, fmt.Errorf("%s: %w", o.Key, err))
			}
		}
	}
	if failed > maxMailboxErrors {
		errs = append(errs, fmt.Errorf("and %d more objects", failed-maxMailboxErrors))
	}
	return m.res, errors.Join(errs...)
}

// loadMailbox reads what is known of the bucket, and forgets the rejected objects that are gone
// when the listing is whole.
func (s *Service) loadMailbox(ctx context.Context, m *mailboxRead, objs []provider.MailboxObject, whole bool) error {
	if whole {
		keys := make([]string, len(objs))
		for i, o := range objs {
			keys[i], _ = provider.MailboxAgent(o.Key)
		}
		if _, err := s.pool.Exec(ctx, `DELETE FROM mailbox_rejects r WHERE r.account_id = $1
			AND NOT EXISTS (SELECT 1 FROM unnest($2::text[]) k WHERE k = r.mailbox_key)`, m.accountID, keys); err != nil {
			return err
		}
	}
	m.agents, m.rejects = map[string]mailboxAgent{}, map[string]string{}
	rows, err := s.pool.Query(ctx, `SELECT mailbox_key, id, coalesce(mailbox_etag, ''), revoked_at IS NOT NULL FROM agents
		WHERE account_id = $1 AND mailbox_key IS NOT NULL`, m.accountID)
	if err != nil {
		return err
	}
	var key, etag string
	var a mailboxAgent
	if _, err := pgx.ForEachRow(rows, []any{&key, &a.id, &a.etag, &a.revoked}, func() error {
		m.agents[key] = a
		if !a.revoked {
			m.active++
		}
		return nil
	}); err != nil {
		return err
	}
	if rows, err = s.pool.Query(ctx, "SELECT mailbox_key, etag FROM mailbox_rejects WHERE account_id = $1", m.accountID); err != nil {
		return err
	}
	_, err = pgx.ForEachRow(rows, []any{&key, &etag}, func() error { m.rejects[key] = etag; return nil })
	return err
}

// readMailboxObject reads one report.
func (s *Service) readMailboxObject(ctx context.Context, m *mailboxRead, key string, o provider.MailboxObject) error {
	if text("key", key, maxText, true) != nil {
		return nil
	}
	a := m.agents[key]
	if a.revoked || (a.id != 0 && a.etag == o.ETag) || o.Size > MaxCompressed {
		return nil
	}
	if rejected, ok := m.rejects[key]; a.id == 0 && ok && rejected == o.ETag {
		return nil
	}
	if a.id == 0 && m.active >= maxMailboxAgents {
		return fmt.Errorf("the account already has %d mailbox agents", m.active)
	}
	if m.bytes >= maxMailboxBytes || (a.id == 0 && (m.added >= maxMailboxNew || m.addedBytes >= maxMailboxNewBytes)) {
		return nil
	}
	select {
	case s.mailbox <- struct{}{}:
		defer func() { <-s.mailbox }()
	case <-ctx.Done():
		return ctx.Err()
	}
	body, err := m.mb.MailboxRead(ctx, m.acc, m.bucket, o.Key, MaxCompressed)
	if err != nil {
		return err
	}
	var rep Report
	size, _, err := measure(body, true)
	m.bytes += size
	if a.id == 0 {
		m.added++
		m.addedBytes += size
	}
	if err == nil {
		rep, err = Decode(bytes.NewReader(body), true)
	}
	if err == nil && a.id == 0 {
		if a.id, err = s.registerMailbox(ctx, m.accountID, m.acc.ExternalID, key, rep.Kind); err == nil {
			m.active++
		}
	}
	if err == nil {
		_, err = s.Ingest(ctx, a.id, rep)
	}
	var note *string
	switch {
	case errors.Is(err, ErrInvalid):
		msg := err.Error()
		note = &msg
		m.res.Rejected++
	case err != nil:
		return err
	default:
		m.res.Read++
	}
	if a.id == 0 {
		_, err = s.pool.Exec(ctx, `INSERT INTO mailbox_rejects (account_id, mailbox_key, etag) VALUES ($1, $2, $3)
			ON CONFLICT (account_id, mailbox_key) DO UPDATE SET etag = EXCLUDED.etag`, m.accountID, key, o.ETag)
		return err
	}
	_, err = s.pool.Exec(ctx, "UPDATE agents SET mailbox_etag = $2, last_error = $3 WHERE id = $1", a.id, o.ETag, note)
	return err
}

// registerMailbox creates the agent of a mailbox object on its first report.
func (s *Service) registerMailbox(ctx context.Context, accountID int64, external, key, kind string) (int64, error) {
	if kind != KindHost && kind != KindCluster {
		return 0, invalid("kind must be host or cluster")
	}
	var id int64
	err := s.pool.QueryRow(ctx, `INSERT INTO agents (kind, name, transport, account_id, mailbox_key) VALUES ($1, $2, 'bucket', $3, $4)
		ON CONFLICT (account_id, mailbox_key) WHERE mailbox_key IS NOT NULL DO UPDATE SET mailbox_key = EXCLUDED.mailbox_key RETURNING id`,
		kind, path.Join(external, key), accountID, key).Scan(&id)
	return id, err
}
