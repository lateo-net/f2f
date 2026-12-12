package protocol

import "crypto/sha256"

// PowDifficulty is the number of leading zero bits required to create a community.
// On a CPU that computes about eight million SHA-256 hashes per second, the
// expected wait is about eight seconds (2^26 hashes). A lucky attempt finishes
// in a few seconds; an unlucky one can approach a minute. Client and server
// must use this same value: the server rejects anything easier.
const PowDifficulty = 26

// VerifyPoW reports whether SHA-256(challenge concatenated with nonce) has at
// least difficulty leading zero bits.
func VerifyPoW(challenge, nonce string, difficulty int) bool {
	if difficulty <= 0 || difficulty > 256 {
		return false
	}
	h := sha256.Sum256([]byte(challenge + nonce))
	zeros := 0
	for _, b := range h {
		if b == 0 {
			zeros += 8
			continue
		}
		for i := 7; i >= 0; i-- {
			if b&(1<<uint(i)) == 0 {
				zeros++
			} else {
				return zeros >= difficulty
			}
		}
	}
	return zeros >= difficulty
}
