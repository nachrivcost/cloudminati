package aws

import (
	"context"
	"encoding/pem"
	"errors"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/acm"
	acmtypes "github.com/aws/aws-sdk-go-v2/service/acm/types"

	"github.com/nachrivcost/cloudminati/internal/certs"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// acmCache keeps the DER of each certificate by ARN, serial and expiry, so GetCertificate is only
// called when a certificate is new or renewed. It is per process; a restart reads them again.
var acmCache = struct {
	sync.Mutex
	m map[string][]byte
}{m: map[string][]byte{}}

const acmCacheMax = 50000

func acmCacheKey(d *acmtypes.CertificateDetail) string {
	return aws.ToString(d.CertificateArn) + "|" + aws.ToString(d.Serial) + "|" + aws.ToTime(d.NotAfter).UTC().Format(time.RFC3339)
}

// acmListInputs are the listings that together return every certificate: by default
// ListCertificates only returns RSA 1024/2048 keys, two key pair origins and no N2 certificates (https://docs.aws.amazon.com/acm/latest/APIReference/API_ListCertificates.html);
// whether it returns the ones CloudFront manages is undocumented, so they get their own listing.
func acmListInputs() []*acm.ListCertificatesInput {
	all := &acm.ListCertificatesInput{
		Includes:                  &acmtypes.Filters{KeyTypes: acmtypes.KeyAlgorithm("").Values()},
		CertificateKeyPairOrigins: acmtypes.CertificateKeyPairOrigin("").Values(),
	}
	n2 := &acm.ListCertificatesInput{
		Includes:                  &acmtypes.Filters{KeyTypes: acmtypes.KeyAlgorithm("").Values()},
		CertificateKeyPairOrigins: acmtypes.CertificateKeyPairOrigin("").Values(),
		RootHierarchyTypes:        acmtypes.RootHierarchyType("").Values(),
	}
	cloudfront := &acm.ListCertificatesInput{
		Includes:                  &acmtypes.Filters{KeyTypes: acmtypes.KeyAlgorithm("").Values(), ManagedBy: acmtypes.CertificateManagedByCloudfront},
		CertificateKeyPairOrigins: acmtypes.CertificateKeyPairOrigin("").Values(),
	}
	return []*acm.ListCertificatesInput{all, n2, cloudfront}
}

func collectCertificates(ctx context.Context, c *clients, s provider.Scope, _ provider.Account, emit func(provider.Resource) error) error {
	seen := map[string]bool{}
	for _, in := range acmListInputs() {
		pg := acm.NewListCertificatesPaginator(c.acm, in)
		for pg.HasMorePages() {
			out, err := pg.NextPage(ctx)
			if err != nil {
				return wrap("ListCertificates", err)
			}
			for _, sum := range out.CertificateSummaryList {
				arn := aws.ToString(sum.CertificateArn)
				if arn == "" || seen[arn] {
					continue
				}
				seen[arn] = true
				r, err := certificateResource(ctx, c, s, arn)
				if errors.Is(err, errGone) {
					continue
				}
				if err != nil {
					return err
				}
				if err := emit(r); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

var errGone = errors.New("certificate deleted while listing")

func certificateResource(ctx context.Context, c *clients, s provider.Scope, arn string) (provider.Resource, error) {
	out, err := c.acm.DescribeCertificate(ctx, &acm.DescribeCertificateInput{CertificateArn: aws.String(arn)})
	var nf *acmtypes.ResourceNotFoundException
	if errors.As(err, &nf) {
		return provider.Resource{}, errGone
	}
	if err != nil {
		return provider.Resource{}, wrap("DescribeCertificate", err)
	}
	d := out.Certificate
	attrs := map[string]any{
		"type": string(d.Type), "domain_name": aws.ToString(d.DomainName), "in_use_by": sortStrings(append([]string{}, d.InUseBy...)),
		"key_pair_origin": string(d.CertificateKeyPairOrigin), "managed_by": string(d.ManagedBy),
		"renewal_eligibility": string(d.RenewalEligibility),
	}
	if d.RenewalSummary != nil {
		attrs["renewal_status"] = string(d.RenewalSummary.RenewalStatus)
	}
	if d.FailureReason != "" {
		attrs["failure_reason"] = string(d.FailureReason)
	}
	if d.NotAfter != nil {
		attrs["not_after"] = aws.ToTime(d.NotAfter).UTC().Format(time.RFC3339)
	}
	tags, err := c.acm.ListTagsForCertificate(ctx, &acm.ListTagsForCertificateInput{CertificateArn: aws.String(arn)})
	if errors.As(err, &nf) {
		return provider.Resource{}, errGone
	}
	if err != nil {
		return provider.Resource{}, wrap("ListTagsForCertificate", err)
	}
	r := provider.Resource{
		ProviderType: typeCertificate, NativeID: arn, ARNOrSelfLink: arn, Name: aws.ToString(d.DomainName),
		Region: s.Region, State: string(d.Status), Tags: map[string]string{}, Attributes: attrs, CreatedAt: d.CreatedAt,
	}
	for _, t := range tags.Tags {
		r.Tags[aws.ToString(t.Key)] = aws.ToString(t.Value)
	}
	// Only issued certificates have a body; a pending or failed request has no serial.
	if aws.ToString(d.Serial) != "" {
		der, err := certificateDER(ctx, c, d)
		if err != nil {
			return provider.Resource{}, err
		}
		r.Certificate = der
	}
	return r, nil
}

func certificateDER(ctx context.Context, c *clients, d *acmtypes.CertificateDetail) ([]byte, error) {
	key := acmCacheKey(d)
	acmCache.Lock()
	der, ok := acmCache.m[key]
	acmCache.Unlock()
	if ok {
		return der, nil
	}
	out, err := c.acm.GetCertificate(ctx, &acm.GetCertificateInput{CertificateArn: d.CertificateArn})
	var nf *acmtypes.ResourceNotFoundException
	var pending *acmtypes.RequestInProgressException
	switch {
	case errors.As(err, &nf):
		return nil, errGone
	case errors.As(err, &pending):
		return nil, nil
	case err != nil:
		return nil, wrap("GetCertificate", err)
	}
	b, _ := pem.Decode([]byte(aws.ToString(out.Certificate)))
	if b == nil || b.Type != "CERTIFICATE" {
		return nil, nil
	}
	if _, err := certs.Parse(b.Bytes); err != nil {
		return nil, nil
	}
	acmCache.Lock()
	if len(acmCache.m) >= acmCacheMax {
		acmCache.m = map[string][]byte{}
	}
	acmCache.m[key] = b.Bytes
	acmCache.Unlock()
	return b.Bytes, nil
}
