package client

import (
	"encoding/base64"
	"testing"
	"time"

	"f2f/internal/protocol"
)

// TestSignStampMatchesProtocolVerify checks that the shared stamp is accepted
// by the same verifier the server uses.
func TestSignStampMatchesProtocolVerify(t *testing.T) {
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	cid := protocol.CommunityID("amis", "secret-fort-123456789")
	st := SignStamp(cid, "leave", id)
	sig, err := base64.StdEncoding.DecodeString(st.Signature)
	if err != nil {
		t.Fatal(err)
	}
	if !protocol.Verify(id.PublicKey, cid, id.ID, st.Timestamp, []byte("leave"), sig) {
		t.Fatal("stamp rejected")
	}
	if st.Timestamp < time.Now().Unix()-2 {
		t.Fatalf("timestamp %d", st.Timestamp)
	}
}
