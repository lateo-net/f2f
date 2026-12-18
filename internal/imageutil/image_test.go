package imageutil

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
)

// TestReencodeDropsPayload checks that a PNG with extra bytes stays a PNG,
// that the extra bytes are gone, and that transparency is kept.
func TestReencodeDropsPayload(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 2000, 20))
	for x := 0; x < 2000; x++ {
		src.SetNRGBA(x, 0, color.NRGBA{R: 200, G: 10, B: 10, A: 128})
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	buf.WriteString("<script>alert(1)</script>")
	format, out, err := Reencode(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if format != "png" {
		t.Fatalf("format %s", format)
	}
	if bytes.Contains(out, []byte("<script>")) {
		t.Fatal("payload survived re-encoding")
	}
	if len(out) > MaxBytes {
		t.Fatalf("png is %d bytes", len(out))
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := jpeg.Decode(bytes.NewReader(out)); err == nil {
		t.Fatal("png was stored as jpeg")
	}
	if img.Bounds().Dx() != MaxEdgeOut {
		t.Fatalf("width %d, want %d", img.Bounds().Dx(), MaxEdgeOut)
	}
	_, _, _, a := img.At(0, 0).RGBA()
	if a == 0 || a == 0xffff {
		t.Fatalf("alpha %d, want the source transparency", a)
	}
}

// TestReencodeKeepsJPEG checks that a JPEG is rebuilt as a JPEG.
func TestReencodeKeepsJPEG(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 8, 8))
	src.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, src, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	buf.WriteString("<script>")
	format, out, err := Reencode(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if format != "jpeg" || bytes.Contains(out, []byte("<script>")) {
		t.Fatalf("format %s kept a payload", format)
	}
	if _, err := jpeg.Decode(bytes.NewReader(out)); err != nil {
		t.Fatal(err)
	}
}

// TestReencodeRejectsUnsafeInputs checks format, declared size and SVG.
func TestReencodeRejectsUnsafeInputs(t *testing.T) {
	if _, _, err := Reencode([]byte("<svg xmlns='http://www.w3.org/2000/svg'><script>alert(1)</script></svg>")); err == nil {
		t.Fatal("svg must be refused")
	}
	if _, _, err := Reencode([]byte("GIF89a")); err == nil || !strings.Contains(err.Error(), "GIF") {
		t.Fatal("gif must be refused")
	}
	if _, _, err := Reencode(pngIHDR(20000, 20000)); err == nil {
		t.Fatal("huge declared size must be refused")
	}
	if _, _, err := Reencode(nil); err == nil {
		t.Fatal("empty must be refused")
	}
}

// TestSanitizeMessageKeepsOneCleanImage checks that prose survives, a hostile
// marker is rebuilt as JPEG, and a second marker is dropped.
func TestSanitizeMessageKeepsOneCleanImage(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 8, 8))
	src.Set(0, 0, color.White)
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	format, pixels, err := Reencode(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	pixels = append(pixels, []byte("<script>")...)
	msg := "bonjour\n" + Marker(format, pixels) + "\n[[img:data:image/gif;base64,R0lGODlh]]"
	out := SanitizeMessage(msg)
	if !strings.HasPrefix(out, "bonjour\n[[img:data:image/png;base64,") {
		t.Fatalf("unexpected message %s", out[:min(80, len(out))])
	}
	if strings.Contains(out, "gif") || strings.Contains(out, "<script>") {
		t.Fatal("unsafe marker kept")
	}
	if strings.Count(out, "[[img:") != 1 {
		t.Fatal("want exactly one image")
	}
	raw := out[strings.Index(out, "base64,")+7 : len(out)-2]
	pixels, err = base64.StdEncoding.DecodeString(raw)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(pixels, []byte("<script>")) {
		t.Fatal("payload still in the image")
	}
	if _, err := png.Decode(bytes.NewReader(pixels)); err != nil {
		t.Fatal(err)
	}
}

// TestReencodeAvatarShrinks checks that a wide picture becomes a small profile image.
func TestReencodeAvatarShrinks(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 800, 40))
	for x := 0; x < 800; x++ {
		src.SetNRGBA(x, 0, color.NRGBA{R: 20, G: 40, B: 200, A: 255})
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	buf.WriteString("<script>alert(1)</script>")
	format, out, err := ReencodeAvatar(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if format != "png" && format != "jpeg" {
		t.Fatalf("format %s", format)
	}
	if len(out) > AvatarBytes || bytes.Contains(out, []byte("<script>")) {
		t.Fatalf("avatar is %d bytes and kept a payload", len(out))
	}
	img, _, err := image.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() > AvatarEdge || img.Bounds().Dy() > AvatarEdge {
		t.Fatalf("avatar size %v", img.Bounds())
	}
	if _, _, err := ReencodeAvatar([]byte("<svg xmlns='http://www.w3.org/2000/svg'/>")); err == nil {
		t.Fatal("svg must be refused")
	}
}

// pngIHDR builds a PNG header that only declares a size, for the limit check.
func pngIHDR(w, h uint32) []byte {
	payload := make([]byte, 13)
	binary.BigEndian.PutUint32(payload[0:], w)
	binary.BigEndian.PutUint32(payload[4:], h)
	payload[8] = 8
	payload[9] = 2
	sum := crc32.ChecksumIEEE(append([]byte("IHDR"), payload...))
	var buf bytes.Buffer
	buf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	var u [4]byte
	binary.BigEndian.PutUint32(u[:], 13)
	buf.Write(u[:])
	buf.WriteString("IHDR")
	buf.Write(payload)
	binary.BigEndian.PutUint32(u[:], sum)
	buf.Write(u[:])
	return buf.Bytes()
}
