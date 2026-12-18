package templates

import (
	"strings"
	"testing"
)

// TestSwatchReadsColorAndOnePicture checks a theme preview keeps the page
// colors and one embedded picture, and drops a remote or oversized image.
func TestSwatchReadsColorAndOnePicture(t *testing.T) {
	css := `body { background-color: #120e0c; background-image: url("data:image/png;base64,aaaa"); color: #f4ead8; }`
	color, ink, image := Swatch(css)
	if color != "#120e0c" || ink != "#f4ead8" || image != "data:image/png;base64,aaaa" {
		t.Fatalf("swatch %q %q %q", color, ink, image)
	}
	remote := `body { background-color: #111; background-image: url("https://evil.test/a.png"); color: #eee; }`
	color, ink, image = Swatch(remote)
	if color != "#111" || ink != "#eee" || image != "" {
		t.Fatalf("remote picture kept: %q %q %q", color, ink, image)
	}
	huge := `body { background-color: #222; background-image: url("data:image/jpeg;base64,` + strings.Repeat("A", swatchImageMax) + `"); color: #ddd; }`
	color, ink, image = Swatch(huge)
	if color != "#222" || ink != "#ddd" || image != "" {
		t.Fatalf("oversized picture kept: %q %q len %d", color, ink, len(image))
	}
}
