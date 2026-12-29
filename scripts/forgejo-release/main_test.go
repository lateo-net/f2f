package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// fmtID formats a release id for the fake asset path.
func fmtID(id int64) string {
	return fmt.Sprintf("%d", id)
}

func TestPublishCreatesStableRelease(t *testing.T) {
	dir := writeReleaseDir(t)
	fake := newForgejoFake(t)
	setForgejoEnv(t, fake.URL)
	if err := publish("v0.1.0", dir, "v0.1.0", "Release stable v0.1.0.", false, false); err != nil {
		t.Fatal(err)
	}
	if fake.release("v0.1.0") == nil {
		t.Fatal("stable release missing")
	}
	if fake.release("v0.1.0").Prerelease {
		t.Fatal("stable release marked prerelease")
	}
	if !fake.hasAsset("v0.1.0", "manifest.json") || !fake.hasAsset("v0.1.0", "f2f-client-linux-amd64") {
		t.Fatalf("assets: %#v", fake.release("v0.1.0").Assets)
	}
}

func TestPublishRefusesExistingStable(t *testing.T) {
	dir := writeReleaseDir(t)
	fake := newForgejoFake(t)
	fake.putRelease("v0.1.0", false)
	setForgejoEnv(t, fake.URL)
	if err := publish("v0.1.0", dir, "", "", false, false); err == nil {
		t.Fatal("existing stable release replaced")
	}
}

func TestPublishReplacesUnstable(t *testing.T) {
	dir := writeReleaseDir(t)
	fake := newForgejoFake(t)
	fake.putRelease("unstable", true)
	setForgejoEnv(t, fake.URL)
	if err := publish("unstable", dir, "unstable", "unstable", true, true); err != nil {
		t.Fatal(err)
	}
	rel := fake.release("unstable")
	if rel == nil || !rel.Prerelease {
		t.Fatalf("unstable: %#v", rel)
	}
	if fake.deletes < 2 {
		t.Fatalf("unstable was not replaced: deletes=%d", fake.deletes)
	}
}

func TestPublishRefusesReplaceOfStable(t *testing.T) {
	if err := publish("v0.1.0", t.TempDir(), "", "", false, true); err == nil {
		t.Fatal("stable replace accepted")
	}
}

func TestReleaseFilesRequireSignedManifest(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte("{}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := releaseFiles(dir); err == nil {
		t.Fatal("unsigned directory accepted")
	}
}

// writeReleaseDir prepares a minimal signed release directory.
func writeReleaseDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"manifest.json", "manifest.json.sig", "f2f-client-linux-amd64"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// setForgejoEnv points the publisher at the fake API.
func setForgejoEnv(t *testing.T, server string) {
	t.Helper()
	t.Setenv("FORGEJO_API_URL", server+"/api/v1")
	t.Setenv("FORGEJO_TOKEN", "test-token")
	t.Setenv("GITHUB_REPOSITORY", "lateo/f2f")
	t.Setenv("GITHUB_SHA", "abc123")
}

type fakeRelease struct {
	ID         int64
	Tag        string
	Prerelease bool
	Assets     []string
}

type forgejoFake struct {
	*httptest.Server
	mu       sync.Mutex
	nextID   int64
	releases map[string]*fakeRelease
	deletes  int
}

// newForgejoFake serves the release endpoints used by the publisher.
func newForgejoFake(t *testing.T) *forgejoFake {
	t.Helper()
	fake := &forgejoFake{nextID: 1, releases: map[string]*fakeRelease{}}
	fake.Server = httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(fake.Close)
	return fake
}

// putRelease seeds an existing release.
func (f *forgejoFake) putRelease(tag string, prerelease bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.releases[tag] = &fakeRelease{ID: f.nextID, Tag: tag, Prerelease: prerelease}
	f.nextID++
}

// release returns a copy of the named release.
func (f *forgejoFake) release(tag string) *fakeRelease {
	f.mu.Lock()
	defer f.mu.Unlock()
	rel := f.releases[tag]
	if rel == nil {
		return nil
	}
	copy := *rel
	copy.Assets = append([]string(nil), rel.Assets...)
	return &copy
}

// hasAsset reports whether the release received name.
func (f *forgejoFake) hasAsset(tag, name string) bool {
	rel := f.release(tag)
	if rel == nil {
		return false
	}
	for _, asset := range rel.Assets {
		if asset == name {
			return true
		}
	}
	return false
}

// serve handles the subset of the ForgeJo API used by the publisher.
func (f *forgejoFake) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "token test-token" {
		http.Error(w, "auth", http.StatusUnauthorized)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/repos/lateo/f2f")
	switch {
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/releases/tags/"):
		tag := strings.TrimPrefix(path, "/releases/tags/")
		f.mu.Lock()
		rel := f.releases[tag]
		f.mu.Unlock()
		if rel == nil {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": rel.ID})
	case r.Method == http.MethodDelete && strings.HasPrefix(path, "/releases/tags/"):
		tag := strings.TrimPrefix(path, "/releases/tags/")
		f.mu.Lock()
		delete(f.releases, tag)
		f.deletes++
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodDelete && strings.HasPrefix(path, "/tags/"):
		f.mu.Lock()
		f.deletes++
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPost && path == "/releases":
		var in struct {
			Tag        string `json:"tag_name"`
			Prerelease bool   `json:"prerelease"`
		}
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &in)
		f.mu.Lock()
		if _, exists := f.releases[in.Tag]; exists {
			f.mu.Unlock()
			http.Error(w, "exists", http.StatusConflict)
			return
		}
		rel := &fakeRelease{ID: f.nextID, Tag: in.Tag, Prerelease: in.Prerelease}
		f.nextID++
		f.releases[in.Tag] = rel
		f.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"id": rel.ID})
	case r.Method == http.MethodPost && strings.Contains(path, "/assets"):
		name := r.URL.Query().Get("name")
		idText := strings.TrimPrefix(path, "/releases/")
		idText = strings.TrimSuffix(idText, "/assets")
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, rel := range f.releases {
			if fmtID(rel.ID) == idText {
				rel.Assets = append(rel.Assets, name)
				w.WriteHeader(http.StatusCreated)
				return
			}
		}
		http.NotFound(w, r)
	default:
		http.NotFound(w, r)
	}
}
