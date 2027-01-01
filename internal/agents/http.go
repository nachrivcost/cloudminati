package agents

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Report rate per agent: agents send at start and every 6 h, so a few per hour is plenty.
const (
	reportEvery = 10 * time.Minute
	reportBurst = 3
	// maxSmall and maxLarge bound the reports held in memory at once. The large ones, up to
	// MaxUncompressed and several times that decoded, wait in their own line.
	maxSmall  = 4
	maxLarge  = 1
	smallCost = 8 << 20
	// elementCost is about what one element takes in memory besides its text.
	elementCost = 128
	// slotWait is how long a report waits for its turn before the agent is told to come back.
	slotWait = 30 * time.Second
	// dailyBytes is the volume of a machine at the limits of a report, sent every 6 h.
	dailyBytes = 4 * MaxUncompressed
	burstBytes = 3 * MaxUncompressed
)

// Handler serves the agent API, mounted on the ingest listener only.
func Handler(s *Service, log *slog.Logger) http.Handler {
	h := &handler{svc: s, log: log, agents: map[int64]*sender{}, small: make(chan struct{}, maxSmall), large: make(chan struct{}, maxLarge)}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /agent/v1/report", h.report)
	mux.HandleFunc("/agent/v1/", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such endpoint"})
	})
	return mux
}

type handler struct {
	svc *Service
	log *slog.Logger
	// small and large are taken once the body is here, so a slow sender holds none.
	small, large chan struct{}

	mu     sync.Mutex
	agents map[int64]*sender
}

// sender is what one agent has sent lately.
type sender struct {
	reports, bytes *rate.Limiter
	// busy holds one report at a time.
	busy sync.Mutex
}

func (h *handler) sender(id int64) *sender {
	h.mu.Lock()
	defer h.mu.Unlock()
	s, ok := h.agents[id]
	if !ok {
		s = &sender{reports: rate.NewLimiter(rate.Every(reportEvery), reportBurst), bytes: rate.NewLimiter(dailyBytes/rate.Limit(24*60*60), burstBytes)}
		h.agents[id] = s
	}
	return s
}

// later asks the agent to send the report again after d.
func later(w http.ResponseWriter, status int, d time.Duration, msg string) {
	w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(d.Seconds()))))
	writeJSON(w, status, map[string]string{"error": msg})
}

func (h *handler) report(w http.ResponseWriter, r *http.Request) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": ErrUnauthorized.Error()})
		return
	}
	a, err := h.svc.Authenticate(r.Context(), token)
	if errors.Is(err, ErrUnauthorized) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		h.internal(w, r, err)
		return
	}
	from := h.sender(a.ID)
	if !from.busy.TryLock() {
		later(w, http.StatusTooManyRequests, reportEvery, "another report of this agent is being read")
		return
	}
	defer from.busy.Unlock()
	if !from.reports.Allow() {
		later(w, http.StatusTooManyRequests, reportEvery, "too many reports")
		return
	}
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "content type must be application/json"})
		return
	}
	gz := r.Header.Get("Content-Encoding")
	if gz != "" && gz != "gzip" {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "only gzip encoding is accepted"})
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxCompressed))
	if err != nil {
		h.reject(w, a, fmt.Errorf("%w: %w", ErrInvalid, err))
		return
	}
	size, elements, err := measure(body, gz == "gzip")
	if err != nil {
		h.reject(w, a, err)
		return
	}
	if res := from.bytes.ReserveN(time.Now(), int(size)); res.Delay() > 0 {
		wait := res.Delay()
		res.Cancel()
		later(w, http.StatusTooManyRequests, wait, "too much data today")
		return
	}
	slots := h.small
	if size+elements*elementCost > smallCost {
		slots = h.large
	}
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-time.After(slotWait):
		later(w, http.StatusServiceUnavailable, time.Minute, "busy with other reports")
		return
	case <-r.Context().Done():
		return
	}
	rep, err := Decode(bytes.NewReader(body), gz == "gzip")
	if err != nil {
		h.reject(w, a, err)
		return
	}
	out, err := h.svc.Ingest(r.Context(), a.ID, rep)
	switch {
	case errors.Is(err, ErrUnauthorized):
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrInvalid):
		h.reject(w, a, err)
	case err != nil:
		h.internal(w, r, err)
	default:
		writeJSON(w, http.StatusOK, map[string]string{"outcome": string(out)})
	}
}

func (h *handler) reject(w http.ResponseWriter, a Agent, err error) {
	h.log.Warn("agent report rejected", "agent", a.ID, "err", err)
	status := http.StatusBadRequest
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) || strings.Contains(err.Error(), "larger than") {
		status = http.StatusRequestEntityTooLarge
	}
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func (h *handler) internal(w http.ResponseWriter, r *http.Request, err error) {
	h.log.Error("agent request failed", "path", r.URL.Path, "err", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
