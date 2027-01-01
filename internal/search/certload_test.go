package search

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// TestCertificateSearchLoad times the cert: searches on a database filled by loadtest seed and
// loadtest certificates: CLOUDMINATI_SEARCH_LOAD_URL=postgres://… go test -run Load.
func TestCertificateSearchLoad(t *testing.T) {
	url := os.Getenv("CLOUDMINATI_SEARCH_LOAD_URL")
	if url == "" {
		t.Skip("CLOUDMINATI_SEARCH_LOAD_URL is not set")
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	s := New(pool)
	for _, in := range []string{
		"cert:expires<30d", "cert:expired", "cert:weak", "cert:domain:*.client7.example", "cert:domain:www.client3.example",
		"cert:issuer:legacy", "cert:alg:rsa-1024", `cert:weak client:"Cliente 024"`, "www.client3.example",
	} {
		var ms []float64
		var total int64
		for range 20 {
			start := time.Now()
			p := search(t, s, in, Options{GroupBy: "client"})
			ms = append(ms, float64(time.Since(start).Milliseconds()))
			total = p.Total
		}
		slices.Sort(ms)
		p95 := ms[len(ms)*95/100]
		t.Logf("%-40s total %6d  p50 %5.0f ms  p95 %5.0f ms", in, total, ms[len(ms)/2], p95)
		if p95 > 2000 {
			t.Errorf("%s: p95 %.0f ms above 2 s", in, p95)
		}
	}
}
