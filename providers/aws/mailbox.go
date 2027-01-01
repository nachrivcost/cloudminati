package aws

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// DefaultMailbox implements provider.Mailbox: the bucket the onboarding template creates.
func (p *Provider) DefaultMailbox(a provider.Account) string {
	return "cloudminati-agents-" + a.ExternalID
}

// mailboxClient returns an S3 client in the bucket's region, or provider.ErrNoMailbox. Every call
// names the account as the expected owner: bucket names are global and anyone can squat one.
func (p *Provider) mailboxClient(ctx context.Context, a provider.Account, bucket string) (s3API, error) {
	c, err := p.clientsFor(ctx, a, homeRegion)
	if err != nil {
		return nil, err
	}
	loc, err := c.s3For(homeRegion).GetBucketLocation(ctx, &s3.GetBucketLocationInput{Bucket: aws.String(bucket), ExpectedBucketOwner: aws.String(a.ExternalID)})
	if err != nil {
		return nil, mailboxErr("GetBucketLocation", err)
	}
	return c.s3For(bucketRegion(string(loc.LocationConstraint))), nil
}

// mailboxErr turns a missing bucket, or one the role cannot reach, into provider.ErrNoMailbox.
func mailboxErr(op string, err error) error {
	var ae smithy.APIError
	if errors.As(err, &ae) && (ae.ErrorCode() == "NoSuchBucket" || noAccessCodes[ae.ErrorCode()]) {
		return fmt.Errorf("%s: %w: %s", op, provider.ErrNoMailbox, ae.ErrorCode())
	}
	return wrap(op, err)
}

// MailboxObjects implements provider.Mailbox.
func (p *Provider) MailboxObjects(ctx context.Context, a provider.Account, bucket string) ([]provider.MailboxObject, error) {
	c, err := p.mailboxClient(ctx, a, bucket)
	if err != nil {
		return nil, err
	}
	var out []provider.MailboxObject
	pages := s3.NewListObjectsV2Paginator(c, &s3.ListObjectsV2Input{Bucket: aws.String(bucket), Prefix: aws.String(provider.MailboxPrefix), ExpectedBucketOwner: aws.String(a.ExternalID)})
	for listed := 0; pages.HasMorePages(); {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, mailboxErr("ListObjectsV2", err)
		}
		if listed += len(page.Contents); listed > provider.MaxMailboxListed {
			return out, provider.ErrMailboxFull
		}
		for _, o := range page.Contents {
			key := aws.ToString(o.Key)
			if _, ok := provider.MailboxAgent(key); ok {
				if len(out) == provider.MaxMailboxObjects {
					return out, provider.ErrMailboxFull
				}
				out = append(out, provider.MailboxObject{Key: key, ETag: strings.Trim(aws.ToString(o.ETag), `"`), Size: aws.ToInt64(o.Size)})
			}
		}
	}
	return out, nil
}

// MailboxRead implements provider.Mailbox.
func (p *Provider) MailboxRead(ctx context.Context, a provider.Account, bucket, key string, limit int64) ([]byte, error) {
	c, err := p.mailboxClient(ctx, a, bucket)
	if err != nil {
		return nil, err
	}
	o, err := c.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(bucket), Key: aws.String(key), ExpectedBucketOwner: aws.String(a.ExternalID)})
	if err != nil {
		return nil, mailboxErr("GetObject", err)
	}
	defer func() { _ = o.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(o.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", key, limit)
	}
	return b, nil
}
