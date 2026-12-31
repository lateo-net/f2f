package protocol

import "testing"

// TestCleanNicknameAndPresenceBody checks the display-name bounds and the
// signed presence bytes with private and public endpoints.
func TestCleanNicknameAndPresenceBody(t *testing.T) {
	if name, ok := CleanNickname("  "); !ok || name != "" {
		t.Fatalf("blank: %q %v", name, ok)
	}
	name, ok := CleanNickname("  Ada ")
	if !ok || name != "Ada" {
		t.Fatalf("name %q ok=%v", name, ok)
	}
	if _, ok := CleanNickname("ligne\ndeux"); ok {
		t.Fatal("a newline should be refused")
	}
	if _, ok := CleanNickname("nom|autre"); ok {
		t.Fatal("a presence delimiter should be refused in a nickname")
	}
	if !ValidPresenceEndpoint("whatever") || ValidPresenceEndpoint("host|other") || ValidPresenceEndpoint("host\nother") {
		t.Fatal("presence endpoint delimiter validation")
	}
	long := ""
	for i := 0; i < 17; i++ {
		long += "é"
	}
	if _, ok := CleanNickname(long); ok {
		t.Fatal("17 runes should be refused")
	}
	if string(PresenceBody("1.2.3.4:1", "", "PUB", "")) != "1.2.3.4:1||PUB" {
		t.Fatalf("empty name body: %s", PresenceBody("1.2.3.4:1", "", "PUB", ""))
	}
	if string(PresenceBody("1.2.3.4:1", "203.0.113.1:2", "PUB", "Ada")) != "1.2.3.4:1|203.0.113.1:2|PUB|Ada" {
		t.Fatalf("named body: %s", PresenceBody("1.2.3.4:1", "203.0.113.1:2", "PUB", "Ada"))
	}
}
