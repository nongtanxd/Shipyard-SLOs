// demo-app: the smallest useful app for Shipyard. It shows the contract an app needs:
//   - listen on $PORT
//   - answer a health check (/healthz)
//   - optionally expose http_requests_total{code} on /metrics, so Shipyard can judge
//     each canary by its error rate and alert on the SLO
//
// Standard library only.
package main

import (
	"fmt"
	"log"
	"math/rand/v2"
	"net/http"
	"os"
	"sort"
	"strconv"
	"sync"
	"time"
)

var version = "dev" // set with -ldflags "-X main.version=..."

type counter struct {
	mu     sync.Mutex
	byCode map[int]uint64
}

func (c *counter) inc(code int) {
	c.mu.Lock()
	c.byCode[code]++
	c.mu.Unlock()
}

// ServeHTTP writes the counters in the Prometheus text format.
func (c *counter) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	codes := make([]int, 0, len(c.byCode))
	for code := range c.byCode {
		codes = append(codes, code)
	}
	sort.Ints(codes)
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	fmt.Fprintln(w, "# HELP http_requests_total HTTP requests by status code.")
	fmt.Fprintln(w, "# TYPE http_requests_total counter")
	for _, code := range codes {
		fmt.Fprintf(w, "http_requests_total{code=\"%d\"} %d\n", code, c.byCode[code])
	}
}

type recorder struct {
	http.ResponseWriter
	code int
}

func (r *recorder) WriteHeader(code int) { r.code = code; r.ResponseWriter.WriteHeader(code) }

func main() {
	greeting := envOr("GREETING", "Hello")
	failRate, _ := strconv.ParseFloat(os.Getenv("FAIL_RATE"), 64) // for canary demos
	requests := &counter{byCode: map[int]uint64{}}
	started := time.Now()

	app := http.NewServeMux()
	app.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, "%s! demo-app %s, up %s\n", greeting, version, time.Since(started).Round(time.Second))
	})
	app.HandleFunc("GET /api/time", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"time":%q}`+"\n", time.Now().UTC().Format(time.RFC3339))
	})

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, "ok") })
	mux.Handle("GET /metrics", requests)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		rec := &recorder{ResponseWriter: w, code: http.StatusOK}
		if failRate > 0 && rand.Float64() < failRate {
			http.Error(rec, "injected failure", http.StatusInternalServerError)
		} else {
			app.ServeHTTP(rec, r)
		}
		requests.inc(rec.code)
	})

	addr := ":" + envOr("PORT", "8080")
	log.Printf("demo-app %s listening on %s", version, addr)
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(srv.ListenAndServe())
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
