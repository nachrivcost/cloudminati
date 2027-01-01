package server

import (
	"errors"
	"io"
	"net/http"
	"time"
)

// Time to receive a request body: the API takes up to 1 MiB and the agents send up to 8 MiB.
const (
	webBodyTimeout    = time.Minute
	ingestBodyTimeout = 3 * time.Minute
)

// replyTimeout is how long a request may take, answer included: a client that never reads keeps it in
// memory. The longest is the download of a CBOM.
const replyTimeout = 15 * time.Minute

// bodyDeadline drops clients that send their body too slowly. http.Server.ReadTimeout would also
// cancel handlers that run longer than it, such as an export, so the limit ends with the body.
func bodyDeadline(d time.Duration, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rc := http.NewResponseController(w)
		// On every request: the deadline belongs to the connection, which serves several.
		_ = rc.SetWriteDeadline(time.Now().Add(replyTimeout))
		if r.Body != nil && r.Body != http.NoBody {
			if rc.SetReadDeadline(time.Now().Add(d)) == nil {
				r.Body = &timedBody{ReadCloser: r.Body, rc: rc}
			}
		}
		next.ServeHTTP(w, r)
	})
}

type timedBody struct {
	io.ReadCloser
	rc *http.ResponseController
}

func (b *timedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if errors.Is(err, io.EOF) {
		_ = b.rc.SetReadDeadline(time.Time{})
	}
	return n, err
}
