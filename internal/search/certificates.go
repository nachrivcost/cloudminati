package search

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nachrivcost/cloudminati/internal/certs"
)

// Certificate filter operations.
const (
	CertAll      = "all"
	CertExpired  = "expired"
	CertExpiring = "expiring"
	CertExpires  = "expires_within"
	CertWeak     = "weak"
	CertDomain   = "domain"
	CertIssuer   = "issuer"
	CertAlg      = "alg"
	CertSHA256   = "sha256"
)

// CertFilter is one cert: filter; Days is set for expires<Nd.
type CertFilter struct {
	Op    string `json:"op"`
	Value string `json:"value,omitempty"`
	Days  int    `json:"days,omitempty"`
}

// ErrCertFilter rejects an unknown cert: filter.
var ErrCertFilter = errors.New("unknown certificate filter: use cert:expired, cert:expiring, cert:expires<30d, cert:weak, cert:domain:<name>, cert:issuer:<text>, cert:alg:rsa-1024 or cert:sha256:<fingerprint>")

var (
	expiresWithin = regexp.MustCompile(`^expires<(\d{1,4})d$`)
	certAlg       = regexp.MustCompile(`^(rsa|ecdsa|ed25519|md2|md5|sha1|sha256|sha384|sha512)(-(\d{3,5}))?$`)
	hexOnly       = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func parseCert(v string) (CertFilter, error) {
	lv := strings.ToLower(v)
	switch lv {
	case "*", CertAll:
		return CertFilter{Op: CertAll}, nil
	case CertExpired, CertExpiring, CertWeak:
		return CertFilter{Op: lv}, nil
	}
	if m := expiresWithin.FindStringSubmatch(lv); m != nil {
		d, _ := strconv.Atoi(m[1])
		return CertFilter{Op: CertExpires, Days: d}, nil
	}
	op, arg, ok := strings.Cut(lv, ":")
	if !ok || arg == "" {
		return CertFilter{}, ErrCertFilter
	}
	switch op {
	case CertDomain:
		arg = strings.TrimSuffix(arg, ".")
		if strings.Trim(strings.TrimPrefix(arg, "*."), ".") == "" {
			return CertFilter{}, fmt.Errorf("invalid domain %q", arg)
		}
		return CertFilter{Op: CertDomain, Value: arg}, nil
	case CertIssuer:
		return CertFilter{Op: CertIssuer, Value: arg}, nil
	case CertAlg:
		if !certAlg.MatchString(arg) {
			return CertFilter{}, fmt.Errorf("invalid algorithm %q: use rsa, rsa-2048, ecdsa-256, ed25519 or a hash such as sha1", arg)
		}
		return CertFilter{Op: CertAlg, Value: arg}, nil
	case CertSHA256:
		fp := strings.NewReplacer(":", "", " ", "").Replace(arg)
		if !hexOnly.MatchString(fp) {
			return CertFilter{}, fmt.Errorf("invalid SHA-256 fingerprint %q", arg)
		}
		return CertFilter{Op: CertSHA256, Value: fp}, nil
	}
	return CertFilter{}, ErrCertFilter
}

func certExplain(fs []CertFilter) []Explain {
	var out []Explain
	add := func(key string, args ...string) { out = append(out, Explain{Key: key, Args: args}) }
	for _, f := range fs {
		switch f.Op {
		case CertAll:
			add("cert_all")
		case CertExpired:
			add("cert_expired")
		case CertExpiring:
			add("cert_expiring")
		case CertExpires:
			add("cert_expires", strconv.Itoa(f.Days))
		case CertWeak:
			add("cert_weak")
		case CertDomain:
			if s, ok := strings.CutPrefix(f.Value, "*."); ok {
				add("cert_wildcard", s)
			} else {
				add("cert_domain", f.Value)
			}
		case CertIssuer:
			add("cert_issuer", f.Value)
		case CertAlg:
			add("cert_alg", f.Value)
		case CertSHA256:
			add("cert_sha256", f.Value[:16]+"…")
		}
	}
	return out
}

// CertMatch is a certificate found at a result: on the provider resource itself or by its agent.
type CertMatch struct {
	// Key opens the certificate's page; it is the fingerprint unless an agent contradicts others.
	Key                string     `json:"key,omitempty"`
	SHA256             string     `json:"sha256,omitempty"`
	Subject            string     `json:"subject,omitempty"`
	Issuer             string     `json:"issuer,omitempty"`
	SANs               []string   `json:"sans"`
	NotAfter           *time.Time `json:"not_after"`
	KeyAlgorithm       string     `json:"key_algorithm,omitempty"`
	KeyBits            int        `json:"key_bits,omitempty"`
	SignatureAlgorithm string     `json:"signature_algorithm,omitempty"`
	Source             string     `json:"source"`
	// Location is the path on the machine or namespace/Kind/name in the cluster.
	Location string   `json:"location,omitempty"`
	Status   string   `json:"status"`
	Weak     []string `json:"weak,omitempty"`
}

// maxCertDetails bounds the certificates shown under one result.
const maxCertDetails = 20

// certPolicy reads the policy inside the search transaction.
func certPolicy(ctx context.Context, tx pgx.Tx) certs.Policy {
	var raw []byte
	if err := tx.QueryRow(ctx, "SELECT value FROM settings WHERE key = $1", certs.PolicyKey).Scan(&raw); err != nil {
		return certs.DefaultPolicy
	}
	var p certs.Policy
	if json.Unmarshal(raw, &p) != nil || p.Validate() != nil {
		return certs.DefaultPolicy
	}
	return p
}

// certLocations is every certificate location with its certificate's data, or what the location
// itself keeps when there is no certificate, and the resource it belongs to.
const certLocations = `SELECT coalesce(l.resource_id, ag.resource_id) AS rid, c.key, c.sha256, c.subject, c.issuer,
		coalesce(c.sans, l.sans, '{}') AS sans, coalesce(c.not_after, l.not_after) AS not_after,
		coalesce(c.key_algorithm, l.key_algorithm) AS alg, coalesce(c.key_bits, l.key_bits) AS bits,
		c.signature_algorithm AS sig, l.source,
		coalesce(l.path, l.k8s_namespace || '/' || l.k8s_kind || '/' || l.k8s_name) AS location
	FROM certificate_locations l
	LEFT JOIN certificates c ON c.id = l.certificate_id
	LEFT JOIN agents ag ON ag.id = l.agent_id`

// CertWhere turns the cert: filters and term of q into conditions on a row x with the columns of
// certLocations: sha256, subject, issuer, sans, not_after, alg, bits and sig.
func CertWhere(q Query, pol certs.Policy, arg func(any) string) []string {
	var where []string
	weakHashes := make([]string, len(pol.WeakHashes))
	copy(weakHashes, pol.WeakHashes)
	sigParts := `string_to_array(regexp_replace(upper(coalesce(x.sig, '')), '[-_ ]+', ' ', 'g'), ' ')`
	for _, f := range q.Certs {
		switch f.Op {
		case CertExpired:
			where = append(where, "x.not_after <= now()")
		case CertExpiring:
			where = append(where, "x.not_after > now()", fmt.Sprintf("x.not_after < now() + interval '%d days'", pol.ExpiringDays))
		case CertExpires:
			where = append(where, "x.not_after > now()", fmt.Sprintf("x.not_after < now() + interval '%d days'", f.Days))
		case CertWeak:
			where = append(where, fmt.Sprintf("((x.alg = 'rsa' AND x.bits > 0 AND x.bits < %d) OR %s && %s::text[])",
				pol.MinRSABits, sigParts, arg(weakHashes)))
		case CertDomain:
			if suffix, ok := strings.CutPrefix(f.Value, "*."); ok {
				where = append(where, fmt.Sprintf("EXISTS (SELECT 1 FROM unnest(x.sans) s WHERE s = %s OR s LIKE %s)",
					arg(suffix), arg("%."+likeEscape(suffix))))
			} else {
				names := []string{f.Value}
				if _, parent, ok := strings.Cut(f.Value, "."); ok && strings.Contains(parent, ".") {
					names = append(names, "*."+parent)
				}
				where = append(where, "x.sans && "+arg(names)+"::text[]")
			}
		case CertIssuer:
			where = append(where, "lower(x.issuer) LIKE "+arg("%"+likeEscape(f.Value)+"%"))
		case CertAlg:
			m := certAlg.FindStringSubmatch(f.Value)
			if m[1] == "rsa" || m[1] == "ecdsa" || m[1] == "ed25519" {
				where = append(where, "x.alg = "+arg(m[1]))
				if m[3] != "" {
					bits, _ := strconv.Atoi(m[3])
					where = append(where, "x.bits = "+arg(bits))
				}
			} else {
				where = append(where, sigParts+" && "+arg([]string{strings.ToUpper(m[1])})+"::text[]")
			}
		case CertSHA256:
			where = append(where, "x.sha256 = "+arg(f.Value))
		}
	}
	if q.Term != "" {
		ph := arg("%" + likeEscape(q.Term) + "%")
		where = append(where, "(lower(coalesce(x.subject, '')) LIKE "+ph+" OR EXISTS (SELECT 1 FROM unnest(x.sans) s WHERE s LIKE "+ph+"))")
	}
	return where
}

// certificateIDs returns the resources with certificates that pass the cert: filters, the
// certificates of each, and how many matching certificates belong to agents not linked to a
// resource.
func (s *Searcher) certificateIDs(ctx context.Context, tx pgx.Tx, q Query) (ids []int64, details map[int64][]CertMatch, unlinked int64, err error) {
	pol := certPolicy(ctx, tx)
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	where := CertWhere(q, pol, arg)
	sql := "SELECT x.* FROM (" + certLocations + ") x"
	if len(where) > 0 {
		sql += " WHERE " + strings.Join(where, " AND ")
	}
	sql += " ORDER BY x.rid NULLS LAST, x.not_after NULLS LAST"
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, nil, 0, err
	}
	defer rows.Close()
	details = map[int64][]CertMatch{}
	now := time.Now()
	for rows.Next() {
		var rid *int64
		var m CertMatch
		var key, sha, subject, issuer, alg, sig, location *string
		var bits *int
		if err := rows.Scan(&rid, &key, &sha, &subject, &issuer, &m.SANs, &m.NotAfter, &alg, &bits, &sig, &m.Source, &location); err != nil {
			return nil, nil, 0, err
		}
		if rid == nil {
			unlinked++
			continue
		}
		m.Key, m.SHA256, m.Subject, m.Issuer, m.KeyAlgorithm, m.SignatureAlgorithm, m.Location =
			deref(key), deref(sha), deref(subject), deref(issuer), deref(alg), deref(sig), deref(location)
		if bits != nil {
			m.KeyBits = *bits
		}
		if m.NotAfter != nil {
			m.Status = pol.Status(*m.NotAfter, now)
		}
		m.Weak = pol.Weak(m.KeyAlgorithm, m.KeyBits, m.SignatureAlgorithm)
		if _, seen := details[*rid]; !seen {
			ids = append(ids, *rid)
		}
		if len(details[*rid]) < maxCertDetails {
			details[*rid] = append(details[*rid], m)
		}
	}
	return ids, details, unlinked, rows.Err()
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// CertificateHint tells a name search how many certificates carry the name (a bare
// name also searches the SANs).
type CertificateHint struct {
	Count int64  `json:"count"`
	Query string `json:"query"`
}

func (s *Searcher) certHint(ctx context.Context, tx pgx.Tx, q Query, page *Page) error {
	var f CertFilter
	switch q.Kind {
	case KindFQDN, KindFQDNPart:
		// An exact name without resources falls back to a partial search; the name is still exact here.
		if !hostname.MatchString(q.Term) {
			return nil
		}
		f = CertFilter{Op: CertDomain, Value: q.Term}
	case KindFQDNSuffix:
		f = CertFilter{Op: CertDomain, Value: "*." + q.Term}
	default:
		return nil
	}
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	cq := Query{Certs: []CertFilter{f}}
	sql := "SELECT count(*) FROM (" + certLocations + ") x WHERE " + strings.Join(CertWhere(cq, certs.DefaultPolicy, arg), " AND ")
	var n int64
	if err := tx.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		page.Certificates = &CertificateHint{Count: n, Query: "cert:domain:" + f.Value}
	}
	return nil
}
