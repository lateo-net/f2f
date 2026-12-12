package templates

import (
	"archive/zip"
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

func tinyPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.NRGBA{R: 200, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func zipBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, body := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestExtractInlinesPNG(t *testing.T) {
	raw := zipBytes(t, map[string]string{
		"style.css": "body { background: url(fond.png); }",
		"fond.png":  string(tinyPNG(t)),
	})
	_, css, err := ExtractTemplate(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(css, `url("data:image/png;base64,`) {
		t.Fatalf("css = %s", css)
	}
	if _, _, err := Sanitize("", css); err != nil {
		t.Fatal(err)
	}
}

func TestExtractRejectsRemoteAndMissing(t *testing.T) {
	raw := zipBytes(t, map[string]string{
		"style.css": "body { background: url(https://evil.test/a.png); }",
	})
	_, css, err := ExtractTemplate(raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Sanitize("", css); err == nil {
		t.Fatal("remote image was accepted")
	}
	missing := zipBytes(t, map[string]string{
		"style.css": "body { background: url(absent.png); }",
	})
	if _, _, err := ExtractTemplate(missing); err == nil {
		t.Fatal("missing image was accepted")
	}
	note := zipBytes(t, map[string]string{
		"style.css": "body{}",
		"note.txt":  "x",
	})
	if _, _, err := ExtractTemplate(note); err == nil {
		t.Fatal("unexpected file was accepted")
	}
}

func TestSanitizeAllowsImageTag(t *testing.T) {
	pngURL := dataImageURL("png", tinyPNG(t))
	html := `<img src="` + pngURL + `" alt="">`
	if _, _, err := Sanitize(html, ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Sanitize(`<img src="https://evil.test/a.png">`, ""); err == nil {
		t.Fatal("remote img was accepted")
	}
	if _, _, err := Sanitize("", `body{background:url("data:image/svg+xml;base64,PHN2Zz4=")}`); err == nil {
		t.Fatal("svg data url was accepted")
	}
}
