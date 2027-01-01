package search

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/nachrivcost/cloudminati/internal/cryptoinv"
)

// Key and TLS filter operations.
const (
	CryptoAll         = "all"
	KeyAlg            = "alg"
	KeyQuantumVuln    = "quantum-vulnerable"
	KeyQuantumSafe    = "quantum-safe"
	KeyUsage          = "usage"
	KeyManaged        = "managed"
	TLSWeak           = "weak"
	TLSOlder          = "older"
	TLSVersion        = "version"
	TLSPQ             = "pq"
	TLSNoPQ           = "no-pq"
	TLSPolicy         = "policy"
	TLSCipher         = "cipher"
	cryptoKindKey     = "key"
	cryptoKindTLS     = "tls"
	maxCryptoDetails  = 20
	cryptoFilterUsage = "use key:*, key:alg:rsa-2048, key:alg:ec-p256, key:alg:ml-dsa-65, key:quantum-vulnerable, key:quantum-safe, " +
		"key:usage:sign, key:managed:customer, tls:*, tls:weak, tls:<1.2, tls:1.0, tls:pq, tls:no-pq, tls:policy:<text> or tls:cipher:<text>"
)

// CryptoFilter is one key: or tls: filter; Kind is "key" or "tls".
type CryptoFilter struct {
	Kind  string `json:"kind"`
	Op    string `json:"op"`
	Value string `json:"value,omitempty"`
	// Family, Bits, Curve and Parameter are the parts of a key:alg: filter.
	Family    string `json:"family,omitempty"`
	Bits      int    `json:"bits,omitempty"`
	Curve     string `json:"curve,omitempty"`
	Parameter string `json:"parameter,omitempty"`
}

// ErrCryptoFilter rejects an unknown key: or tls: filter.
var ErrCryptoFilter = errors.New("unknown cryptography filter: " + cryptoFilterUsage)

var (
	digits  = regexp.MustCompile(`^\d{2,5}$`)
	ecCurve = regexp.MustCompile(`^p-?(256|384|521)$`)
)

func parseKey(v string) (CryptoFilter, error) {
	lv := strings.ToLower(v)
	f := CryptoFilter{Kind: cryptoKindKey}
	switch lv {
	case "*", CryptoAll:
		f.Op = CryptoAll
		return f, nil
	case KeyQuantumVuln, KeyQuantumSafe:
		f.Op = lv
		return f, nil
	}
	op, arg, ok := strings.Cut(lv, ":")
	if !ok || arg == "" {
		return f, ErrCryptoFilter
	}
	f.Op, f.Value = op, arg
	switch op {
	case KeyAlg:
		return parseKeyAlg(f, arg)
	case KeyUsage:
		for _, u := range cryptoinv.Usages {
			if arg == u || strings.ReplaceAll(arg, "-", "_") == u {
				f.Value = u
				return f, nil
			}
		}
		return f, fmt.Errorf("invalid key usage %q: use one of %s", arg, strings.Join(cryptoinv.Usages, ", "))
	case KeyManaged:
		if arg != cryptoinv.ManagedCustomer && arg != cryptoinv.ManagedProvider {
			return f, fmt.Errorf("invalid key manager %q: use customer or provider", arg)
		}
		return f, nil
	}
	return f, ErrCryptoFilter
}

// parseKeyAlg splits "rsa-2048", "ec-p256", "ec-secp256k1", "ml-dsa-65" or "aes" into its parts.
func parseKeyAlg(f CryptoFilter, arg string) (CryptoFilter, error) {
	for _, fam := range cryptoinv.Families {
		rest, ok := strings.CutPrefix(arg, fam)
		if !ok || (rest != "" && rest[0] != '-') {
			continue
		}
		f.Family, rest = fam, strings.TrimPrefix(rest, "-")
		switch {
		case rest == "":
		case (fam == cryptoinv.MLDSA || fam == cryptoinv.MLKEM || fam == cryptoinv.SLHDSA) && rest != "":
			f.Parameter = rest
		case fam == cryptoinv.EC && ecCurve.MatchString(rest):
			f.Curve = "P-" + ecCurve.FindStringSubmatch(rest)[1]
		case fam == cryptoinv.EC && rest == "secp256k1":
			f.Curve = rest
		case digits.MatchString(rest):
			f.Bits, _ = strconv.Atoi(rest)
		default:
			return f, fmt.Errorf("invalid key algorithm %q: use rsa-2048, ec-p256, ec-secp256k1, aes-256 or ml-dsa-65", arg)
		}
		return f, nil
	}
	return f, fmt.Errorf("unknown key algorithm %q: use one of %s", arg, strings.Join(cryptoinv.Families, ", "))
}

func parseTLS(v string) (CryptoFilter, error) {
	lv := strings.ToLower(v)
	f := CryptoFilter{Kind: cryptoKindTLS}
	switch lv {
	case "*", CryptoAll:
		f.Op = CryptoAll
		return f, nil
	case TLSWeak, TLSPQ, TLSNoPQ:
		f.Op = lv
		return f, nil
	}
	if older, ok := strings.CutPrefix(lv, "<"); ok {
		if p := cryptoinv.Protocol(older); p != "" && p != "ssl3" {
			f.Op, f.Value = TLSOlder, p
			return f, nil
		}
		return f, fmt.Errorf("invalid TLS version %q: use tls:<1.2", v)
	}
	if p := cryptoinv.Protocol(lv); p != "" {
		f.Op, f.Value = TLSVersion, p
		return f, nil
	}
	op, arg, ok := strings.Cut(lv, ":")
	if !ok || arg == "" || (op != TLSPolicy && op != TLSCipher) {
		return f, ErrCryptoFilter
	}
	f.Op, f.Value = op, arg
	return f, nil
}

func cryptoExplain(fs []CryptoFilter) []Explain {
	var out []Explain
	add := func(key string, args ...string) { out = append(out, Explain{Key: key, Args: args}) }
	for _, f := range fs {
		switch f.Op {
		case CryptoAll:
			add(f.Kind + "_all")
		case KeyAlg:
			add("key_alg", f.Value)
		case KeyQuantumVuln:
			add("key_quantum_vulnerable")
		case KeyQuantumSafe:
			add("key_quantum_safe")
		case KeyUsage:
			add("key_usage", f.Value)
		case KeyManaged:
			add("key_managed", f.Value)
		case TLSWeak:
			add("tls_weak")
		case TLSOlder:
			add("tls_older", f.Value)
		case TLSVersion:
			add("tls_version", f.Value)
		case TLSPQ:
			add("tls_pq")
		case TLSNoPQ:
			add("tls_no_pq")
		case TLSPolicy:
			add("tls_policy", f.Value)
		case TLSCipher:
			add("tls_cipher", f.Value)
		}
	}
	return out
}

// CryptoMatch is a key or a TLS listener found at a result.
type CryptoMatch struct {
	Kind              string   `json:"kind"`
	Name              string   `json:"name"`
	Algorithm         string   `json:"algorithm,omitempty"`
	KeyBits           int      `json:"key_bits,omitempty"`
	Curve             string   `json:"curve,omitempty"`
	Parameter         string   `json:"parameter,omitempty"`
	Usage             string   `json:"usage,omitempty"`
	ManagedBy         string   `json:"managed_by,omitempty"`
	QuantumVulnerable *bool    `json:"quantum_vulnerable,omitempty"`
	Policy            string   `json:"policy,omitempty"`
	Protocols         []string `json:"protocols,omitempty"`
	Ciphers           []string `json:"ciphers,omitempty"`
	PQ                *bool    `json:"pq_key_exchange,omitempty"`
	Weak              []string `json:"weak,omitempty"`
	WeakCiphers       []string `json:"weak_ciphers,omitempty"`
}

// CryptoPolicy reads the TLS policy of settings, or the default one.
func CryptoPolicy(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) cryptoinv.Policy {
	var raw []byte
	if err := q.QueryRow(ctx, "SELECT value FROM settings WHERE key = $1", cryptoinv.PolicyKey).Scan(&raw); err != nil {
		return cryptoinv.DefaultPolicy
	}
	var p cryptoinv.Policy
	if json.Unmarshal(raw, &p) != nil || p.Validate() != nil {
		return cryptoinv.DefaultPolicy
	}
	return p
}

// cipherParts is the SQL twin of cryptoinv.CipherParts.
const cipherParts = `string_to_array(regexp_replace(upper(c), '[-_]+', ' ', 'g'), ' ')`

// CryptoRows is every resource_crypto row with the name of its resource, for CryptoWhere.
const CryptoRows = `(SELECT c.*, r.name AS resource_name FROM resource_crypto c JOIN resources r ON r.id = c.resource_id)`

// CryptoWhere turns the key: and tls: filters and the term of q into conditions on a row x of
// CryptoRows.
func CryptoWhere(q Query, pol cryptoinv.Policy, arg func(any) string) []string {
	var where []string
	older := func(v string) []string { return cryptoinv.Protocols[:max(cryptoinv.ProtocolIndex(v), 0)] }
	weakCipher := func() string {
		return "EXISTS (SELECT 1 FROM unnest(x.ciphers) c WHERE " + cipherParts + " && " + arg(pol.WeakCipherParts()) + "::text[])"
	}
	for _, f := range q.Crypto {
		where = append(where, "x.kind = "+arg(f.Kind))
		switch f.Op {
		case KeyAlg:
			where = append(where, "x.algorithm = "+arg(f.Family))
			if f.Bits > 0 {
				where = append(where, "x.key_bits = "+arg(f.Bits))
			}
			if f.Curve != "" {
				where = append(where, "lower(x.key_curve) = "+arg(strings.ToLower(f.Curve)))
			}
			if f.Parameter != "" {
				where = append(where, "lower(x.parameter) = "+arg(f.Parameter))
			}
		case KeyQuantumVuln:
			where = append(where, "x.quantum_vulnerable")
		case KeyQuantumSafe:
			where = append(where, "NOT x.quantum_vulnerable")
		case KeyUsage:
			where = append(where, "x.usage = "+arg(f.Value))
		case KeyManaged:
			where = append(where, "x.managed_by = "+arg(f.Value))
		case TLSWeak:
			where = append(where, "(x.protocols && "+arg(older(pol.MinTLS))+"::text[] OR "+weakCipher()+")")
		case TLSOlder:
			where = append(where, "x.protocols && "+arg(older(f.Value))+"::text[]")
		case TLSVersion:
			where = append(where, arg(f.Value)+" = ANY(x.protocols)")
		case TLSPQ:
			where = append(where, "x.pq_key_exchange")
		case TLSNoPQ:
			where = append(where, "NOT x.pq_key_exchange")
		case TLSPolicy:
			where = append(where, "lower(coalesce(x.policy, '')) LIKE "+arg("%"+likeEscape(f.Value)+"%"))
		case TLSCipher:
			where = append(where, "EXISTS (SELECT 1 FROM unnest(x.ciphers) c WHERE lower(c) LIKE "+arg("%"+likeEscape(f.Value)+"%")+")")
		}
	}
	if q.Term != "" {
		ph := arg("%" + likeEscape(q.Term) + "%")
		where = append(where, "(lower(x.name) LIKE "+ph+" OR lower(coalesce(x.policy, '')) LIKE "+ph+" OR lower(x.resource_name) LIKE "+ph+")")
	}
	return where
}

// cryptoIDs returns the resources with keys or TLS listeners that pass the filters and what
// matched in each.
func (s *Searcher) cryptoIDs(ctx context.Context, tx pgx.Tx, q Query) ([]int64, map[int64][]CryptoMatch, error) {
	pol := CryptoPolicy(ctx, tx)
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	sql := `SELECT x.resource_id, x.kind, x.name, x.algorithm, x.key_bits, x.key_curve, x.parameter, x.usage, x.managed_by,
		x.quantum_vulnerable, x.policy, x.protocols, x.ciphers, x.pq_key_exchange FROM ` + CryptoRows + ` x`
	if where := CryptoWhere(q, pol, arg); len(where) > 0 {
		sql += " WHERE " + strings.Join(where, " AND ")
	}
	sql += " ORDER BY x.resource_id, x.name"
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var ids []int64
	details := map[int64][]CryptoMatch{}
	for rows.Next() {
		var rid int64
		m, err := scanCrypto(rows, &rid)
		if err != nil {
			return nil, nil, err
		}
		m.Weak, m.WeakCiphers = CryptoWeak(pol, m)
		if _, seen := details[rid]; !seen {
			ids = append(ids, rid)
		}
		if len(details[rid]) < maxCryptoDetails {
			details[rid] = append(details[rid], m)
		}
	}
	return ids, details, rows.Err()
}

// scanCrypto reads the columns of cryptoIDs after resource_id.
func scanCrypto(rows pgx.Rows, rid *int64) (CryptoMatch, error) {
	var m CryptoMatch
	var alg, curve, param, usage, managed, policy *string
	var bits *int
	if err := rows.Scan(rid, &m.Kind, &m.Name, &alg, &bits, &curve, &param, &usage, &managed, &m.QuantumVulnerable, &policy,
		&m.Protocols, &m.Ciphers, &m.PQ); err != nil {
		return m, err
	}
	m.Algorithm, m.Curve, m.Parameter, m.Usage, m.ManagedBy, m.Policy = deref(alg), deref(curve), deref(param), deref(usage), deref(managed), deref(policy)
	if bits != nil {
		m.KeyBits = *bits
	}
	return m, nil
}

// CryptoWeak applies the TLS policy to a listener: the reasons and the weak suites.
func CryptoWeak(pol cryptoinv.Policy, m CryptoMatch) ([]string, []string) {
	if m.Kind != cryptoKindTLS {
		return nil, nil
	}
	var weak []string
	for _, c := range m.Ciphers {
		if pol.WeakCipher(c) {
			weak = append(weak, c)
		}
	}
	return pol.Weak(m.Protocols, m.Ciphers), weak
}
