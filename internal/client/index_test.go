package client

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"f2f/internal/protocol"
)

// TestFetchFileIndexReadsCiphertext checks that a search can download the
// opaque indexes without sending the query, and that this client's own blob
// is left out. Both the peer and derived-community signatures are checked.
func TestFetchFileIndexReadsCiphertext(t *testing.T) {
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	const secret = "secret-fort-123456789"
	cid := protocol.CommunityID("test", secret)
	communityKey, err := protocol.DeriveCommunityKey(cid, secret)
	if err != nil {
		t.Fatal(err)
	}
	blob := []byte("ciphertext")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") != "" {
			t.Errorf("query was sent: %s", r.URL.RawQuery)
		}
		q := r.URL.Query()
		ts, err := strconv.ParseInt(q.Get("timestamp"), 10, 64)
		if err != nil {
			t.Errorf("timestamp: %v", err)
			return
		}
		sig, err := base64.StdEncoding.DecodeString(q.Get("signature"))
		if err != nil {
			t.Errorf("signature: %v", err)
			return
		}
		if !protocol.Verify(id.PublicKey, cid, id.ID, ts, []byte("GET /v1/index"), sig) {
			t.Error("peer signature")
		}
		communitySig, err := base64.StdEncoding.DecodeString(q.Get("community_signature"))
		if err != nil {
			t.Errorf("community signature: %v", err)
			return
		}
		if !protocol.VerifyCommunity(communityKey.PublicKey, cid, id.ID, ts, []byte("GET /v1/index"), communitySig) {
			t.Error("community signature")
		}
		w.Header().Set("Content-Type", "application/json")
		own := base64.StdEncoding.EncodeToString([]byte("mine"))
		other := base64.StdEncoding.EncodeToString(blob)
		w.Write([]byte(`{"` + id.ID + `":"` + own + `","peer-b":"` + other + `"}`))
	}))
	defer srv.Close()

	got, err := FetchFileIndex(srv.URL, cid, id, secret, 0)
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
