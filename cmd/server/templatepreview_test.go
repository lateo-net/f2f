//go:build linux

package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"f2f/internal/storage"
	"f2f/internal/templates"
)

// TestTemplatePreviewUsesThePictureRatio checks that a missing swatch is built
// on the first read, at the picture's proportions, and that light is refused.
func TestTemplatePreviewUsesThePictureRatio(t *testing.T) {
	st, err := storage.Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s := &Server{store: st}
	const id = "abcd1234abcd1234"
	css := previewSheet(t, 960, 540)
	if err := st.SaveTemplate(id, "Gunnm", "<p>x</p>", css, "a", ""); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/template/preview?id=light", nil)
	req.RemoteAddr = "192.0.2.40:40000"
	s.handleTemplatePreview(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("light: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/v1/template/preview?id="+id, nil)
	req.RemoteAddr = "192.0.2.41:40000"
	s.handleTemplatePreview(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), fmt.Sprintf(`"width":%d`, templates.PreviewEdge)) || !strings.Contains(rec.Body.String(), `"height":270`) {
		t.Fatalf("preview: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "data:image/jpeg;base64,") {
		t.Fatal("preview is not a jpeg")
	}
	missing, err := st.TemplatesMissingPreview(8)
	if err != nil || len(missing) != 0 {
		t.Fatalf("stored preview missing %+v err %v", missing, err)
	}
}

// TestEnsureMissingPreviewsBuildsOne checks the daily pass fills a theme
// that was stored without a swatch.
func TestEnsureMissingPreviewsBuildsOne(t *testing.T) {
	st, err := storage.Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s := &Server{store: st}
	const id = "abcd1234abcd1234"
	if err := st.SaveTemplate(id, "Gunnm", "<p>x</p>", "body{background-color:#222;color:#ddd}", "a", ""); err != nil {
		t.Fatal(err)
	}
	s.ensureMissingPreviews()
	got, ok, err := st.GetTemplatePreview(id)
	if err != nil || !ok || got.Color != "#222" || got.Ink != "#ddd" {
		t.Fatalf("preview %+v ok %v err %v", got, ok, err)
	}
	s.ensureMissingPreviews()
	missing, err := st.TemplatesMissingPreview(8)
	if err != nil || len(missing) != 0 {
		t.Fatalf("built again %+v err %v", missing, err)
	}
}

// previewSheet is a stylesheet with one wide PNG, as an uploaded theme stores it.
func previewSheet(t *testing.T, w, h int) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.NRGBA{R: 10, G: 20, B: 30, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	url := "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
	return `body { background-color: #120e0c; background-image: url("` + url + `"); color: #f4ead8; }`
}
