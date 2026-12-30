package protocol

import "time"

// SecretGenerationHeader is the decimal secret generation of a community.
// It changes when the moderator rotates the community secret. The secret
// itself is never placed in the header.
const SecretGenerationHeader = "X-F2f-Secret-Gen"

// SecretDueHeader is "1" when the stored community secret may be rotated.
// Only the moderator client acts on it. The value does not include the secret.
const SecretDueHeader = "X-F2f-Secret-Due"

// SecretRotatePeriod is the shortest interval between two secret rotations.
// 32 days is a multiple of 8. The previous secret stays accepted until the
// following rotation, so a member absent for about one period can still return.
const SecretRotatePeriod = 32 * 24 * time.Hour

// RekeyBlobMax is the largest opaque rekey blob the server stores.
// The blob is a community-secret ciphertext of the next secret, not the secret.
const RekeyBlobMax = 4096

// SecretRotateDue reports whether a community created at createdAt and last
// rotated at rotatedAt may rotate at now. A zero rotatedAt uses createdAt.
func SecretRotateDue(createdAt, rotatedAt, now int64) bool {
	start := rotatedAt
	if start <= 0 {
		start = createdAt
	}
	if start <= 0 || now < start {
		return false
	}
	return now-start >= int64(SecretRotatePeriod/time.Second)
}
