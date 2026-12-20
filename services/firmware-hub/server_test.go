package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

var testLog = slog.New(slog.NewTextHandler(io.Discard, nil))

// fakeBuild returns a manifest.json and firmware pair that pass validation.
func fakeBuild(branch, commit string, passed, total int) ([]byte, []byte) {
	fw := []byte("firmware-" + branch + "-" + commit)
	sum := sha256.Sum256(fw)
	m := map[string]any{
		"repo": "pmipheta/project-mad", "branch": branch, "commit": commit,
		"commit_message": "test commit", "built_at": "2026-12-20T10:00:00Z",
		"tests":    map[string]any{"passed": passed, "total": total, "suites": []any{}},
		"size":     map[string]any{"flash_bytes": 150000, "ram_bytes": 90000},
		"firmware": map[string]any{"file": "oscilloscope.bin", "bytes": len(fw), "sha256": hex.EncodeToString(sum[:])},
	}
	mj, _ := json.Marshal(m)
	return mj, fw
}

func upload(t *testing.T, h http.Handler, token string, manifest, fw []byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	p, _ := mw.CreateFormFile("manifest", "manifest.json")
	p.Write(manifest)
	p, _ = mw.CreateFormFile("firmware", "oscilloscope.bin")
	p.Write(fw)
	mw.Close()
	req := httptest.NewRequest("POST", "/api/builds", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func newTestServer(store Store) (*Server, http.Handler) {
	s := NewServer(Config{Version: "test", UploadToken: "secret"}, store, testLog)
	return s, s.Routes()
}

func TestUploadListAndDownload(t *testing.T) {
	_, h := newTestServer(NewMemStore())
	m, fw := fakeBuild("main", "108ab00aaaa", 13, 13)

	if rec := upload(t, h, "wrong", m, fw); rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad token: got %d, want 401", rec.Code)
	}
	if rec := upload(t, h, "secret", m, fw); rec.Code != http.StatusCreated {
		t.Fatalf("upload: got %d %s", rec.Code, rec.Body)
	}
	if rec := upload(t, h, "secret", m, fw); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate upload: got %d, want 409", rec.Code)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/builds?branch=main", nil))
	var builds []Build
	if err := json.Unmarshal(rec.Body.Bytes(), &builds); err != nil || len(builds) != 1 {
		t.Fatalf("list: %v, %d builds, body %s", err, len(builds), rec.Body)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", fmt.Sprintf("/builds/%d/firmware.bin", builds[0].ID), nil))
	if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), fw) {
		t.Fatalf("download: got %d, body %q", rec.Code, rec.Body)
	}

	for _, path := range []string{"/", "/?branch=main", "/builds/1"} {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), "108ab00") {
			t.Fatalf("GET %s: got %d, body missing commit:\n%s", path, rec.Code, rec.Body)
		}
	}
}

func TestUploadRejectsChecksumMismatch(t *testing.T) {
	_, h := newTestServer(NewMemStore())
	m, _ := fakeBuild("main", "abc1234", 13, 13)
	if rec := upload(t, h, "secret", m, []byte("tampered")); rec.Code != http.StatusBadRequest {
		t.Fatalf("got %d, want 400", rec.Code)
	}
}

func TestNotFound(t *testing.T) {
	_, h := newTestServer(NewMemStore())
	for _, path := range []string{"/builds/99", "/builds/abc", "/builds/99/firmware.bin", "/nope"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: got %d, want 404", path, rec.Code)
		}
	}
}

func TestFailRateInjectsErrorsButNotHealth(t *testing.T) {
	s := NewServer(Config{FailRate: 1}, NewMemStore(), testLog)
	h := s.Routes()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/builds", nil))
	if rec.Code != 500 {
		t.Fatalf("FAIL_RATE=1: got %d, want 500", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/healthz", nil))
	if rec.Code != 200 {
		t.Fatalf("healthz must not be affected: got %d", rec.Code)
	}
}

func TestLatestGreenPerBranch(t *testing.T) {
	store := NewMemStore()
	s, _ := newTestServer(store)
	ctx := context.Background()
	for _, c := range []struct {
		commit        string
		passed, total int
	}{{"c1", 13, 13}, {"c2", 12, 13}} {
		m, fw := fakeBuild("main", c.commit, c.passed, c.total)
		if _, err := s.addBuild(ctx, "upload", m, fw); err != nil {
			t.Fatal(err)
		}
	}
	builds, _ := store.ListBuilds(ctx, "", 10)
	if got := latestGreenPerBranch(builds)["main"]; got != 1 {
		t.Fatalf("latest green on main = %d, want 1 (build 2 has a failing suite)", got)
	}
}

func TestSyncImportsReleases(t *testing.T) {
	m, fw := fakeBuild("main", "deadbeef", 13, 13)
	var gh *httptest.Server
	gh = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/me/shipyard/releases":
			fmt.Fprintf(w, `[{"tag_name":"fw-main-deadbee","assets":[
				{"name":"manifest.json","browser_download_url":"%[1]s/m"},
				{"name":"oscilloscope.bin","browser_download_url":"%[1]s/b"}]},
				{"tag_name":"v1.0.0","assets":[]}]`, gh.URL)
		case "/m":
			w.Write(m)
		case "/b":
			w.Write(fw)
		default:
			http.NotFound(w, r)
		}
	}))
	defer gh.Close()

	s, _ := newTestServer(NewMemStore())
	y := &Syncer{Server: s, Repo: "me/shipyard", APIBase: gh.URL, Client: gh.Client()}
	for run, want := range []int{1, 0} { // second run must not import it again
		n, err := y.SyncOnce(context.Background())
		if err != nil || n != want {
			t.Fatalf("sync run %d: added %d (err %v), want %d", run+1, n, err, want)
		}
	}
}

// TestPGStore runs against a real Postgres when TEST_DATABASE_URL is set (CI does this).
func TestPGStore(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pg, err := NewPGStore(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	if _, err := pg.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if applied, err := pg.Migrate(ctx); err != nil || len(applied) != 0 {
		t.Fatalf("second migrate should be a no-op: %v %v", applied, err)
	}
	s, h := newTestServer(pg)
	m, fw := fakeBuild("feature/pg-test", "pg0001", 13, 13)
	id, err := s.addBuild(ctx, "fw-pg-test", m, fw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.addBuild(ctx, "fw-pg-test", m, fw); err != ErrDuplicate {
		t.Fatalf("duplicate: got %v, want ErrDuplicate", err)
	}
	if ok, _ := pg.HasSource(ctx, "fw-pg-test"); !ok {
		t.Fatal("HasSource = false")
	}
	got, err := pg.Firmware(ctx, id)
	if err != nil || !bytes.Equal(got, fw) {
		t.Fatalf("firmware round trip: %v", err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", fmt.Sprintf("/builds/%d", id), nil))
	if rec.Code != 200 {
		t.Fatalf("build page: %d", rec.Code)
	}
}
