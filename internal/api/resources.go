package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/nachrivcost/cloudminati/internal/hierarchy"
	"github.com/nachrivcost/cloudminati/internal/search"
	"github.com/nachrivcost/cloudminati/internal/store"
)

func (a *api) resourceRoutes() []route {
	return []route{
		{"GET", "/search", anyUser, a.fair(a.search)},
		{"GET", "/resources/{id}", anyUser, a.getResource},
		{"GET", "/resources/{id}/events", anyUser, a.resourceEvents},
		{"GET", "/resources/{id}/inventory", anyUser, a.heavy(a.resourceInventory)},
		{"GET", "/clients/{id}/summary", anyUser, a.heavy(a.clientSummary)},
		{"GET", "/accounts/{id}/resources", anyUser, a.accountResources},
	}
}

func (a *api) search(w http.ResponseWriter, r *http.Request) {
	q, err := search.Parse(r.URL.Query().Get("q"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	page, err := a.Search.Search(r.Context(), q, search.Options{
		Limit: limit, Cursor: r.URL.Query().Get("cursor"), GroupBy: r.URL.Query().Get("group_by"),
	})
	if errors.Is(err, search.ErrBadCursor) || errors.Is(err, search.ErrTooManyCandidates) || errors.Is(err, search.ErrBadAttribute) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if errors.Is(err, search.ErrTooSlow) {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

type periodJSON struct {
	Value     string     `json:"value"`
	Kind      string     `json:"kind,omitempty"`
	ValidFrom time.Time  `json:"valid_from"`
	ValidTo   *time.Time `json:"valid_to"`
}

type versionJSON struct {
	Product   *string `json:"product"`
	Raw       *string `json:"raw"`
	Ecosystem *string `json:"ecosystem"`
	Precision *int32  `json:"precision"`
}

type resourceJSON struct {
	ID                int64           `json:"id"`
	Provider          string          `json:"provider"`
	ProviderType      string          `json:"provider_type"`
	NormalizedType    string          `json:"normalized_type"`
	NativeID          string          `json:"native_id"`
	ARN               string          `json:"arn_or_self_link"`
	Name              string          `json:"name"`
	Region            string          `json:"region"`
	State             string          `json:"state"`
	Version           *versionJSON    `json:"version"`
	Tags              json.RawMessage `json:"tags"`
	Attributes        json.RawMessage `json:"attributes"`
	IPs               []periodJSON    `json:"ips"`
	FQDNs             []periodJSON    `json:"fqdns"`
	FirstSeenAt       time.Time       `json:"first_seen_at"`
	CreatedAtProvider *time.Time      `json:"created_at_provider"`
	LastChangedAt     time.Time       `json:"last_changed_at"`
	DeletedAt         *time.Time      `json:"deleted_at"`
	// Reconstructed resources were rebuilt from audit events, with partial data.
	Reconstructed bool `json:"reconstructed"`
	// TrackingSince is the account's first sync: changes are recorded from then on.
	TrackingSince time.Time `json:"tracking_since"`
	// LastSyncAt is the last successful collection of the resource's scope.
	LastSyncAt *time.Time `json:"last_sync_at"`
	Client     *refJSON   `json:"client"`
	Project    *refJSON   `json:"project"`
	Account    refJSON    `json:"account"`
}

type refJSON struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	ExternalID string `json:"external_id,omitempty"`
}

func (a *api) getResource(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	d, err := a.Store.ResourceDetail(r.Context(), id)
	if err != nil {
		a.fail(w, r, notFound(err, "resource not found"))
		return
	}
	ips, err := a.Store.ResourceIPs(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	fqdns, err := a.Store.ResourceFQDNs(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	out := resourceJSON{
		ID: d.ID, Provider: d.Provider, ProviderType: d.ProviderType, NormalizedType: d.NormalizedType, NativeID: d.NativeID,
		ARN: d.ArnOrSelfLink, Name: d.Name, Region: d.Region, State: d.State, Tags: d.Tags, Attributes: d.Attributes,
		FirstSeenAt: d.FirstSeenAt, CreatedAtProvider: d.CreatedAtProvider, LastChangedAt: d.LastChangedAt, DeletedAt: d.DeletedAt,
		Reconstructed: d.Reconstructed, TrackingSince: d.TrackingSince,
		LastSyncAt: d.ScopeLastSuccessAt, Account: refJSON{ID: d.AccountID, Name: d.AccountName, ExternalID: d.AccountExternalID},
		IPs: []periodJSON{}, FQDNs: []periodJSON{},
	}
	if d.VersionRaw != nil {
		out.Version = &versionJSON{Product: d.VersionProduct, Raw: d.VersionRaw, Ecosystem: d.VersionEcosystem, Precision: d.VersionPrecision}
	}
	if d.ProjectID != nil {
		out.Project = &refJSON{ID: *d.ProjectID, Name: deref(d.ProjectName)}
	}
	if d.ClientID != nil {
		out.Client = &refJSON{ID: *d.ClientID, Name: deref(d.ClientName)}
	}
	for _, ip := range ips {
		out.IPs = append(out.IPs, periodJSON{Value: ip.Ip.String(), Kind: ip.Kind, ValidFrom: ip.ValidFrom, ValidTo: ip.ValidTo})
	}
	for _, f := range fqdns {
		out.FQDNs = append(out.FQDNs, periodJSON{Value: f.Fqdn, ValidFrom: f.ValidFrom, ValidTo: f.ValidTo})
	}
	writeJSON(w, http.StatusOK, out)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

type eventJSON struct {
	ID         int64           `json:"id"`
	OccurredAt time.Time       `json:"occurred_at"`
	DetectedAt time.Time       `json:"detected_at"`
	Kind       string          `json:"change_kind"`
	Field      *string         `json:"field"`
	OldValue   json.RawMessage `json:"old_value"`
	NewValue   json.RawMessage `json:"new_value"`
	Source     string          `json:"source"`
	authorJSON
}

// authorJSON is who made a change and why it is unknown.
type authorJSON struct {
	Attribution   string  `json:"attribution"`
	AuthorType    *string `json:"author_type"`
	AuthorID      *string `json:"author_id"`
	AuthorRole    *string `json:"author_role"`
	AuthorSession *string `json:"author_session"`
	UnknownReason *string `json:"unknown_reason"`
}

type eventsJSON struct {
	Events []eventJSON `json:"events"`
	Total  int64       `json:"total"`
}

const maxEvents = 200

type eventFilter struct {
	from, to      *time.Time
	limit, offset int32
}

// eventFilterOf reads from (inclusive) and to (exclusive), in RFC 3339, limit and offset.
func eventFilterOf(r *http.Request) (eventFilter, error) {
	f := eventFilter{limit: maxEvents}
	q := r.URL.Query()
	for name, dst := range map[string]**time.Time{"from": &f.from, "to": &f.to} {
		if v := q.Get(name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				return f, fmt.Errorf("%w: %s must be an RFC 3339 date and time", errBadRequest, name)
			}
			*dst = &t
		}
	}
	for name, dst := range map[string]*int32{"limit": &f.limit, "offset": &f.offset} {
		if v := q.Get(name); v != "" {
			n, err := strconv.ParseInt(v, 10, 32)
			if err != nil || n < 0 {
				return f, fmt.Errorf("%w: invalid %s", errBadRequest, name)
			}
			*dst = int32(n)
		}
	}
	if f.limit == 0 || f.limit > maxEvents {
		f.limit = maxEvents
	}
	return f, nil
}

func (a *api) resourceEvents(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	f, err := eventFilterOf(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	total, err := a.Store.CountResourceEvents(r.Context(), store.CountResourceEventsParams{ResourceID: id, Since: f.from, Until: f.to})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	evs, err := a.Store.ResourceEvents(r.Context(), store.ResourceEventsParams{ResourceID: id, Since: f.from, Until: f.to, Lim: f.limit, Skip: f.offset})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, eventsJSON{Total: total, Events: mapAll(evs, func(e store.ResourceEventsRow) eventJSON {
		return eventJSON{ID: e.ID, OccurredAt: e.OccurredAt, DetectedAt: e.DetectedAt, Kind: e.ChangeKind, Field: e.Field,
			OldValue: e.OldValue, NewValue: e.NewValue, Source: e.Source, authorJSON: authorJSON{
				Attribution: e.Attribution, AuthorType: e.AuthorType, AuthorID: e.AuthorID, AuthorRole: e.AuthorRole,
				AuthorSession: e.AuthorSession, UnknownReason: e.UnknownReason,
			}}
	})})
}

type summaryAccountJSON struct {
	accountJSON
	TypeCounts map[string]int64 `json:"type_counts"`
}

type summaryProjectJSON struct {
	projectJSON
	Accounts   []summaryAccountJSON `json:"accounts"`
	TypeCounts map[string]int64     `json:"type_counts"`
}

type summaryJSON struct {
	Client     clientJSON           `json:"client"`
	Projects   []summaryProjectJSON `json:"projects"`
	TypeCounts map[string]int64     `json:"type_counts"`
}

// clientSummary returns the projects of a client, their accounts with provider and resources per normalized type.
func (a *api) clientSummary(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	c, err := a.Hierarchy.GetClient(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	projects, err := a.Hierarchy.ListProjects(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	byProject, err := a.Store.ClientTypeCounts(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	byAccount, err := a.Store.AccountTypeCounts(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	out := summaryJSON{Client: toClient(c), Projects: []summaryProjectJSON{}, TypeCounts: map[string]int64{}}
	accCounts := map[int64]map[string]int64{}
	for _, row := range byAccount {
		if accCounts[row.AccountID] == nil {
			accCounts[row.AccountID] = map[string]int64{}
		}
		accCounts[row.AccountID][row.NormalizedType] = row.Count
	}
	for _, p := range projects {
		sp := summaryProjectJSON{projectJSON: toProject(p), Accounts: []summaryAccountJSON{}, TypeCounts: map[string]int64{}}
		for _, row := range byProject {
			if row.ProjectID == p.ID {
				sp.TypeCounts[row.NormalizedType] = row.Count
				out.TypeCounts[row.NormalizedType] += row.Count
			}
		}
		pid := p.ID
		accs, err := a.Hierarchy.ListAccounts(r.Context(), hierarchyFilter(&pid))
		if err != nil {
			a.fail(w, r, err)
			return
		}
		for _, acc := range accs {
			counts := accCounts[acc.ID]
			if counts == nil {
				counts = map[string]int64{}
			}
			sp.Accounts = append(sp.Accounts, summaryAccountJSON{accountJSON: toAccount(acc), TypeCounts: counts})
		}
		out.Projects = append(out.Projects, sp)
	}
	writeJSON(w, http.StatusOK, out)
}

type resourceRowJSON struct {
	ID             int64  `json:"id"`
	Name           string `json:"name"`
	NativeID       string `json:"native_id"`
	ProviderType   string `json:"provider_type"`
	NormalizedType string `json:"normalized_type"`
	Region         string `json:"region"`
	State          string `json:"state"`
}

type resourceListJSON struct {
	Resources []resourceRowJSON `json:"resources"`
	// After is the id to pass as after= for the next page, or 0 when there is none.
	After int64 `json:"after"`
}

// accountResources lists the active resources of an account, optionally of one normalized type.
func (a *api) accountResources(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	const pageSize = 100
	rows, err := a.Store.AccountResources(r.Context(), store.AccountResourcesParams{
		AccountID: id, NormalizedType: queryString(r, "type"), After: after, Lim: pageSize + 1,
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	out := resourceListJSON{Resources: []resourceRowJSON{}}
	for i, row := range rows {
		if i == pageSize {
			out.After = rows[i-1].ID
			break
		}
		out.Resources = append(out.Resources, resourceRowJSON{ID: row.ID, Name: row.Name, NativeID: row.NativeID,
			ProviderType: row.ProviderType, NormalizedType: row.NormalizedType, Region: row.Region, State: row.State})
	}
	writeJSON(w, http.StatusOK, out)
}

func hierarchyFilter(projectID *int64) hierarchy.AccountFilter {
	return hierarchy.AccountFilter{ProjectID: projectID}
}
