// Package search parses the single search box and runs it on the inventory.
package search

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strings"

	"github.com/nachrivcost/cloudminati/internal/version"
)

// Kinds of the main term.
const (
	KindNone       = "none"
	KindIP         = "ip"
	KindCIDR       = "cidr"
	KindFQDN       = "fqdn"
	KindFQDNSuffix = "fqdn_suffix"
	KindFQDNPart   = "fqdn_partial"
	KindText       = "text"
	KindAll        = "all"
	// KindVersion is a product and a version constraint: "kubernetes 1.35", "postgresql < 15".
	KindVersion = "version"
	// KindSoftware is a package of the internal inventory and an optional constraint:
	// "symfony/http-kernel < 6", "software:openssl".
	KindSoftware = "software"
	// KindCertificate is a cert: search on certificate data.
	KindCertificate = "certificate"
	// KindCrypto is a key: or tls: search on the cryptographic inventory.
	KindCrypto = "crypto"
)

// MinTrigram is the shortest term searched anywhere in a name; shorter ones are prefixes.
const MinTrigram = 3

// Tag is a tag:key=value filter; an empty Value matches any value of the key.
type Tag struct {
	Key   string `json:"key"`
	Value string `json:"value,omitempty"`
}

// Explain is one part of how a query was understood: a fixed key and its values.
type Explain struct {
	Key  string   `json:"key"`
	Args []string `json:"args,omitempty"`
}

// Query is a parsed search.
type Query struct {
	Kind    string       `json:"kind"`
	Term    string       `json:"term,omitempty"`
	IP      netip.Addr   `json:"-"`
	Prefix  netip.Prefix `json:"-"`
	Types   []string     `json:"types,omitempty"`
	Provs   []string     `json:"providers,omitempty"`
	Regions []string     `json:"regions,omitempty"`
	Clients []string     `json:"clients,omitempty"`
	Projs   []string     `json:"projects,omitempty"`
	Accts   []string     `json:"accounts,omitempty"`
	Prods   []string     `json:"products,omitempty"`
	Vers    []string     `json:"versions,omitempty"`
	Tags    []Tag        `json:"tags,omitempty"`
	Attrs   []AttrFilter `json:"attributes,omitempty"`
	attrs   []attrCond
	Certs   []CertFilter   `json:"certificates,omitempty"`
	Crypto  []CryptoFilter `json:"crypto,omitempty"`
	Deleted bool           `json:"deleted"`
	// Product and Constraint are set for KindVersion.
	Product    string `json:"product,omitempty"`
	Constraint string `json:"constraint,omitempty"`
	ids        []int64
	// guessed marks a software search read from "name constraint": without such a package it
	// is searched as text.
	guessed bool
	// Explain says how the query was understood; the UI words each part in its language.
	Explain []Explain `json:"explain"`
}

// HasFilters reports whether any filter is set.
func (q Query) HasFilters() bool {
	return len(q.Types)+len(q.Provs)+len(q.Regions)+len(q.Clients)+len(q.Projs)+len(q.Accts)+len(q.Prods)+len(q.Vers)+len(q.Tags)+len(q.Attrs) > 0
}

// Limits of a query: a constraint is compared with every candidate version, and each filter adds SQL.
const (
	maxQueryBytes      = 2000
	maxFilters         = 50
	maxConstraintBytes = 100
	maxComparisons     = 10
)

// ErrTooLong means the query exceeds those limits.
var ErrTooLong = errors.New("the search is too long, use fewer words, filters or comparisons")

// ErrEmpty means there is nothing to search for.
var ErrEmpty = errors.New("type an IP, CIDR, FQDN or name, or add a filter such as type:vm")

// hostname matches a lowercase DNS name with at least one dot and a final label of letters.
var hostname = regexp.MustCompile(`^([a-z0-9_]([a-z0-9_-]*[a-z0-9_])?\.)+[a-z][a-z0-9-]*[a-z0-9]$`)

// tokenize splits on spaces, keeping "quoted text" (also after a key, as in client:"ACME Corp") together.
func tokenize(s string) []string {
	var out []string
	var b strings.Builder
	quoted := false
	for _, r := range s {
		switch {
		case r == '"':
			quoted = !quoted
		case (r == ' ' || r == '\t') && !quoted:
			if b.Len() > 0 {
				out = append(out, b.String())
				b.Reset()
			}
		default:
			b.WriteRune(r)
		}
	}
	if b.Len() > 0 {
		out = append(out, b.String())
	}
	return out
}

// Parse interprets the search box. It is deterministic and never fails on unknown words, which
// become part of the text term.
func Parse(input string) (Query, error) {
	q := Query{Kind: KindNone}
	if len(input) > maxQueryBytes {
		return q, ErrTooLong
	}
	var words []string
	filters := 0
	for _, tok := range tokenize(input) {
		key, val, ok := strings.Cut(tok, ":")
		if !ok || val == "" {
			words = append(words, tok)
			continue
		}
		if filters++; filters > maxFilters {
			return q, ErrTooLong
		}
		switch strings.ToLower(key) {
		case "type":
			q.Types = append(q.Types, strings.ToLower(val))
		case "provider":
			q.Provs = append(q.Provs, strings.ToLower(val))
		case "region":
			q.Regions = append(q.Regions, strings.ToLower(val))
		case "client":
			q.Clients = append(q.Clients, val)
		case "project":
			q.Projs = append(q.Projs, val)
		case "account":
			q.Accts = append(q.Accts, val)
		case "product":
			q.Prods = append(q.Prods, strings.ToLower(val))
		case "version":
			q.Vers = append(q.Vers, val)
		case "tag":
			k, v, _ := strings.Cut(val, "=")
			q.Tags = append(q.Tags, Tag{Key: k, Value: v})
		case "attr":
			q.Attrs = append(q.Attrs, parseAttr(val))
		case "software", "sw":
			q.Kind, q.Product = KindSoftware, strings.ToLower(val)
		case "cert", "certificate":
			f, err := parseCert(val)
			if err != nil {
				return q, err
			}
			q.Certs = append(q.Certs, f)
		case "key", "tls":
			parse := parseKey
			if strings.EqualFold(key, "tls") {
				parse = parseTLS
			}
			f, err := parse(val)
			if err != nil {
				return q, err
			}
			q.Crypto = append(q.Crypto, f)
		case "deleted":
			q.Deleted = strings.EqualFold(val, "true") || val == "1" || strings.EqualFold(val, "yes")
		default:
			// Not a filter: IPv6 addresses and "host:port" style text stay in the term.
			words = append(words, tok)
		}
	}
	term := strings.TrimSpace(strings.Join(words, " "))
	q.Term = term
	if len(q.Crypto) > 0 {
		kinds := map[string]bool{}
		for _, f := range q.Crypto {
			kinds[f.Kind] = true
		}
		if len(kinds) > 1 || len(q.Certs) > 0 {
			return q, errors.New("key:, tls: and cert: search different things: use one of them per search")
		}
		// Words next to the filters narrow by key, listener or policy name.
		q.Kind, q.Term = KindCrypto, strings.ToLower(term)
		q.explain()
		return q, nil
	}
	if len(q.Certs) > 0 {
		// Words next to cert: filters narrow the certificates by name.
		q.Kind, q.Term = KindCertificate, strings.ToLower(term)
		q.explain()
		return q, nil
	}
	if q.Kind == KindSoftware {
		q.Constraint, q.Term = term, strings.TrimSpace(q.Product+" "+term)
		if longConstraint(term) {
			return q, ErrTooLong
		}
		if term != "" && !constraint(term) {
			return q, fmt.Errorf("invalid version constraint %q", term)
		}
		q.explain()
		return q, nil
	}
	if versionQuery(&q, words) || softwareQuery(&q, words) {
		q.explain()
		return q, nil
	}
	if err := q.classify(); err != nil {
		return q, err
	}
	if q.Kind == KindNone && !q.HasFilters() {
		return q, ErrEmpty
	}
	q.explain()
	return q, nil
}

// versionQuery recognizes a catalog product followed by a version or an operator.
func versionQuery(q *Query, words []string) bool {
	if len(words) < 2 {
		return false
	}
	p, ok := version.Lookup(words[0])
	if !ok {
		return false
	}
	c := strings.Join(words[1:], " ")
	if !strings.ContainsAny(c[:1], "0123456789<>=!v") || longConstraint(c) {
		return false
	}
	if _, err := version.Match(version.Dotted, c, "0"); err != nil {
		return false
	}
	q.Kind, q.Product, q.Constraint, q.Term = KindVersion, p.ID, c, strings.ToLower(strings.Join(words, " "))
	return true
}

// softwareQuery recognizes a package name followed by a version constraint.
func softwareQuery(q *Query, words []string) bool {
	if len(words) < 2 || !constraint(strings.Join(words[1:], " ")) {
		return false
	}
	q.Kind, q.Product, q.Constraint = KindSoftware, strings.ToLower(words[0]), strings.Join(words[1:], " ")
	q.Term, q.guessed = q.Product+" "+q.Constraint, true
	return true
}

func longConstraint(c string) bool {
	n := 0
	for _, f := range strings.FieldsFunc(c, func(r rune) bool { return r == ' ' || r == ',' || r == '|' }) {
		if strings.Trim(f, "<>=!^~") != "" { // in "< 7.4" the operator is not another comparison
			n++
		}
	}
	return len(c) > maxConstraintBytes || n > maxComparisons
}

// constraint reports whether c reads as a version constraint in some ecosystem: "7.4", "< 6",
// "^6.4", "~2.0", ">=1.2,<2".
func constraint(c string) bool {
	if c == "" || longConstraint(c) || !strings.ContainsAny(c[:1], "0123456789<>=!v^~") {
		return false
	}
	for _, eco := range []version.Ecosystem{version.Dotted, version.Npm, version.PyPI} {
		if _, err := version.Match(eco, c, "0"); err == nil {
			return true
		}
	}
	return false
}

func (q *Query) classify() error {
	t := q.Term
	if t == "" {
		return nil
	}
	if t == "*" {
		q.Kind = KindAll
		return nil
	}
	if ip, err := netip.ParseAddr(t); err == nil {
		q.Kind, q.IP, q.Term = KindIP, ip.Unmap(), ip.Unmap().String()
		return nil
	}
	if p, err := netip.ParsePrefix(t); err == nil {
		p = p.Masked()
		q.Kind, q.Prefix, q.Term = KindCIDR, p, p.String()
		return nil
	}
	lower := strings.ToLower(t)
	if suffix, ok := strings.CutPrefix(lower, "*."); ok {
		if strings.Trim(suffix, ".") == "" {
			return fmt.Errorf("invalid domain %q", t)
		}
		q.Kind, q.Term = KindFQDNSuffix, strings.TrimSuffix(suffix, ".")
		return nil
	}
	if hostname.MatchString(strings.TrimSuffix(lower, ".")) {
		q.Kind, q.Term = KindFQDN, strings.TrimSuffix(lower, ".")
		return nil
	}
	q.Kind, q.Term = KindText, lower
	return nil
}

func (q *Query) explain() {
	add := func(key string, args ...string) { q.Explain = append(q.Explain, Explain{Key: key, Args: args}) }
	switch q.Kind {
	case KindIP:
		add("ip", q.Term)
	case KindCIDR:
		add("cidr", q.Term)
	case KindFQDN:
		add("fqdn", q.Term)
	case KindFQDNSuffix:
		add("fqdn_suffix", q.Term)
	case KindFQDNPart:
		add("fqdn_part", q.Term)
	case KindAll:
		add("all")
	case KindVersion:
		label := q.Product
		if p, ok := version.Lookup(q.Product); ok {
			label = p.Label
		}
		add("version", label, q.Constraint)
	case KindSoftware:
		if q.Constraint == "" {
			add("software_any", q.Product)
		} else {
			add("software", q.Product, q.Constraint)
		}
	case KindCertificate:
		q.Explain = append(q.Explain, certExplain(q.Certs)...)
		if q.Term != "" {
			add("cert_name", q.Term)
		}
	case KindCrypto:
		q.Explain = append(q.Explain, cryptoExplain(q.Crypto)...)
		if q.Term != "" {
			add("crypto_name", q.Term)
		}
	case KindText:
		if len([]rune(q.Term)) < MinTrigram {
			add("text_prefix", q.Term)
		} else {
			add("text", q.Term)
		}
	}
	filter := func(key string, vs []string) {
		if len(vs) > 0 {
			add(key, vs...)
		}
	}
	filter("filter_type", q.Types)
	filter("filter_provider", q.Provs)
	filter("filter_region", q.Regions)
	filter("filter_client", q.Clients)
	filter("filter_project", q.Projs)
	filter("filter_account", q.Accts)
	filter("filter_product", q.Prods)
	filter("filter_version", q.Vers)
	for _, t := range q.Tags {
		if t.Value == "" {
			add("tag_key", t.Key)
		} else {
			add("tag", t.Key, t.Value)
		}
	}
	for _, a := range q.Attrs {
		if a.Op == "" {
			add("attr_any", a.Name)
		} else {
			add("attr", a.Name, a.Op, a.Value)
		}
	}
	if q.Deleted {
		add("deleted")
	} else {
		add("active_only")
	}
}
