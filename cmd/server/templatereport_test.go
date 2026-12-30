//go:build linux

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/templates"
)

// themeCallN gives each test request its own source address.
var themeCallN int

// themeCall posts one signed theme action and returns the recorder.
// Each call uses its own address so the per-address budget does not hide the rule under test.
func themeCall(s *Server, id *protocol.PeerIdentity, path, payload, themeID string) *httptest.ResponseRecorder {
	themeCallN++
	ts := time.Now().Unix()
	sig := id.Sign(protocol.TemplateScope, id.ID, ts, []byte(payload))
	body, _ := json.Marshal(map[string]any{
		"id":         themeID,
		"peer_id":    id.ID,
		"timestamp":  ts,
		"signature":  base64.StdEncoding.EncodeToString(sig),
		"public_key": base64.StdEncoding.EncodeToString(id.PublicKey),
	})
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	req.RemoteAddr = fmt.Sprintf("192.0.2.%d:40000", themeCallN)
	rec := httptest.NewRecorder()
	switch path {
	case "/v1/templates/report":
		s.handleTemplateReport(rec, req)
	case "/v1/templates/reports":
		s.handleTemplateReports(rec, req)
	case "/v1/templates/ignore":
		s.handleTemplateIgnore(rec, req)
	default:
		s.handleTemplateRemove(rec, req)
	}
	return rec
}

// TestTemplateRemovalNeedsAReport checks that a member can report a theme,
// that only a moderator can delete it, and that an unreported theme stays.
func TestTemplateRemovalNeedsAReport(t *testing.T) {
	s, cid := wallChainFixture(t)
	mod, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	member, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.store.SetCreator(cid, mod.ID); err != nil {
		t.Fatal(err)
	}
	s.themeModerators = map[string]bool{mod.ID: true}
	const id = "abcd1234abcd1234"
	if err := s.store.SaveTemplate(id, "gunnm", "<p>x</p>", "body{}", "a", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.store.NoteTemplateUploader(id, mod.ID); err != nil {
		t.Fatal(err)
	}
	if rec := themeCall(s, member, "/v1/templates/report", protocol.TemplateReportPayload("light"), "light"); rec.Code != http.StatusBadRequest {
		t.Fatalf("light: %d %s", rec.Code, rec.Body.String())
	}
	if rec := themeCall(s, member, "/v1/templates/report", protocol.TemplateReportPayload("missingmissing1"), "missingmissing1"); rec.Code != http.StatusNotFound {
		t.Fatalf("missing: %d %s", rec.Code, rec.Body.String())
	}
	if rec := themeCall(s, mod, "/v1/templates/remove", protocol.TemplateRemovePayload(id), id); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not reported") {
		t.Fatalf("unreported remove: %d %s", rec.Code, rec.Body.String())
	}
	if rec := themeCall(s, member, "/v1/templates/report", protocol.TemplateReportPayload(id), id); rec.Code != http.StatusOK {
		t.Fatalf("report: %d %s", rec.Code, rec.Body.String())
	}
	if rec := themeCall(s, member, "/v1/templates/report", protocol.TemplateReportPayload(id), id); rec.Code != http.StatusOK {
		t.Fatalf("repeat: %d %s", rec.Code, rec.Body.String())
	}
	rows, err := s.store.ListTemplateReports()
	if err != nil || len(rows) != 1 || rows[0].Peer != member.ID || rows[0].Name != "gunnm" {
		t.Fatalf("stored %+v err %v", rows, err)
	}
	if rec := themeCall(s, member, "/v1/templates/remove", protocol.TemplateRemovePayload(id), id); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not moderator") {
		t.Fatalf("member remove: %d %s", rec.Code, rec.Body.String())
	}
	if rec := themeCall(s, member, "/v1/templates/reports", protocol.TemplateReportsPayload(), ""); rec.Code != http.StatusForbidden {
		t.Fatalf("member list: %d %s", rec.Code, rec.Body.String())
	}
	listed := themeCall(s, mod, "/v1/templates/reports", protocol.TemplateReportsPayload(), "")
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), member.ID) || !strings.Contains(listed.Body.String(), "Gunnm") || !strings.Contains(listed.Body.String(), `"uploader":"`+mod.ID+`"`) || strings.Contains(listed.Body.String(), `"author"`) {
		t.Fatalf("moderator list: %d %s", listed.Code, listed.Body.String())
	}
	get := httptest.NewRecorder()
	s.handleTemplates(get, httptest.NewRequest(http.MethodGet, "/v1/templates", nil))
	if get.Code != http.StatusOK || !strings.Contains(get.Body.String(), `"reported"`) || !strings.Contains(get.Body.String(), id) {
		body, _ := io.ReadAll(get.Body)
		t.Fatalf("public list: %d %s", get.Code, body)
	}
	if rec := themeCall(s, mod, "/v1/templates/remove", protocol.TemplateRemovePayload(id), id); rec.Code != http.StatusOK {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body.String())
	}
	ok, err := s.store.TemplateExists(id)
	if err != nil || ok {
		t.Fatalf("deleted theme still stored %v err %v", ok, err)
	}
	if rec := themeCall(s, mod, "/v1/templates/remove", protocol.TemplateRemovePayload(id), id); rec.Code != http.StatusNotFound {
		t.Fatalf("second remove: %d %s", rec.Code, rec.Body.String())
	}
}

// TestTemplateIgnoreClearsReports checks that a moderator can dismiss theme
// reports without deleting the theme, and that a later report lists it again.
func TestTemplateIgnoreClearsReports(t *testing.T) {
	s, cid := wallChainFixture(t)
	mod, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	member, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.store.SetCreator(cid, mod.ID); err != nil {
		t.Fatal(err)
	}
	s.themeModerators = map[string]bool{mod.ID: true}
	const id = "abcd1234abcd1234"
	if err := s.store.SaveTemplate(id, "Gunnm", "<p>x</p>", "body{}", "a", ""); err != nil {
		t.Fatal(err)
	}
	if rec := themeCall(s, mod, "/v1/templates/ignore", protocol.TemplateIgnorePayload("light"), "light"); rec.Code != http.StatusBadRequest {
		t.Fatalf("light: %d %s", rec.Code, rec.Body.String())
	}
	if rec := themeCall(s, mod, "/v1/templates/ignore", protocol.TemplateIgnorePayload("missingmissing1"), "missingmissing1"); rec.Code != http.StatusNotFound {
		t.Fatalf("missing: %d %s", rec.Code, rec.Body.String())
	}
	if rec := themeCall(s, member, "/v1/templates/report", protocol.TemplateReportPayload(id), id); rec.Code != http.StatusOK {
		t.Fatalf("report: %d %s", rec.Code, rec.Body.String())
	}
	if rec := themeCall(s, member, "/v1/templates/ignore", protocol.TemplateIgnorePayload(id), id); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not moderator") {
		t.Fatalf("member ignore: %d %s", rec.Code, rec.Body.String())
	}
	if rec := themeCall(s, mod, "/v1/templates/ignore", protocol.TemplateIgnorePayload(id), id); rec.Code != http.StatusOK {
		t.Fatalf("ignore: %d %s", rec.Code, rec.Body.String())
	}
	rows, err := s.store.ListTemplateReports()
	if err != nil || len(rows) != 0 {
		t.Fatalf("reports after ignore: %+v err %v", rows, err)
	}
	ok, err := s.store.TemplateExists(id)
	if err != nil || !ok {
		t.Fatalf("theme removed by ignore ok=%v err %v", ok, err)
	}
	if rec := themeCall(s, mod, "/v1/templates/ignore", protocol.TemplateIgnorePayload(id), id); rec.Code != http.StatusOK {
		t.Fatalf("second ignore: %d %s", rec.Code, rec.Body.String())
	}
	if rec := themeCall(s, mod, "/v1/templates/remove", protocol.TemplateRemovePayload(id), id); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not reported") {
		t.Fatalf("remove after ignore: %d %s", rec.Code, rec.Body.String())
	}
	if rec := themeCall(s, member, "/v1/templates/report", protocol.TemplateReportPayload(id), id); rec.Code != http.StatusOK {
		t.Fatalf("report again: %d %s", rec.Code, rec.Body.String())
	}
	rows, err = s.store.ListTemplateReports()
	if err != nil || len(rows) != 1 || rows[0].Peer != member.ID {
		t.Fatalf("report returned: %+v err %v", rows, err)
	}
}

// TestSignedTemplateListNamesTheThemeModerator checks that a signed catalog
// read says whether this peer may moderate themes. An anonymous read omits
// the flag. A community creator who is not listed is not a theme moderator.
func TestSignedTemplateListNamesTheThemeModerator(t *testing.T) {
	s, cid := wallChainFixture(t)
	mod, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	creator, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.store.SetCreator(cid, creator.ID); err != nil {
		t.Fatal(err)
	}
	s.themeModerators = map[string]bool{mod.ID: true}

	anon := httptest.NewRecorder()
	s.handleTemplates(anon, httptest.NewRequest(http.MethodGet, "/v1/templates", nil))
	if anon.Code != http.StatusOK || strings.Contains(anon.Body.String(), "theme_moderator") {
		t.Fatalf("anonymous list: %d %s", anon.Code, anon.Body.String())
	}

	listed := signedTemplateList(s, mod)
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), `"theme_moderator":true`) {
		t.Fatalf("listed peer: %d %s", listed.Code, listed.Body.String())
	}
	other := signedTemplateList(s, creator)
	if other.Code != http.StatusOK || !strings.Contains(other.Body.String(), `"theme_moderator":false`) {
		t.Fatalf("community creator: %d %s", other.Code, other.Body.String())
	}

	bad := httptest.NewRecorder()
	s.handleTemplates(bad, httptest.NewRequest(http.MethodGet, "/v1/templates?peer_id="+mod.ID, nil))
	if bad.Code != http.StatusUnauthorized {
		t.Fatalf("partial signature: %d %s", bad.Code, bad.Body.String())
	}
}

// signedTemplateList asks GET /v1/templates with a theme-role signature.
func signedTemplateList(s *Server, id *protocol.PeerIdentity) *httptest.ResponseRecorder {
	themeCallN++
	ts := time.Now().Unix()
	sig := id.Sign(protocol.TemplateScope, id.ID, ts, []byte(protocol.TemplateRolePayload()))
	query := url.Values{}
	query.Set("peer_id", id.ID)
	query.Set("timestamp", strconv.FormatInt(ts, 10))
	query.Set("signature", base64.StdEncoding.EncodeToString(sig))
	query.Set("public_key", base64.StdEncoding.EncodeToString(id.PublicKey))
	req := httptest.NewRequest(http.MethodGet, "/v1/templates?"+query.Encode(), nil)
	req.RemoteAddr = fmt.Sprintf("192.0.2.%d:40000", themeCallN)
	rec := httptest.NewRecorder()
	s.handleTemplates(rec, req)
	return rec
}

// postThemeUpload posts one template body and returns the recorder.
func postThemeUpload(s *Server, body []byte, addr string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/v1/templates", bytes.NewReader(body))
	req.RemoteAddr = addr
	rec := httptest.NewRecorder()
	s.handleTemplates(rec, req)
	return rec
}

// TestTemplateUploadRecordsTheSigner checks that a signed upload stores the
// signer, that a later signer does not replace that peer, and that a missing
// or bad signature stores nothing.
func TestTemplateUploadRecordsTheSigner(t *testing.T) {
	s, _ := wallChainFixture(t)
	signer, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	other, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	html := "<p>x</p>"
	id := templates.ID("Gunnm", html)
	unsigned, _ := json.Marshal(map[string]string{
		"name": "gunnm", "html": html, "css": "body{}", "author": "local",
	})
	if rec := postThemeUpload(s, unsigned, "192.0.2.70:40000"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unsigned: %d %s", rec.Code, rec.Body.String())
	}
	ok, err := s.store.TemplateExists(id)
	if err != nil || ok {
		t.Fatalf("unsigned stored ok=%v err %v", ok, err)
	}
	badHTML := "<p>y</p>"
	badID := templates.ID("Asimov", badHTML)
	ts := time.Now().Unix()
	wrong := signer.Sign(protocol.TemplateScope, signer.ID, ts, []byte(protocol.TemplateUploadPayload("not-this-page")))
	bad, _ := json.Marshal(map[string]any{
		"name": "Asimov", "html": badHTML, "css": "body{}",
		"peer_id": signer.ID, "timestamp": ts,
		"signature":  base64.StdEncoding.EncodeToString(wrong),
		"public_key": base64.StdEncoding.EncodeToString(signer.PublicKey),
	})
	if rec := postThemeUpload(s, bad, "192.0.2.71:40000"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad signature: %d %s", rec.Code, rec.Body.String())
	}
	ok, err = s.store.TemplateExists(badID)
	if err != nil || ok {
		t.Fatalf("bad signature stored ok=%v err %v", ok, err)
	}
	ts = time.Now().Unix()
	sig := signer.Sign(protocol.TemplateScope, signer.ID, ts, []byte(protocol.TemplateUploadPayload(id)))
	good, _ := json.Marshal(map[string]any{
		"name": "Gunnm", "html": html, "css": "body{}", "author": "alice",
		"peer_id": signer.ID, "timestamp": ts,
		"signature":  base64.StdEncoding.EncodeToString(sig),
		"public_key": base64.StdEncoding.EncodeToString(signer.PublicKey),
	})
	if rec := postThemeUpload(s, good, "192.0.2.72:40000"); rec.Code != http.StatusOK {
		t.Fatalf("signed: %d %s", rec.Code, rec.Body.String())
	}
	if got := templateColumn(t, s, id, "uploader"); got != signer.ID {
		t.Fatalf("uploader %q", got)
	}
	if got := templateColumn(t, s, id, "author"); got != "alice" {
		t.Fatalf("author %q", got)
	}
	ts = time.Now().Unix()
	sig = other.Sign(protocol.TemplateScope, other.ID, ts, []byte(protocol.TemplateUploadPayload(id)))
	again, _ := json.Marshal(map[string]any{
		"name": "Gunnm", "html": html, "css": "body{}",
		"peer_id": other.ID, "timestamp": ts,
		"signature":  base64.StdEncoding.EncodeToString(sig),
		"public_key": base64.StdEncoding.EncodeToString(other.PublicKey),
	})
	if rec := postThemeUpload(s, again, "192.0.2.73:40000"); rec.Code != http.StatusOK {
		t.Fatalf("second signer: %d %s", rec.Code, rec.Body.String())
	}
	if got := templateColumn(t, s, id, "uploader"); got != signer.ID {
		t.Fatalf("uploader replaced %q", got)
	}
}

// TestThemeCatalogRefusesANewThemeWhenFull checks the uploaded catalog cap.
// A re-upload of an id already stored is still accepted.
func TestThemeCatalogRefusesANewThemeWhenFull(t *testing.T) {
	s, _ := wallChainFixture(t)
	signer, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < maxUploadedThemes; i++ {
		id := fmt.Sprintf("%016x", i+1)
		if err := s.store.SaveTemplate(id, fmt.Sprintf("Theme %d", i), "<p>x</p>", "body{}", "a", ""); err != nil {
			t.Fatal(err)
		}
	}
	html := "<p>full</p>"
	name := "Overflow"
	id := templates.ID(name, html)
	ts := time.Now().Unix()
	sig := signer.Sign(protocol.TemplateScope, signer.ID, ts, []byte(protocol.TemplateUploadPayload(id)))
	body, _ := json.Marshal(map[string]any{
		"name": name, "html": html, "css": "body{}",
		"peer_id": signer.ID, "timestamp": ts,
		"signature":  base64.StdEncoding.EncodeToString(sig),
		"public_key": base64.StdEncoding.EncodeToString(signer.PublicKey),
	})
	if rec := postThemeUpload(s, body, "192.0.2.80:40000"); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("full catalog: %d %s", rec.Code, rec.Body.String())
	}
	existing := fmt.Sprintf("%016x", 1)
	ok, err := s.store.TemplateExists(existing)
	if err != nil || !ok {
		t.Fatalf("seed missing ok=%v err %v", ok, err)
	}
}

// templateColumn reads one stored field of a theme.
func templateColumn(t *testing.T, s *Server, id, key string) string {
	t.Helper()
	rows, err := s.store.ListTemplates()
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row["id"] == id {
			return row[key]
		}
	}
	t.Fatalf("missing %s", id)
	return ""
}
