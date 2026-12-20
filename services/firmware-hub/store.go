package main

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"
)

// Manifest is the manifest.json written by toolchain/build.sh for every firmware build.
type Manifest struct {
	Repo          string    `json:"repo"`
	Branch        string    `json:"branch"`
	Commit        string    `json:"commit"`
	CommitMessage string    `json:"commit_message"`
	BuiltAt       time.Time `json:"built_at"`
	Toolchain     string    `json:"toolchain"`
	Warnings      int       `json:"warnings"`
	Tests         struct {
		Passed int     `json:"passed"`
		Total  int     `json:"total"`
		Suites []Suite `json:"suites"`
	} `json:"tests"`
	Size struct {
		Text       int64 `json:"text"`
		Data       int64 `json:"data"`
		BSS        int64 `json:"bss"`
		FlashBytes int64 `json:"flash_bytes"`
		RAMBytes   int64 `json:"ram_bytes"`
	} `json:"size"`
	Firmware struct {
		File   string `json:"file"`
		Bytes  int64  `json:"bytes"`
		SHA256 string `json:"sha256"`
	} `json:"firmware"`
}

type Suite struct {
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
}

// Build is one stored firmware build: its manifest plus bookkeeping fields.
type Build struct {
	ID       int64    `json:"id"`
	Source   string   `json:"source"` // release tag it was imported from, or "upload"
	Manifest Manifest `json:"manifest"`
}

// TestsGreen reports whether every host test suite passed.
func (b Build) TestsGreen() bool {
	return b.Manifest.Tests.Total > 0 && b.Manifest.Tests.Passed == b.Manifest.Tests.Total
}

var (
	ErrNotFound  = errors.New("not found")
	ErrDuplicate = errors.New("build already exists")
)

// Store is where builds live. Postgres in production, memory in tests and local dev.
type Store interface {
	AddBuild(ctx context.Context, source string, m Manifest, firmware []byte) (int64, error)
	ListBuilds(ctx context.Context, branch string, limit int) ([]Build, error)
	GetBuild(ctx context.Context, id int64) (Build, error)
	Firmware(ctx context.Context, id int64) ([]byte, error)
	HasSource(ctx context.Context, source string) (bool, error)
	Branches(ctx context.Context) ([]string, error)
	Ping(ctx context.Context) error
}

// MemStore is an in-memory Store.
type MemStore struct {
	mu     sync.RWMutex
	builds []Build
	blobs  map[int64][]byte
}

func NewMemStore() *MemStore { return &MemStore{blobs: map[int64][]byte{}} }

func (s *MemStore) AddBuild(_ context.Context, source string, m Manifest, fw []byte) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, b := range s.builds {
		if b.Manifest.Firmware.SHA256 == m.Firmware.SHA256 && b.Manifest.Commit == m.Commit {
			return 0, ErrDuplicate
		}
		if source != "upload" && b.Source == source {
			return 0, ErrDuplicate
		}
	}
	id := int64(len(s.builds) + 1)
	s.builds = append(s.builds, Build{ID: id, Source: source, Manifest: m})
	s.blobs[id] = fw
	return id, nil
}

func (s *MemStore) ListBuilds(_ context.Context, branch string, limit int) ([]Build, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Build
	for i := len(s.builds) - 1; i >= 0; i-- {
		b := s.builds[i]
		if branch == "" || b.Manifest.Branch == branch {
			out = append(out, b)
		}
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

func (s *MemStore) GetBuild(_ context.Context, id int64) (Build, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if id < 1 || id > int64(len(s.builds)) {
		return Build{}, ErrNotFound
	}
	return s.builds[id-1], nil
}

func (s *MemStore) Firmware(_ context.Context, id int64) ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fw, ok := s.blobs[id]
	if !ok {
		return nil, ErrNotFound
	}
	return fw, nil
}

func (s *MemStore) HasSource(_ context.Context, source string) (bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, b := range s.builds {
		if b.Source == source {
			return true, nil
		}
	}
	return false, nil
}

func (s *MemStore) Branches(_ context.Context) ([]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	seen := map[string]bool{}
	var out []string
	for _, b := range s.builds {
		if !seen[b.Manifest.Branch] {
			seen[b.Manifest.Branch] = true
			out = append(out, b.Manifest.Branch)
		}
	}
	sort.Strings(out)
	return out, nil
}

func (s *MemStore) Ping(context.Context) error { return nil }
