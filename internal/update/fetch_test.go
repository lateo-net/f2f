package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCheckFetchURLCustomLANAndPublic(t *testing.T) {
	lan := Policy{Enabled: true, Source: SourceCustom, Channel: ChannelStable, URL: "http://127.0.0.1/f2f", AllowHTTP: true}
	if err := checkFetchURL(lan, lan.URL+"/stable/manifest.json"); err != nil {
		t.Fatal(err)
	}
	public := lan
	public.URL = "https://8.8.8.8/f2f"
	if err := checkFetchURL(public, "https://8.8.8.8/f2f/stable/manifest.json"); err == nil {
		t.Fatal("public custom address accepted")
	}
}

func TestFetchManifestRejectsUnsignedLAN(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/stable/manifest.json" {
			_, _ = w.Write([]byte(`{"channel":"stable","commit":"e666e18abcd","date":"2026-12-28","files":{"f2f-client-linux-amd64":{"sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","size":6}}}`))
			return
		}
		if r.URL.Path == "/stable/manifest.json.sig" {
			_, _ = w.Write(make([]byte, 64))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	p := Policy{Enabled: true, Source: SourceCustom, Channel: ChannelStable, URL: srv.URL, AllowHTTP: true}
	if _, err := FetchManifest(context.Background(), p); err == nil {
		t.Fatal("unsigned manifest accepted")
	}
}

func TestFetchRedirectMustKeepPolicy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://8.8.8.8/stable/manifest.json", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	p := Policy{Enabled: true, Source: SourceCustom, Channel: ChannelStable, URL: srv.URL, AllowHTTP: true}
	if _, err := FetchManifest(context.Background(), p); err == nil {
		t.Fatal("redirect to a public address accepted")
	}
}
