package protocol

import (
	"strconv"
	"testing"
)

// TestVerifyPoWMatchesLeadingZeroBits solves a tiny puzzle and checks that
// the verifier accepts that difficulty and rejects a harder one.
func TestVerifyPoWMatchesLeadingZeroBits(t *testing.T) {
	const challenge = "pow-test"
	const easy = 12
	var nonce string
	for n := uint64(1); n < 1<<20; n++ {
		candidate := strconv.FormatUint(n, 10)
		if VerifyPoW(challenge, candidate, easy) {
			nonce = candidate
			break
		}
	}
	if nonce == "" {
		t.Fatal("no nonce found for difficulty 12")
	}
	if !VerifyPoW(challenge, nonce, easy) {
		t.Fatal("verifier rejected its own solution")
	}
	if VerifyPoW(challenge, nonce, easy+8) {
		t.Fatal("a 12-bit solution must not pass as 20 bits")
	}
	if VerifyPoW(challenge, nonce, 0) || VerifyPoW(challenge, nonce, 257) {
		t.Fatal("difficulty outside 1..256 must be rejected")
	}
}
