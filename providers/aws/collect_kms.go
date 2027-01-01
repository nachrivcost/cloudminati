package aws

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/cryptoinv"
)

// awsKeyCache keeps the metadata of AWS managed keys, which their owner cannot change, by ARN.
var awsKeyCache = struct {
	sync.Mutex
	m map[string]kmstypes.KeyMetadata
}{m: map[string]kmstypes.KeyMetadata{}}

const awsKeyCacheMax = 50000

func collectKeys(ctx context.Context, c *clients, s provider.Scope, _ provider.Account, emit func(provider.Resource) error) error {
	var ids []kmstypes.KeyListEntry
	pg := kms.NewListKeysPaginator(c.kms, &kms.ListKeysInput{Limit: aws.Int32(1000)})
	for pg.HasMorePages() {
		out, err := pg.NextPage(ctx)
		if err != nil {
			return wrap("ListKeys", err)
		}
		ids = append(ids, out.Keys...)
	}
	if len(ids) == 0 {
		return nil
	}
	aliases := map[string][]string{}
	apg := kms.NewListAliasesPaginator(c.kms, &kms.ListAliasesInput{Limit: aws.Int32(100)})
	for apg.HasMorePages() {
		out, err := apg.NextPage(ctx)
		if err != nil {
			return wrap("ListAliases", err)
		}
		for _, a := range out.Aliases {
			if id := aws.ToString(a.TargetKeyId); id != "" {
				aliases[id] = append(aliases[id], aws.ToString(a.AliasName))
			}
		}
	}
	for _, k := range ids {
		r, err := key(ctx, c, s, k, aliases[aws.ToString(k.KeyId)])
		if err != nil {
			return err
		}
		if err := emit(r); err != nil {
			return err
		}
	}
	return nil
}

func key(ctx context.Context, c *clients, s provider.Scope, k kmstypes.KeyListEntry, aliases []string) (provider.Resource, error) {
	keyARN := aws.ToString(k.KeyArn)
	sort.Strings(aliases)
	r := provider.Resource{
		ProviderType: typeKey, NativeID: keyARN, ARNOrSelfLink: keyARN, Name: aws.ToString(k.KeyId), Region: s.Region,
		Tags: map[string]string{}, Attributes: map[string]any{"aliases": aliases},
	}
	if len(aliases) > 0 {
		r.Name = aliases[0]
	}
	md, err := describeKey(ctx, c, k)
	if code := deniedCode(err); code != "" {
		// The key policy can deny what IAM allows: the key is listed without metadata.
		r.Attributes["metadata_unavailable"] = code
		r.Attributes[provider.AttrTagsUnavailable] = code
		return r, nil
	}
	if err != nil {
		return r, wrap("DescribeKey", err)
	}
	r.State, r.CreatedAt = string(md.KeyState), timePtr(md.CreationDate)
	spec := string(md.KeySpec)
	attrs := r.Attributes
	attrs["key_spec"], attrs["key_usage"] = spec, string(md.KeyUsage)
	attrs["key_manager"], attrs["origin"] = string(md.KeyManager), string(md.Origin)
	attrs["description"], attrs["multi_region"] = aws.ToString(md.Description), aws.ToBool(md.MultiRegion)
	if md.DeletionDate != nil {
		attrs["deletion_date"] = md.DeletionDate.UTC()
	}
	managed := cryptoinv.ManagedProvider
	if md.KeyManager == kmstypes.KeyManagerTypeCustomer {
		managed = cryptoinv.ManagedCustomer
		// AWS managed keys take no tags (https://docs.aws.amazon.com/kms/latest/developerguide/tagging-keys.html).
		tp := kms.NewListResourceTagsPaginator(c.kms, &kms.ListResourceTagsInput{KeyId: aws.String(keyARN)})
		for tp.HasMorePages() {
			out, err := tp.NextPage(ctx)
			if code := deniedCode(err); code != "" {
				attrs[provider.AttrTagsUnavailable] = code
				break
			}
			if err != nil {
				return r, wrap("ListResourceTags", err)
			}
			for _, t := range out.Tags {
				r.Tags[aws.ToString(t.TagKey)] = aws.ToString(t.TagValue)
			}
		}
	}
	e := kmsKeySpec(spec)
	e.Kind, e.Name, e.ManagedBy, e.Usage = provider.CryptoKey, aws.ToString(k.KeyId), managed, kmsUsage(md.KeyUsage)
	r.Crypto = []provider.Crypto{e}
	return r, nil
}

// describeKey reads by key ARN, never by alias: a predefined alias without a key creates it (https://docs.aws.amazon.com/kms/latest/APIReference/API_DescribeKey.html).
func describeKey(ctx context.Context, c *clients, k kmstypes.KeyListEntry) (kmstypes.KeyMetadata, error) {
	keyARN := aws.ToString(k.KeyArn)
	awsKeyCache.Lock()
	md, ok := awsKeyCache.m[keyARN]
	awsKeyCache.Unlock()
	if ok {
		return md, nil
	}
	out, err := c.kms.DescribeKey(ctx, &kms.DescribeKeyInput{KeyId: aws.String(keyARN)})
	if err != nil {
		return kmstypes.KeyMetadata{}, err
	}
	md = *out.KeyMetadata
	if md.KeyManager == kmstypes.KeyManagerTypeAws && md.KeyState == kmstypes.KeyStateEnabled {
		awsKeyCache.Lock()
		if len(awsKeyCache.m) >= awsKeyCacheMax {
			clear(awsKeyCache.m)
		}
		awsKeyCache.m[keyARN] = md
		awsKeyCache.Unlock()
	}
	return md, nil
}

// kmsKeySpec maps a KMS key spec (https://docs.aws.amazon.com/kms/latest/APIReference/API_KeyMetadata.html) to the normalized algorithm.
func kmsKeySpec(spec string) provider.Crypto {
	num := func(s string) int {
		n, _ := strconv.Atoi(s)
		return n
	}
	switch {
	case spec == "SYMMETRIC_DEFAULT":
		return provider.Crypto{Algorithm: cryptoinv.AES, Bits: 256, Parameter: "GCM"}
	case strings.HasPrefix(spec, "RSA_"):
		return provider.Crypto{Algorithm: cryptoinv.RSA, Bits: num(strings.TrimPrefix(spec, "RSA_"))}
	case strings.HasPrefix(spec, "HMAC_"):
		return provider.Crypto{Algorithm: cryptoinv.HMAC, Bits: num(strings.TrimPrefix(spec, "HMAC_")), Parameter: "SHA-" + strings.TrimPrefix(spec, "HMAC_")}
	case strings.HasPrefix(spec, "ECC_NIST_P"):
		n := strings.TrimPrefix(spec, "ECC_NIST_P")
		return provider.Crypto{Algorithm: cryptoinv.EC, Bits: num(n), Curve: "P-" + n}
	case spec == "ECC_SECG_P256K1":
		return provider.Crypto{Algorithm: cryptoinv.EC, Bits: 256, Curve: "secp256k1"}
	case spec == "ECC_NIST_EDWARDS25519":
		return provider.Crypto{Algorithm: cryptoinv.Ed25519, Bits: 256, Curve: "Ed25519"}
	case spec == "SM2":
		return provider.Crypto{Algorithm: cryptoinv.SM2, Bits: 256, Curve: "SM2"}
	case strings.HasPrefix(spec, "ML_DSA_"):
		return provider.Crypto{Algorithm: cryptoinv.MLDSA, Parameter: strings.TrimPrefix(spec, "ML_DSA_")}
	case strings.HasPrefix(spec, "ML_KEM_"):
		return provider.Crypto{Algorithm: cryptoinv.MLKEM, Parameter: strings.TrimPrefix(spec, "ML_KEM_")}
	}
	return provider.Crypto{Algorithm: cryptoinv.Other, Parameter: spec}
}

func kmsUsage(u kmstypes.KeyUsageType) string {
	switch u {
	case kmstypes.KeyUsageTypeSignVerify:
		return cryptoinv.UsageSign
	case kmstypes.KeyUsageTypeEncryptDecrypt:
		return cryptoinv.UsageEncrypt
	case kmstypes.KeyUsageTypeGenerateVerifyMac:
		return cryptoinv.UsageMAC
	case kmstypes.KeyUsageTypeKeyAgreement:
		return cryptoinv.UsageKeyAgreement
	case "ENCAPSULATE_DECAPSULATE":
		return cryptoinv.UsageKEM
	}
	return ""
}
