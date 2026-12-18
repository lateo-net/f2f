// Package imageutil turns a picture into a small file that contains only pixels.
// Chat and wall messages use it so an attached file cannot carry a script,
// an extra chunk, or a layout-breaking size. A PNG stays a PNG and a JPEG
// stays a JPEG. GIF is refused.
package imageutil

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"
)

const (
	// MaxInput is the largest original file accepted before decoding.
	MaxInput = 8 << 20
	// MaxEdgeIn rejects a picture whose width or height exceeds this,
	// so a tiny compressed file cannot expand into a huge bitmap.
	MaxEdgeIn = 8192
	// MaxPixels rejects a picture with more pixels than this, even when
	// each side stays under MaxEdgeIn.
	MaxPixels = 1 << 24
	// MaxEdgeOut is the longest side of the picture that is actually sent.
	MaxEdgeOut = 1280
	// MaxBytes is the largest image stored in a message.
	MaxBytes = 200 << 10
	// maxProseRunes caps the text kept beside one image.
	maxProseRunes = 4096
)

// AvatarEdge is the longest side of a profile picture shared with members.
const AvatarEdge = 96

// AvatarBytes is the largest profile picture stored or sent.
// A chat image may be much larger. A profile is sent to every connected peer
// and kept on their disk, so it stays small.
const AvatarBytes = 32 << 10

// Reencode decodes a JPEG or a PNG and returns the same format, rebuilt from pixels.
// The longest side is at most MaxEdgeOut and the file is at most MaxBytes.
// Pixels are decoded and encoded again, so metadata, extra chunks and any
// bytes that were not part of the picture are dropped. A PNG keeps its
// transparency. GIF, SVG and WebP are refused.
func Reencode(data []byte) (format string, pixels []byte, err error) {
	img, format, err := decodePicture(data)
	if err != nil {
		return "", nil, err
	}
	if format == "png" {
		pixels, err = encodePNG(img)
		return "png", pixels, err
	}
	pixels, err = encodeJPEG(img)
	return "jpeg", pixels, err
}

// ReencodeAvatar builds a profile picture from a JPEG or a PNG.
// The longest side is AvatarEdge. A PNG that still exceeds AvatarBytes is
// written as a JPEG, so a photo can be shared. GIF, SVG and WebP are refused.
func ReencodeAvatar(data []byte) (format string, pixels []byte, err error) {
	img, format, err := decodePicture(data)
	if err != nil {
		return "", nil, err
	}
	img = fit(img, AvatarEdge)
	if format == "png" {
		var buf bytes.Buffer
		enc := png.Encoder{CompressionLevel: png.BestCompression}
		if err := enc.Encode(&buf, img); err == nil && buf.Len() <= AvatarBytes {
			return "png", buf.Bytes(), nil
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 75}); err != nil {
		return "", nil, err
	}
	if buf.Len() > AvatarBytes {
		return "", nil, errors.New("avatar trop lourd")
	}
	return "jpeg", buf.Bytes(), nil
}

// decodePicture checks the bounds and returns the pixels of a JPEG or a PNG.
// The format is the one the bytes actually are, after the header check.
func decodePicture(data []byte) (image.Image, string, error) {
	if len(data) == 0 {
		return nil, "", errors.New("image vide")
	}
	if len(data) > MaxInput {
		return nil, "", errors.New("image trop lourde")
	}
	if isGIF(data) {
		return nil, "", errors.New("GIF refusé")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		if errors.Is(err, image.ErrFormat) {
			return nil, "", errors.New("format d'image non accepté (JPEG ou PNG)")
		}
		return nil, "", errors.New("image illisible")
	}
	if format != "jpeg" && format != "png" {
		return nil, "", errors.New("format d'image non accepté (JPEG ou PNG)")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > MaxEdgeIn || cfg.Height > MaxEdgeIn || cfg.Width*cfg.Height > MaxPixels {
		return nil, "", errors.New("image trop grande")
	}
	img, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", errors.New("image illisible")
	}
	return img, format, nil
}

// isGIF reports a GIF header. Those files are refused before decoding,
// so an animation is never reduced to a still image.
func isGIF(data []byte) bool {
	return bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a"))
}

// fit scales src so its longest side is at most maxEdge.
// An already smaller picture is returned unchanged.
func fit(src image.Image, maxEdge int) image.Image {
	return FitEdge(src, maxEdge)
}

// FitEdge scales src so its longest side is at most maxEdge.
// An already smaller picture is returned unchanged. The proportions stay,
// and the picture is not enlarged. A nil image or a maxEdge below 1 is unchanged.
func FitEdge(src image.Image, maxEdge int) image.Image {
	if src == nil || maxEdge < 1 {
		return src
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= maxEdge && h <= maxEdge {
		return src
	}
	nw, nh := w, h
	if w >= h {
		nw = maxEdge
		nh = h * maxEdge / w
	} else {
		nh = maxEdge
		nw = w * maxEdge / h
	}
	if nw < 1 {
		nw = 1
	}
	if nh < 1 {
		nh = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := 0; y < nh; y++ {
		sy0 := b.Min.Y + y*h/nh
		sy1 := b.Min.Y + (y+1)*h/nh
		if sy1 <= sy0 {
			sy1 = sy0 + 1
		}
		for x := 0; x < nw; x++ {
			sx0 := b.Min.X + x*w/nw
			sx1 := b.Min.X + (x+1)*w/nw
			if sx1 <= sx0 {
				sx1 = sx0 + 1
			}
			var r, g, bl, a, n uint64
			for yy := sy0; yy < sy1; yy++ {
				for xx := sx0; xx < sx1; xx++ {
					cr, cg, cb, ca := src.At(xx, yy).RGBA()
					r += uint64(cr)
					g += uint64(cg)
					bl += uint64(cb)
					a += uint64(ca)
					n++
				}
			}
			dst.SetRGBA(x, y, color.RGBA{
				R: uint8((r / n) >> 8),
				G: uint8((g / n) >> 8),
				B: uint8((bl / n) >> 8),
				A: uint8((a / n) >> 8),
			})
		}
	}
	return dst
}

// encodeJPEG writes a JPEG, shrinking and lowering quality until it fits MaxBytes.
func encodeJPEG(src image.Image) ([]byte, error) {
	cur := src
	var last []byte
	for _, edge := range []int{MaxEdgeOut, 960, 720} {
		cur = fit(cur, edge)
		for _, q := range []int{82, 68, 52} {
			var buf bytes.Buffer
			if err := jpeg.Encode(&buf, cur, &jpeg.Options{Quality: q}); err != nil {
				return nil, err
			}
			last = buf.Bytes()
			if len(last) <= MaxBytes {
				return last, nil
			}
		}
	}
	if len(last) > MaxBytes {
		return nil, errors.New("image encore trop lourde après réduction")
	}
	return last, nil
}

// encodePNG writes a PNG, shrinking until it fits MaxBytes.
// Compression does not change the format: a PNG is not turned into a JPEG.
func encodePNG(src image.Image) ([]byte, error) {
	cur := src
	var last []byte
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	for _, edge := range []int{MaxEdgeOut, 960, 720, 480} {
		cur = fit(cur, edge)
		var buf bytes.Buffer
		if err := enc.Encode(&buf, cur); err != nil {
			return nil, err
		}
		last = buf.Bytes()
		if len(last) <= MaxBytes {
			return last, nil
		}
	}
	if len(last) > MaxBytes {
		return nil, errors.New("image encore trop lourde après réduction")
	}
	return last, nil
}

// Marker builds the single token a chat or wall message uses for one image.
// format is "jpeg" or "png", matching the bytes.
func Marker(format string, pixels []byte) string {
	mime := "image/jpeg"
	if format == "png" {
		mime = "image/png"
	}
	return "[[img:data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(pixels) + "]]"
}

// SanitizeMessage keeps the prose and at most one image.
// The image is decoded and re-encoded. A marker that is not a real picture,
// or any further marker, is removed. The prose is capped at maxProseRunes.
func SanitizeMessage(text string) string {
	var clean string
	if i := strings.Index(text, "[[img:"); i >= 0 {
		rest := text[i:]
		if j := strings.Index(rest, "]]"); j > len("[[img:") && j < 500_000 {
			token := rest[:j+2]
			if raw, ok := markerBytes(token); ok {
				if format, out, err := Reencode(raw); err == nil {
					clean = Marker(format, out)
				}
			}
		}
	}
	prose := clipRunes(strings.TrimSpace(stripImgSpans(text)), maxProseRunes)
	if clean == "" {
		return prose
	}
	if prose == "" {
		return clean
	}
	return prose + "\n" + clean
}

// markerBytes reports the image bytes of a well-formed JPEG or PNG marker.
func markerBytes(token string) ([]byte, bool) {
	var raw string
	switch {
	case strings.HasPrefix(token, "[[img:data:image/jpeg;base64,") && strings.HasSuffix(token, "]]"):
		raw = strings.TrimSuffix(strings.TrimPrefix(token, "[[img:data:image/jpeg;base64,"), "]]")
	case strings.HasPrefix(token, "[[img:data:image/png;base64,") && strings.HasSuffix(token, "]]"):
		raw = strings.TrimSuffix(strings.TrimPrefix(token, "[[img:data:image/png;base64,"), "]]")
	default:
		return nil, false
	}
	if raw == "" || len(raw) > 400_000 {
		return nil, false
	}
	for _, c := range raw {
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '+', c == '/', c == '=':
		default:
			return nil, false
		}
	}
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(b) == 0 || len(b) > MaxInput {
		return nil, false
	}
	return b, true
}

// stripImgSpans removes every image marker, including ones that are not a valid JPEG or PNG.
func stripImgSpans(s string) string {
	const open = "[[img:"
	var b strings.Builder
	for {
		i := strings.Index(s, open)
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		rest := s[i+len(open):]
		j := strings.Index(rest, "]]")
		if j < 0 || j > 500_000 {
			return strings.TrimSpace(b.String())
		}
		s = rest[j+2:]
	}
}

// clipRunes returns s unchanged when it is short enough, otherwise its first n runes.
func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
