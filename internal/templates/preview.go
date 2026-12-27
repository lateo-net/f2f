package templates

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/jpeg"
	"regexp"
	"strings"

	"f2f/internal/imageutil"
)

const (
	// PreviewEdge is the longest side of a stored theme preview.
	// The picture keeps its proportions. A smaller original is not enlarged.
	PreviewEdge = 480
	// PreviewBytes is the largest JPEG stored for one theme preview.
	PreviewBytes = 48 << 10
)

// previewURLMax is the longest data URL BuildPreview will decode.
// It covers one embedded picture at MaxImageBytes, written in base64.
const previewURLMax = MaxImageBytes*4/3 + 64

// previewColor matches a whole color the preview may carry into a style.
var previewColor = regexp.MustCompile(`^(?:#[0-9a-fA-F]{3,8}|rgba?\([^)]{1,40}\)|hsla?\([^)]{1,40}\))$`)

// Preview is the small picture and the two colors of one theme.
// Image is a JPEG data URL. Width and Height are its pixel size.
type Preview struct {
	Color  string `json:"color"`
	Ink    string `json:"ink"`
	Image  string `json:"image"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// BuildPreview makes a theme preview from a stylesheet.
// The picture is the first embedded JPEG, PNG, or GIF, scaled so its longest
// side is at most PreviewEdge. Colors come from the page background and text.
// A remote address, an SVG, or a picture that will not shrink is left out.
// The stylesheet itself is not copied and is not logged.
func BuildPreview(css string) Preview {
	color, ink, _ := Swatch(css)
	out := Preview{Color: color, Ink: ink}
	raw, format, ok := previewBytes(firstDataImage(css, previewURLMax))
	if !ok {
		return CleanPreview(out)
	}
	img, ok := previewDecode(raw, format)
	if !ok {
		return CleanPreview(out)
	}
	img = imageutil.FitEdge(img, PreviewEdge)
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	if w < 1 || h < 1 || w > PreviewEdge || h > PreviewEdge {
		return CleanPreview(out)
	}
	jpegBytes, err := encodePreviewJPEG(img)
	if err != nil {
		return CleanPreview(out)
	}
	out.Image = "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(jpegBytes)
	out.Width = w
	out.Height = h
	return CleanPreview(out)
}

// CleanPreview drops a color, a picture, or a size the page must not trust.
// The picture has to be a baseline-sized JPEG at most PreviewEdge on a side.
// Width and Height are read from that JPEG, so the box matches the file.
func CleanPreview(p Preview) Preview {
	if !previewColor.MatchString(p.Color) {
		p.Color = ""
	}
	if !previewColor.MatchString(p.Ink) {
		p.Ink = ""
	}
	raw := cleanPreviewJPEG(p.Image)
	if raw == nil {
		p.Image = ""
		p.Width = 0
		p.Height = 0
		return p
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > PreviewEdge || cfg.Height > PreviewEdge {
		p.Image = ""
		p.Width = 0
		p.Height = 0
		return p
	}
	p.Width = cfg.Width
	p.Height = cfg.Height
	return p
}

// previewBytes returns the payload of one embedded picture.
// format is png, jpeg, or gif. Anything else is refused.
func previewBytes(dataURL string) ([]byte, string, bool) {
	dataURL = strings.TrimSpace(dataURL)
	lower := strings.ToLower(dataURL)
	var format, prefix string
	switch {
	case strings.HasPrefix(lower, "data:image/png;base64,"):
		format, prefix = "png", "data:image/png;base64,"
	case strings.HasPrefix(lower, "data:image/jpeg;base64,"):
		format, prefix = "jpeg", "data:image/jpeg;base64,"
	case strings.HasPrefix(lower, "data:image/gif;base64,"):
		format, prefix = "gif", "data:image/gif;base64,"
	default:
		return nil, "", false
	}
	encoded := dataURL[len(prefix):]
	if len(encoded) > base64.StdEncoding.EncodedLen(MaxImageBytes) {
		return nil, "", false
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw) == 0 || len(raw) > MaxImageBytes {
		return nil, "", false
	}
	return raw, format, true
}

// previewDecode checks the declared size, then returns the pixels.
// A GIF contributes its first frame. The decoded format must match the URL.
func previewDecode(raw []byte, format string) (image.Image, bool) {
	cfg, got, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || got != format {
		return nil, false
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > MaxImageEdge || cfg.Height > MaxImageEdge {
		return nil, false
	}
	if cfg.Width > imageutil.MaxPixels/cfg.Height {
		return nil, false
	}
	img, got, err := image.Decode(bytes.NewReader(raw))
	if err != nil || got != format {
		return nil, false
	}
	return img, true
}

// encodePreviewJPEG writes a baseline JPEG that fits PreviewBytes.
// Quality steps down until it does. A picture that still does not fit is refused.
func encodePreviewJPEG(img image.Image) ([]byte, error) {
	var last []byte
	for _, q := range []int{80, 60, 40} {
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: q}); err != nil {
			return nil, err
		}
		last = buf.Bytes()
		if len(last) <= PreviewBytes {
			return last, nil
		}
	}
	return nil, errPreviewTooLarge
}

// cleanPreviewJPEG returns the JPEG bytes when the data URL is a small preview.
func cleanPreviewJPEG(dataURL string) []byte {
	const prefix = "data:image/jpeg;base64,"
	if !strings.HasPrefix(dataURL, prefix) {
		return nil
	}
	if len(dataURL) > PreviewBytes*4/3+len(prefix)+8 {
		return nil
	}
	raw, err := base64.StdEncoding.DecodeString(dataURL[len(prefix):])
	if err != nil || len(raw) == 0 || len(raw) > PreviewBytes {
		return nil
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || format != "jpeg" || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > PreviewEdge || cfg.Height > PreviewEdge {
		return nil
	}
	return raw
}

// errPreviewTooLarge is the sentinel when every quality still exceeds PreviewBytes.
var errPreviewTooLarge = previewError("preview too large")

// previewError is a small sentinel error for preview encoding.
type previewError string

// Error returns the sentinel text.
func (e previewError) Error() string { return string(e) }
