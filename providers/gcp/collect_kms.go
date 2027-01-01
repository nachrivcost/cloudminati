package gcp

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/sync/errgroup"
	cloudkms "google.golang.org/api/cloudkms/v1"
	"google.golang.org/api/googleapi"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/cryptoinv"
)

// kmsConcurrency bounds the locations of a project read at once; the read quota is 600 requests
// per minute and region, charged to the project of the keys (https://docs.cloud.google.com/kms/quotas).
const kmsConcurrency = 8

// collectKeys lists the Cloud KMS keys of every location: keyRings.list does not accept
// locations/- (https://docs.cloud.google.com/kms/docs/reference/rest/v1/projects.locations.keyRings/list).
func collectKeys(ctx context.Context, c *clients, project string, emit func(provider.Resource) error) error {
	var locations []string
	err := c.kms.Projects.Locations.List("projects/"+project).Pages(ctx, func(page *cloudkms.ListLocationsResponse) error {
		for _, l := range page.Locations {
			locations = append(locations, l.Name)
		}
		return nil
	})
	if err != nil {
		return ignoreDisabled(project, "locations.list", err)
	}
	var mu sync.Mutex
	var keys []provider.Resource
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(kmsConcurrency)
	for _, l := range locations {
		g.Go(func() error {
			var rings []string
			err := c.kms.Projects.Locations.KeyRings.List(l).Pages(gctx, func(page *cloudkms.ListKeyRingsResponse) error {
				for _, r := range page.KeyRings {
					rings = append(rings, r.Name)
				}
				return nil
			})
			if kmsDisabled(err) {
				return nil
			}
			if err != nil {
				return ignoreDisabled(project, "keyRings.list", err)
			}
			for _, ring := range rings {
				err := c.kms.Projects.Locations.KeyRings.CryptoKeys.List(ring).Pages(gctx, func(page *cloudkms.ListCryptoKeysResponse) error {
					mu.Lock()
					defer mu.Unlock()
					for _, k := range page.CryptoKeys {
						keys = append(keys, cryptoKey(k))
					}
					return nil
				})
				if err != nil {
					return ignoreDisabled(project, "cryptoKeys.list", err)
				}
			}
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return err
	}
	for _, k := range keys {
		if err := emit(k); err != nil {
			return err
		}
	}
	return nil
}

// kmsDisabled reports whether Cloud KMS is not enabled in the project of the keys. locations.list
// works anyway and keyRings.list fails without ErrorInfo; a disabled quota project carries it.
func kmsDisabled(err error) bool {
	var ge *googleapi.Error
	return errors.As(err, &ge) && ge.Code == http.StatusForbidden && reason(err) == "" &&
		strings.HasPrefix(ge.Message, "Google Cloud KMS API has not been used in project ")
}

func cryptoKey(k *cloudkms.CryptoKey) provider.Resource {
	// projects/<p>/locations/<l>/keyRings/<r>/cryptoKeys/<k>
	attrs := map[string]any{
		"key_ring": segmentAfter(k.Name, "keyRings"), "purpose": k.Purpose, "rotation_period": k.RotationPeriod,
		"next_rotation": k.NextRotationTime, "import_only": k.ImportOnly, "destroy_scheduled_duration": k.DestroyScheduledDuration,
	}
	algorithm, state := "", ""
	switch {
	case k.Primary != nil:
		// Only ENCRYPT_DECRYPT keys have a primary version (https://docs.cloud.google.com/kms/docs/reference/rest/v1/projects.locations.keyRings.cryptoKeys).
		algorithm, state = k.Primary.Algorithm, lower(k.Primary.State)
		attrs["protection_level"], attrs["primary_version"] = k.Primary.ProtectionLevel, lastSegment(k.Primary.Name)
	case k.VersionTemplate != nil:
		algorithm = k.VersionTemplate.Algorithm
		attrs["protection_level"] = k.VersionTemplate.ProtectionLevel
	}
	attrs["algorithm"] = algorithm
	r := provider.Resource{
		ProviderType: typeKey, NativeID: k.Name, ARNOrSelfLink: k.Name, Name: lastSegment(k.Name),
		Region: location(k.Name), State: state, Tags: k.Labels, Attributes: attrs, CreatedAt: created(k.CreateTime),
	}
	if r.Tags == nil {
		r.Tags = map[string]string{}
	}
	if algorithm != "" {
		e := kmsAlgorithm(algorithm)
		e.Kind, e.Name, e.ManagedBy, e.Usage = provider.CryptoKey, k.Name, cryptoinv.ManagedCustomer, kmsPurpose(k.Purpose)
		r.Crypto = []provider.Crypto{e}
	}
	return r
}

// kmsAlgorithm maps a CryptoKeyVersionAlgorithm (https://docs.cloud.google.com/kms/docs/reference/rest/v1/CryptoKeyVersionAlgorithm) to the normalized algorithm.
func kmsAlgorithm(a string) provider.Crypto {
	num := func(s string) int {
		n, _ := strconv.Atoi(s)
		return n
	}
	parts := strings.Split(a, "_")
	switch {
	case a == "GOOGLE_SYMMETRIC_ENCRYPTION":
		return provider.Crypto{Algorithm: cryptoinv.AES, Bits: 256, Parameter: "GCM"}
	case strings.HasPrefix(a, "AES_") && len(parts) == 3:
		// AES_256_GCM, AES_128_CBC, AES_256_CTR, AES_256_KWP.
		return provider.Crypto{Algorithm: cryptoinv.AES, Bits: num(parts[1]), Parameter: parts[2]}
	case strings.HasPrefix(a, "RSA_"):
		// RSA_SIGN_PSS_2048_SHA256, RSA_SIGN_RAW_PKCS1_4096, RSA_DECRYPT_OAEP_3072_SHA1.
		c := provider.Crypto{Algorithm: cryptoinv.RSA}
		var scheme []string
		for _, p := range parts[2:] {
			if n := num(p); n >= 1024 {
				c.Bits = n
			} else {
				scheme = append(scheme, p)
			}
		}
		c.Parameter = strings.Join(scheme, "-")
		return c
	case a == "EC_SIGN_P256_SHA256", a == "KEM_ECDH_P256":
		return provider.Crypto{Algorithm: cryptoinv.EC, Bits: 256, Curve: "P-256"}
	case a == "EC_SIGN_P384_SHA384", a == "KEM_ECDH_P384":
		return provider.Crypto{Algorithm: cryptoinv.EC, Bits: 384, Curve: "P-384"}
	case a == "EC_SIGN_SECP256K1_SHA256":
		return provider.Crypto{Algorithm: cryptoinv.EC, Bits: 256, Curve: "secp256k1"}
	case a == "EC_SIGN_ED25519":
		return provider.Crypto{Algorithm: cryptoinv.Ed25519, Bits: 256, Curve: "Ed25519"}
	case strings.HasPrefix(a, "HMAC_SHA"):
		bits := num(strings.TrimPrefix(a, "HMAC_SHA"))
		if bits == 1 {
			bits = 160
		}
		return provider.Crypto{Algorithm: cryptoinv.HMAC, Bits: bits, Parameter: "SHA-" + strings.TrimPrefix(a, "HMAC_SHA")}
	case strings.HasPrefix(a, "ML_KEM_"):
		return provider.Crypto{Algorithm: cryptoinv.MLKEM, Parameter: strings.TrimPrefix(a, "ML_KEM_")}
	case a == "KEM_XWING":
		return provider.Crypto{Algorithm: cryptoinv.XWing}
	case strings.HasPrefix(a, "PQ_SIGN_ML_DSA_"):
		return provider.Crypto{Algorithm: cryptoinv.MLDSA, Parameter: parts[4]}
	case strings.Contains(a, "SLH_DSA_"):
		// PQ_SIGN_SLH_DSA_SHA2_128S, PQ_SIGN_HASH_SLH_DSA_SHA2_128S_SHA256.
		_, rest, _ := strings.Cut(a, "SLH_DSA_")
		p := strings.Split(rest, "_")
		return provider.Crypto{Algorithm: cryptoinv.SLHDSA, Parameter: p[0] + "-" + strings.ToLower(p[1])}
	}
	return provider.Crypto{Algorithm: cryptoinv.Other, Parameter: a}
}

func kmsPurpose(p string) string {
	switch p {
	case "ENCRYPT_DECRYPT", "RAW_ENCRYPT_DECRYPT", "ASYMMETRIC_DECRYPT":
		return cryptoinv.UsageEncrypt
	case "ASYMMETRIC_SIGN":
		return cryptoinv.UsageSign
	case "MAC":
		return cryptoinv.UsageMAC
	case "KEY_ENCAPSULATION":
		return cryptoinv.UsageKEM
	}
	return ""
}
