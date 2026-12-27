package templates

import (
	"fmt"
	stdhtml "html"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"
)

// MaxTemplateSize is the stored HTML plus CSS, after pictures are inlined.
// Base64 expands a full-size picture by about a third, so the stored sheet
// is twice the unpacked archive.
const MaxTemplateSize = 2048 * 1024

var (
	forbiddenTags = regexp.MustCompile(`(?i)<\s*/?\s*(script|iframe|object|embed|form|meta|link|base|svg|math|video|audio|source|frame|frameset|applet)\b`)
	eventAttrs    = regexp.MustCompile(`(?i)\s+on[a-z]+\s*=`)
	jsURLs        = regexp.MustCompile(`(?i)(javascript|vbscript)\s*:|data\s*:\s*text\s*/\s*html`)
	cssDanger     = regexp.MustCompile(`(?i)(expression\s*\(|javascript:|behavior\s*:|@import)`)
)

// safeRelativeLink accepts only relative references and same-page fragments.
// HTML entities are decoded before validation so character references cannot
// disguise an active URL scheme. Absolute-scheme, network-path, and backslash
// forms are rejected rather than relying on browser URL parsing differences.
// A single leading slash is a same-origin relative reference and remains valid.
func safeRelativeLink(ref string) bool {
	ref = stdhtml.UnescapeString(strings.TrimSpace(ref))
	if ref == "" || strings.ContainsAny(ref, "\x00\t\r\n ") || strings.Contains(ref, `\`) {
		return false
	}
	if strings.HasPrefix(ref, "#") {
		return true
	}
	if strings.HasPrefix(ref, "//") {
		return false
	}
	u, err := url.Parse(ref)
	if err != nil || u.Scheme != "" || u.Host != "" || u.Opaque != "" {
		return false
	}
	return true
}

// htmlLinksOK enforces the documented relative-link rule for every href,
// including unquoted attributes and duplicate attributes.
func htmlLinksOK(htmlContent string) error {
	for _, m := range htmlHref.FindAllStringSubmatch(htmlContent, -1) {
		if !safeRelativeLink(htmlAttrValue(m)) {
			return fmt.Errorf("link URL not allowed")
		}
	}
	return nil
}

// cssValidationText removes CSS comments outside quoted strings so a comment
// cannot split the name of a url() function or hide an active construct from
// validation. Unterminated comments or strings are rejected. CSS escapes are
// refused separately because decoding them would require a full CSS parser.
func cssValidationText(css string) (string, bool) {
	var out strings.Builder
	out.Grow(len(css))
	var quote byte
	for i := 0; i < len(css); {
		if quote != 0 {
			out.WriteByte(css[i])
			if css[i] == '\\' && i+1 < len(css) {
				i++
				out.WriteByte(css[i])
			} else if css[i] == quote {
				quote = 0
			}
			i++
			continue
		}
		if css[i] == '\'' || css[i] == '"' {
			quote = css[i]
			out.WriteByte(css[i])
			i++
			continue
		}
		if i+1 < len(css) && css[i] == '/' && css[i+1] == '*' {
			end := strings.Index(css[i+2:], "*/")
			if end < 0 {
				return "", false
			}
			i += end + 4
			continue
		}
		out.WriteByte(css[i])
		i++
	}
	if quote != 0 {
		return "", false
	}
	return out.String(), true
}

// Sanitize validates and returns cleaned HTML and CSS.
// Dangerous constructs are rejected with an error.
func Sanitize(htmlContent, cssContent string) (string, string, error) {
	if len(htmlContent)+len(cssContent) > MaxTemplateSize {
		return "", "", errf("template too large (max %d bytes)", MaxTemplateSize)
	}
	if !utf8.ValidString(htmlContent) || !utf8.ValidString(cssContent) {
		return "", "", errf("invalid utf-8")
	}
	if strings.Contains(cssContent, `\`) {
		return "", "", errf("CSS escapes are not allowed")
	}
	validationCSS, ok := cssValidationText(cssContent)
	if !ok {
		return "", "", errf("unterminated CSS comment or string")
	}

	// Reject dangerous constructs outright
	if forbiddenTags.MatchString(htmlContent) {
		return "", "", errf("forbidden tag detected")
	}
	if eventAttrs.MatchString(htmlContent) {
		return "", "", errf("event handler attributes are not allowed")
	}
	if jsURLs.MatchString(htmlContent) || jsURLs.MatchString(cssContent) || jsURLs.MatchString(validationCSS) {
		return "", "", errf("javascript/vbscript/data URLs are not allowed")
	}
	if cssDanger.MatchString(cssContent) || cssDanger.MatchString(validationCSS) {
		return "", "", errf("dangerous CSS construct detected")
	}
	if err := cssImageURLsOK(cssContent); err != nil {
		return "", "", err
	}
	if validationCSS != cssContent {
		if err := cssImageURLsOK(validationCSS); err != nil {
			return "", "", err
		}
	}
	if err := htmlImageSrcsOK(htmlContent); err != nil {
		return "", "", err
	}
	if err := htmlLinksOK(htmlContent); err != nil {
		return "", "", err
	}

	// fieldset only groups markup. form stays forbidden, so a template cannot submit.
	allowed := map[string]bool{
		"div": true, "span": true, "p": true, "h1": true, "h2": true, "h3": true,
		"ul": true, "ol": true, "li": true, "a": true, "button": true,
		"input": true, "label": true, "section": true, "header": true,
		"footer": true, "nav": true, "br": true, "hr": true, "strong": true,
		"em": true, "small": true, "code": true, "pre": true,
		"kbd": true, "samp": true, "fieldset": true,
		"img": true,
	}
	// crude tag scan
	tagRe := regexp.MustCompile(`<\s*/?\s*([a-zA-Z0-9]+)`)
	for _, m := range tagRe.FindAllStringSubmatch(htmlContent, -1) {
		tag := strings.ToLower(m[1])
		if !allowed[tag] {
			return "", "", errf("tag <%s> is not allowed", tag)
		}
	}

	// After validation, return the original content (dangerous parts already rejected)
	return htmlContent, cssContent, nil
}

func errf(format string, args ...any) error {
	return fmt.Errorf(format, args...)
}
