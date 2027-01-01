package api

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

const (
	// heavyTimeout bounds the routes that read the inventory of a whole scope.
	heavyTimeout = 15 * time.Second
	// cbomTimeout is longer: a CBOM has every certificate and TLS listener of the scope.
	cbomTimeout = 2 * time.Minute
)

// errBusy is a request that did not get its turn, or its answer, in time.
var errBusy = errors.New("the server is busy, try again in a moment")

// turns lets each user do one thing at a time.
type turns struct {
	mu    sync.Mutex
	users map[int64]*turn
}

type turn struct {
	ch chan struct{}
	// refs counts who holds or waits for the turn.
	refs int
}

// take waits for the turn of a user and returns how to give it back.
func (t *turns) take(ctx context.Context, user int64, limit int) (func(), error) {
	t.mu.Lock()
	if t.users == nil {
		t.users = map[int64]*turn{}
	}
	u := t.users[user]
	if u == nil {
		u = &turn{ch: make(chan struct{}, limit)}
		t.users[user] = u
	}
	u.refs++
	t.mu.Unlock()
	leave := func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if u.refs--; u.refs == 0 {
			delete(t.users, user)
		}
	}
	select {
	case u.ch <- struct{}{}:
		return func() { <-u.ch; leave() }, nil
	case <-ctx.Done():
		leave()
		return nil, errBusy
	}
}

// fair keeps one user from taking every turn of the searches.
func (a *api) fair(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), heavyTimeout)
		defer cancel()
		u, _ := currentUser(r)
		done, err := a.heavyTurns.take(ctx, u.ID, a.Search.UserSlots())
		if err != nil {
			a.fail(w, r, err)
			return
		}
		defer done()
		next(w, r)
	}
}

// oneAssign runs one assignment of each user at a time: they wait for the locks of the accounts, each
// with a connection.
func (a *api) oneAssign(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), heavyTimeout)
		defer cancel()
		u, _ := currentUser(r)
		done, err := a.assignTurns.take(ctx, u.ID, 1)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		defer done()
		next(w, r)
	}
}

// heavy runs a handler that reads a whole scope: with a deadline and in the turns of the searches,
// which leave connections for the rest.
func (a *api) heavy(next http.HandlerFunc) http.HandlerFunc {
	return a.fair(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), heavyTimeout)
		defer cancel()
		release, err := a.Search.Acquire(ctx)
		if err != nil {
			a.fail(w, r, errBusy)
			return
		}
		rw := &releasing{ResponseWriter: w, release: sync.OnceFunc(release)}
		defer rw.release()
		next(rw, r.WithContext(ctx))
	})
}

// releasing gives the turn back when the answer starts: a client that does not read it holds none.
type releasing struct {
	http.ResponseWriter
	release func()
}

func (r *releasing) WriteHeader(status int) {
	r.release()
	r.ResponseWriter.WriteHeader(status)
}

func (r *releasing) Write(b []byte) (int, error) {
	r.release()
	return r.ResponseWriter.Write(b)
}

func (r *releasing) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// outOfTime tells a query cut by a deadline of the server.
func outOfTime(err error) bool {
	var pg *pgconn.PgError
	return errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &pg) && pg.Code == "57014")
}
