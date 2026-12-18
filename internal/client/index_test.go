package client

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"

	"f2f/internal/protocol"
)

// TestFetchFileIndexReadsCiphertext checks that a search can download the
// opaque indexes without sending the query, and that this client's own blob
// is left out.
func TestFetchFileIndexReadsCiphertext(t *testing.T) {
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	blob := []byte("ciphertext")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") != "" {
			t.Errorf("query was sent: %s", r.URL.RawQuery)
		}
		q := r.URL.Query()
		ts := q.Get("timestamp")
		var n int64
		for _, c := range ts {
			n = n*10 + int64(c-'0')
		}
		sig, err := base64.StdEncoding.DecodeString(q.Get("signature"))
		if err != nil {
			t.Fatal(err)
		}
		if !protocol.Verify(id.PublicKey, q.Get("community_id"), id.ID, n, []byte("GET /v1/index"), sig) {
			t.Fatal("signature")
		}
		w.Header().Set("Content-Type", "application/json")
		own := base64.StdEncoding.EncodeToString([]byte("mine"))
		other := base64.StdEncoding.EncodeToString(blob)
		w.Write([]byte(`{"` + id.ID + `":"` + own + `","peer-b":"` + other + `"}`))
	}))
	defer srv.Close()

	got, err := FetchFileIndex(srv.URL, "community", id)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got[id.ID]; ok {
		t.Fatal("own index was kept")
	}
	if string(got["peer-b"]) != string(blob) {
		t.Fatalf("blob %q", got["peer-b"])
	}
}
