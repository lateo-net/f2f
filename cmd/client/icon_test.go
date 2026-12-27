package main

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"f2f"
)

// TestBrandMarkStaysWithEveryTemplate checks the mark is in the page chrome,
// before any theme stylesheet, so light, dark, and an upload all show it.
func TestBrandMarkStaysWithEveryTemplate(t *testing.T) {
	start := strings.Index(homePage, `<div class="topbar">`)
	row := strings.Index(homePage, `<div class="status-row">`)
	if start < 0 || row < start {
		t.Fatal("title row missing")
	}
	head := homePage[start:row]
	if !strings.Contains(head, `class="mark" src="/f2f_alt.png"`) || !strings.Contains(head, `class="brand"`) {
		t.Fatalf("mark: %s", head)
	}
	css := strings.Index(homePage, `.topbar h1.brand img { display: block !important;`)
	theme := strings.Index(homePage, `id="template-css"`)
	if css < 0 || theme < css {
		t.Fatal("mark rule should be in the page stylesheet, before the theme")
	}
	if !strings.Contains(homePage, `<link rel="icon" href="/f2f_alt.png"`) {
		t.Fatal("favicon missing")
	}
	if !strings.Contains(homePage, `.doc img[src$="f2f_alt.png"]`) {
		t.Fatal("introduction picture should stay a modest size")
	}
}

// TestIconRouteServesTheMark checks both paths used by the page and the guides.
func TestIconRouteServesTheMark(t *testing.T) {
	c := &Client{}
	req := httptest.NewRequest(http.MethodGet, "/f2f_alt.png", nil)
	rr := httptest.NewRecorder()
	c.handleUI(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("missing UI token: %d", rr.Code)
	}
	c.config.UIToken = "tokensecret"
	for _, path := range []string{"/f2f_alt.png", "/docs/f2f_alt.png"} {
		req := httptest.NewRequest(http.MethodGet, path+"?token=tokensecret", nil)
		rr := httptest.NewRecorder()
		c.handleUI(rr, req)
		if rr.Code != http.StatusOK || rr.Header().Get("Content-Type") != "image/png" || !bytes.HasPrefix(rr.Body.Bytes(), []byte("\x89PNG")) {
			t.Fatalf("%s: %d %q %d bytes", path, rr.Code, rr.Header().Get("Content-Type"), rr.Body.Len())
		}
	}
	req = httptest.NewRequest(http.MethodPost, "/f2f_alt.png?token=tokensecret", nil)
	rr = httptest.NewRecorder()
	c.handleUI(rr, req)
	if rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST icon: %d", rr.Code)
	}
}

// TestIconICOPacksTheMark checks the Windows icon is built from the same PNG.
func TestIconICOPacksTheMark(t *testing.T) {
	raw := guides.IconPNG()
	if !bytes.HasPrefix(raw, []byte("\x89PNG")) {
		t.Fatal("embedded mark is not a PNG")
	}
	ico := iconICO(raw)
	if len(ico) < 22 || ico[0] != 0 || ico[1] != 0 || ico[2] != 1 || ico[3] != 0 {
		t.Fatalf("icon header: %x", ico[:6])
	}
	count := binary.LittleEndian.Uint16(ico[4:6])
	if count != 4 {
		t.Fatalf("icon count %d", count)
	}
	small := iconPNGSize(raw, 32)
	cfg, err := png.DecodeConfig(bytes.NewReader(small))
	if err != nil || cfg.Width != 32 || cfg.Height != 32 {
		t.Fatalf("scaled mark: %v %dx%d", err, cfg.Width, cfg.Height)
	}
}

// TestReadmesShowTheMark checks each introduction renders the picture.
func TestReadmesShowTheMark(t *testing.T) {
	for _, id := range []string{"README.md", "README-FR.md", "README-EN.md"} {
		html, err := renderManual(filepath.Join("..", ".."), id)
		if err != nil {
			t.Fatal(id, err)
		}
		if !strings.Contains(html, `src="docs/f2f_alt.png"`) {
			t.Fatalf("%s does not show the mark", id)
		}
	}
}
