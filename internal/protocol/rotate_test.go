package protocol

import "testing"

// TestSecretRotateDueUsesCreatedAtThenRotatedAt checks the 32-day minimum
// and that a missing rotation time falls back to the creation time.
func TestSecretRotateDueUsesCreatedAtThenRotatedAt(t *testing.T) {
	period := int64(SecretRotatePeriod.Seconds())
	if SecretRotateDue(100, 0, 100+period-1) {
		t.Fatal("rotation accepted before the period")
	}
	if !SecretRotateDue(100, 0, 100+period) {
		t.Fatal("rotation refused at the period")
	}
	if SecretRotateDue(100, 200, 200+period-1) {
		t.Fatal("rotation accepted from created_at after a later rotation")
	}
	if !SecretRotateDue(100, 200, 200+period) {
		t.Fatal("rotation refused after the period from rotated_at")
	}
}
