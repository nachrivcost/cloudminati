package metadata

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

const (
	maxNoteLen  = 20000
	maxTitleLen = 200
	maxURLLen   = 2000
)

// ErrForbidden means only the author or an administrator may change the note or link.
var ErrForbidden = errors.New("only its author or an administrator can change it")

// Note is a Markdown note with its author and dates.
type Note struct {
	ID        int64     `json:"id"`
	Body      string    `json:"body"`
	AuthorID  *int64    `json:"author_id"`
	Author    *string   `json:"author"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Link is a link to external documentation.
type Link struct {
	ID          int64     `json:"id"`
	Title       string    `json:"title"`
	URL         string    `json:"url"`
	CreatedByID *int64    `json:"created_by_id"`
	CreatedBy   *string   `json:"created_by"`
	CreatedAt   time.Time `json:"created_at"`
}

// Actor is who changes a note or link.
type Actor struct {
	UserID int64
	Admin  bool
}

func cleanNote(body string) (string, error) {
	if strings.TrimSpace(body) == "" {
		return "", fmt.Errorf("%w: the note is empty", ErrInvalid)
	}
	if utf8.RuneCountInString(body) > maxNoteLen {
		return "", fmt.Errorf("%w: a note has at most %d characters", ErrInvalid, maxNoteLen)
	}
	return body, nil
}

const noteCols = `n.id, n.body_md, n.author_user_id, coalesce(nullif(u.display_name, ''), u.email), n.created_at, n.updated_at`

func scanNote(row pgx.Row) (Note, error) {
	var n Note
	err := row.Scan(&n.ID, &n.Body, &n.AuthorID, &n.Author, &n.CreatedAt, &n.UpdatedAt)
	return n, err
}

// Notes returns the notes of an element, newest first.
func (s *Service) Notes(ctx context.Context, t Target) ([]Note, error) {
	if err := t.Validate(); err != nil {
		return nil, err
	}
	if err := s.exists(ctx, s.pool, t); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+noteCols+` FROM notes n LEFT JOIN users u ON u.id = n.author_user_id
		WHERE n.`+t.column()+` = $1 ORDER BY n.created_at DESC, n.id DESC`, t.ID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Note, error) { return scanNote(r) })
}

func (s *Service) note(ctx context.Context, id int64) (Note, error) {
	n, err := scanNote(s.pool.QueryRow(ctx, `SELECT `+noteCols+` FROM notes n LEFT JOIN users u ON u.id = n.author_user_id WHERE n.id = $1`, id))
	return n, mapErr(err, "")
}

// AddNote adds a note to an element.
func (s *Service) AddNote(ctx context.Context, t Target, body string, a Actor) (Note, error) {
	if err := t.Validate(); err != nil {
		return Note{}, err
	}
	body, err := cleanNote(body)
	if err != nil {
		return Note{}, err
	}
	var id int64
	err = s.pool.QueryRow(ctx, `INSERT INTO notes (`+t.column()+`, body_md, author_user_id) VALUES ($1, $2, $3) RETURNING id`,
		t.ID, body, a.UserID).Scan(&id)
	if err != nil {
		return Note{}, mapErr(err, "")
	}
	return s.note(ctx, id)
}

// UpdateNote changes the text of a note; only its author or an administrator may.
func (s *Service) UpdateNote(ctx context.Context, id int64, body string, a Actor) (Note, error) {
	body, err := cleanNote(body)
	if err != nil {
		return Note{}, err
	}
	if err := s.owns(ctx, "notes", "author_user_id", id, a); err != nil {
		return Note{}, err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE notes SET body_md = $2, updated_at = now() WHERE id = $1`, id, body); err != nil {
		return Note{}, err
	}
	return s.note(ctx, id)
}

// DeleteNote removes a note; only its author or an administrator may.
func (s *Service) DeleteNote(ctx context.Context, id int64, a Actor) error {
	if err := s.owns(ctx, "notes", "author_user_id", id, a); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM notes WHERE id = $1`, id)
	return err
}

// owns checks that a may change row id of table, whose creator is in column.
func (s *Service) owns(ctx context.Context, table, column string, id int64, a Actor) error {
	var owner *int64
	if err := s.pool.QueryRow(ctx, `SELECT `+column+` FROM `+table+` WHERE id = $1`, id).Scan(&owner); err != nil {
		return mapErr(err, "")
	}
	if a.Admin || (owner != nil && *owner == a.UserID) {
		return nil
	}
	return ErrForbidden
}

func cleanLink(title, raw string) (string, string, error) {
	title = strings.TrimSpace(title)
	raw = strings.TrimSpace(raw)
	if title == "" || utf8.RuneCountInString(title) > maxTitleLen {
		return "", "", fmt.Errorf("%w: the title is required and has at most %d characters", ErrInvalid, maxTitleLen)
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || len(raw) > maxURLLen {
		return "", "", fmt.Errorf("%w: the link must be an http or https URL", ErrInvalid)
	}
	return title, raw, nil
}

const linkCols = `l.id, l.title, l.url, l.created_by, coalesce(nullif(u.display_name, ''), u.email), l.created_at`

// Links returns the documentation links of an element by title.
func (s *Service) Links(ctx context.Context, t Target) ([]Link, error) {
	if err := t.Validate(); err != nil {
		return nil, err
	}
	if err := s.exists(ctx, s.pool, t); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+linkCols+` FROM doc_links l LEFT JOIN users u ON u.id = l.created_by
		WHERE l.`+t.column()+` = $1 ORDER BY lower(l.title), l.id`, t.ID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Link, error) {
		var l Link
		err := r.Scan(&l.ID, &l.Title, &l.URL, &l.CreatedByID, &l.CreatedBy, &l.CreatedAt)
		return l, err
	})
}

// AddLink adds a documentation link to an element.
func (s *Service) AddLink(ctx context.Context, t Target, title, raw string, a Actor) (Link, error) {
	if err := t.Validate(); err != nil {
		return Link{}, err
	}
	title, raw, err := cleanLink(title, raw)
	if err != nil {
		return Link{}, err
	}
	var l Link
	err = s.pool.QueryRow(ctx, `INSERT INTO doc_links (`+t.column()+`, title, url, created_by) VALUES ($1, $2, $3, $4)
		RETURNING id, title, url, created_by, created_at`, t.ID, title, raw, a.UserID).
		Scan(&l.ID, &l.Title, &l.URL, &l.CreatedByID, &l.CreatedAt)
	return l, mapErr(err, "")
}

// DeleteLink removes a link; only whoever added it or an administrator may.
func (s *Service) DeleteLink(ctx context.Context, id int64, a Actor) error {
	if err := s.owns(ctx, "doc_links", "created_by", id, a); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM doc_links WHERE id = $1`, id)
	return err
}
