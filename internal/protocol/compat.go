package protocol

// Compat is the direct-link compatibility number announced with presence.
// Two clients open a session only when they publish the same number.
// A missing number means an older client, which cannot finish the current
// handshake. Bump this constant when a change makes that handshake fail.
// The git version string is not this number: two builds can share Compat.
const Compat = 1

// maxCompat is the largest compatibility number accepted from a peer.
// A claim outside 0..maxCompat is stored as 0, which means unknown.
const maxCompat = 1024

// ClipCompat keeps an announced compatibility number inside the accepted range.
// A negative or oversized value becomes 0 so a bad claim cannot hide a peer
// from the member list; the client then treats that peer as incompatible.
func ClipCompat(n int) int {
	if n < 0 || n > maxCompat {
		return 0
	}
	return n
}
