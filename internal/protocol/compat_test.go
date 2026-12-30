package protocol

import "testing"

// TestClipCompatKeepsTheAnnouncedNumber checks the accepted range and the
// unknown value used for a claim that cannot be a compatibility number.
func TestClipCompatKeepsTheAnnouncedNumber(t *testing.T) {
	if Compat < 1 {
		t.Fatal("the current handshake needs a positive compatibility number")
	}
	if got := ClipCompat(Compat); got != Compat {
		t.Fatalf("current compat clipped to %d", got)
	}
	if got := ClipCompat(0); got != 0 {
		t.Fatalf("missing compat clipped to %d", got)
	}
	if got := ClipCompat(-1); got != 0 {
		t.Fatalf("negative compat clipped to %d", got)
	}
	if got := ClipCompat(maxCompat); got != maxCompat {
		t.Fatalf("upper bound clipped to %d", got)
	}
	if got := ClipCompat(maxCompat + 1); got != 0 {
		t.Fatalf("oversized compat clipped to %d", got)
	}
}
