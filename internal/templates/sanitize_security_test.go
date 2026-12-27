package templates

import "testing"

// TestSanitizeRejectsUnsafeHTMLURLAttributes covers unquoted attributes and
// active link targets, which a quoted-only regular expression could miss.
func TestSanitizeRejectsUnsafeHTMLURLAttributes(t *testing.T) {
	tests := []string{
		`<img src=https://evil.test/a.png>`,
		`<img src=javascript:alert(1)>`,
		`<a href=javascript:alert(1)>click</a>`,
		`<a href="data:text/html;base64,PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0Pg==">click</a>`,
		`<a href="java&#x73;cript:alert(1)">click</a>`,
		`<a href="//evil.test/path">click</a>`,
	}
	for _, input := range tests {
		if _, _, err := Sanitize(input, ""); err == nil {
			t.Errorf("unsafe HTML URL was accepted: %s", input)
		}
	}
}

// TestSanitizeAllowsRelativeHTMLLinks checks that the documented relative
// links and same-page fragments remain usable.
func TestSanitizeAllowsRelativeHTMLLinks(t *testing.T) {
	tests := []string{
		`<a href="guide.html">guide</a>`,
		`<a href=../guide.html>guide</a>`,
		`<a href="./guide.html">guide</a>`,
		`<a href="/local/guide.html">guide</a>`,
		`<a href="#section">section</a>`,
		`<a href="?page=2">page</a>`,
	}
	for _, input := range tests {
		if _, _, err := Sanitize(input, ""); err != nil {
			t.Errorf("relative link was rejected: %s: %v", input, err)
		}
	}
}

// TestSanitizeRejectsObfuscatedCSSURLs covers CSS escapes and comments that
// can split a url() token before a browser interprets the stylesheet.
func TestSanitizeRejectsObfuscatedCSSURLs(t *testing.T) {
	tests := []string{
		`body { background: u\72l(https://evil.test/a.png); }`,
		`body { background: u/**/rl(https://evil.test/a.png); }`,
		`body { background: u/**/rl("https://evil.test/a.png"); }`,
		`body { background: u/**/rl(javascript:alert(1)); }`,
	}
	for _, input := range tests {
		if _, _, err := Sanitize("", input); err == nil {
			t.Errorf("obfuscated CSS URL was accepted: %s", input)
		}
	}
}

// TestExtractInlinesUnquotedHTMLImage checks that the extraction rewrite and
// the sanitizer use the same unquoted src syntax.
func TestExtractInlinesUnquotedHTMLImage(t *testing.T) {
	raw := zipBytes(t, map[string]string{
		"index.html": `<img src=fond.png>`,
		"fond.png":   string(tinyPNG(t)),
	})
	html, _, err := ExtractTemplate(raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Sanitize(html, ""); err != nil {
		t.Fatalf("inlined HTML image was rejected: %v", err)
	}
}
