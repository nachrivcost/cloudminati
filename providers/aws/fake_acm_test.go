package aws

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"slices"
	"sync/atomic"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/acm"
	acmtypes "github.com/aws/aws-sdk-go-v2/service/acm/types"
)

const (
	acmPrefix  = "arn:aws:acm:eu-west-1:" + testAccount + ":certificate/"
	certRSA    = acmPrefix + "rsa"
	certEC     = acmPrefix + "ec384"
	certN2     = acmPrefix + "n2"
	certNoBody = acmPrefix + "pending"
	certCF     = acmPrefix + "cloudfront"
	albARN     = "arn:aws:elasticloadbalancing:eu-west-1:" + testAccount + ":loadbalancer/app/web/7f3a"
)

// acmGetCalls counts GetCertificate, which must only run for new or renewed certificates.
var acmGetCalls atomic.Int64

type fakeCert struct {
	key    acmtypes.KeyAlgorithm
	origin acmtypes.CertificateKeyPairOrigin
	n2     bool
	cf     bool
	pem    string
}

var fakeCerts = func() map[string]fakeCert {
	mk := func(cn string, ec bool) string {
		tpl := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: cn}, DNSNames: []string{cn},
			NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(60 * 24 * time.Hour)}
		var pub, priv any
		if ec {
			k, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
			pub, priv = &k.PublicKey, k
		} else {
			k, _ := rsa.GenerateKey(rand.Reader, 2048)
			pub, priv = &k.PublicKey, k
		}
		der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, pub, priv)
		if err != nil {
			panic(err)
		}
		return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	}
	return map[string]fakeCert{
		certRSA:    {key: acmtypes.KeyAlgorithmRsa2048, origin: acmtypes.CertificateKeyPairOriginCustomerProvided, pem: mk("shop.example.com", false)},
		certEC:     {key: acmtypes.KeyAlgorithmEcSecp384r1, origin: acmtypes.CertificateKeyPairOriginAwsManaged, pem: mk("api.example.com", true)},
		certN2:     {key: acmtypes.KeyAlgorithmRsa2048, origin: acmtypes.CertificateKeyPairOriginAwsManaged, n2: true, pem: mk("n2.example.com", false)},
		certNoBody: {key: acmtypes.KeyAlgorithmRsa2048, origin: acmtypes.CertificateKeyPairOriginAwsManaged},
		certCF:     {key: acmtypes.KeyAlgorithmRsa2048, origin: acmtypes.CertificateKeyPairOriginAwsManaged, cf: true, pem: mk("cdn.example.com", false)},
	}
}()

// ListCertificates applies the documented default filters (https://docs.aws.amazon.com/acm/latest/APIReference/API_ListCertificates.html): RSA 1024/2048 only, two key
// pair origins and no N2 certificates unless asked; CloudFront's only with managedBy (worst case).
func (f fakeAWS) ListCertificates(_ context.Context, in *acm.ListCertificatesInput, _ ...func(*acm.Options)) (*acm.ListCertificatesOutput, error) {
	if err := f.deny("acm"); err != nil {
		return nil, err
	}
	out := &acm.ListCertificatesOutput{}
	if !f.here() {
		return out, nil
	}
	keys := []acmtypes.KeyAlgorithm{acmtypes.KeyAlgorithmRsa1024, acmtypes.KeyAlgorithmRsa2048}
	if in.Includes != nil && len(in.Includes.KeyTypes) > 0 {
		keys = in.Includes.KeyTypes
	}
	origins := []acmtypes.CertificateKeyPairOrigin{acmtypes.CertificateKeyPairOriginAwsManaged, acmtypes.CertificateKeyPairOriginCustomerProvided}
	if len(in.CertificateKeyPairOrigins) > 0 {
		origins = in.CertificateKeyPairOrigins
	}
	cf := in.Includes != nil && in.Includes.ManagedBy == acmtypes.CertificateManagedByCloudfront
	for _, arn := range []string{certRSA, certEC, certN2, certNoBody, certCF} {
		c := fakeCerts[arn]
		if slices.Contains(keys, c.key) && slices.Contains(origins, c.origin) && c.n2 == (len(in.RootHierarchyTypes) > 0) && c.cf == cf {
			out.CertificateSummaryList = append(out.CertificateSummaryList, acmtypes.CertificateSummary{CertificateArn: aws.String(arn)})
		}
	}
	return out, nil
}

func (f fakeAWS) DescribeCertificate(_ context.Context, in *acm.DescribeCertificateInput, _ ...func(*acm.Options)) (*acm.DescribeCertificateOutput, error) {
	arn := aws.ToString(in.CertificateArn)
	d := &acmtypes.CertificateDetail{CertificateArn: in.CertificateArn, DomainName: aws.String("example.com"), Status: acmtypes.CertificateStatusIssued,
		Type: acmtypes.CertificateTypeAmazonIssued, Serial: aws.String("07"), NotAfter: aws.Time(time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC))}
	switch arn {
	case certRSA:
		d.Type, d.InUseBy = acmtypes.CertificateTypeImported, []string{albARN}
	case certNoBody:
		d.Status, d.Serial, d.NotAfter = acmtypes.CertificateStatusPendingValidation, nil, nil
	}
	return &acm.DescribeCertificateOutput{Certificate: d}, nil
}

func (f fakeAWS) GetCertificate(_ context.Context, in *acm.GetCertificateInput, _ ...func(*acm.Options)) (*acm.GetCertificateOutput, error) {
	acmGetCalls.Add(1)
	c := fakeCerts[aws.ToString(in.CertificateArn)]
	if c.pem == "" {
		return nil, &acmtypes.RequestInProgressException{}
	}
	return &acm.GetCertificateOutput{Certificate: aws.String(c.pem)}, nil
}

func (f fakeAWS) ListTagsForCertificate(context.Context, *acm.ListTagsForCertificateInput, ...func(*acm.Options)) (*acm.ListTagsForCertificateOutput, error) {
	return &acm.ListTagsForCertificateOutput{Tags: []acmtypes.Tag{{Key: aws.String("env"), Value: aws.String("prod")}}}, nil
}
