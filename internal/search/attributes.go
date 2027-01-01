package search

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrBadAttribute means an attr: filter names an unknown attribute or a value it cannot hold.
var ErrBadAttribute = errors.New("invalid attribute filter")

// AttrFilter is an attr:name[op value] filter. An empty Op matches any value.
type AttrFilter struct {
	Name  string `json:"name"`
	Op    string `json:"op,omitempty"`
	Value string `json:"value,omitempty"`
}

// attrCond is an AttrFilter resolved against its definition.
type attrCond struct {
	def    int64
	typ    string
	levels []string
	op     string
	val    any
}

// maxElements caps the clients, projects and accounts listed per level.
const maxElements = 50

// Element is a client, project or account that has the searched attribute values itself.
type Element struct {
	Level   string `json:"level"`
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Client  string `json:"client,omitempty"`
	Project string `json:"project,omitempty"`
	// Value is the value of the first attribute filter, as text.
	Value string `json:"value"`
}

var attrOps = []string{"!=", ">=", "<=", "=", ">", "<"}

func parseAttr(s string) AttrFilter {
	at, op := -1, ""
	for _, o := range attrOps {
		if i := strings.Index(s, o); i > 0 && (at < 0 || i < at || (i == at && len(o) > len(op))) {
			at, op = i, o
		}
	}
	if at < 0 {
		return AttrFilter{Name: strings.TrimSpace(s)}
	}
	return AttrFilter{Name: strings.TrimSpace(s[:at]), Op: op, Value: strings.TrimSpace(s[at+len(op):])}
}

// resolveAttrs reads the definitions of the attr: filters and checks their values.
func resolveAttrs(ctx context.Context, tx pgx.Tx, q *Query) error {
	q.attrs = nil
	for _, f := range q.Attrs {
		var c attrCond
		var options []string
		err := tx.QueryRow(ctx, `SELECT id, type, levels, options FROM attribute_definitions WHERE lower(name) = lower($1)`, f.Name).
			Scan(&c.def, &c.typ, &c.levels, &options)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("%w: there is no attribute named %q", ErrBadAttribute, f.Name)
		}
		if err != nil {
			return err
		}
		c.op = f.Op
		if f.Op != "" {
			if c.val, err = attrValue(c.typ, f.Op, f.Value, options); err != nil {
				return fmt.Errorf("%w: %s: %v", ErrBadAttribute, f.Name, err)
			}
		}
		q.attrs = append(q.attrs, c)
	}
	return nil
}

func attrValue(typ, op, v string, options []string) (any, error) {
	if (op != "=" && op != "!=") && typ != "number" && typ != "date" {
		return nil, fmt.Errorf("only = and != apply to this type")
	}
	switch typ {
	case "bool":
		switch strings.ToLower(v) {
		case "true", "sí", "si", "yes", "1":
			return true, nil
		case "false", "no", "0":
			return false, nil
		}
		return nil, fmt.Errorf("use true or false")
	case "text":
		if v == "" {
			return nil, fmt.Errorf("missing value")
		}
		return strings.ToLower(v), nil
	case "enum", "multi_enum":
		for _, o := range options {
			if strings.EqualFold(o, v) {
				if typ == "enum" {
					return strings.ToLower(o), nil
				}
				return o, nil
			}
		}
		return nil, fmt.Errorf("%q is not one of its options (%s)", v, strings.Join(options, ", "))
	case "number":
		v = strings.Replace(v, ",", ".", 1)
		if _, _, err := big.ParseFloat(v, 10, 64, big.ToNearestEven); err != nil || len(v) > 40 {
			return nil, fmt.Errorf("%q is not a number", v)
		}
		return v, nil
	case "date":
		for _, layout := range []string{"2006-01-02", "02/01/2006"} {
			if t, err := time.Parse(layout, v); err == nil {
				return t.Format("2006-01-02"), nil
			}
		}
		return nil, fmt.Errorf("%q is not a date (YYYY-MM-DD)", v)
	}
	return nil, fmt.Errorf("unknown type %s", typ)
}

// attrSQL is the condition on the attribute_values row aliased v, definition included.
func attrSQL(p *plan, v string, c attrCond) string {
	cond := v + ".definition_id = " + p.arg(c.def)
	if c.op == "" {
		return cond
	}
	var col, cast string
	switch c.typ {
	case "bool":
		col = v + ".value_bool"
	case "text", "enum":
		col = "lower(" + v + ".value_text)"
	case "number":
		col, cast = v+".value_number", "::numeric"
	case "date":
		col, cast = v+".value_date", "::date"
	case "multi_enum":
		has := v + ".value_options @> ARRAY[" + p.arg(c.val) + "::text]"
		if c.op == "!=" {
			has = "NOT " + has
		}
		return cond + " AND " + has
	}
	op := c.op
	if op == "!=" {
		op = "<>"
	}
	return cond + " AND " + col + " " + op + " " + p.arg(c.val) + cast
}

// attrExists is the condition that the element in column col (r.id, c.id...) satisfies c.
func attrExists(p *plan, level, col string, c attrCond) string {
	if !slices.Contains(c.levels, level) {
		return "false"
	}
	return "EXISTS (SELECT 1 FROM attribute_values v WHERE v." + level + "_id = " + col + " AND " + attrSQL(p, "v", c) + ")"
}

// elementsApply reports whether the query can match clients, projects or accounts: only
// attribute filters and hierarchy names.
func elementsApply(q Query) bool {
	return len(q.attrs) > 0 && (q.Kind == KindNone || q.Kind == KindAll) &&
		len(q.Types)+len(q.Provs)+len(q.Regions)+len(q.Prods)+len(q.Vers)+len(q.Tags) == 0
}

const valueText = `coalesce(CASE WHEN v.value_bool THEN 'sí' WHEN NOT v.value_bool THEN 'no' END, v.value_text,
	v.value_number::text, to_char(v.value_date, 'DD/MM/YYYY'), array_to_string(v.value_options, ', '), '')`

// elements lists the clients, projects and accounts that have the attribute values themselves.
func (s *Searcher) elements(ctx context.Context, tx pgx.Tx, q Query, page *Page) error {
	lower := func(vs []string) []string {
		out := make([]string, len(vs))
		for i, v := range vs {
			out[i] = strings.ToLower(v)
		}
		return out
	}
	levels := []struct{ level, from, id, name, client, project string }{
		{"client", "clients c", "c.id", "c.name", "''", "''"},
		{"project", "projects p JOIN clients c ON c.id = p.client_id", "p.id", "p.name", "c.name", "''"},
		{"account", "cloud_accounts a LEFT JOIN projects p ON p.id = a.project_id LEFT JOIN clients c ON c.id = p.client_id",
			"a.id", "a.name", "coalesce(c.name, '')", "coalesce(p.name, '')"},
	}
	page.Elements = []Element{}
	for _, l := range levels {
		p := &plan{}
		var where []string
		for _, c := range q.attrs {
			where = append(where, attrExists(p, l.level, l.id, c))
		}
		if slices.Contains(where, "false") {
			continue
		}
		if len(q.Clients) > 0 {
			where = append(where, "lower(c.name) = ANY("+p.arg(lower(q.Clients))+")")
		}
		if len(q.Projs) > 0 {
			if l.level == "client" {
				continue
			}
			where = append(where, "lower(p.name) = ANY("+p.arg(lower(q.Projs))+")")
		}
		if len(q.Accts) > 0 {
			if l.level != "account" {
				continue
			}
			ph := p.arg(lower(q.Accts))
			where = append(where, "(lower(a.name) = ANY("+ph+") OR a.external_id = ANY("+ph+"))")
		}
		first := q.attrs[0]
		sql := `SELECT ` + l.id + `, ` + l.name + `, ` + l.client + `, ` + l.project + `,
			coalesce((SELECT ` + valueText + ` FROM attribute_values v WHERE v.` + l.level + `_id = ` + l.id + ` AND v.definition_id = ` + p.arg(first.def) + `), '')
			FROM ` + l.from + ` WHERE ` + strings.Join(where, " AND ") + ` ORDER BY lower(` + l.name + `), ` + l.id + ` LIMIT ` + p.arg(maxElements+1)
		rows, err := tx.Query(ctx, sql, p.args...)
		if err != nil {
			return err
		}
		n := 0
		for rows.Next() {
			e := Element{Level: l.level}
			if err := rows.Scan(&e.ID, &e.Name, &e.Client, &e.Project, &e.Value); err != nil {
				rows.Close()
				return err
			}
			if n++; n > maxElements {
				page.ElementsCapped = true
				break
			}
			page.Elements = append(page.Elements, e)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	return nil
}
