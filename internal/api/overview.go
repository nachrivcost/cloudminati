package api

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nachrivcost/cloudminati/internal/certificates"
	"github.com/nachrivcost/cloudminati/internal/cryptography"
	"github.com/nachrivcost/cloudminati/internal/store"
)

func (a *api) overviewRoutes() []route {
	return []route{
		{"GET", "/overview", anyUser, a.heavy(a.overview(scopeGlobal))},
		{"GET", "/clients/{id}/overview", anyUser, a.heavy(a.overview(scopeClient))},
		{"GET", "/projects/{id}/overview", anyUser, a.heavy(a.overview(scopeProject))},
		{"GET", "/accounts/{id}/overview", anyUser, a.heavy(a.overview(scopeAccount))},
		{"GET", "/account-list", anyUser, a.heavy(a.accountList)},
	}
}

type accountRowJSON struct {
	ID             int64       `json:"id"`
	Name           string      `json:"name"`
	ExternalID     string      `json:"external_id"`
	Provider       string      `json:"provider"`
	Status         string      `json:"status"`
	LastSyncAt     *time.Time  `json:"last_sync_at"`
	LastSyncStatus *string     `json:"last_sync_status"`
	Problem        bool        `json:"problem"`
	Resources      int64       `json:"resources"`
	Client         nameRefJSON `json:"client"`
	Project        nameRefJSON `json:"project"`
}

type nameRefJSON struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// accountList lists the linked accounts with the overview's rules, so its counts match the overview's.
// Filters: client_id, project_id, provider and problems=true.
func (a *api) accountList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var f store.OverviewAccountsParams
	for key, dst := range map[string]**int64{"client_id": &f.ClientID, "project_id": &f.ProjectID} {
		if v := q.Get(key); v != "" {
			id, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				writeError(w, http.StatusBadRequest, key+" must be a number")
				return
			}
			*dst = &id
		}
	}
	accounts, err := a.Store.OverviewAccounts(r.Context(), f)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	aggs, err := a.aggs(r.Context(), f)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	resources := map[int64]int64{}
	for _, c := range aggs.counts {
		resources[c.AccountID] += c.Count
	}
	out := []accountRowJSON{}
	for _, acc := range accounts {
		bad := acc.Status != "disabled" && problem(acc.Status, acc.LastSyncStatus)
		if (q.Get("provider") != "" && acc.Provider != q.Get("provider")) || (q.Get("problems") == "true" && !bad) {
			continue
		}
		out = append(out, accountRowJSON{
			ID: acc.ID, Name: acc.Name, ExternalID: acc.ExternalID, Provider: acc.Provider, Status: acc.Status,
			LastSyncAt: acc.LastSyncAt, LastSyncStatus: acc.LastSyncStatus, Problem: bad, Resources: resources[acc.ID],
			Client: nameRefJSON{ID: acc.ClientID, Name: acc.ClientName}, Project: nameRefJSON{ID: acc.ProjectID, Name: acc.ProjectName},
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// overviewVersions bounds the managed versions listed in an overview.
const overviewVersions = 60

const (
	scopeGlobal  = "global"
	scopeClient  = "client"
	scopeProject = "project"
	scopeAccount = "account"
)

type scopeRefJSON struct {
	Scope string `json:"scope"`
	ID    int64  `json:"id"`
	Name  string `json:"name"`
}

type providerShareJSON struct {
	Provider  string `json:"provider"`
	Accounts  int64  `json:"accounts"`
	Resources int64  `json:"resources"`
}

type problemJSON struct {
	Account        scopeRefJSON `json:"account"`
	Client         string       `json:"client"`
	Project        string       `json:"project"`
	Status         string       `json:"status"`
	LastSyncStatus *string      `json:"last_sync_status"`
	LastSyncAt     *time.Time   `json:"last_sync_at"`
}

type healthJSON struct {
	OK         int64         `json:"ok"`
	Problems   int64         `json:"problems"`
	Disabled   int64         `json:"disabled"`
	NeverSync  int64         `json:"never_synced"`
	OldestSync *time.Time    `json:"oldest_sync_at"`
	Accounts   []problemJSON `json:"problem_accounts"`
	// Oldest are the healthy accounts whose data is the oldest, oldest first.
	Oldest []problemJSON `json:"oldest_accounts"`
}

type typeCountJSON struct {
	Type  string `json:"type"`
	Count int64  `json:"count"`
}

type versionCountJSON struct {
	Type      string `json:"type"`
	Product   string `json:"product"`
	Ecosystem string `json:"ecosystem"`
	Version   string `json:"version"`
	Count     int64  `json:"count"`
}

type childJSON struct {
	ID         int64            `json:"id"`
	Name       string           `json:"name"`
	Provider   string           `json:"provider,omitempty"`
	ExternalID string           `json:"external_id,omitempty"`
	Status     string           `json:"status,omitempty"`
	Accounts   int64            `json:"accounts"`
	Problems   int64            `json:"problems"`
	Resources  int64            `json:"resources"`
	OldestSync *time.Time       `json:"oldest_sync_at"`
	Types      map[string]int64 `json:"types"`
}

type changeJSON struct {
	ID           int64        `json:"id"`
	OccurredAt   time.Time    `json:"occurred_at"`
	Kind         string       `json:"change_kind"`
	Field        *string      `json:"field"`
	ResourceID   int64        `json:"resource_id"`
	ResourceName string       `json:"resource_name"`
	Type         string       `json:"normalized_type"`
	Account      scopeRefJSON `json:"account"`
	Source       string       `json:"source"`
	authorJSON
}

type overviewJSON struct {
	Scope string         `json:"scope"`
	Path  []scopeRefJSON `json:"path"`
	// Account carries the scope's own account; only set at account scope.
	Account   *accountJSON        `json:"account,omitempty"`
	Clients   int64               `json:"clients"`
	Projects  int64               `json:"projects"`
	Accounts  int64               `json:"accounts"`
	Pending   int64               `json:"pending_accounts"`
	Resources int64               `json:"resources"`
	Providers []providerShareJSON `json:"providers"`
	Health    healthJSON          `json:"health"`
	Types     []typeCountJSON     `json:"types"`
	Versions  []versionCountJSON  `json:"versions"`
	ChildKind string              `json:"child_kind,omitempty"`
	Children  []childJSON         `json:"children"`
	Changes   []changeJSON        `json:"changes"`
	// TrackingSince is the first sync of an account (account scope only): changes are recorded from then on.
	TrackingSince *time.Time `json:"tracking_since,omitempty"`
	// Certificates are the figures of the certificate inventory of the scope.
	Certificates *certificates.Counts `json:"certificates,omitempty"`
	// Crypto are the figures of the cryptographic inventory of the scope.
	Crypto *cryptography.Counts `json:"crypto,omitempty"`
}

// problem reports whether an account needs attention: no access, gone from its organization or a failed last sync.
func problem(status string, last *string) bool {
	if status == "no_access" || status == "removed_from_org" {
		return true
	}
	return last != nil && (*last == "error" || *last == "partial" || *last == "no_access")
}

// overview is the summary of one level of the hierarchy, or of the whole instance.
func (a *api) overview(scope string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		out, err := a.buildOverview(r, scope)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}
}

func (a *api) buildOverview(r *http.Request, scope string) (*overviewJSON, error) {
	ctx := r.Context()
	out := &overviewJSON{Scope: scope, Path: []scopeRefJSON{}, Providers: []providerShareJSON{}, Types: []typeCountJSON{},
		Versions: []versionCountJSON{}, Children: []childJSON{}, Changes: []changeJSON{}, Health: healthJSON{Accounts: []problemJSON{}, Oldest: []problemJSON{}}}
	var f store.OverviewAccountsParams
	if scope != scopeGlobal {
		id, err := pathID(r, "id")
		if err != nil {
			return nil, err
		}
		if err := a.scopePath(ctx, out, scope, id, &f); err != nil {
			return nil, err
		}
	}
	accounts, err := a.Store.OverviewAccounts(ctx, f)
	if err != nil {
		return nil, err
	}
	aggs, err := a.aggs(ctx, f)
	if err != nil {
		return nil, err
	}
	changes, err := a.Store.OverviewChanges(ctx, store.OverviewChangesParams{ClientID: f.ClientID, ProjectID: f.ProjectID, AccountID: f.AccountID, Lim: 8})
	if err != nil {
		return nil, err
	}
	if scope == scopeAccount {
		since, err := a.Store.AccountTrackingSince(ctx, *f.AccountID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		out.TrackingSince = since
	}

	perAccount := map[int64]map[string]int64{}
	types := map[string]int64{}
	for _, c := range aggs.counts {
		if perAccount[c.AccountID] == nil {
			perAccount[c.AccountID] = map[string]int64{}
		}
		perAccount[c.AccountID][c.NormalizedType] += c.Count
		types[c.NormalizedType] += c.Count
		out.Resources += c.Count
	}
	for t, n := range types {
		out.Types = append(out.Types, typeCountJSON{Type: t, Count: n})
	}
	sort.Slice(out.Types, func(i, j int) bool {
		if out.Types[i].Count != out.Types[j].Count {
			return out.Types[i].Count > out.Types[j].Count
		}
		return out.Types[i].Type < out.Types[j].Type
	})

	children := map[int64]*childJSON{}
	var order []int64
	providers := map[string]*providerShareJSON{}
	projects := map[int64]bool{}
	for _, acc := range accounts {
		projects[acc.ProjectID] = true
		out.Accounts++
		total := sum(perAccount[acc.ID])
		p := providers[acc.Provider]
		if p == nil {
			p = &providerShareJSON{Provider: acc.Provider}
			providers[acc.Provider] = p
		}
		p.Accounts++
		p.Resources += total

		bad := problem(acc.Status, acc.LastSyncStatus)
		switch {
		case acc.Status == "disabled":
			out.Health.Disabled++
		case bad:
			out.Health.Problems++
			out.Health.Accounts = append(out.Health.Accounts, problemJSON{
				Account: scopeRefJSON{Scope: scopeAccount, ID: acc.ID, Name: acc.Name}, Client: acc.ClientName, Project: acc.ProjectName,
				Status: acc.Status, LastSyncStatus: acc.LastSyncStatus, LastSyncAt: acc.LastSyncAt,
			})
		case acc.LastSyncAt == nil:
			out.Health.NeverSync++
		default:
			out.Health.OK++
			out.Health.Oldest = append(out.Health.Oldest, problemJSON{
				Account: scopeRefJSON{Scope: scopeAccount, ID: acc.ID, Name: acc.Name}, Client: acc.ClientName, Project: acc.ProjectName,
				Status: acc.Status, LastSyncStatus: acc.LastSyncStatus, LastSyncAt: acc.LastSyncAt,
			})
		}
		if acc.Status != "disabled" && acc.LastSyncAt != nil && (out.Health.OldestSync == nil || acc.LastSyncAt.Before(*out.Health.OldestSync)) {
			out.Health.OldestSync = acc.LastSyncAt
		}

		key, name := acc.ID, acc.Name
		switch scope {
		case scopeGlobal:
			key, name = acc.ClientID, acc.ClientName
		case scopeClient:
			key, name = acc.ProjectID, acc.ProjectName
		case scopeAccount:
			continue
		}
		ch := children[key]
		if ch == nil {
			ch = &childJSON{ID: key, Name: name, Types: map[string]int64{}}
			if scope == scopeProject {
				ch.Provider, ch.ExternalID, ch.Status = acc.Provider, acc.ExternalID, acc.Status
			}
			children[key] = ch
			order = append(order, key)
		}
		ch.Accounts++
		if bad {
			ch.Problems++
		}
		ch.Resources += total
		for t, n := range perAccount[acc.ID] {
			ch.Types[t] += n
		}
		if acc.Status != "disabled" && acc.LastSyncAt != nil && (ch.OldestSync == nil || acc.LastSyncAt.Before(*ch.OldestSync)) {
			ch.OldestSync = acc.LastSyncAt
		}
	}
	sort.SliceStable(out.Health.Oldest, func(i, j int) bool { return out.Health.Oldest[i].LastSyncAt.Before(*out.Health.Oldest[j].LastSyncAt) })
	if len(out.Health.Oldest) > 3 {
		out.Health.Oldest = out.Health.Oldest[:3]
	}
	for _, p := range providers {
		out.Providers = append(out.Providers, *p)
	}
	sort.Slice(out.Providers, func(i, j int) bool { return out.Providers[i].Resources > out.Providers[j].Resources })
	out.Projects = int64(len(projects))

	// Clients and projects with no accounts yet still belong to the overview.
	if err := a.emptyChildren(ctx, out, scope, f, children, &order); err != nil {
		return nil, err
	}
	for _, id := range order {
		out.Children = append(out.Children, *children[id])
	}
	if a.Certificates != nil {
		c, err := a.Certificates.Counts(ctx, certificates.Scope{ClientID: f.ClientID, ProjectID: f.ProjectID, AccountID: f.AccountID})
		if err != nil {
			return nil, err
		}
		out.Certificates = &c
	}
	if a.Crypto != nil {
		c, err := a.Crypto.Counts(ctx, cryptography.Scope{ClientID: f.ClientID, ProjectID: f.ProjectID, AccountID: f.AccountID})
		if err != nil {
			return nil, err
		}
		out.Crypto = &c
	}
	for _, v := range aggs.versions {
		out.Versions = append(out.Versions, versionCountJSON{Type: v.NormalizedType, Product: v.Product, Ecosystem: v.Ecosystem, Version: v.Version, Count: v.Count})
	}
	for _, c := range changes {
		out.Changes = append(out.Changes, changeJSON{ID: c.ID, OccurredAt: c.OccurredAt, Kind: c.ChangeKind, Field: c.Field, ResourceID: c.ResourceID,
			ResourceName: firstNonEmpty(c.ResourceName, c.NativeID), Type: c.NormalizedType, Account: scopeRefJSON{Scope: scopeAccount, ID: c.AccountID, Name: c.AccountName},
			Source: c.Source, authorJSON: authorJSON{
				Attribution: c.Attribution, AuthorType: c.AuthorType, AuthorID: c.AuthorID, AuthorRole: c.AuthorRole,
				AuthorSession: c.AuthorSession, UnknownReason: c.UnknownReason,
			}})
	}
	return out, nil
}

// scopePath fills the breadcrumb and the account filter for a non-global scope.
func (a *api) scopePath(ctx context.Context, out *overviewJSON, scope string, id int64, f *store.OverviewAccountsParams) error {
	clientRef := func(cid int64) error {
		c, err := a.Hierarchy.GetClient(ctx, cid)
		if err != nil {
			return notFound(err, "client not found")
		}
		out.Path = append(out.Path, scopeRefJSON{Scope: scopeClient, ID: c.ID, Name: c.Name})
		return nil
	}
	projectRef := func(pid int64) error {
		p, err := a.Hierarchy.GetProject(ctx, pid)
		if err != nil {
			return notFound(err, "project not found")
		}
		if err := clientRef(p.ClientID); err != nil {
			return err
		}
		out.Path = append(out.Path, scopeRefJSON{Scope: scopeProject, ID: p.ID, Name: p.Name})
		return nil
	}
	switch scope {
	case scopeClient:
		f.ClientID = &id
		out.ChildKind = scopeProject
		return clientRef(id)
	case scopeProject:
		f.ProjectID = &id
		out.ChildKind = scopeAccount
		return projectRef(id)
	default:
		acc, err := a.Hierarchy.GetAccount(ctx, id)
		if err != nil {
			return notFound(err, "account not found")
		}
		if acc.ProjectID != nil {
			if err := projectRef(*acc.ProjectID); err != nil {
				return err
			}
		}
		out.Path = append(out.Path, scopeRefJSON{Scope: scopeAccount, ID: acc.ID, Name: acc.Name})
		aj := toAccount(acc)
		out.Account = &aj
		f.AccountID = &id
		return nil
	}
}

func (a *api) emptyChildren(ctx context.Context, out *overviewJSON, scope string, f store.OverviewAccountsParams, children map[int64]*childJSON, order *[]int64) error {
	add := func(id int64, name string) {
		if children[id] == nil {
			children[id] = &childJSON{ID: id, Name: name, Types: map[string]int64{}}
			*order = append(*order, id)
		}
	}
	switch scope {
	case scopeGlobal:
		out.ChildKind = scopeClient
		clients, err := a.Hierarchy.ListClients(ctx)
		if err != nil {
			return err
		}
		for _, c := range clients {
			add(c.ID, c.Name)
		}
		totals, err := a.Store.CountClientsAndProjects(ctx)
		if err != nil {
			return err
		}
		out.Clients, out.Projects = totals.Clients, totals.Projects
		if out.Pending, err = a.Store.CountPendingAccounts(ctx); err != nil {
			return err
		}
	case scopeClient:
		projects, err := a.Hierarchy.ListProjects(ctx, *f.ClientID)
		if err != nil {
			return err
		}
		for _, p := range projects {
			add(p.ID, p.Name)
		}
		out.Clients, out.Projects = 1, int64(len(projects))
	}
	// Keep the hierarchy's name order whatever came first.
	sort.SliceStable(*order, func(i, j int) bool {
		return strings.ToLower(children[(*order)[i]].Name) < strings.ToLower(children[(*order)[j]].Name)
	})
	return nil
}

func sum(m map[string]int64) int64 {
	var n int64
	for _, v := range m {
		n += v
	}
	return n
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}
