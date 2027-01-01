package agents

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
	"github.com/nachrivcost/cloudminati/internal/certs"
)

// maxCertificates bounds the certificates of one report (tens per machine).
const maxCertificates = agentapi.MaxCertificates

var (
	sha256Hex     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	certKeyAlgos  = map[string]bool{certs.KeyRSA: true, certs.KeyECDSA: true, certs.KeyEd25519: true, certs.KeyOther: true}
	certSourcesBy = map[string]map[string]bool{
		KindHost:    {agentapi.CertHostFile: true},
		KindCluster: {agentapi.CertK8sSecret: true, agentapi.CertCertManager: true},
	}
)

// validateCertificates accepts only typed certificate metadata.
func validateCertificates(r *Report) error {
	if len(r.Certificates) > maxCertificates {
		return invalid("too many certificates")
	}
	seen := map[string]bool{}
	for i, c := range r.Certificates {
		at := fmt.Sprintf("certificates[%d]", i)
		if !certSourcesBy[r.Kind][c.Source] {
			return invalid("%s: source %q is not valid for a %s agent", at, c.Source, r.Kind)
		}
		if c.Source == agentapi.CertHostFile {
			if err := text(at+".path", c.Path, maxPath, true); err != nil {
				return err
			}
			if c.Namespace != "" || c.Name != "" {
				return invalid("%s: a file has no Kubernetes object", at)
			}
		} else {
			if err := texts(at, c.Namespace, c.Name); err != nil {
				return err
			}
			if c.Path != "" {
				return invalid("%s: a Kubernetes object has no path", at)
			}
		}
		key := c.Source + "\x00" + c.Path + "\x00" + c.Namespace + "\x00" + c.Name
		if seen[key] {
			return invalid("%s: duplicated", at)
		}
		seen[key] = true
		if c.SHA256 == "" {
			// Only cert-manager is read without the certificate itself.
			if c.Source != agentapi.CertCertManager {
				return invalid("%s: sha256 is required", at)
			}
		} else if !sha256Hex.MatchString(c.SHA256) {
			return invalid("%s: sha256 must be 64 lowercase hex digits", at)
		}
		if c.SHA256 != "" && (c.NotAfter.IsZero() || c.NotBefore.IsZero() || c.SignatureAlgorithm == "" || c.KeyAlgorithm == "") {
			return invalid("%s: dates and algorithms are required", at)
		}
		for _, d := range []time.Time{c.NotBefore, c.NotAfter} {
			if !d.IsZero() && !agentapi.ValidTime(d) {
				return invalid("%s: date out of range", at)
			}
		}
		if c.KeyAlgorithm != "" && !certKeyAlgos[c.KeyAlgorithm] {
			return invalid("%s: unknown key algorithm %q", at, c.KeyAlgorithm)
		}
		if c.KeyBits < 0 || c.KeyBits > agentapi.MaxKeyBits {
			return invalid("%s: bad key size", at)
		}
		for _, v := range []string{c.Subject, c.Issuer} {
			if err := text(at+".name", v, maxPath, false); err != nil {
				return err
			}
		}
		for _, v := range []string{c.Serial, c.KeyCurve, c.SignatureAlgorithm} {
			if err := text(at, v, maxText, false); err != nil {
				return err
			}
		}
		if len(c.SANs) > certs.MaxSANs {
			return invalid("%s: too many names", at)
		}
		for _, n := range c.SANs {
			if err := text(at+".sans", n, maxText, true); err != nil {
				return err
			}
		}
	}
	return nil
}

// applyCertificates replaces the certificate locations of the agent with those of the report.
// They hang from the agent, so they are kept whether or not it is linked.
func applyCertificates(ctx context.Context, tx pgx.Tx, agentID int64, rep Report) error {
	if _, err := tx.Exec(ctx, "DELETE FROM certificate_locations WHERE agent_id = $1", agentID); err != nil {
		return err
	}
	now := rep.CollectedAt
	// In one order, so that two reports with the same certificates never deadlock.
	list := slices.Clone(rep.Certificates)
	slices.SortStableFunc(list, func(a, b agentapi.Certificate) int { return strings.Compare(a.SHA256, b.SHA256) })
	for _, c := range list {
		var certID *int64
		if c.SHA256 != "" {
			id, err := upsertDeclared(ctx, tx, agentID, c, now)
			if err != nil {
				return err
			}
			certID = &id
		}
		var notAfter any
		if !c.NotAfter.IsZero() {
			notAfter = c.NotAfter
		}
		var sans []string
		if certID == nil {
			sans = c.SANs
		}
		if _, err := tx.Exec(ctx, `INSERT INTO certificate_locations (certificate_id, agent_id, source, path, k8s_namespace, k8s_kind, k8s_name,
				not_after, key_algorithm, key_bits, sans, last_seen_at)
			VALUES ($1, $2, $3, NULLIF($4, ''), NULLIF($5, ''), $6, NULLIF($7, ''), $8, NULLIF($9, ''), NULLIF($10, 0), $11, $12)`,
			certID, agentID, c.Source, c.Path, c.Namespace, k8sKind(c.Source), c.Name, notAfter, c.KeyAlgorithm, c.KeyBits, sans, now); err != nil {
			return err
		}
	}
	return nil
}

// upsertDeclared returns the row of a certificate declared by an agent. The shared row of the
// fingerprint is used when it says the same or the instance parsed it from a provider; otherwise
// the declaration stays in a row of its own, so an agent never changes what others see.
func upsertDeclared(ctx context.Context, tx pgx.Tx, agentID int64, c agentapi.Certificate, now time.Time) (int64, error) {
	sans := c.SANs
	if sans == nil {
		sans = []string{}
	}
	const insert = `INSERT INTO certificates (sha256, subject, issuer, serial, sans, not_before, not_after, key_algorithm,
			key_bits, key_curve, signature_algorithm, self_signed, first_seen_at, last_seen_at, agent_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NULLIF($9, 0), NULLIF($10, ''), $11, $12, $13, $13, $14)
		ON CONFLICT (key) DO UPDATE SET last_seen_at = GREATEST(certificates.last_seen_at, EXCLUDED.last_seen_at)`
	args := []any{c.SHA256, c.Subject, c.Issuer, c.Serial, sans, c.NotBefore, c.NotAfter, c.KeyAlgorithm, c.KeyBits, c.KeyCurve,
		c.SignatureAlgorithm, c.SelfSigned, now}
	var id int64
	var agrees bool
	err := tx.QueryRow(ctx, insert+` RETURNING id, verified OR (subject = $2 AND issuer = $3 AND serial = $4 AND sans = $5
		AND not_before = $6 AND not_after = $7 AND key_algorithm = $8 AND key_bits IS NOT DISTINCT FROM NULLIF($9, 0)
		AND key_curve IS NOT DISTINCT FROM NULLIF($10, '') AND signature_algorithm = $11 AND self_signed = $12)`,
		append(args, nil)...).Scan(&id, &agrees)
	if err != nil || agrees {
		return id, err
	}
	err = tx.QueryRow(ctx, insert+`, subject = EXCLUDED.subject, issuer = EXCLUDED.issuer, serial = EXCLUDED.serial, sans = EXCLUDED.sans,
		not_before = EXCLUDED.not_before, not_after = EXCLUDED.not_after, key_algorithm = EXCLUDED.key_algorithm, key_bits = EXCLUDED.key_bits,
		key_curve = EXCLUDED.key_curve, signature_algorithm = EXCLUDED.signature_algorithm, self_signed = EXCLUDED.self_signed RETURNING id`,
		append(args, agentID)...).Scan(&id)
	return id, err
}

func k8sKind(source string) *string {
	var k string
	switch source {
	case agentapi.CertK8sSecret:
		k = "Secret"
	case agentapi.CertCertManager:
		k = "Certificate"
	default:
		return nil
	}
	return &k
}
