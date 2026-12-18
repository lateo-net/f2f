package templates

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

// TestBuildPreviewKeepsThePictureRatio checks that a wide picture is scaled
// to PreviewEdge on its long side, and that a small one is not enlarged.
func TestBuildPreviewKeepsThePictureRatio(t *testing.T) {
	wide := previewCSS(t, 960, 540, "#120e0c", "#f4ead8")
	got := BuildPreview(wide)
	if got.Color != "#120e0c" || got.Ink != "#f4ead8" {
		t.Fatalf("colors %q %q", got.Color, got.Ink)
	}
	if got.Width != PreviewEdge || got.Height != 270 {
		t.Fatalf("size %d×%d", got.Width, got.Height)
	}
	if !strings.HasPrefix(got.Image, "data:image/jpeg;base64,") {
		t.Fatalf("image %q", got.Image[:min(40, len(got.Image))])
	}
	small := previewCSS(t, 100, 40, "#111111", "#eeeeee")
	got = BuildPreview(small)
	if got.Width != 100 || got.Height != 40 {
		t.Fatalf("small size %d×%d", got.Width, got.Height)
	}
	remote := `body { background-color: #111; background-image: url("https://evil.test/a.png"); color: #eee; }`
	got = BuildPreview(remote)
	if got.Color != "#111" || got.Ink != "#eee" || got.Image != "" || got.Width != 0 {
		t.Fatalf("remote kept %+v", got)
	}
}

// previewCSS builds a stylesheet whose background is one solid PNG.
func previewCSS(t *testing.T, w, h int, bg, ink string) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.NRGBA{R: 10, G: 20, B: 30, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	url := "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
	return `body { background-color: ` + bg + `; background-image: url("` + url + `"); color: ` + ink + `; }`
}
