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

// TestChatLogOmitsTheMessageUnlessDebug checks that a received chat names the
// sender and keeps the text out of the log unless debug is on.
func TestChatLogOmitsTheMessageUnlessDebug(t *testing.T) {
	buf := captureClientLog(t)
	prev := debugLogging
	t.Cleanup(func() { debugLogging = prev })

	c := &Client{}
	secret := "texte-secret-du-salon"
	debugLogging = false
	c.logChatMessage("abcdef0123456789", "community-one", secret, false)
	got := buf.String()
	if !strings.Contains(got, "Message reçu de abcdef01") || strings.Contains(got, secret) {
		t.Fatalf("plain chat log: %s", got)
	}

	buf.Reset()
	debugLogging = true
	c.logChatMessage("abcdef0123456789", "community-one", secret, true)
	got = buf.String()
	if !strings.Contains(got, "pm from abcdef01") || !strings.Contains(got, secret) {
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
	if !strings.Contains(got, "Réception de fichier depuis abcdef01") || !strings.Contains(got, "Envoi de fichier vers fedcba98") || strings.Contains(got, name) {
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
