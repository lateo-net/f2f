package templates

import (
	"regexp"
	"strings"
)

// swatchImageMax is the largest embedded picture a report preview keeps.
// A bigger stylesheet still yields its colors. The picture is not logged.
const swatchImageMax = 220 << 10

var (
	swatchColor = regexp.MustCompile(`(?i)background-color:\s*(#[0-9a-fA-F]{3,8}|rgba?\([^)]{1,40}\)|hsla?\([^)]{1,40}\))`)
	swatchInk   = regexp.MustCompile(`(?i)(?:^|[{;}])\s*color:\s*(#[0-9a-fA-F]{3,8}|rgba?\([^)]{1,40}\)|hsla?\([^)]{1,40}\))`)
)

// Swatch reads a background color, a text color, and one embedded picture
// from a theme stylesheet. The picture must be a data URL of a jpeg, png,
// or gif, and at most swatchImageMax bytes. A remote address or an SVG is
// dropped so the preview stays a swatch.
func Swatch(css string) (color, ink, image string) {
	if m := swatchColor.FindStringSubmatch(css); len(m) == 2 {
		color = m[1]
	}
	if m := swatchInk.FindStringSubmatch(css); len(m) == 2 {
		ink = m[1]
	}
	return color, ink, firstDataImage(css, swatchImageMax)
}

// firstDataImage returns the first safe embedded picture in a stylesheet.
// Quoted and bare url() forms are both accepted. The value is the data URL
// without the url() wrapper. max is the longest URL kept, in bytes.
func firstDataImage(css string, max int) string {
	type mark struct {
		prefix string
		quote  byte
		skip   int
	}
	marks := []mark{
		{`url("data:image/jpeg`, '"', len(`url("`)},
		{`url("data:image/png`, '"', len(`url("`)},
		{`url("data:image/gif`, '"', len(`url("`)},
		{`url('data:image/jpeg`, '\'', len(`url('`)},
		{`url('data:image/png`, '\'', len(`url('`)},
		{`url('data:image/gif`, '\'', len(`url('`)},
		{`url(data:image/jpeg`, 0, len(`url(`)},
		{`url(data:image/png`, 0, len(`url(`)},
		{`url(data:image/gif`, 0, len(`url(`)},
	}
	best := -1
	var skip int
	var quote byte
	for _, m := range marks {
		i := strings.Index(css, m.prefix)
		if i < 0 || (best >= 0 && i >= best) {
			continue
		}
		best = i
		skip = m.skip
		quote = m.quote
	}
	if best < 0 || best+skip > len(css) {
		return ""
	}
	rest := css[best+skip:]
	end := -1
	if quote != 0 {
		end = strings.IndexByte(rest, quote)
	} else {
		end = strings.IndexByte(rest, ')')
	}
	if end <= len("data:image/gif") || end > max {
		return ""
	}
	url := rest[:end]
	if strings.ContainsAny(url, " \t\r\n\"'<>") || !strings.HasPrefix(url, "data:image/") {
		return ""
	}
	return url
}
