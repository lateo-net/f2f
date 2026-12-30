package main

import (
	"bytes"
	"log"
	"os"
	"strings"
	"testing"
)

// captureClientLog redirects the process log for one test and restores it after.
func captureClientLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &buf
}

// TestChatLogOmitsTheMessageUnlessDebug checks that chat lines name the peer
// or the community, distinguish salon and private messages, and keep the text
// out of the log unless debug is on.
func TestChatLogOmitsTheMessageUnlessDebug(t *testing.T) {
	buf := captureClientLog(t)
	prev := debugLogging
	t.Cleanup(func() { debugLogging = prev })

	c := &Client{}
	secret := "texte-secret-du-salon"
	debugLogging = false
	c.logChatMessage("abcdef0123456789", "community-one", secret, false, false)
	c.logChatMessage("abcdef0123456789", "community-one", secret, true, false)
	c.logChatMessage("fedcba9876543210", "community-one", secret, true, true)
	c.logChatMessage("", "community-one", secret, false, true)
	got := buf.String()
	for _, want := range []string{
		"broadcast message from abcdef01 [communit]",
		"private message from abcdef01 [communit]",
		"private message to fedcba98 [communit]",
		"broadcast message to [communit]",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("plain chat log missing %q: %s", want, got)
		}
	}
	if strings.Contains(got, secret) {
		t.Fatalf("plain chat log kept the text: %s", got)
	}

	buf.Reset()
	debugLogging = true
	c.logChatMessage("abcdef0123456789", "community-one", secret, true, false)
	c.logChatMessage("", "community-one", secret, false, true)
	got = buf.String()
	if !strings.Contains(got, "private message from abcdef01 [communit]: "+secret) || !strings.Contains(got, "broadcast message to [communit]: "+secret) {
		t.Fatalf("debug chat log: %s", got)
	}
}

// TestTransferLogOmitsTheFilenameUnlessDebug checks that send and receive
// lines name the peer and keep the filename out of the log unless debug is on.
func TestTransferLogOmitsTheFilenameUnlessDebug(t *testing.T) {
	buf := captureClientLog(t)
	prev := debugLogging
	t.Cleanup(func() { debugLogging = prev })

	name := "fichier-secret.bin"
	debugLogging = false
	logFileReceive("abcdef0123456789", name, "at offset 0")
	logFileSend("fedcba9876543210", name)
	got := buf.String()
	if !strings.Contains(got, "file receive from abcdef01") || !strings.Contains(got, "file send to fedcba98") || strings.Contains(got, name) {
		t.Fatalf("plain transfer log: %s", got)
	}

	buf.Reset()
	debugLogging = true
	logFileReceive("abcdef0123456789", name, "at offset 0")
	logFileSend("fedcba9876543210", name)
	got = buf.String()
	if !strings.Contains(got, name) || !strings.Contains(got, "download "+name) || !strings.Contains(got, "upload "+name) {
		t.Fatalf("debug transfer log: %s", got)
	}
}
