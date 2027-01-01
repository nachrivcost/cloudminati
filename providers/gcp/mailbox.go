package gcp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"

	"google.golang.org/api/googleapi"
	"google.golang.org/api/storage/v1"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// DefaultMailbox implements provider.Mailbox: the project's agents bucket. The project
// grants the hub read access on this bucket only (roles/storage.objectViewer); the inventory role
// already lists the project's buckets, which proves the owner.
func (p *Provider) DefaultMailbox(a provider.Account) string {
	return "cloudminati-agents-" + a.ExternalID
}

// mailboxErr turns a missing bucket, or one the hub cannot read, into provider.ErrNoMailbox.
func mailboxErr(op string, err error) error {
	var ge *googleapi.Error
	if errors.As(err, &ge) && (ge.Code == http.StatusNotFound || ge.Code == http.StatusForbidden || ge.Code == http.StatusUnauthorized) {
		return fmt.Errorf("%s: %w: %d", op, provider.ErrNoMailbox, ge.Code)
	}
	return fmt.Errorf("%s: %w", op, err)
}

// owned checks that the bucket belongs to the account's project: bucket names are global, so
// anyone could create the conventional name in their own project and make it readable.
func owned(ctx context.Context, c *clients, project, bucket string) error {
	found := false
	err := c.storage.Buckets.List(project).Prefix(bucket).Fields("items(name),nextPageToken").
		Pages(ctx, func(page *storage.Buckets) error {
			for _, b := range page.Items {
				found = found || b.Name == bucket
			}
			return nil
		})
	if err != nil {
		return mailboxErr("buckets.list", err)
	}
	if !found {
		return fmt.Errorf("buckets.list: %w: %s is not in project %s", provider.ErrNoMailbox, bucket, project)
	}
	return nil
}

// MailboxObjects implements provider.Mailbox.
func (p *Provider) MailboxObjects(ctx context.Context, a provider.Account, bucket string) ([]provider.MailboxObject, error) {
	c, err := p.clientsFor(ctx, a)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	if err := owned(ctx, c, a.ExternalID, bucket); err != nil {
		return nil, err
	}
	var out []provider.MailboxObject
	listed := 0
	err = c.storage.Objects.List(bucket).Prefix(provider.MailboxPrefix).Fields("items(name,etag,size),nextPageToken").
		Pages(ctx, func(page *storage.Objects) error {
			if listed += len(page.Items); listed > provider.MaxMailboxListed {
				return provider.ErrMailboxFull
			}
			for _, o := range page.Items {
				if _, ok := provider.MailboxAgent(o.Name); ok {
					if len(out) == provider.MaxMailboxObjects {
						return provider.ErrMailboxFull
					}
					out = append(out, provider.MailboxObject{Key: o.Name, ETag: o.Etag, Size: int64(o.Size)}) //nolint:gosec // reports are small
				}
			}
			return nil
		})
	if errors.Is(err, provider.ErrMailboxFull) {
		return out, err
	}
	if err != nil {
		return nil, mailboxErr("objects.list", err)
	}
	return out, nil
}

// MailboxRead implements provider.Mailbox.
func (p *Provider) MailboxRead(ctx context.Context, a provider.Account, bucket, key string, limit int64) ([]byte, error) {
	c, err := p.clientsFor(ctx, a)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	if err := owned(ctx, c, a.ExternalID, bucket); err != nil {
		return nil, err
	}
	resp, err := c.storage.Objects.Get(bucket, key).Context(ctx).Download()
	if err != nil {
		return nil, mailboxErr("objects.get", err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", key, limit)
	}
	return b, nil
}
