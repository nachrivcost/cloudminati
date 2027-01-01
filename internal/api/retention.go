package api

import (
	"errors"
	"net/http"

	"github.com/riverqueue/river"

	"github.com/nachrivcost/cloudminati/internal/queue"
	"github.com/nachrivcost/cloudminati/internal/retention"
	"github.com/nachrivcost/cloudminati/internal/worker"
)

func (a *api) retentionRoutes() []route {
	if a.Retention == nil {
		return nil
	}
	return []route{
		{"GET", "/retention", adminOnly, a.getRetention},
		{"PUT", "/retention", adminOnly, a.putRetention},
		{"POST", "/retention/run", adminOnly, a.runRetention},
		{"DELETE", "/resources/{id}", adminOnly, a.removeResource},
	}
}

type retentionJSON struct {
	Policy  retention.Policy  `json:"policy"`
	Default retention.Policy  `json:"default"`
	MaxDays int               `json:"max_days"`
	LastRun *retention.Result `json:"last_run"`
	Running bool              `json:"running"`
}

func (a *api) getRetention(w http.ResponseWriter, r *http.Request) {
	p, err := a.Retention.Policy(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	last, err := a.Retention.LastRun(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var running bool
	if err := a.Pool.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM river_job WHERE kind = $1
		AND state IN ('available', 'pending', 'retryable', 'running', 'scheduled'))`, worker.RetentionArgs{}.Kind()).Scan(&running); err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, retentionJSON{Policy: p, Default: retention.DefaultPolicy, MaxDays: retention.MaxDays, LastRun: last, Running: running})
}

func (a *api) putRetention(w http.ResponseWriter, r *http.Request) {
	var p retention.Policy
	if err := decode(r, &p); err != nil {
		a.fail(w, r, err)
		return
	}
	if err := a.Retention.SetPolicy(r.Context(), p); err != nil {
		a.fail(w, r, retentionError(err))
		return
	}
	a.getRetention(w, r)
}

// runRetention queues a cleanup now, with the given days or the stored policy.
func (a *api) runRetention(w http.ResponseWriter, r *http.Request) {
	var p *retention.Policy
	if r.ContentLength != 0 {
		p = &retention.Policy{}
		if err := decode(r, p); err != nil {
			a.fail(w, r, err)
			return
		}
		if err := p.Validate(); err != nil {
			a.fail(w, r, retentionError(err))
			return
		}
	}
	if _, err := queue.Insert(r.Context(), a.Queue, worker.RetentionArgs{Policy: p}, &river.InsertOpts{Priority: queue.PriorityHigh}); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// removeResource deletes a deleted resource and its history for good.
func (a *api) removeResource(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	switch err := a.Retention.DeleteResource(r.Context(), id); {
	case errors.Is(err, retention.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, retention.ErrNotDeleted):
		writeError(w, http.StatusConflict, err.Error())
	case err != nil:
		a.fail(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func retentionError(err error) error {
	if errors.Is(err, retention.ErrInvalid) {
		return errors.Join(errBadRequest, err)
	}
	return err
}
