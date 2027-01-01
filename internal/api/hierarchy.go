package api

import (
	"net/http"
	"time"

	"github.com/nachrivcost/cloudminati/internal/connections"
	"github.com/nachrivcost/cloudminati/internal/hierarchy"
	"github.com/nachrivcost/cloudminati/internal/store"
)

type clientJSON struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

type projectJSON struct {
	ID        int64     `json:"id"`
	ClientID  int64     `json:"client_id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

type accountJSON struct {
	ID             int64      `json:"id"`
	Provider       string     `json:"provider"`
	ExternalID     string     `json:"external_id"`
	Name           string     `json:"name"`
	ProjectID      *int64     `json:"project_id"`
	RoleARN        *string    `json:"role_arn"`
	ConnectionID   *int64     `json:"connection_id"`
	Status         string     `json:"status"`
	LastSyncAt     *time.Time `json:"last_sync_at"`
	LastSyncStatus *string    `json:"last_sync_status"`
	NextSyncAt     *time.Time `json:"next_sync_at"`
	EnabledRegions []string   `json:"enabled_regions"`
	CreatedAt      time.Time  `json:"created_at"`
}

type moveJSON struct {
	FromProjectID *int64    `json:"from_project_id"`
	FromProject   *string   `json:"from_project"`
	ToProjectID   *int64    `json:"to_project_id"`
	ToProject     *string   `json:"to_project"`
	MovedAt       time.Time `json:"moved_at"`
	MovedByUserID *int64    `json:"moved_by_user_id"`
	MovedBy       *string   `json:"moved_by"`
}

func toClient(c store.Client) clientJSON {
	return clientJSON{ID: c.ID, Name: c.Name, CreatedAt: c.CreatedAt}
}

func toProject(p store.Project) projectJSON {
	return projectJSON{ID: p.ID, ClientID: p.ClientID, Name: p.Name, CreatedAt: p.CreatedAt}
}

func toAccount(a store.CloudAccount) accountJSON {
	return accountJSON{
		ID: a.ID, Provider: a.Provider, ExternalID: a.ExternalID, Name: a.Name, ProjectID: a.ProjectID,
		RoleARN: a.RoleArn, ConnectionID: a.ConnectionID, Status: a.Status, LastSyncAt: a.LastSyncAt, LastSyncStatus: a.LastSyncStatus,
		NextSyncAt: a.NextSyncAt, EnabledRegions: a.EnabledRegions, CreatedAt: a.CreatedAt,
	}
}

func mapAll[T, U any](in []T, f func(T) U) []U {
	out := make([]U, len(in))
	for i, v := range in {
		out[i] = f(v)
	}
	return out
}

func (a *api) hierarchyRoutes() []route {
	return []route{
		{"GET", "/clients", anyUser, a.listClients},
		{"POST", "/clients", adminOnly, a.createClient},
		{"GET", "/clients/{id}", anyUser, a.getClient},
		{"PATCH", "/clients/{id}", adminOnly, a.renameClient},
		{"DELETE", "/clients/{id}", adminOnly, a.deleteClient},
		{"GET", "/clients/{id}/projects", anyUser, a.listProjects},
		{"POST", "/clients/{id}/projects", adminOnly, a.createProject},

		{"GET", "/projects", anyUser, a.listAllProjects},
		{"GET", "/projects/{id}", anyUser, a.getProject},
		{"PATCH", "/projects/{id}", adminOnly, a.renameProject},
		{"DELETE", "/projects/{id}", adminOnly, a.deleteProject},

		{"GET", "/accounts", anyUser, a.listAccounts},
		{"POST", "/accounts", adminOnly, a.createAccount},
		// Users assign pending accounts and move accounts.
		{"POST", "/accounts/assign", anyUser, a.oneAssign(a.assignAccounts)},
		{"GET", "/accounts/{id}", anyUser, a.getAccount},
		{"PATCH", "/accounts/{id}", adminOnly, a.updateAccount},
		{"DELETE", "/accounts/{id}", adminOnly, a.deleteAccount},
		{"POST", "/accounts/{id}/assign", anyUser, a.oneAssign(a.assignAccount)},
		{"GET", "/accounts/{id}/moves", anyUser, a.accountMoves},
	}
}

type nameBody struct {
	Name string `json:"name"`
}

func (a *api) listClients(w http.ResponseWriter, r *http.Request) {
	cs, err := a.Hierarchy.ListClients(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, mapAll(cs, toClient))
}

func (a *api) createClient(w http.ResponseWriter, r *http.Request) {
	var b nameBody
	if err := decode(r, &b); err != nil {
		a.fail(w, r, err)
		return
	}
	c, err := a.Hierarchy.CreateClient(r.Context(), b.Name)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toClient(c))
}

func (a *api) getClient(w http.ResponseWriter, r *http.Request) {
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
	writeJSON(w, http.StatusOK, toClient(c))
}

func (a *api) renameClient(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var b nameBody
	if err := decode(r, &b); err != nil {
		a.fail(w, r, err)
		return
	}
	c, err := a.Hierarchy.RenameClient(r.Context(), id, b.Name)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toClient(c))
}

func (a *api) deleteClient(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err == nil {
		err = a.Hierarchy.DeleteClient(r.Context(), id)
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) listProjects(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	ps, err := a.Hierarchy.ListProjects(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, mapAll(ps, toProject))
}

func (a *api) createProject(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var b nameBody
	if err := decode(r, &b); err != nil {
		a.fail(w, r, err)
		return
	}
	p, err := a.Hierarchy.CreateProject(r.Context(), id, b.Name)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toProject(p))
}

func (a *api) getProject(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	p, err := a.Hierarchy.GetProject(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toProject(p))
}

func (a *api) renameProject(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var b nameBody
	if err := decode(r, &b); err != nil {
		a.fail(w, r, err)
		return
	}
	p, err := a.Hierarchy.RenameProject(r.Context(), id, b.Name)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toProject(p))
}

func (a *api) deleteProject(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err == nil {
		err = a.Hierarchy.DeleteProject(r.Context(), id)
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) listAccounts(w http.ResponseWriter, r *http.Request) {
	projectID, err := queryID(r, "project_id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	as, err := a.Hierarchy.ListAccounts(r.Context(), hierarchy.AccountFilter{
		ProjectID: projectID, Status: queryString(r, "status"), Provider: queryString(r, "provider"),
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, mapAll(as, toAccount))
}

type createAccountBody struct {
	Provider     string  `json:"provider"`
	ExternalID   string  `json:"external_id"`
	Name         string  `json:"name"`
	ProjectID    *int64  `json:"project_id"`
	RoleARN      *string `json:"role_arn"`
	ConnectionID *int64  `json:"connection_id"`
}

func (a *api) createAccount(w http.ResponseWriter, r *http.Request) {
	var b createAccountBody
	if err := decode(r, &b); err != nil {
		a.fail(w, r, err)
		return
	}
	if err := checkRole(b.Provider, b.ExternalID, b.RoleARN); err != nil {
		a.fail(w, r, err)
		return
	}
	acc, err := a.Hierarchy.CreateAccount(r.Context(), hierarchy.NewAccount{
		Provider: b.Provider, ExternalID: b.ExternalID, Name: b.Name, ProjectID: b.ProjectID, RoleARN: b.RoleARN,
		ConnectionID: b.ConnectionID,
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.enqueueFirstSync(r, acc)
	writeJSON(w, http.StatusCreated, toAccount(acc))
}

func (a *api) getAccount(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	acc, err := a.Hierarchy.GetAccount(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toAccount(acc))
}

// checkRole refuses the role of another AWS account; without one the default role is used.
func checkRole(provider, externalID string, role *string) error {
	if provider != "aws" || role == nil || *role == "" {
		return nil
	}
	return connections.CheckRoleARN(externalID, *role)
}

type updateAccountBody struct {
	Name    *string `json:"name"`
	RoleARN *string `json:"role_arn"`
	Enabled *bool   `json:"enabled"`
	// ConnectionID 0 unlinks the connection.
	ConnectionID *int64 `json:"connection_id"`
}

func (a *api) updateAccount(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var b updateAccountBody
	if err := decode(r, &b); err != nil {
		a.fail(w, r, err)
		return
	}
	acc, err := a.Hierarchy.GetAccount(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if b.Name != nil || b.RoleARN != nil {
		name, role := acc.Name, acc.RoleArn
		if b.Name != nil {
			name = *b.Name
		}
		if b.RoleARN != nil {
			role = b.RoleARN
			if err := checkRole(acc.Provider, acc.ExternalID, role); err != nil {
				a.fail(w, r, err)
				return
			}
		}
		if acc, err = a.Hierarchy.UpdateAccount(r.Context(), id, name, role); err != nil {
			a.fail(w, r, err)
			return
		}
	}
	if b.ConnectionID != nil {
		conn := b.ConnectionID
		if *conn == 0 {
			conn = nil
		}
		if acc, err = a.Connections.SetAccountConnection(r.Context(), id, conn); err != nil {
			a.fail(w, r, err)
			return
		}
	}
	if b.Enabled != nil {
		if acc, err = a.Hierarchy.SetAccountEnabled(r.Context(), id, *b.Enabled); err != nil {
			a.fail(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, toAccount(acc))
}

func (a *api) deleteAccount(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err == nil {
		err = a.Hierarchy.DeleteAccount(r.Context(), id)
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type assignBody struct {
	ProjectID int64 `json:"project_id"`
}

func (a *api) assignAccount(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var b assignBody
	if err := decode(r, &b); err != nil {
		a.fail(w, r, err)
		return
	}
	acc, err := a.Hierarchy.AssignAccount(r.Context(), id, b.ProjectID, userID(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.enqueueFirstSync(r, acc)
	writeJSON(w, http.StatusOK, toAccount(acc))
}

type bulkAssignBody struct {
	AccountIDs []int64 `json:"account_ids"`
	ProjectID  int64   `json:"project_id"`
}

func (a *api) assignAccounts(w http.ResponseWriter, r *http.Request) {
	var b bulkAssignBody
	if err := decode(r, &b); err != nil {
		a.fail(w, r, err)
		return
	}
	as, err := a.Hierarchy.AssignAccounts(r.Context(), b.AccountIDs, b.ProjectID, userID(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.enqueueFirstSync(r, as...)
	writeJSON(w, http.StatusOK, mapAll(as, toAccount))
}

func (a *api) accountMoves(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if _, err := a.Hierarchy.GetAccount(r.Context(), id); err != nil {
		a.fail(w, r, err)
		return
	}
	ms, err := a.Hierarchy.AccountMoves(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, mapAll(ms, func(m store.ListAccountMovesRow) moveJSON {
		return moveJSON{
			FromProjectID: m.FromProjectID, FromProject: m.FromProject, ToProjectID: m.ToProjectID, ToProject: m.ToProject,
			MovedAt: m.MovedAt, MovedByUserID: m.MovedByUserID, MovedBy: m.MovedBy,
		}
	}))
}

type projectWithClientJSON struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	ClientID   int64  `json:"client_id"`
	ClientName string `json:"client_name"`
}

func (a *api) listAllProjects(w http.ResponseWriter, r *http.Request) {
	ps, err := a.Store.ListAllProjects(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, mapAll(ps, func(p store.ListAllProjectsRow) projectWithClientJSON {
		return projectWithClientJSON{ID: p.ID, Name: p.Name, ClientID: p.ClientID, ClientName: p.ClientName}
	}))
}
