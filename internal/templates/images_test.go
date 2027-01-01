package templates

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"

	"f2f/internal/imageutil"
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

// TestExtractRejectsANinthFile checks the archive entry cap.
// Eight entries are the page, the stylesheet, the manifest, and five pictures.
func TestExtractRejectsANinthFile(t *testing.T) {
	files := map[string]string{
		"index.html":    "<p>x</p>",
		"style.css":     "body{}",
		"template.json": "{}",
	}
	for i := 1; i <= 6; i++ {
		files[string(rune('a'+i-1))+".png"] = string(tinyPNG(t))
	}
	if _, _, err := ExtractTemplate(zipBytes(t, files)); err == nil {
		t.Fatal("nine files were accepted")
	}
	delete(files, "f.png")
	if _, _, err := ExtractTemplate(zipBytes(t, files)); err != nil {
		t.Fatal(err)
	}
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

// TestSanitizeAllowsReadingTags checks the tags a theme may use for a plate of text.
// form stays rejected: a template must not submit.
func TestSanitizeAllowsReadingTags(t *testing.T) {
	html := `<fieldset><pre><code>index</code></pre><p><kbd>f2f</kbd> <samp>ok</samp></p></fieldset>`
	if _, _, err := Sanitize(html, ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Sanitize(`<fieldset><form></form></fieldset>`, ""); err == nil {
		t.Fatal("form was accepted")
	}
}

// TestExampleArchivesPassIngestion checks the local theme zips.
// Extraction inlines each picture, and the sanitizer accepts the page.
// The built-in dark theme stays separate from these archives.
func TestExampleArchivesPassIngestion(t *testing.T) {
	for _, path := range []string{
		"../../examples/themes/gunnm.zip",
		"../../examples/themes/asimov.zip",
		"../../examples/themes/marc-aurele.zip",
		"../../examples/themes/loisel.zip",
		"../../examples/themes/ichthus.zip",
		"../../examples/themes/deftones.zip",
		"../../examples/themes/tolkien.zip",
		"../../examples/themes/army.zip",
		"../../examples/themes/blade-runner.zip",
		"../../examples/themes/waste.zip",
	} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		html, css, err := ExtractTemplate(raw)
		if err != nil {
			t.Fatal(path, err)
		}
		inlined := strings.Contains(css, `url("data:image/png;base64,`) || strings.Contains(css, `url("data:image/jpeg;base64,`)
		if html == "" || !inlined {
			t.Fatal(path, "archive did not yield html and an inlined picture")
		}
		if _, _, err := Sanitize(html, css); err != nil {
			t.Fatal(path, err)
		}
	}
	if _, ok := Lookup("dark"); !ok {
		t.Fatal("built-in dark theme missing")
	}
	if _, ok := Lookup("waste"); !ok {
		t.Fatal("built-in waste theme missing")
	}
}

// pngWithDimensions changes only the PNG header so a test can exercise the
// pixel-count guard without allocating a multi-gigapixel bitmap.
func pngWithDimensions(t *testing.T, width, height int) []byte {
	t.Helper()
	raw := tinyPNG(t)
	binary.BigEndian.PutUint32(raw[16:20], uint32(width))
	binary.BigEndian.PutUint32(raw[20:24], uint32(height))
	binary.BigEndian.PutUint32(raw[29:33], crc32.ChecksumIEEE(raw[12:29]))
	return raw
}

func TestImagePixelLimitPrecedesDecode(t *testing.T) {
	width := MaxImageEdge
	height := imageutil.MaxPixels/width + 1
	raw := pngWithDimensions(t, width, height)
	if err := validImage("png", raw); err == nil {
		t.Fatal("an image exceeding MaxPixels was accepted")
	}
	if _, ok := previewDecode(raw, "png"); ok {
		t.Fatal("previewDecode accepted an image exceeding MaxPixels")
	}
}

func TestDataImageBase64LimitPrecedesDecode(t *testing.T) {
	encoded := strings.Repeat("A", base64.StdEncoding.EncodedLen(MaxImageBytes)+4)
	dataURL := "data:image/png;base64," + encoded
	if parseDataImage(dataURL) {
		t.Fatal("parseDataImage accepted an oversized payload")
	}
	if _, _, ok := previewBytes(dataURL); ok {
		t.Fatal("previewBytes accepted an oversized payload")
	}
}
