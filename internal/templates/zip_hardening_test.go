package templates

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"testing"
)

// TestExtractTemplateChecksActualUncompressedSize uses a valid ZIP whose
// local and central size headers are forged smaller than the payload. The
// extractor must reject the actual expansion instead of accepting a prefix.
func TestExtractTemplateRejectsParentTraversalBeforeCleaning(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	entry, err := zw.Create("../style.css")
	if err != nil {
		t.Fatalf("create ZIP entry: %v", err)
	}
	if _, err := entry.Write([]byte("body{}")); err != nil {
		t.Fatalf("write ZIP payload: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close ZIP writer: %v", err)
	}
	if _, _, err := ExtractTemplate(buf.Bytes()); err == nil {
		t.Fatal("archive with a parent traversal name was accepted")
	}
}

func TestExtractTemplateChecksActualUncompressedSize(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	entry, err := zw.Create("style.css")
	if err != nil {
		t.Fatalf("create ZIP entry: %v", err)
	}
	if _, err := entry.Write(bytes.Repeat([]byte("a"), MaxUncompressed+1)); err != nil {
		t.Fatalf("write ZIP payload: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close ZIP writer: %v", err)
	}
	raw := append([]byte(nil), buf.Bytes()...)
	centralPatched := false
	for i := 0; i+4 <= len(raw); i++ {
		switch binary.LittleEndian.Uint32(raw[i : i+4]) {
		case 0x04034b50: // local file header
			if i+26 <= len(raw) {
				binary.LittleEndian.PutUint32(raw[i+22:i+26], 1)
			}
		case 0x02014b50: // central directory header
			if i+28 <= len(raw) {
				binary.LittleEndian.PutUint32(raw[i+24:i+28], 1)
				centralPatched = true
			}
		}
	}
	if !centralPatched {
		t.Fatal("could not locate the central ZIP header")
	}
	if _, _, err := ExtractTemplate(raw); err == nil {
		t.Fatal("archive with a forged uncompressed size was accepted")
	}
}
