package api

import (
	"encoding/json"
	"net/http"
	"regexp"
	"time"

	"github.com/nachrivcost/cloudminati/internal/auth"
	"github.com/nachrivcost/cloudminati/internal/hierarchy"
	"github.com/nachrivcost/cloudminati/internal/queue"
	"github.com/nachrivcost/cloudminati/internal/store"
	"github.com/nachrivcost/cloudminati/internal/worker"
)

func (a *api) syncRoutes() []route {
	return []route{
		{"POST", "/accounts/{id}/sync", anyUser, a.syncAccount},
		{"GET", "/accounts/{id}/syncs", anyUser, a.listSyncRuns},
		{"GET", "/sync-runs/{id}", anyUser, a.getSyncRun},
	}
}

type syncRunJSON struct {
	ID           int64           `json:"id"`
	AccountID    int64           `json:"account_id"`
	Trigger      string          `json:"trigger"`
	Status       string          `json:"status"`
	QueuedAt     time.Time       `json:"queued_at"`
	StartedAt    *time.Time      `json:"started_at"`
	FinishedAt   *time.Time      `json:"finished_at"`
	Scopes       json.RawMessage `json:"scopes"`
	Stats        json.RawMessage `json:"stats"`
	ErrorSummary *string         `json:"error_summary"`
}

func toSyncRun(u store.User) func(store.SyncRun) syncRunJSON {
	return func(r store.SyncRun) syncRunJSON {
		out := syncRunJSON{
			ID: r.ID, AccountID: r.AccountID, Trigger: r.Trigger, Status: r.Status, QueuedAt: r.QueuedAt,
			StartedAt: r.StartedAt, FinishedAt: r.FinishedAt, Scopes: r.Scopes, Stats: r.Stats, ErrorSummary: r.ErrorSummary,
		}
		if r.ErrorSummary != nil {
			msg := errorFor(u, *r.ErrorSummary)
			out.ErrorSummary = &msg
		}
		out.Stats = json.RawMessage(errorFor(u, string(r.Stats)))
		out.Scopes = json.RawMessage(errorFor(u, string(r.Scopes)))
		return out
	}
}

// identityARN is an identity, such as the hub's, in the text of a provider error: an IAM or STS ARN,
// a Google service account or a principal of Workload Identity Federation.
var identityARN = regexp.MustCompile(`arn:aws[a-z-]*:(iam|sts)::\d*:[^\s"'\\,;)]+|[\w.-]+@[\w.-]+\.gserviceaccount\.com|` +
	`(principal(Set)?:)?//iam\.googleapis\.com/[^\s"'\\,;)]+`)

// errorFor hides the identities of a provider error from who is not an administrator.
func errorFor(u store.User, msg string) string {
	if u.Role == auth.RoleAdmin {
		return msg
	}
	return identityARN.ReplaceAllString(msg, "[identity hidden]")
}

func hideIdentities(u store.User, msg *string) {
	if msg != nil {
		*msg = errorFor(u, *msg)
	}
}

// syncAccount queues a manual sync with high priority, or returns the one already active.
func (a *api) syncAccount(w http.ResponseWriter, r *http.Request) {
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
	if !hierarchy.Schedulable(acc) && acc.Status != hierarchy.StatusNoAccess {
		writeError(w, http.StatusConflict, "the account is "+acc.Status+"; only active accounts are synced")
		return
	}
	res, err := worker.EnqueueSync(r.Context(), a.Pool, a.Queue, id, worker.TriggerManual, queue.PriorityHigh)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if res.Duplicate && res.Run.JobID != nil {
		if err := worker.Prioritize(r.Context(), a.Pool, *res.Run.JobID, queue.PriorityHigh); err != nil {
			a.fail(w, r, err)
			return
		}
	}
	status := http.StatusAccepted
	if res.Duplicate {
		status = http.StatusOK
	}
	u, _ := currentUser(r)
	writeJSON(w, status, toSyncRun(u)(res.Run))
}

// enqueueFirstSync queues the first sync of accounts that have just been assigned.
func (a *api) enqueueFirstSync(r *http.Request, accounts ...store.CloudAccount) {
	if a.Queue == nil {
		return
	}
	for _, acc := range accounts {
		if !hierarchy.Schedulable(acc) || acc.LastSyncAt != nil {
			continue
		}
		if _, err := worker.EnqueueSync(r.Context(), a.Pool, a.Queue, acc.ID, worker.TriggerFirst, queue.PriorityHigh); err != nil {
			a.Log.Error("enqueue first sync", "account", acc.ID, "err", err)
		}
	}
}

func (a *api) listSyncRuns(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if _, err := a.Hierarchy.GetAccount(r.Context(), id); err != nil {
		a.fail(w, r, err)
		return
	}
	runs, err := a.Store.ListSyncRuns(r.Context(), store.ListSyncRunsParams{AccountID: id, Lim: 20})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	u, _ := currentUser(r)
	writeJSON(w, http.StatusOK, mapAll(runs, toSyncRun(u)))
}

func (a *api) getSyncRun(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	run, err := a.Store.GetSyncRun(r.Context(), id)
	if err != nil {
		a.fail(w, r, notFound(err, "sync run not found"))
		return
	}
	u, _ := currentUser(r)
	writeJSON(w, http.StatusOK, toSyncRun(u)(run))
}
