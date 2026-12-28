package avatars

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"f2f/internal/imageutil"
)

// TestCatalogListsEveryEmbeddedSheet checks that the compiled grids are offered
// in the settings order, each with 16 faces.
func TestCatalogListsEveryEmbeddedSheet(t *testing.T) {
	sheets, err := Catalog()
	if err != nil {
		t.Fatal(err)
	}
	if len(sheets) != len(knownSheets) {
		t.Fatalf("sheets = %d, want %d", len(sheets), len(knownSheets))
	}
	for i, sheet := range sheets {
		if sheet.ID != knownSheets[i].ID || sheet.Title != knownSheets[i].Title || sheet.Faces != FacesPerSheet {
			t.Fatalf("sheet %d = %+v", i, sheet)
		}
	}
}

// TestLookupFaceCutsACenteredPortrait checks every face is a small PNG or JPEG,
// and that an unknown pick is refused.
func TestLookupFaceCutsACenteredPortrait(t *testing.T) {
	sheets, err := Catalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, sheet := range sheets {
		for n := 0; n < FacesPerSheet; n++ {
			face, err := LookupFace(sheet.ID, n)
			if err != nil {
				t.Fatalf("%s/%d: %v", sheet.ID, n, err)
			}
			if face.Format != "png" && face.Format != "jpeg" {
				t.Fatalf("%s/%d format %s", sheet.ID, n, face.Format)
			}
			if len(face.Pixels) == 0 || len(face.Pixels) > imageutil.AvatarBytes {
				t.Fatalf("%s/%d size %d", sheet.ID, n, len(face.Pixels))
			}
			img, _, err := image.Decode(bytes.NewReader(face.Pixels))
			if err != nil {
				t.Fatal(err)
			}
			if img.Bounds().Dx() > imageutil.AvatarEdge || img.Bounds().Dy() > imageutil.AvatarEdge {
				t.Fatalf("%s/%d bounds %v", sheet.ID, n, img.Bounds())
			}
		}
		if _, err := LookupFace(sheet.ID, FacesPerSheet); err == nil {
			t.Fatal("face index 16 was accepted")
		}
	}
	if _, err := LookupFace("missing", 0); err == nil {
		t.Fatal("unknown sheet was accepted")
	}
	if _, err := LookupFace("../animals", 0); err == nil {
		t.Fatal("path sheet was accepted")
	}
}

// TestCropFaceFollowsTheOpaqueCircle checks a synthetic 4×4 sheet is cropped
// around the drawn circle, not around the raw band.
func TestCropFaceFollowsTheOpaqueCircle(t *testing.T) {
	const edge = 256
	img := image.NewNRGBA(image.Rect(0, 0, edge, edge))
	// One opaque square in the first band, inset like the real sheets.
	for y := 35; y < 55; y++ {
		for x := 35; x < 55; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 200, G: 40, B: 40, A: 255})
		}
	}
	crop, err := cropFace(img, 0)
	if err != nil {
		t.Fatal(err)
	}
	if crop.Bounds().Dx() != 20 || crop.Bounds().Dy() != 20 {
		t.Fatalf("crop %v", crop.Bounds())
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, crop); err != nil {
		t.Fatal(err)
	}
	if _, _, err := imageutil.ReencodeAvatar(buf.Bytes()); err != nil {
		t.Fatal(err)
	}
}
