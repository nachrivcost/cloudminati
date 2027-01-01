package api

import (
	"errors"
	"net/http"
	"regexp"

	"github.com/nachrivcost/cloudminati/internal/agents"
)

func (a *api) agentRoutes() []route {
	if a.Agents == nil {
		return nil
	}
	return []route{
		{"GET", "/agents", adminOnly, a.listAgents},
		{"POST", "/agents", adminOnly, a.createAgent},
		{"POST", "/agents/{id}/revoke", adminOnly, a.revokeAgent},
		{"PUT", "/agents/{id}/resource", adminOnly, a.linkAgent},
		{"POST", "/agents/{id}/auto-link", adminOnly, a.autoLinkAgent},
		{"GET", "/agent-settings", adminOnly, a.agentSettings},
		{"PUT", "/accounts/{id}/agent-bucket", adminOnly, a.putAgentBucket},
		{"PUT", "/agent-settings", adminOnly, a.putAgentSettings},
	}
}

func (a *api) listAgents(w http.ResponseWriter, r *http.Request) {
	list, err := a.Agents.List(r.Context())
	if err != nil {
		a.agentFail(w, r, err)
		return
	}
	if list == nil {
		list = []agents.Agent{}
	}
	writeJSON(w, http.StatusOK, list)
}

// createAgent registers an agent; its token is in this response only.
func (a *api) createAgent(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind     string `json:"kind"`
		Name     string `json:"name"`
		ClientID *int64 `json:"client_id"`
	}
	if err := decode(r, &in); err != nil {
		a.fail(w, r, err)
		return
	}
	var by *int64
	if u, ok := currentUser(r); ok {
		by = &u.ID
	}
	ag, token, err := a.Agents.CreateFor(r.Context(), in.Kind, in.Name, in.ClientID, by)
	if err != nil {
		a.agentFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, struct {
		agents.Agent
		Token string `json:"token"`
	}{ag, token})
}

func (a *api) revokeAgent(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	ag, err := a.Agents.Revoke(r.Context(), id)
	if err != nil {
		a.agentFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, ag)
}

// linkAgent associates an agent with its machine or cluster by hand; null unlinks it.
func (a *api) linkAgent(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var in struct {
		ResourceID *int64 `json:"resource_id"`
	}
	if err := decode(r, &in); err != nil {
		a.fail(w, r, err)
		return
	}
	ag, err := a.Agents.Link(r.Context(), id, in.ResourceID)
	if err != nil {
		a.agentFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, ag)
}

// autoLinkAgent lets the identity hints of the last report choose the agent's machine.
func (a *api) autoLinkAgent(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	ag, err := a.Agents.AutoLink(r.Context(), id)
	if err != nil {
		a.agentFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, ag)
}

type agentSettingsJSON struct {
	StaleHours int `json:"stale_hours"`
}

// agentSettings returns the threshold after which an agent's data is marked stale.
func (a *api) agentSettings(w http.ResponseWriter, r *http.Request) {
	h, err := a.Agents.StaleHours(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, agentSettingsJSON{StaleHours: h})
}

func (a *api) putAgentSettings(w http.ResponseWriter, r *http.Request) {
	var in agentSettingsJSON
	if err := decode(r, &in); err != nil {
		a.fail(w, r, err)
		return
	}
	if err := a.Agents.SetStaleHours(r.Context(), in.StaleHours); err != nil {
		a.agentFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, in)
}

// bucketName accepts S3 and Cloud Storage bucket names.
var bucketName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,220}[a-z0-9]$`)

// putAgentBucket sets the bucket the account's agents write to when it is not the conventional
// cloudminati-agents-<account>; an empty name goes back to the convention.
func (a *api) putAgentBucket(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var in struct {
		Bucket string `json:"bucket"`
	}
	if err := decode(r, &in); err != nil {
		a.fail(w, r, err)
		return
	}
	var bucket *string
	if in.Bucket != "" {
		if !bucketName.MatchString(in.Bucket) {
			writeError(w, http.StatusBadRequest, "invalid bucket name")
			return
		}
		bucket = &in.Bucket
	}
	tag, err := a.Pool.Exec(r.Context(), "UPDATE cloud_accounts SET agent_bucket = $2 WHERE id = $1", id, bucket)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if tag.RowsAffected() == 0 {
		writeError(w, http.StatusNotFound, "account not found")
		return
	}
	writeJSON(w, http.StatusOK, in)
}

func (a *api) agentFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, agents.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, agents.ErrConflict):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, agents.ErrInvalid):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		a.fail(w, r, err)
	}
}
