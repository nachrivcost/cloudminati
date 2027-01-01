package agents

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nachrivcost/cloudminati/internal/connections"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/hierarchy"
	"github.com/nachrivcost/cloudminati/internal/store"
)

// AccountMailboxes is the MailboxSource of linked accounts: the account's provider, its access and
// its bucket, the configured one or the provider's convention.
type AccountMailboxes struct {
	Pool        *pgxpool.Pool
	Registry    *provider.Registry
	Connections *connections.Service
}

// Mailbox implements MailboxSource; it returns a nil Mailbox for an inactive account or a provider
// without mailboxes.
func (m AccountMailboxes) Mailbox(ctx context.Context, accountID int64) (provider.Mailbox, provider.Account, string, error) {
	acc, err := store.New(m.Pool).GetAccount(ctx, accountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, provider.Account{}, "", nil
	}
	if err != nil || acc.Status != hierarchy.StatusActive {
		return nil, provider.Account{}, "", err
	}
	p, _ := m.Registry.Provider(acc.Provider)
	mb, ok := p.(provider.Mailbox)
	if !ok {
		return nil, provider.Account{}, "", nil
	}
	pa, err := m.Connections.Account(ctx, acc)
	if err != nil {
		return nil, provider.Account{}, "", err
	}
	var bucket *string
	if err := m.Pool.QueryRow(ctx, "SELECT agent_bucket FROM cloud_accounts WHERE id = $1", accountID).Scan(&bucket); err != nil {
		return nil, provider.Account{}, "", err
	}
	if bucket == nil || *bucket == "" {
		return mb, pa, mb.DefaultMailbox(pa), nil
	}
	return mb, pa, *bucket, nil
}
