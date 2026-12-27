package templates

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"path"
	"strings"
)

const (
	// MaxZipSize is the largest archive file accepted.
	// A JPEG does not shrink in the zip, so this matches the unpacked budget.
	MaxZipSize = 1024 * 1024
	// MaxUncompressed is the total unpacked size of every file in the archive.
	// A zip that expands past it is refused, which stops a small archive from
	// becoming a large theme.
	MaxUncompressed = 1024 * 1024
	// MaxFiles is how many entries one archive may contain.
	// Eight covers the page, the stylesheet, the manifest, and five pictures.
	MaxFiles = 8
)

// ExtractTemplate validates a zip and extracts index.html, style.css, and
// picture files. Pictures are inlined as data URLs. Path traversal, zip
// bombs, and unexpected files are rejected.
func ExtractTemplate(data []byte) (html, css string, err error) {
	if len(data) > MaxZipSize {
		return "", "", fmt.Errorf("archive too large")
	}
	if len(data) < 4 || data[0] != 'P' || data[1] != 'K' {
		return "", "", fmt.Errorf("not a zip file")
	}

	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", "", fmt.Errorf("invalid zip: %v", err)
	}
	if len(r.File) > MaxFiles {
		return "", "", fmt.Errorf("too many files in archive")
	}

	var total int64
	images := map[string][]byte{}
	for _, f := range r.File {
		// Reject parent components before path.Clean can remove them. Cleaning
		// first would turn ../style.css into the allowed name style.css.
		if strings.Contains(f.Name, "..") {
			return "", "", fmt.Errorf("path traversal rejected: %s", f.Name)
		}
		// reject directories and suspicious names
		name := path.Clean("/" + f.Name)
		if strings.Contains(name, "..") || strings.HasPrefix(name, "/.") {
			return "", "", fmt.Errorf("path traversal rejected: %s", f.Name)
		}
		base := path.Base(name)
		if base == "." || base == ".." || strings.HasPrefix(base, ".") {
			return "", "", fmt.Errorf("hidden or invalid name: %s", f.Name)
		}
		// only allow the page, the stylesheet, the manifest, and pictures
		if base != "index.html" && base != "style.css" && base != "template.json" && !isImageFile(base) {
			return "", "", fmt.Errorf("unexpected file: %s", base)
		}
		if f.UncompressedSize64 > MaxUncompressed {
			return "", "", fmt.Errorf("file too large: %s", base)
		}
		remaining := int64(MaxUncompressed) - total
		if remaining <= 0 {
			return "", "", fmt.Errorf("uncompressed size exceeds limit")
		}

		rc, err := f.Open()
		if err != nil {
			return "", "", err
		}
		// Read one byte beyond the remaining budget. ZIP headers are not
		// trusted: a forged size must not cause silent truncation or a bomb.
		content, readErr := io.ReadAll(io.LimitReader(rc, remaining+1))
		closeErr := rc.Close()
		if readErr != nil {
			return "", "", readErr
		}
		if closeErr != nil {
			return "", "", closeErr
		}
		if int64(len(content)) > remaining {
			return "", "", fmt.Errorf("uncompressed size exceeds limit")
		}
		total += int64(len(content))

		switch {
		case base == "index.html":
			html = string(content)
		case base == "style.css":
			css = string(content)
		case isImageFile(base):
			key := strings.ToLower(base)
			if _, dup := images[key]; dup {
				return "", "", fmt.Errorf("duplicate image: %s", base)
			}
			if err := validImage(imageFormat(base), content); err != nil {
				return "", "", fmt.Errorf("%s: %v", base, err)
			}
			images[key] = content
		}
	}
	html, css, err = embedImages(html, css, images)
	if err != nil {
		return "", "", err
	}

	if html == "" && css == "" {
		return "", "", fmt.Errorf("archive must contain index.html and/or style.css")
	}
	return html, css, nil
}
