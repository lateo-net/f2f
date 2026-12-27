package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"f2f/internal/session"
)

// newReplacedSessionClient builds the minimal state shared by the stale-frame
// tests. The current connection is newSec; oldSec represents the frame sender.
func newReplacedSessionClient(community, peer string, oldSec, newSec *session.SecureConn) *Client {
	return &Client{
		config:        Config{Communities: []CommunityConfig{{ID: community, Secret: "secret"}}},
		conns:         map[string]*session.SecureConn{peer: newSec},
		linkCommunity: map[string]string{peer: community},
		peers:         map[string][]PeerView{community: {{PeerID: peer}}},
		chat:          make(map[string][]ChatMsg),
		chatOutbox:    []ChatDelivery{{ID: "delivery", CommunityID: community, PeerID: peer, Payload: "CHAT kept"}},
	}
}

// TestStaleDirectChatAndAckAreIgnored checks that a frame from a replaced
// direct session cannot append chat or remove the corresponding outbox row.
func TestStaleDirectChatAndAckAreIgnored(t *testing.T) {
	community := strings.Repeat("a", 64)
	peer := strings.Repeat("b", 64)
	oldSec, newSec := &session.SecureConn{}, &session.SecureConn{}
	c := newReplacedSessionClient(community, peer, oldSec, newSec)

	if ok := c.handleChatForSession(peer, community, []byte("CHAT stale"), oldSec); ok {
		t.Fatal("stale direct chat was accepted")
	}
	c.acknowledgeChatDeliveryForSession(peer, community, "delivery", oldSec)
	c.mu.RLock()
	messages := len(c.chat[community])
	outbox := len(c.chatOutbox)
	c.mu.RUnlock()
	if messages != 0 || outbox != 1 {
		t.Fatalf("stale frame changed state: messages=%d outbox=%d", messages, outbox)
	}
}

// TestStaleBinaryFrameDoesNotWrite checks that an old session cannot write a
// chunk into an active download after its connection has been replaced.
func TestStaleBinaryFrameDoesNotWrite(t *testing.T) {
	community := strings.Repeat("a", 64)
	peer := strings.Repeat("b", 64)
	oldSec, newSec := &session.SecureConn{}, &session.SecureConn{}
	c := newReplacedSessionClient(community, peer, oldSec, newSec)
	dir := t.TempDir()
	path := filepath.Join(dir, "file.part")
	row := &Download{CommunityID: community, PeerID: peer, Name: "file", Path: path, Total: 4, Status: "active"}
	c.config.DownloadDir = dir
	c.downloads = map[string]*Download{peer + "|file": row}

	c.handleBinaryDataForSession(peer, community, "file", 0, []byte("data"), false, oldSec)
	if row.Offset != 0 || row.Status != "active" {
		t.Fatalf("stale frame changed download: %+v", row)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("stale frame created a partial file: %v", err)
	}
}

// TestUploadAdmissionRejectsReplacedSession checks that a stale GET cannot
// create an upload row before the exact session check.
func TestUploadAdmissionRejectsReplacedSession(t *testing.T) {
	community := strings.Repeat("a", 64)
	peer := strings.Repeat("b", 64)
	oldSec, newSec := &session.SecureConn{}, &session.SecureConn{}
	c := newReplacedSessionClient(community, peer, oldSec, newSec)

	ok, gen := c.admitUploadAtMetadataForSession(peer, community, "file", "", "", "file", 0, 0, 4, -1, "", oldSec)
	if ok || gen != 0 || len(c.uploads) != 0 {
		t.Fatalf("stale GET admitted an upload: ok=%v gen=%d rows=%d", ok, gen, len(c.uploads))
	}
}

// TestUploadGenerationRejectsReplacedRow checks that a goroutine launched for
// an older generation cannot consume or fail a replacement upload row.
func TestUploadGenerationRejectsReplacedRow(t *testing.T) {
	community := strings.Repeat("a", 64)
	peer := strings.Repeat("b", 64)
	oldSec, newSec := &session.SecureConn{}, &session.SecureConn{}
	c := newReplacedSessionClient(community, peer, oldSec, newSec)
	row := &Download{CommunityID: community, PeerID: peer, Name: "file", Status: "active", Gen: 2, Total: 4}
	c.uploads = map[string]*Download{peer + "|file": row}

	c.runUploadForGenerationAndSession(peer, community, "file", 1, newSec)
	if c.uploads[peer+"|file"] != row || row.Gen != 2 || row.Status != "active" {
		t.Fatalf("old upload generation changed replacement row: %+v", row)
	}
}

// TestStaleDownloadGETIsParked checks that a replaced session cannot leave an
// active row with no GET in flight on either connection.
func TestStaleDownloadGETIsParked(t *testing.T) {
	community := strings.Repeat("a", 64)
	peer := strings.Repeat("b", 64)
	oldSec, newSec := &session.SecureConn{}, &session.SecureConn{}
	c := newReplacedSessionClient(community, peer, oldSec, newSec)
	dir := t.TempDir()
	row := &Download{CommunityID: community, PeerID: peer, Name: "file", Path: filepath.Join(dir, "file.part"), Total: 4, Status: "active"}
	c.config.DownloadDir = dir
	c.downloads = map[string]*Download{peer + "|file": row}
	job := downloadJob{peer: peer, community: community, name: "file", offset: 0, length: 4, conn: oldSec, row: row}

	c.sendDownloadGET(job)
	if row.Status != "interrupted" || row.Offset != 0 {
		t.Fatalf("stale GET left an active row: %+v", row)
	}
}
