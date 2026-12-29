//go:build linux

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/storage"
)

const (
	oldDropTemplateID = "1111111111111111"
	newDropTemplateID = "2222222222222222"
)

// templateDropFixture stores two copies of one global theme name.
func templateDropFixture(t *testing.T) (*Server, *storage.Store) {
	t.Helper()
	st, err := storage.Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.SaveTemplate(oldDropTemplateID, "Army", "", "old", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveTemplate(newDropTemplateID, "Army", "", "new", "", ""); err != nil {
		t.Fatal(err)
	}
	return &Server{store: st, communities: map[string]*Community{}, lockouts: map[string]*lockout{}}, st
}

// templateDropRequest sends one duplicate cleanup request, optionally signed.
func templateDropRequest(s *Server, id *protocol.PeerIdentity, signed bool) *httptest.ResponseRecorder {
	body := map[string]any{"drop": []string{oldDropTemplateID}}
	if signed {
		ts := time.Now().Unix()
		payload := "template-drop|" + oldDropTemplateID
		sig := id.Sign(protocol.TemplateScope, id.ID, ts, []byte(payload))
		body["peer_id"] = id.ID
		body["timestamp"] = ts
		body["signature"] = base64.StdEncoding.EncodeToString(sig)
		body["public_key"] = base64.StdEncoding.EncodeToString(id.PublicKey)
	}
	raw, _ := json.Marshal(body)
	rec := httptest.NewRecorder()
	s.handleTemplateDrop(rec, httptest.NewRequest(http.MethodPost, "/v1/templates/drop", bytes.NewReader(raw)))
	return rec
}

// TestTemplateDropRequiresSignature checks that cleanup cannot be anonymous.
func TestTemplateDropRequiresSignature(t *testing.T) {
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}

	t.Run("unsigned request is refused", func(t *testing.T) {
		s, st := templateDropFixture(t)
		if rec := templateDropRequest(s, id, false); rec.Code != http.StatusUnauthorized {
			t.Fatalf("unsigned drop: %d %s", rec.Code, rec.Body.String())
		}
		if exists, err := st.TemplateExists(oldDropTemplateID); err != nil || !exists {
			t.Fatalf("unsigned drop deleted a template: exists=%v err=%v", exists, err)
		}
	})

	t.Run("signature over the ID set succeeds", func(t *testing.T) {
		s, st := templateDropFixture(t)
		if rec := templateDropRequest(s, id, true); rec.Code != http.StatusOK {
			t.Fatalf("signed drop: %d %s", rec.Code, rec.Body.String())
		}
		if exists, err := st.TemplateExists(oldDropTemplateID); err != nil || exists {
			t.Fatalf("signed drop did not delete the old copy: exists=%v err=%v", exists, err)
		}
		if exists, err := st.TemplateExists(newDropTemplateID); err != nil || !exists {
			t.Fatalf("signed drop deleted the retained copy: exists=%v err=%v", exists, err)
		}
	})
}
