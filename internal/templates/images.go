package templates

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"path"
	"regexp"
	"strings"
)

// MaxImageBytes is the largest single picture a template may embed.
// It matches the unpacked archive, so one picture can fill the theme.
const MaxImageBytes = 1024 * 1024

// MaxImageEdge is the largest side, in pixels, of one embedded picture.
// The bound limits how much memory a decode can use.
const MaxImageEdge = 8192

// imageName matches a picture file the archive is allowed to carry.
var imageName = regexp.MustCompile(`(?i)^[a-z0-9][a-z0-9._-]{0,48}\.(?:png|jpe?g|gif)$`)

// cssURL finds url(...) values. Groups are the single-quoted, double-quoted,
// and bare forms.
var cssURL = regexp.MustCompile(`(?i)url\(\s*(?:'([^']*)'|"([^"]*)"|([^)'"\s]+))\s*\)`)

// htmlSrc finds quoted src attributes.
var htmlSrc = regexp.MustCompile(`(?i)\bsrc\s*=\s*(?:'([^']*)'|"([^"]*)")`)

// isImageFile reports whether base is a picture name the archive may contain.
func isImageFile(base string) bool {
	return imageName.MatchString(base)
}

// localImageBase returns the file name when ref points at a picture in the
// archive. Remote and data URLs are not local.
func localImageBase(ref string) (string, bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" || strings.Contains(ref, ":") || strings.Contains(ref, `\`) || strings.Contains(ref, "..") {
		return "", false
	}
	ref = strings.TrimPrefix(ref, "./")
	base := path.Base(ref)
	if !isImageFile(base) {
		return "", false
	}
	return strings.ToLower(base), true
}

// imageFormat is the encoding named by a file extension.
func imageFormat(base string) string {
	switch strings.ToLower(path.Ext(base)) {
	case ".png":
		return "png"
	case ".jpg", ".jpeg":
		return "jpeg"
	case ".gif":
		return "gif"
	default:
		return ""
	}
}

// imageMIME is the data-URL type for a decoded format.
func imageMIME(format string) string {
	switch format {
	case "png":
		return "image/png"
	case "jpeg":
		return "image/jpeg"
	case "gif":
		return "image/gif"
	default:
		return ""
	}
}

// validImage accepts a PNG, JPEG, or GIF whose pixels decode and stay small.
func validImage(want string, raw []byte) error {
	if len(raw) == 0 || len(raw) > MaxImageBytes {
		return fmt.Errorf("image size")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || format != want {
		return fmt.Errorf("unsupported image")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > MaxImageEdge || cfg.Height > MaxImageEdge {
		return fmt.Errorf("image dimensions")
	}
	if _, _, err = image.Decode(bytes.NewReader(raw)); err != nil {
		return fmt.Errorf("image undecodable")
	}
	return nil
}

// dataImageURL builds a data URL after the bytes have been checked.
func dataImageURL(format string, raw []byte) string {
	return "data:" + imageMIME(format) + ";base64," + base64.StdEncoding.EncodeToString(raw)
}

// parseDataImage accepts a data URL whose payload is a real PNG, JPEG, or GIF.
func parseDataImage(ref string) bool {
	ref = strings.TrimSpace(ref)
	lower := strings.ToLower(ref)
	var format, prefix string
	switch {
	case strings.HasPrefix(lower, "data:image/png;base64,"):
		format, prefix = "png", "data:image/png;base64,"
	case strings.HasPrefix(lower, "data:image/jpeg;base64,"):
		format, prefix = "jpeg", "data:image/jpeg;base64,"
	case strings.HasPrefix(lower, "data:image/gif;base64,"):
		format, prefix = "gif", "data:image/gif;base64,"
	default:
		return false
	}
	raw, err := base64.StdEncoding.DecodeString(ref[len(prefix):])
	if err != nil {
		return false
	}
	return validImage(format, raw) == nil
}

// cssImageURLsOK reports whether every CSS url() is an embedded picture.
func cssImageURLsOK(css string) error {
	for _, m := range cssURL.FindAllStringSubmatch(css, -1) {
		if !parseDataImage(cssURLValue(m)) {
			return fmt.Errorf("image URL not allowed")
		}
	}
	return nil
}

// htmlImageSrcsOK reports whether every src is an embedded picture.
func htmlImageSrcsOK(html string) error {
	if regexp.MustCompile(`(?i)\ssrcset\s*=`).MatchString(html) {
		return fmt.Errorf("srcset is not allowed")
	}
	for _, m := range htmlSrc.FindAllStringSubmatch(html, -1) {
		if !parseDataImage(cssURLValue(m)) {
			return fmt.Errorf("image URL not allowed")
		}
	}
	return nil
}

// cssURLValue returns the first non-empty capture of a url() or src match.
func cssURLValue(m []string) string {
	for _, part := range m[1:] {
		if part != "" {
			return part
		}
	}
	return ""
}

// embedImages replaces local picture names in CSS url() and HTML src with
// data URLs. A name that is not in the archive is an error. Other URLs are
// left for the sanitizer to accept or reject.
func embedImages(html, css string, files map[string][]byte) (string, string, error) {
	urls := map[string]string{}
	for name, raw := range files {
		format := imageFormat(name)
		if err := validImage(format, raw); err != nil {
			return "", "", fmt.Errorf("%s: %w", name, err)
		}
		urls[name] = dataImageURL(format, raw)
	}
	html, err := replaceImageRefs(html, urls, true)
	if err != nil {
		return "", "", err
	}
	css, err = replaceImageRefs(css, urls, false)
	if err != nil {
		return "", "", err
	}
	return html, css, nil
}

// replaceImageRefs rewrites local picture references in HTML src or CSS url().
func replaceImageRefs(s string, urls map[string]string, html bool) (string, error) {
	var missing error
	swap := func(ref string) string {
		base, ok := localImageBase(ref)
		if !ok {
			return ""
		}
		u, found := urls[base]
		if !found {
			missing = fmt.Errorf("missing image %s", base)
			return ""
		}
		return u
	}
	if html {
		s = htmlSrc.ReplaceAllStringFunc(s, func(match string) string {
			m := htmlSrc.FindStringSubmatch(match)
			next := swap(cssURLValue(m))
			if next == "" {
				return match
			}
			quote := `"`
			if strings.Contains(match, `'`) && !strings.Contains(match, `"`) {
				quote = `'`
			}
			return " src=" + quote + next + quote
		})
	} else {
		s = cssURL.ReplaceAllStringFunc(s, func(match string) string {
			m := cssURL.FindStringSubmatch(match)
			next := swap(cssURLValue(m))
			if next == "" {
				return match
			}
			return `url("` + next + `")`
		})
	}
	if missing != nil {
		return "", missing
	}
	return s, nil
}
