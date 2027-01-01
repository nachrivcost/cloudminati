// Package agents registers the host and cluster agents and turns their reports into the internal
// inventory. The same ingestion serves every transport.
package agents

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
	"github.com/nachrivcost/cloudminati/internal/scanner"
)

// Agent kinds.
const (
	KindHost    = agentapi.KindHost
	KindCluster = agentapi.KindCluster
)

// TokenPrefix marks agent tokens, so that leaked ones are easy to spot.
const TokenPrefix = "coa_"

var (
	// ErrNotFound is an unknown agent.
	ErrNotFound = errors.New("agent not found")
	// ErrConflict is a name already in use.
	ErrConflict = errors.New("an agent with that name already exists")
	// ErrUnauthorized covers unknown and revoked tokens alike.
	ErrUnauthorized = errors.New("invalid or revoked agent token")
)

// Agent is a registered agent, without its token.
type Agent struct {
	ID          int64   `json:"id"`
	Kind        string  `json:"kind"`
	Name        string  `json:"name"`
	Transport   string  `json:"transport"`
	TokenPrefix *string `json:"token_prefix"`
	Privileged  bool    `json:"privileged"`
	Restricted  bool    `json:"restricted"`
	// PullSecrets means the cluster agent reads imagePullSecrets.
	PullSecrets bool `json:"pull_secrets"`
	// ClientID limits automatic linking to the accounts of one client.
	ClientID     *int64     `json:"client_id"`
	ClientName   *string    `json:"client_name"`
	ResourceID   *int64     `json:"resource_id"`
	ResourceName *string    `json:"resource_name"`
	AgentVersion *string    `json:"agent_version"`
	LastReportAt *time.Time `json:"last_report_at"`
	// LinkMode is auto or manual; LinkNote says why an agent is not linked.
	LinkMode *string `json:"link_mode"`
	LinkNote *string `json:"link_note"`
	// LastError is why the last report from a bucket was rejected.
	LastError *string    `json:"last_error"`
	RevokedAt *time.Time `json:"revoked_at"`
	CreatedAt time.Time  `json:"created_at"`
	// State is never, active, stale or revoked; set by List and Get.
	State string `json:"state"`
}

// Requester records an image and queues its scan, or stores the inventory of an image scanned on
// a host (scanner.Service).
type Requester interface {
	// AgentBudget is how many scans the agent may still queue; RequestFor records an image and
	// queues its scan if queue is set.
	AgentBudget(ctx context.Context, agentID int64) (int, error)
	RequestFor(ctx context.Context, agentID int64, ref scanner.Ref, tag string, queue bool) (id int64, queued bool, err error)
	StoreLocalImage(ctx context.Context, agentID int64, localID, repository string, items []scanner.Item) (int64, error)
	StoreAgentImage(ctx context.Context, agentID int64, ref scanner.Ref, items []scanner.Item, osName, osVersion, agentVersion string) (int64, error)
}

// Service manages agents and ingests their reports.
type Service struct {
	pool  *pgxpool.Pool
	scans Requester
	now   func() time.Time
	// mailbox bounds the reports from buckets held in memory at once.
	mailbox chan struct{}
}

// New returns a Service.
func New(pool *pgxpool.Pool, scans Requester) *Service {
	return &Service{pool: pool, scans: scans, now: time.Now, mailbox: make(chan struct{}, 2)}
}

const agentCols = `id, kind, name, transport, token_prefix, privileged, restricted, pull_secrets, client_id, (SELECT c.name FROM clients c WHERE c.id = client_id), resource_id, (SELECT coalesce(r.name, r.native_id) FROM resources r WHERE r.id = resource_id), agent_version, last_report_at, link_mode, link_note, last_error, revoked_at, created_at`

func scanAgent(row pgx.Row) (Agent, error) {
	var a Agent
	err := row.Scan(&a.ID, &a.Kind, &a.Name, &a.Transport, &a.TokenPrefix, &a.Privileged, &a.Restricted, &a.PullSecrets, &a.ClientID, &a.ClientName, &a.ResourceID, &a.ResourceName, &a.AgentVersion,
		&a.LastReportAt, &a.LinkMode, &a.LinkNote, &a.LastError, &a.RevokedAt, &a.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Agent{}, ErrNotFound
	}
	return a, err
}

func hashToken(t string) []byte {
	h := sha256.Sum256([]byte(t))
	return h[:]
}

// Create registers an HTTPS agent and returns its token, which is never shown again.
func (s *Service) Create(ctx context.Context, kind, name string, by *int64) (Agent, string, error) {
	return s.CreateFor(ctx, kind, name, nil, by)
}

// CreateFor is Create with the client the agent belongs to: it only links automatically to
// machines and clusters of that client's accounts. Nil means any account.
func (s *Service) CreateFor(ctx context.Context, kind, name string, clientID, by *int64) (Agent, string, error) {
	name = strings.TrimSpace(name)
	if kind != KindHost && kind != KindCluster {
		return Agent{}, "", invalid("kind must be host or cluster")
	}
	if err := text("name", name, maxText, true); err != nil {
		return Agent{}, "", err
	}
	token := TokenPrefix + rand.Text() + rand.Text()
	a, err := scanAgent(s.pool.QueryRow(ctx, `INSERT INTO agents (kind, name, token_hash, token_prefix, created_by, client_id)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING `+agentCols, kind, name, hashToken(token), token[:len(TokenPrefix)+6], by, clientID))
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return Agent{}, "", ErrConflict
	}
	if errors.As(err, &pgErr) && pgErr.Code == "23503" {
		return Agent{}, "", invalid("client %d does not exist", *clientID)
	}
	return a, token, err
}

// List returns every agent, newest first.
func (s *Service) List(ctx context.Context) ([]Agent, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+agentCols+" FROM agents ORDER BY id DESC")
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Agent, error) { return scanAgent(r) })
	if err != nil {
		return nil, err
	}
	hours, err := s.StaleHours(ctx)
	if err != nil {
		return nil, err
	}
	for i := range list {
		list[i].State = state(list[i], time.Duration(hours)*time.Hour, s.now())
	}
	return list, nil
}

// Get returns one agent.
func (s *Service) Get(ctx context.Context, id int64) (Agent, error) {
	a, err := scanAgent(s.pool.QueryRow(ctx, "SELECT "+agentCols+" FROM agents WHERE id = $1", id))
	if err != nil {
		return Agent{}, err
	}
	hours, err := s.StaleHours(ctx)
	if err != nil {
		return Agent{}, err
	}
	a.State = state(a, time.Duration(hours)*time.Hour, s.now())
	return a, nil
}

// Revoke disables an agent at once: its token stops working on the next request. Its
// data is no longer trusted, so it is unlinked and its inventory leaves the machine.
func (s *Service) Revoke(ctx context.Context, id int64) (Agent, error) {
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		var kind string
		var res *int64
		err := tx.QueryRow(ctx, "SELECT kind, resource_id FROM agents WHERE id = $1 FOR UPDATE", id).Scan(&kind, &res)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if res != nil {
			if err := unapply(ctx, tx, id, kind, *res); err != nil {
				return err
			}
		}
		if err := dropRequests(ctx, tx, id, s.now()); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM certificate_locations WHERE agent_id = $1", id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM certificates WHERE agent_id = $1", id); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE agents SET revoked_at = coalesce(revoked_at, $2), resource_id = NULL, link_mode = NULL,
			link_note = NULL WHERE id = $1`, id, s.now())
		return err
	})
	if err != nil {
		return Agent{}, err
	}
	return s.Get(ctx, id)
}

// dropRequests removes the images of a revoked agent: its own and those that only wait for a scan it asked for.
func dropRequests(ctx context.Context, db scanner.DB, id int64, now time.Time) error {
	if _, err := db.Exec(ctx, "DELETE FROM images WHERE agent_id = $1", id); err != nil {
		return err
	}
	_, err := db.Exec(ctx, "DELETE FROM images i WHERE "+unusedPending, id, now)
	return err
}

// unusedPending are the images that only this agent asked for before $2, still without a scan.
const unusedPending = `i.requested_by = $1 AND i.scan_status = 'pending' AND i.last_seen_at <= $2
	AND NOT EXISTS (SELECT 1 FROM image_usages u WHERE u.image_id = i.id)`

// Authenticate returns the active agent of a token.
func (s *Service) Authenticate(ctx context.Context, token string) (Agent, error) {
	if !strings.HasPrefix(token, TokenPrefix) {
		return Agent{}, ErrUnauthorized
	}
	a, err := scanAgent(s.pool.QueryRow(ctx, "SELECT "+agentCols+" FROM agents WHERE token_hash = $1 AND revoked_at IS NULL", hashToken(token)))
	if errors.Is(err, ErrNotFound) {
		return Agent{}, ErrUnauthorized
	}
	return a, err
}

// Outcome is what an ingestion did with a report.
type Outcome string

// Outcomes of Ingest.
const (
	Applied   Outcome = "applied"   // stored and applied to the linked resource
	Stored    Outcome = "stored"    // stored; applied once the agent is linked to a resource
	Duplicate Outcome = "duplicate" // same report_id as the last one: nothing changed
	Outdated  Outcome = "outdated"  // collected before the stored snapshot: ignored
)

// Ingest validates a report of the agent and makes it its current snapshot, replacing the previous
// one atomically. Sending the same report twice changes nothing.
func (s *Service) Ingest(ctx context.Context, agentID int64, rep Report) (Outcome, error) {
	ctx, cancel := context.WithTimeout(ctx, ingestTimeout)
	defer cancel()
	a, err := s.Get(ctx, agentID)
	if err != nil {
		return "", err
	}
	if a.RevokedAt != nil {
		return "", ErrUnauthorized
	}
	if err := Validate(&rep, a.Kind, s.now()); err != nil {
		return "", err
	}
	var lastID *string
	var collected *time.Time
	const last = "SELECT last_report_id::text, collected_at FROM agents WHERE id = $1"
	if err := s.pool.QueryRow(ctx, last, agentID).Scan(&lastID, &collected); err != nil {
		return "", err
	}
	// Before any work, and again below with the agent locked.
	if out := repeated(rep, lastID, collected); out != "" {
		return out, nil
	}
	start := s.now()
	images, err := s.requestImages(ctx, agentID, rep)
	if err != nil {
		return "", err
	}
	// Without the HTML escapes, which turn one byte into six.
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(rep); err != nil {
		return "", err
	}
	var out Outcome
	err = scanner.RetryTx(ctx, s.pool, func(tx pgx.Tx) error {
		var resourceID *int64
		var revoked *time.Time
		var mode *string
		err := tx.QueryRow(ctx, `SELECT last_report_id::text, collected_at, resource_id, revoked_at, link_mode FROM agents WHERE id = $1 FOR UPDATE`,
			agentID).Scan(&lastID, &collected, &resourceID, &revoked, &mode)
		if err != nil {
			return err
		}
		if revoked != nil {
			return ErrUnauthorized
		}
		if out = repeated(rep, lastID, collected); out != "" {
			return nil
		}
		now := s.now()
		if _, err := tx.Exec(ctx, `UPDATE agents SET last_report_id = $2, last_report_at = $3, collected_at = $4, agent_version = $5,
			privileged = $6, restricted = $7, pull_secrets = $8 WHERE id = $1`, agentID, rep.ReportID, now, rep.CollectedAt, rep.AgentVersion,
			rep.Privileged, rep.Restricted, rep.PullSecrets); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO agent_snapshots (agent_id, report, received_at) VALUES ($1, $2, $3)
			ON CONFLICT (agent_id) DO UPDATE SET report = EXCLUDED.report, received_at = EXCLUDED.received_at`, agentID, body.Bytes(), now); err != nil {
			return err
		}
		out = Stored
		if resourceID == nil && (mode == nil || *mode == "auto") {
			if resourceID, err = autoLink(ctx, tx, agentID, rep); err != nil {
				return err
			}
		}
		if resourceID != nil {
			out = Applied
			if err := apply(ctx, tx, agentID, a.Kind, *resourceID, rep, images); err != nil {
				return err
			}
		}
		if err := dropImages(ctx, tx, agentID, rep, start.Add(-time.Hour)); err != nil {
			return err
		}
		// Last: it locks the rows of certificates that other agents have too.
		return applyCertificates(ctx, tx, agentID, rep)
	})
	// Revoked meanwhile: what requestImages wrote after that goes too.
	if errors.Is(err, ErrUnauthorized) {
		err = errors.Join(err, dropRequests(context.WithoutCancel(ctx), s.pool, agentID, s.now()))
	}
	return out, err
}

// ingestTimeout bounds the work of one report.
const ingestTimeout = 5 * time.Minute

// repeated tells whether a report brings nothing over the last one, or "".
func repeated(rep Report, lastID *string, collected *time.Time) Outcome {
	switch {
	case lastID != nil && *lastID == rep.ReportID:
		return Duplicate
	case collected != nil && !rep.CollectedAt.After(*collected):
		return Outdated
	}
	return ""
}

// dropImages removes the images that only the previous reports of the agent named: those built on
// its host, and those still waiting for a scan that nobody has asked for since before.
func dropImages(ctx context.Context, tx pgx.Tx, agentID int64, rep Report, before time.Time) error {
	if rep.Kind == KindHost {
		local := []string{}
		for _, c := range rep.Containers {
			if c.LocalImageID != "" {
				local = append(local, c.LocalImageID)
			}
		}
		if _, err := tx.Exec(ctx, "DELETE FROM images WHERE agent_id = $1 AND registry = 'local' AND digest <> ALL($2)", agentID, local); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, "DELETE FROM images i WHERE "+unusedPending, agentID, before)
	return err
}

// maxImagesPerReport bounds the scans one report can queue.
const maxImagesPerReport = agentapi.MaxDistinctImages

// requestImages records every image of the report and queues the scans it lacks.
func (s *Service) requestImages(ctx context.Context, agentID int64, rep Report) (map[string]int64, error) {
	budget, err := s.scans.AgentBudget(ctx, agentID)
	if err != nil {
		return nil, err
	}
	ids := map[string]int64{}
	add := func(ref, tag string) error {
		if _, ok := ids[ref]; ok {
			return nil
		}
		if len(ids) >= maxImagesPerReport {
			return invalid("the report has more than %d distinct images", maxImagesPerReport)
		}
		r, err := scanner.ParseRef(ref)
		if err != nil {
			return invalid("%v", err)
		}
		id, queued, err := s.scans.RequestFor(ctx, agentID, r, tag, budget > 0)
		if err != nil {
			return fmt.Errorf("record image %s: %w", ref, err)
		}
		if queued {
			budget--
		}
		ids[ref] = id
		return nil
	}
	for _, c := range rep.Containers {
		if c.Image == "" {
			if c.LocalImageID != "" && len(c.Packages) > 0 {
				if err := s.storeLocal(ctx, agentID, c, ids); err != nil {
					return nil, err
				}
			}
			continue
		}
		if err := add(c.Image, c.Tag); err != nil {
			return nil, err
		}
	}
	for _, w := range rep.Workloads {
		for _, c := range w.Containers {
			if err := add(c.Image, c.Tag); err != nil {
				return nil, err
			}
		}
	}
	if rep.Kind == KindCluster {
		if err := s.agentScans(ctx, agentID, rep, ids); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

// agentScans stores the images the agent scanned with a pull secret, as its own, and points the
// workloads at them where the instance cannot read the image itself: the instance's scan
// wins whenever it has, or may still have, one.
func (s *Service) agentScans(ctx context.Context, agentID int64, rep Report, ids map[string]int64) error {
	own := map[string]int64{}
	digests := make([]string, 0, len(rep.ImageScans))
	for _, sc := range rep.ImageScans {
		ref, err := scanner.ParseRef(sc.Image)
		if err != nil {
			return invalid("%v", err)
		}
		items := make([]scanner.Item, 0, len(sc.Packages))
		for _, p := range sc.Packages {
			if it, ok := scanner.Normalize(scanner.Item{Ecosystem: p.Ecosystem, Name: p.Name, Display: p.Name, Kind: p.Kind,
				Version: p.Version, Location: p.Location}); ok {
				items = append(items, it)
			}
		}
		id, err := s.scans.StoreAgentImage(ctx, agentID, ref, items, sc.OSName, sc.OSVersion, rep.AgentVersion)
		if err != nil {
			return fmt.Errorf("store image %s scanned by the agent: %w", sc.Image, err)
		}
		own[sc.Image] = id
		digests = append(digests, ref.Digest)
	}
	// Scans the agent no longer sends describe nothing the cluster runs.
	if _, err := s.pool.Exec(ctx, "DELETE FROM images WHERE agent_id = $1 AND digest <> ALL($2)", agentID, digests); err != nil {
		return err
	}
	if len(own) == 0 {
		return nil
	}
	shared := make([]int64, 0, len(own))
	for ref := range own {
		shared = append(shared, ids[ref])
	}
	rows, err := s.pool.Query(ctx, "SELECT id FROM images WHERE id = ANY($1) AND scan_status IN ('inaccessible', 'scan_failed')", shared)
	if err != nil {
		return err
	}
	unread, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	for ref, id := range own {
		if slices.Contains(unread, ids[ref]) {
			ids[ref] = id
		}
	}
	return nil
}

// storeLocal stores the inventory of an image built on the host, scanned there in privileged
// mode, once per image id; ids maps the container's empty Image to it via its local id.
func (s *Service) storeLocal(ctx context.Context, agentID int64, c agentapi.Container, ids map[string]int64) error {
	key := "local:" + c.LocalImageID
	if _, ok := ids[key]; ok {
		return nil
	}
	items := make([]scanner.Item, 0, len(c.Packages))
	for _, p := range c.Packages {
		if it, ok := scanner.Normalize(scanner.Item{Ecosystem: p.Ecosystem, Name: p.Name, Display: p.Name, Kind: p.Kind,
			Version: p.Version, Location: p.Location}); ok {
			items = append(items, it)
		}
	}
	repo, _, _ := strings.Cut(c.Tag, ":")
	id, err := s.scans.StoreLocalImage(ctx, agentID, c.LocalImageID, repo, items)
	if err != nil {
		return fmt.Errorf("store local image %s: %w", c.LocalImageID, err)
	}
	ids[key] = id
	return nil
}

// Link associates the agent with its machine or cluster, or unlinks it with nil. The inventory
// moves with it: the stored snapshot is applied to the new resource at once. A manual link, or
// unlink, is never changed automatically; AutoLink gives the choice back to the identity hints.
func (s *Service) Link(ctx context.Context, agentID int64, resourceID *int64) (Agent, error) {
	a, err := s.Get(ctx, agentID)
	if err != nil {
		return Agent{}, err
	}
	err = scanner.RetryTx(ctx, s.pool, func(tx pgx.Tx) error {
		current, revoked, err := lock(ctx, tx, agentID)
		if err != nil {
			return err
		}
		if revoked && resourceID != nil {
			return errRevoked()
		}
		if resourceID != nil {
			var typ string
			err := tx.QueryRow(ctx, "SELECT normalized_type FROM resources WHERE id = $1 AND deleted_at IS NULL", *resourceID).Scan(&typ)
			if errors.Is(err, pgx.ErrNoRows) {
				return invalid("resource %d does not exist or is deleted", *resourceID)
			}
			if err != nil {
				return err
			}
			if want := map[string]string{KindHost: "vm", KindCluster: "k8s_cluster"}[a.Kind]; typ != want {
				return invalid("a %s agent links to a %s resource, not %s", a.Kind, want, typ)
			}
			var other string
			err = tx.QueryRow(ctx, "SELECT name FROM agents WHERE resource_id = $1 AND id <> $2", *resourceID, agentID).Scan(&other)
			if err == nil {
				return invalid("resource %d is already linked to agent %q", *resourceID, other)
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		if current != nil {
			if err := unapply(ctx, tx, agentID, a.Kind, *current); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, "UPDATE agents SET resource_id = $2, link_mode = 'manual', link_note = NULL WHERE id = $1", agentID, resourceID); err != nil {
			return err
		}
		if resourceID == nil {
			return nil
		}
		var body []byte
		err = tx.QueryRow(ctx, "SELECT report FROM agent_snapshots WHERE agent_id = $1", agentID).Scan(&body)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var rep Report
		if err := json.Unmarshal(body, &rep); err != nil {
			return err
		}
		images, err := s.requestImages(ctx, agentID, rep)
		if err != nil {
			return err
		}
		return apply(ctx, tx, agentID, a.Kind, *resourceID, rep, images)
	})
	if err != nil {
		return Agent{}, err
	}
	return s.Get(ctx, agentID)
}

// lock holds the agent for a change of its link, without blocking the rows that refer to it.
func lock(ctx context.Context, tx pgx.Tx, agentID int64) (resourceID *int64, revoked bool, err error) {
	err = tx.QueryRow(ctx, "SELECT resource_id, revoked_at IS NOT NULL FROM agents WHERE id = $1 FOR NO KEY UPDATE", agentID).Scan(&resourceID, &revoked)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return resourceID, revoked, err
}

func errRevoked() error { return invalid("the agent is revoked: its data is not trusted") }

// AutoLink drops a manual choice and links the agent from its last report, if it matches one
// machine unambiguously.
func (s *Service) AutoLink(ctx context.Context, agentID int64) (Agent, error) {
	a, err := s.Get(ctx, agentID)
	if err != nil {
		return Agent{}, err
	}
	err = scanner.RetryTx(ctx, s.pool, func(tx pgx.Tx) error {
		current, revoked, err := lock(ctx, tx, agentID)
		if err != nil {
			return err
		}
		if revoked {
			return errRevoked()
		}
		if current != nil {
			if err := unapply(ctx, tx, agentID, a.Kind, *current); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, "UPDATE agents SET resource_id = NULL, link_mode = NULL, link_note = NULL WHERE id = $1", agentID); err != nil {
			return err
		}
		var body []byte
		err = tx.QueryRow(ctx, "SELECT report FROM agent_snapshots WHERE agent_id = $1", agentID).Scan(&body)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var rep Report
		if err := json.Unmarshal(body, &rep); err != nil {
			return err
		}
		id, err := autoLink(ctx, tx, agentID, rep)
		if err != nil || id == nil {
			return err
		}
		images, err := s.requestImages(ctx, agentID, rep)
		if err != nil {
			return err
		}
		return apply(ctx, tx, agentID, a.Kind, *id, rep, images)
	})
	if err != nil {
		return Agent{}, err
	}
	return s.Get(ctx, agentID)
}
