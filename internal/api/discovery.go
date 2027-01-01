package api

import (
	"net/http"
	"time"

	"github.com/riverqueue/river"

	"github.com/nachrivcost/cloudminati/internal/discovery"
	"github.com/nachrivcost/cloudminati/internal/queue"
	"github.com/nachrivcost/cloudminati/internal/store"
	"github.com/nachrivcost/cloudminati/internal/worker"
)

type discoverySourceJSON struct {
	ID              int64      `json:"id"`
	Provider        string     `json:"provider"`
	Kind            string     `json:"kind"`
	ExternalID      string     `json:"external_id"`
	Name            string     `json:"name"`
	ConnectionID    int64      `json:"connection_id"`
	RoleARN         *string    `json:"role_arn"`
	IntervalSeconds int32      `json:"interval_seconds"`
	NextRunAt       *time.Time `json:"next_run_at"`
	LastRunAt       *time.Time `json:"last_run_at"`
	LastStatus      *string    `json:"last_status"`
	LastError       *string    `json:"last_error"`
	LastFound       *int32     `json:"last_found"`
	TrailURI        *string    `json:"trail_uri"`
	TrailAccountID  *string    `json:"trail_account_id"`
	CreatedAt       time.Time  `json:"created_at"`
}

func toDiscoverySource(s store.DiscoverySource) discoverySourceJSON {
	return discoverySourceJSON{
		ID: s.ID, Provider: s.Provider, Kind: s.Kind, ExternalID: s.ExternalID, Name: s.Name,
		ConnectionID: s.ConnectionID, RoleARN: s.RoleArn, IntervalSeconds: s.IntervalSeconds,
		NextRunAt: s.NextRunAt, LastRunAt: s.LastRunAt, LastStatus: s.LastStatus, LastError: s.LastError,
		LastFound: s.LastFound, TrailURI: s.TrailUri, TrailAccountID: s.TrailAccountID, CreatedAt: s.CreatedAt,
	}
}

func (a *api) discoveryRoutes() []route {
	if a.Discovery == nil {
		return nil
	}
	return []route{
		{"GET", "/discovery-sources", adminOnly, a.listDiscoverySources},
		{"POST", "/discovery-sources", adminOnly, a.createDiscoverySource},
		{"DELETE", "/discovery-sources/{id}", adminOnly, a.deleteDiscoverySource},
		{"PUT", "/discovery-sources/{id}/trail", adminOnly, a.setDiscoveryTrail},
		{"POST", "/discovery-sources/{id}/run", adminOnly, a.runDiscoverySource},
	}
}

func (a *api) listDiscoverySources(w http.ResponseWriter, r *http.Request) {
	ss, err := a.Discovery.List(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, mapAll(ss, toDiscoverySource))
}

type createDiscoverySourceBody struct {
	Kind           string  `json:"kind"`
	ExternalID     string  `json:"external_id"`
	Name           string  `json:"name"`
	ConnectionID   int64   `json:"connection_id"`
	RoleARN        *string `json:"role_arn"`
	TrailURI       *string `json:"trail_uri"`
	TrailAccountID *string `json:"trail_account_id"`
}

func (a *api) createDiscoverySource(w http.ResponseWriter, r *http.Request) {
	var b createDiscoverySourceBody
	if err := decode(r, &b); err != nil {
		a.fail(w, r, err)
		return
	}
	s, err := a.Discovery.Create(r.Context(), discovery.NewSource(b))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toDiscoverySource(s))
}

type discoveryTrailBody struct {
	TrailURI       *string `json:"trail_uri"`
	TrailAccountID *string `json:"trail_account_id"`
}

// setDiscoveryTrail sets the organization trail of a source; empty fields remove it.
func (a *api) setDiscoveryTrail(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var b discoveryTrailBody
	if err := decode(r, &b); err != nil {
		a.fail(w, r, err)
		return
	}
	s, err := a.Discovery.SetTrail(r.Context(), id, b.TrailURI, b.TrailAccountID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toDiscoverySource(s))
}

func (a *api) deleteDiscoverySource(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if err := a.Discovery.Delete(r.Context(), id); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// runDiscoverySource queues a run now; the result shows in the source when it finishes.
func (a *api) runDiscoverySource(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	s, err := a.Discovery.Get(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if _, err := queue.Insert(r.Context(), a.Queue, worker.DiscoveryArgs{SourceID: id}, &river.InsertOpts{Priority: queue.PriorityHigh}); err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, toDiscoverySource(s))
}
