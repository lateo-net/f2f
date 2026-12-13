package main

import (
	"bytes"
	"log"
	"os"
	"strings"
	"testing"
)

// TestNoteServerVersionLogsOnce checks that an accepted server version is
// written once, that a repeat is quiet, and that an empty or broken value is ignored.
func TestNoteServerVersionLogsOnce(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	c := &Client{}
	c.noteServerVersion("")
	c.noteServerVersion("bad\nline")
	if buf.Len() != 0 {
		t.Fatalf("ignored values were logged: %s", buf.String())
	}
	c.noteServerVersion("abcdef123456 2026-12-13 clean")
	c.noteServerVersion("abcdef123456 2026-12-13 clean")
	if strings.Count(buf.String(), "server version") != 1 {
		t.Fatalf("repeat: %s", buf.String())
	}
	c.noteServerVersion("abcdef123456 2026-12-13 dirty")
	if strings.Count(buf.String(), "server version") != 2 {
		t.Fatalf("change: %s", buf.String())
	}
	if !strings.Contains(buf.String(), "server version abcdef123456 2026-12-13 clean") {
		t.Fatalf("text: %s", buf.String())
	}
}
