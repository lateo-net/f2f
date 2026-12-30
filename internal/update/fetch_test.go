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

func TestFetchFollowsSignedQueryRedirect(t *testing.T) {
	body := []byte(`{"channel":"stable","commit":"e666e18abcd","date":"2026-12-28","files":{"f2f-client-linux-amd64":{"sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","size":6}}}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/stable/manifest.json":
			http.Redirect(w, r, "/cdn/manifest.json?sig=abc", http.StatusFound)
		case "/stable/manifest.json.sig":
			http.Redirect(w, r, "/cdn/manifest.json.sig?sig=abc", http.StatusFound)
		case "/cdn/manifest.json":
			_, _ = w.Write(body)
		case "/cdn/manifest.json.sig":
			_, _ = w.Write(make([]byte, 64))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	p := Policy{Enabled: true, Source: SourceCustom, Channel: ChannelStable, URL: srv.URL, AllowHTTP: true}
	if err := checkRedirectURL(p, srv.URL+"/cdn/manifest.json?sig=abc"); err != nil {
		t.Fatal(err)
	}
	// The redirect is followed; the unsigned body is then refused.
	if _, err := FetchManifest(context.Background(), p); err == nil || err.Error() == "téléchargement refusé" || err.Error() == "adresse de mise à jour refusée" {
		t.Fatalf("signed redirect stopped too early: %v", err)
	}
}

func TestFetchServerChecksDigest(t *testing.T) {
	body := []byte("server-bin")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/stable/f2f-server-linux-amd64" {
			_, _ = w.Write(body)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	p := Policy{Enabled: true, Source: SourceCustom, Channel: ChannelStable, URL: srv.URL, AllowHTTP: true}
	m := Manifest{Files: map[string]File{
		"f2f-server-linux-amd64": {SHA256: FileDigest(body), Size: int64(len(body))},
	}}
	got, err := FetchServer(context.Background(), p, m, "linux", "amd64")
	if err != nil || string(got) != string(body) {
		t.Fatalf("fetch: %q %v", got, err)
	}
	m.Files["f2f-server-linux-amd64"] = File{SHA256: FileDigest([]byte("other")), Size: int64(len(body))}
	if _, err := FetchServer(context.Background(), p, m, "linux", "amd64"); err == nil {
		t.Fatal("bad digest accepted")
	}
	if _, err := FetchServer(context.Background(), p, m, "windows", "amd64"); err == nil {
		t.Fatal("windows server accepted")
	}
}

func TestRedirectURLAllowsForgeQuery(t *testing.T) {
	p := DefaultPolicy(false)
	raw := "https://release-assets.githubusercontent.com/github-production-release-asset/1/manifest.json?sig=abc"
	if err := checkRedirectURL(p, raw); err != nil {
		t.Fatal(err)
	}
	if err := checkFetchURL(p, raw); err == nil {
		t.Fatal("configured forge URL with a query was accepted")
	}
}

func TestForgeRedirectRefusesLoopback(t *testing.T) {
	p := DefaultPolicy(false)
	p.AllowHTTP = true
	if err := checkRedirectURL(p, "http://127.0.0.1/manifest.json"); err == nil {
		t.Fatal("forge redirect to loopback accepted")
	}
	if err := checkRedirectURL(p, "http://192.168.1.8/manifest.json"); err == nil {
		t.Fatal("forge redirect to a private address accepted")
	}
	lan := Policy{Enabled: true, Source: SourceCustom, Channel: ChannelStable, URL: "http://127.0.0.1/f2f", AllowHTTP: true}
	if err := checkRedirectURL(lan, "http://127.0.0.1/cdn/manifest.json"); err != nil {
		t.Fatal(err)
	}
}
