package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

//go:embed web/*.html
var webFS embed.FS

const maxFirmwareBytes = 2 << 20 // the STM32F767 has 2 MiB of flash

var (
	httpRequests = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "http_requests_total", Help: "HTTP requests by route and status code.",
	}, []string{"route", "code"})
	httpDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name: "http_request_duration_seconds", Help: "HTTP request latency by route.",
		Buckets: []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5},
	}, []string{"route"})
	buildsAdded = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "firmware_hub_builds_added_total", Help: "Firmware builds added, by how they arrived.",
	}, []string{"via"})
)

type Config struct {
	Version     string
	UploadToken string  // bearer token for POST /api/builds; empty disables uploads
	FailRate    float64 // fraction of requests answered with 500, for the canary rollback demo
}

type Server struct {
	cfg   Config
	store Store
	tmpl  *template.Template
	log   *slog.Logger
}

func NewServer(cfg Config, store Store, log *slog.Logger) *Server {
	funcs := template.FuncMap{
		"short": func(s string) string { return s[:min(7, len(s))] },
		"kib":   func(n int64) string { return fmt.Sprintf("%.1f KiB", float64(n)/1024) },
		"ago":   humanAgo,
		"delta": func(now, before int64) string { return fmt.Sprintf("%+d B", now-before) },
	}
	tmpl := template.Must(template.New("").Funcs(funcs).ParseFS(webFS, "web/*.html"))
	return &Server{cfg: cfg, store: store, tmpl: tmpl, log: log}
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	handle := func(pattern, route string, h http.HandlerFunc) {
		mux.Handle(pattern, s.instrument(route, h))
	}
	handle("GET /{$}", "index", s.handleIndex)
	handle("GET /builds/{id}", "build", s.handleBuild)
	handle("GET /builds/{id}/firmware.bin", "firmware", s.handleFirmware)
	handle("GET /api/builds", "api_list", s.handleAPIList)
	handle("POST /api/builds", "api_upload", s.handleAPIUpload)
	handle("GET /api/version", "version", s.handleVersion)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok") })
	mux.HandleFunc("GET /readyz", s.handleReady)
	mux.Handle("GET /metrics", promhttp.Handler())
	return mux
}

// instrument records metrics for a route and injects failures when FAIL_RATE > 0.
func (s *Server) instrument(route string, h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, code: http.StatusOK}
		if s.cfg.FailRate > 0 && rand.Float64() < s.cfg.FailRate {
			http.Error(rec, "injected failure (FAIL_RATE)", http.StatusInternalServerError)
		} else {
			h(rec, r)
		}
		httpRequests.WithLabelValues(route, strconv.Itoa(rec.code)).Inc()
		httpDuration.WithLabelValues(route).Observe(time.Since(start).Seconds())
	})
}

type statusRecorder struct {
	http.ResponseWriter
	code int
}

func (r *statusRecorder) WriteHeader(code int) { r.code = code; r.ResponseWriter.WriteHeader(code) }

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	branch := r.URL.Query().Get("branch")
	builds, err := s.store.ListBuilds(r.Context(), branch, 100)
	if err != nil {
		s.fail(w, err)
		return
	}
	branches, err := s.store.Branches(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	s.render(w, "index.html", map[string]any{
		"Builds": builds, "Branches": branches, "Branch": branch,
		"Latest": latestGreenPerBranch(builds), "Version": s.cfg.Version,
	})
}

func (s *Server) handleBuild(w http.ResponseWriter, r *http.Request) {
	b, ok := s.lookup(w, r)
	if !ok {
		return
	}
	// Size change against the previous build on the same branch, if any.
	var prev *Build
	if list, err := s.store.ListBuilds(r.Context(), b.Manifest.Branch, 1000); err == nil {
		for i := range list {
			if list[i].ID < b.ID {
				prev = &list[i]
				break
			}
		}
	}
	s.render(w, "build.html", map[string]any{"B": b, "Prev": prev, "Version": s.cfg.Version})
}

func (s *Server) handleFirmware(w http.ResponseWriter, r *http.Request) {
	b, ok := s.lookup(w, r)
	if !ok {
		return
	}
	fw, err := s.store.Firmware(r.Context(), b.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	name := fmt.Sprintf("oscilloscope-%s-%s.bin", strings.ReplaceAll(b.Manifest.Branch, "/", "-"), b.Manifest.Commit[:min(7, len(b.Manifest.Commit))])
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, name))
	w.Header().Set("X-Firmware-SHA256", b.Manifest.Firmware.SHA256)
	w.Write(fw)
}

func (s *Server) handleAPIList(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if n, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && n > 0 && n <= 500 {
		limit = n
	}
	builds, err := s.store.ListBuilds(r.Context(), r.URL.Query().Get("branch"), limit)
	if err != nil {
		s.fail(w, err)
		return
	}
	if builds == nil {
		builds = []Build{}
	}
	writeJSON(w, http.StatusOK, builds)
}

// handleAPIUpload accepts multipart fields "manifest" (manifest.json) and "firmware" (.bin).
func (s *Server) handleAPIUpload(w http.ResponseWriter, r *http.Request) {
	if s.cfg.UploadToken == "" {
		http.Error(w, "uploads are disabled (no UPLOAD_TOKEN set)", http.StatusForbidden)
		return
	}
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if subtle.ConstantTimeCompare([]byte(token), []byte(s.cfg.UploadToken)) != 1 {
		http.Error(w, "bad token", http.StatusUnauthorized)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxFirmwareBytes+1<<20)
	if err := r.ParseMultipartForm(maxFirmwareBytes + 1<<20); err != nil {
		http.Error(w, "bad multipart form: "+err.Error(), http.StatusBadRequest)
		return
	}
	mf, _, err := r.FormFile("manifest")
	if err != nil {
		http.Error(w, "missing manifest", http.StatusBadRequest)
		return
	}
	defer mf.Close()
	ff, _, err := r.FormFile("firmware")
	if err != nil {
		http.Error(w, "missing firmware", http.StatusBadRequest)
		return
	}
	defer ff.Close()
	mraw, _ := io.ReadAll(mf)
	fw, _ := io.ReadAll(ff)
	id, err := s.addBuild(r.Context(), "upload", mraw, fw)
	switch {
	case errors.Is(err, ErrDuplicate):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, errInvalid):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case err != nil:
		s.fail(w, err)
	default:
		buildsAdded.WithLabelValues("upload").Inc()
		writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
	}
}

var errInvalid = errors.New("invalid build")

// addBuild validates a manifest + firmware pair and stores it. Shared by upload and sync.
func (s *Server) addBuild(ctx context.Context, source string, manifestJSON, fw []byte) (int64, error) {
	var m Manifest
	if err := json.Unmarshal(manifestJSON, &m); err != nil {
		return 0, fmt.Errorf("%w: manifest is not valid JSON: %v", errInvalid, err)
	}
	if m.Branch == "" || m.Commit == "" || m.Firmware.SHA256 == "" {
		return 0, fmt.Errorf("%w: manifest needs branch, commit and firmware.sha256", errInvalid)
	}
	if len(fw) == 0 || len(fw) > maxFirmwareBytes {
		return 0, fmt.Errorf("%w: firmware must be 1 byte to 2 MiB, got %d", errInvalid, len(fw))
	}
	sum := sha256.Sum256(fw)
	if got := hex.EncodeToString(sum[:]); !strings.EqualFold(got, m.Firmware.SHA256) {
		return 0, fmt.Errorf("%w: firmware sha256 %s does not match manifest %s", errInvalid, got, m.Firmware.SHA256)
	}
	return s.store.AddBuild(ctx, source, m, fw)
}

func (s *Server) handleVersion(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"version": s.cfg.Version})
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		http.Error(w, "database unreachable", http.StatusServiceUnavailable)
		return
	}
	io.WriteString(w, "ready")
}

func (s *Server) lookup(w http.ResponseWriter, r *http.Request) (Build, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return Build{}, false
	}
	b, err := s.store.GetBuild(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return Build{}, false
	}
	if err != nil {
		s.fail(w, err)
		return Build{}, false
	}
	return b, true
}

func (s *Server) render(w http.ResponseWriter, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.tmpl.ExecuteTemplate(w, name, data); err != nil {
		s.log.Error("render", "template", name, "err", err)
	}
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	s.log.Error("request failed", "err", err)
	http.Error(w, "internal error", http.StatusInternalServerError)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// latestGreenPerBranch maps branch -> ID of the newest build whose tests all passed.
// builds must be newest first.
func latestGreenPerBranch(builds []Build) map[string]int64 {
	out := map[string]int64{}
	for _, b := range builds {
		if _, seen := out[b.Manifest.Branch]; !seen && b.TestsGreen() {
			out[b.Manifest.Branch] = b.ID
		}
	}
	return out
}

func humanAgo(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%d days ago", int(d.Hours()/24))
	}
}
