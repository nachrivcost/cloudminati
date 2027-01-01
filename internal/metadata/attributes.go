// Package metadata stores what users add to clients, projects, accounts and resources: custom
// attributes, notes and documentation links.
package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	// ErrNotFound means the attribute or the element does not exist.
	ErrNotFound = errors.New("not found")
	// ErrConflict means the change clashes with stored data; the wrapped message says how.
	ErrConflict = errors.New("conflict")
	// ErrInvalid means the input is malformed.
	ErrInvalid = errors.New("invalid")
)

// Levels where an attribute can apply, in hierarchy order.
var Levels = []string{"client", "project", "account", "resource"}

// Types of attribute.
var Types = []string{"bool", "text", "number", "date", "enum", "multi_enum"}

const (
	maxNameLen    = 100
	maxOptionLen  = 100
	maxOptions    = 100
	maxTextLen    = 2000
	dateLayout    = "2006-01-02"
	numberMaxSize = 40
)

// Target is the element a value belongs to.
type Target struct {
	Level string
	ID    int64
}

// column is the foreign key column of the level; Level is validated before use.
func (t Target) column() string { return t.Level + "_id" }

// Validate checks the level.
func (t Target) Validate() error {
	if !slices.Contains(Levels, t.Level) {
		return fmt.Errorf("%w: unknown level %q", ErrInvalid, t.Level)
	}
	return nil
}

// Definition is an attribute defined by an administrator.
type Definition struct {
	ID         int64     `json:"id"`
	Name       string    `json:"name"`
	Type       string    `json:"type"`
	Levels     []string  `json:"levels"`
	Options    []string  `json:"options"`
	CreatedAt  time.Time `json:"created_at"`
	ValueCount int64     `json:"value_count"`
}

// DefinitionInput creates or changes a definition. The type cannot change.
type DefinitionInput struct {
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Levels  []string `json:"levels"`
	Options []string `json:"options"`
}

// Value is an attribute that applies to an element, with its value if it has one.
type Value struct {
	Definition Definition `json:"definition"`
	// Value is nil when unset: bool, string, json.Number or []string by type.
	Value     any        `json:"value"`
	UpdatedAt *time.Time `json:"updated_at"`
	UpdatedBy *string    `json:"updated_by"`
}

// Service stores attribute definitions and values.
type Service struct {
	pool *pgxpool.Pool
}

// New returns a Service.
func New(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool}
}

func (in DefinitionInput) clean() (DefinitionInput, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > maxNameLen {
		return in, fmt.Errorf("%w: the name is required and has at most %d characters", ErrInvalid, maxNameLen)
	}
	if !slices.Contains(Types, in.Type) {
		return in, fmt.Errorf("%w: unknown type %q (valid: %s)", ErrInvalid, in.Type, strings.Join(Types, ", "))
	}
	var levels []string
	for _, l := range Levels {
		if slices.Contains(in.Levels, l) {
			levels = append(levels, l)
		}
	}
	for _, l := range in.Levels {
		if !slices.Contains(Levels, l) {
			return in, fmt.Errorf("%w: unknown level %q", ErrInvalid, l)
		}
	}
	if len(levels) == 0 {
		return in, fmt.Errorf("%w: choose at least one level", ErrInvalid)
	}
	in.Levels = levels
	opts := []string{}
	for _, o := range in.Options {
		o = strings.TrimSpace(o)
		if o == "" || utf8.RuneCountInString(o) > maxOptionLen {
			return in, fmt.Errorf("%w: options cannot be empty or longer than %d characters", ErrInvalid, maxOptionLen)
		}
		if slices.Contains(opts, o) {
			return in, fmt.Errorf("%w: option %q is repeated", ErrInvalid, o)
		}
		opts = append(opts, o)
	}
	in.Options = opts
	switch enum := in.Type == "enum" || in.Type == "multi_enum"; {
	case enum && len(opts) == 0:
		return in, fmt.Errorf("%w: a list attribute needs at least one option", ErrInvalid)
	case enum && len(opts) > maxOptions:
		return in, fmt.Errorf("%w: at most %d options", ErrInvalid, maxOptions)
	case !enum && len(opts) > 0:
		return in, fmt.Errorf("%w: only list attributes have options", ErrInvalid)
	}
	return in, nil
}

const definitionCols = `d.id, d.name, d.type, d.levels, d.options, d.created_at,
	(SELECT count(*) FROM attribute_values v WHERE v.definition_id = d.id)`

func scanDefinition(row pgx.Row) (Definition, error) {
	var d Definition
	err := row.Scan(&d.ID, &d.Name, &d.Type, &d.Levels, &d.Options, &d.CreatedAt, &d.ValueCount)
	return d, err
}

// ListDefinitions returns every definition by name.
func (s *Service) ListDefinitions(ctx context.Context) ([]Definition, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+definitionCols+` FROM attribute_definitions d ORDER BY lower(d.name)`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Definition, error) { return scanDefinition(r) })
}

// GetDefinition returns one definition.
func (s *Service) GetDefinition(ctx context.Context, id int64) (Definition, error) {
	d, err := scanDefinition(s.pool.QueryRow(ctx, `SELECT `+definitionCols+` FROM attribute_definitions d WHERE d.id = $1`, id))
	return d, mapErr(err, "")
}

// CreateDefinition adds a definition.
func (s *Service) CreateDefinition(ctx context.Context, in DefinitionInput) (Definition, error) {
	in, err := in.clean()
	if err != nil {
		return Definition{}, err
	}
	var id int64
	err = s.pool.QueryRow(ctx, `INSERT INTO attribute_definitions (name, type, levels, options) VALUES ($1, $2, $3, $4) RETURNING id`,
		in.Name, in.Type, in.Levels, in.Options).Scan(&id)
	if err != nil {
		return Definition{}, mapErr(err, fmt.Sprintf("an attribute named %q already exists", in.Name))
	}
	return s.GetDefinition(ctx, id)
}

// UpdateDefinition renames a definition or changes its levels and options. A level or an option
// still in use cannot be removed.
func (s *Service) UpdateDefinition(ctx context.Context, id int64, in DefinitionInput) (Definition, error) {
	in, err := in.clean()
	if err != nil {
		return Definition{}, err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var typ string
		if err := tx.QueryRow(ctx, `SELECT type FROM attribute_definitions WHERE id = $1 FOR UPDATE`, id).Scan(&typ); err != nil {
			return mapErr(err, "")
		}
		if typ != in.Type {
			return fmt.Errorf("%w: the type of an attribute cannot change", ErrConflict)
		}
		var used []string
		if err := tx.QueryRow(ctx, `SELECT coalesce(array_agg(l), '{}') FROM unnest(ARRAY['client', 'project', 'account', 'resource']) l
			WHERE l <> ALL($2::text[]) AND EXISTS (SELECT 1 FROM attribute_values v WHERE v.definition_id = $1 AND CASE l
				WHEN 'client' THEN v.client_id WHEN 'project' THEN v.project_id WHEN 'account' THEN v.account_id ELSE v.resource_id END IS NOT NULL)`,
			id, in.Levels).Scan(&used); err != nil {
			return err
		}
		if len(used) > 0 {
			return fmt.Errorf("%w: level %s still has values", ErrConflict, strings.Join(used, ", "))
		}
		if err := tx.QueryRow(ctx, `SELECT coalesce(array_agg(DISTINCT o ORDER BY o), '{}') FROM attribute_values v,
			unnest(coalesce(v.value_options, ARRAY[v.value_text])) o
			WHERE v.definition_id = $1 AND $3 IN ('enum', 'multi_enum') AND o <> ALL($2::text[])`, id, in.Options, typ).Scan(&used); err != nil {
			return err
		}
		if len(used) > 0 {
			return fmt.Errorf("%w: option %s is still in use", ErrConflict, strings.Join(used, ", "))
		}
		_, err := tx.Exec(ctx, `UPDATE attribute_definitions SET name = $2, levels = $3, options = $4 WHERE id = $1`,
			id, in.Name, in.Levels, in.Options)
		return mapErr(err, fmt.Sprintf("an attribute named %q already exists", in.Name))
	})
	if err != nil {
		return Definition{}, err
	}
	return s.GetDefinition(ctx, id)
}

// DeleteDefinition removes a definition and all its values.
func (s *Service) DeleteDefinition(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM attribute_definitions WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// Values returns the attributes that apply to the level of t, with the values of t.
// Values of other levels never show.
func (s *Service) Values(ctx context.Context, t Target) ([]Value, error) {
	if err := t.Validate(); err != nil {
		return nil, err
	}
	if err := s.exists(ctx, s.pool, t); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+definitionCols+`, v.value_bool, v.value_text, v.value_number::text,
			to_char(v.value_date, 'YYYY-MM-DD'), v.value_options, v.updated_at, coalesce(nullif(u.display_name, ''), u.email)
		FROM attribute_definitions d
		LEFT JOIN attribute_values v ON v.definition_id = d.id AND v.`+t.column()+` = $2
		LEFT JOIN users u ON u.id = v.updated_by
		WHERE $1 = ANY(d.levels) ORDER BY lower(d.name)`, t.Level, t.ID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Value, error) {
		var (
			v       Value
			b       *bool
			txt     *string
			num     *string
			date    *string
			options []string
		)
		d := &v.Definition
		err := r.Scan(&d.ID, &d.Name, &d.Type, &d.Levels, &d.Options, &d.CreatedAt, &d.ValueCount,
			&b, &txt, &num, &date, &options, &v.UpdatedAt, &v.UpdatedBy)
		switch {
		case b != nil:
			v.Value = *b
		case txt != nil:
			v.Value = *txt
		case num != nil:
			v.Value = json.Number(*num)
		case date != nil:
			v.Value = *date
		case options != nil:
			v.Value = options
		}
		return v, err
	})
}

// SetValue sets or clears (null or empty) the value of an attribute on an element.
func (s *Service) SetValue(ctx context.Context, t Target, definitionID int64, raw json.RawMessage, userID *int64) error {
	if err := t.Validate(); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var d Definition
		err := tx.QueryRow(ctx, `SELECT type, levels, options FROM attribute_definitions WHERE id = $1 FOR SHARE`, definitionID).
			Scan(&d.Type, &d.Levels, &d.Options)
		if err != nil {
			return mapErr(err, "")
		}
		if !slices.Contains(d.Levels, t.Level) {
			return fmt.Errorf("%w: the attribute does not apply to a %s", ErrInvalid, t.Level)
		}
		if err := s.exists(ctx, tx, t); err != nil {
			return err
		}
		col, val, err := parseValue(d, raw)
		if err != nil {
			return err
		}
		if col == "" {
			_, err := tx.Exec(ctx, `DELETE FROM attribute_values WHERE definition_id = $1 AND `+t.column()+` = $2`, definitionID, t.ID)
			return err
		}
		cast := map[string]string{"value_number": "::numeric", "value_date": "::date"}[col]
		_, err = tx.Exec(ctx, `INSERT INTO attribute_values (definition_id, `+t.column()+`, `+col+`, updated_by)
			VALUES ($1, $2, $3`+cast+`, $4)
			ON CONFLICT (`+t.column()+`, definition_id) WHERE `+t.column()+` IS NOT NULL
			DO UPDATE SET `+col+` = EXCLUDED.`+col+`, updated_by = EXCLUDED.updated_by, updated_at = now()`,
			definitionID, t.ID, val, userID)
		return mapErr(err, "")
	})
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func (s *Service) exists(ctx context.Context, q querier, t Target) error {
	table := map[string]string{"client": "clients", "project": "projects", "account": "cloud_accounts", "resource": "resources"}[t.Level]
	var ok bool
	if err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM `+table+` WHERE id = $1)`, t.ID).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: no such %s", ErrNotFound, t.Level)
	}
	return nil
}

// parseValue validates raw against the definition and returns the column and value to store;
// an empty column means the value is cleared.
func parseValue(d Definition, raw json.RawMessage) (string, any, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", nil, nil
	}
	bad := func(want string) (string, any, error) {
		return "", nil, fmt.Errorf("%w: the value must be %s", ErrInvalid, want)
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return bad("valid JSON")
	}
	switch d.Type {
	case "bool":
		b, ok := v.(bool)
		if !ok {
			return bad("true or false")
		}
		return "value_bool", b, nil
	case "text":
		s, ok := v.(string)
		if !ok {
			return bad("a string")
		}
		if s = strings.TrimSpace(s); s == "" {
			return "", nil, nil
		}
		if utf8.RuneCountInString(s) > maxTextLen {
			return bad(fmt.Sprintf("at most %d characters", maxTextLen))
		}
		return "value_text", s, nil
	case "number":
		n, ok := v.(json.Number)
		if !ok || len(n) > numberMaxSize {
			return bad("a number")
		}
		f, _, err := big.ParseFloat(n.String(), 10, 128, big.ToNearestEven)
		if err != nil || f.IsInf() {
			return bad("a number")
		}
		return "value_number", n.String(), nil
	case "date":
		s, ok := v.(string)
		if !ok {
			return bad("a date (YYYY-MM-DD)")
		}
		if s == "" {
			return "", nil, nil
		}
		if _, err := time.Parse(dateLayout, s); err != nil {
			return bad("a date (YYYY-MM-DD)")
		}
		return "value_date", s, nil
	case "enum":
		s, ok := v.(string)
		if !ok {
			return bad("one of the options")
		}
		if s == "" {
			return "", nil, nil
		}
		if !slices.Contains(d.Options, s) {
			return bad("one of the options")
		}
		return "value_text", s, nil
	case "multi_enum":
		list, ok := v.([]any)
		if !ok {
			return bad("a list of options")
		}
		var picked []string
		for _, o := range d.Options {
			for _, x := range list {
				if s, _ := x.(string); s == o {
					picked = append(picked, o)
					break
				}
			}
		}
		for _, x := range list {
			if s, ok := x.(string); !ok || !slices.Contains(d.Options, s) {
				return bad("a list of options")
			}
		}
		if len(picked) == 0 {
			return "", nil, nil
		}
		return "value_options", picked, nil
	}
	return bad("of a known type")
}

func mapErr(err error, conflict string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch pg.Code {
		case "23505":
			if conflict == "" {
				conflict = pg.Message
			}
			return fmt.Errorf("%w: %s", ErrConflict, conflict)
		case "23503":
			return fmt.Errorf("%w: %s", ErrNotFound, pg.Message)
		case "23514":
			return fmt.Errorf("%w: %s", ErrInvalid, pg.Message)
		}
	}
	return err
}
