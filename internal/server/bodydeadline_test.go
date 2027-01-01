package server

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestBodyDeadline(t *testing.T) {
	const limit = 200 * time.Millisecond
	readErr := make(chan error, 1)
	srv := httptest.NewServer(bodyDeadline(limit, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, err := io.Copy(io.Discard, r.Body)
		if err == nil {
			// Work after the body is not bounded by the limit.
			select {
			case <-r.Context().Done():
				err = r.Context().Err()
			case <-time.After(3 * limit):
			}
		}
		readErr <- err
	})))
	defer srv.Close()
	for name, tc := range map[string]struct {
		body string
		ok   bool
	}{"complete": {"0123456789", true}, "stalled": {"01", false}} {
		conn, err := net.Dial("tcp", srv.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fmt.Fprintf(conn, "POST / HTTP/1.1\r\nHost: x\r\nContent-Length: 10\r\n\r\n%s", tc.body)
		select {
		case err := <-readErr:
			if (err == nil) != tc.ok {
				t.Errorf("%s: %v", name, err)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("%s: the handler still waits for the body", name)
		}
		_ = conn.Close()
	}
}
