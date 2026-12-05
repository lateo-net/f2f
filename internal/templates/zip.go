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
	MaxZipSize      = 200 * 1024 // 200 KiB compressed
	MaxUncompressed = 500 * 1024 // 500 KiB uncompressed total
	MaxFiles        = 10
)

// ExtractTemplate validates a zip and extracts index.html / style.css.
// Rejects path traversal, zip bombs, and unexpected files.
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
	for _, f := range r.File {
		// reject directories and suspicious names
		name := path.Clean("/" + f.Name)
		if strings.Contains(name, "..") || strings.HasPrefix(name, "/.") {
			return "", "", fmt.Errorf("path traversal rejected: %s", f.Name)
		}
		base := path.Base(name)
		if base == "." || base == ".." || strings.HasPrefix(base, ".") {
			return "", "", fmt.Errorf("hidden or invalid name: %s", f.Name)
		}
		// only allow expected files
		if base != "index.html" && base != "style.css" && base != "template.json" {
			return "", "", fmt.Errorf("unexpected file: %s", base)
		}
		if f.UncompressedSize64 > MaxUncompressed {
			return "", "", fmt.Errorf("file too large: %s", base)
		}
		total += int64(f.UncompressedSize64)
		if total > MaxUncompressed {
			return "", "", fmt.Errorf("uncompressed size exceeds limit")
		}

		rc, err := f.Open()
		if err != nil {
			return "", "", err
		}
		content, err := io.ReadAll(io.LimitReader(rc, MaxUncompressed))
		rc.Close()
		if err != nil {
			return "", "", err
		}

		switch base {
		case "index.html":
			html = string(content)
		case "style.css":
			css = string(content)
		}
	}

	if html == "" && css == "" {
		return "", "", fmt.Errorf("archive must contain index.html and/or style.css")
	}
	return html, css, nil
}
