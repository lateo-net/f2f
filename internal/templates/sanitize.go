package templates

import (
	"fmt"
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
	jsURLs        = regexp.MustCompile(`(?i)(javascript|vbscript|data:text/html)\s*:`)
	cssDanger     = regexp.MustCompile(`(?i)(expression\s*\(|javascript:|behavior\s*:|@import)`)
)

// Sanitize validates and returns cleaned HTML and CSS.
// Dangerous constructs are rejected with an error.
func Sanitize(htmlContent, cssContent string) (string, string, error) {
	if len(htmlContent)+len(cssContent) > MaxTemplateSize {
		return "", "", errf("template too large (max %d bytes)", MaxTemplateSize)
	}
	if !utf8.ValidString(htmlContent) || !utf8.ValidString(cssContent) {
		return "", "", errf("invalid utf-8")
	}

	// Reject dangerous constructs outright
	if forbiddenTags.MatchString(htmlContent) {
		return "", "", errf("forbidden tag detected")
	}
	if eventAttrs.MatchString(htmlContent) {
		return "", "", errf("event handler attributes are not allowed")
	}
	if jsURLs.MatchString(htmlContent) || jsURLs.MatchString(cssContent) {
		return "", "", errf("javascript/vbscript/data URLs are not allowed")
	}
	if cssDanger.MatchString(cssContent) {
		return "", "", errf("dangerous CSS construct detected")
	}
	if err := cssImageURLsOK(cssContent); err != nil {
		return "", "", err
	}
	if err := htmlImageSrcsOK(htmlContent); err != nil {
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
