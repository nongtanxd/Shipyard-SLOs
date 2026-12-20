package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	syncRuns = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "firmware_hub_sync_runs_total", Help: "GitHub release sync runs, by result.",
	}, []string{"result"})
	lastSyncSuccess = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "firmware_hub_last_sync_success_timestamp_seconds", Help: "Unix time of the last successful sync.",
	})
)

// Syncer imports firmware builds that CI published as GitHub Releases (tag prefix "fw-",
// assets manifest.json + oscilloscope.bin). Pulling means the hub works even inside a
// laptop cluster that GitHub cannot reach.
type Syncer struct {
	Server   *Server
	Repo     string // e.g. "your-user/shipyard"
	Token    string // optional; raises the GitHub API rate limit
	APIBase  string // https://api.github.com, overridable in tests
	Client   *http.Client
	Interval time.Duration
}

type ghRelease struct {
	TagName string `json:"tag_name"`
	Assets  []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
	} `json:"assets"`
}

func (y *Syncer) Run(ctx context.Context) {
	t := time.NewTicker(y.Interval)
	defer t.Stop()
	for {
		n, err := y.SyncOnce(ctx)
		if err != nil {
			syncRuns.WithLabelValues("error").Inc()
			y.Server.log.Warn("sync failed", "err", err)
		} else {
			syncRuns.WithLabelValues("ok").Inc()
			lastSyncSuccess.SetToCurrentTime()
			if n > 0 {
				y.Server.log.Info("sync imported builds", "count", n)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// SyncOnce imports every new release and returns how many builds were added.
func (y *Syncer) SyncOnce(ctx context.Context) (int, error) {
	var releases []ghRelease
	if err := y.getJSON(ctx, fmt.Sprintf("%s/repos/%s/releases?per_page=50", y.APIBase, y.Repo), &releases); err != nil {
		return 0, err
	}
	added := 0
	var errs []error
	// The API lists newest first; import oldest first so IDs follow build order.
	for i := len(releases) - 1; i >= 0; i-- {
		rel := releases[i]
		if !strings.HasPrefix(rel.TagName, "fw-") {
			continue
		}
		if seen, err := y.Server.store.HasSource(ctx, rel.TagName); err != nil {
			return added, err
		} else if seen {
			continue
		}
		urls := map[string]string{}
		for _, a := range rel.Assets {
			urls[a.Name] = a.URL
		}
		if urls["manifest.json"] == "" || urls["oscilloscope.bin"] == "" {
			continue // release still uploading, or not a firmware release
		}
		manifest, err := y.get(ctx, urls["manifest.json"], 1<<20)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		fw, err := y.get(ctx, urls["oscilloscope.bin"], maxFirmwareBytes)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if _, err := y.Server.addBuild(ctx, rel.TagName, manifest, fw); err != nil {
			if !errors.Is(err, ErrDuplicate) {
				errs = append(errs, fmt.Errorf("%s: %w", rel.TagName, err))
			}
			continue
		}
		buildsAdded.WithLabelValues("sync").Inc()
		added++
	}
	return added, errors.Join(errs...)
}

func (y *Syncer) getJSON(ctx context.Context, url string, v any) error {
	body, err := y.get(ctx, url, 10<<20)
	if err != nil {
		return err
	}
	return json.Unmarshal(body, v)
}

func (y *Syncer) get(ctx context.Context, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if y.Token != "" {
		req.Header.Set("Authorization", "Bearer "+y.Token)
	}
	resp, err := y.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit+1))
}
