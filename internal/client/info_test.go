package client

import (
	"encoding/json"
	"testing"
)

// TestDecodeExposureKeepsSeverityAndOlderCodes checks the structured warnings
// and the bare codes still sent by an older server.
func TestDecodeExposureKeepsSeverityAndOlderCodes(t *testing.T) {
	items := decodeExposure(json.RawMessage(`[{"code":"no_proxy","severity":"high"},{"code":"allow_create","severity":"low"}]`))
	if len(items) != 2 || items[0].Code != "no_proxy" || items[0].Severity != "high" || items[1].Severity != "low" {
		t.Fatalf("structured warnings: %+v", items)
	}
	items = decodeExposure(json.RawMessage(`["no_proxy","allow_loopback"]`))
	if len(items) != 2 || items[0].Code != "no_proxy" || items[0].Severity != "moderate" || items[1].Code != "allow_loopback" {
		t.Fatalf("older codes: %+v", items)
	}
	items = decodeExposure(json.RawMessage(`[{"code":"port_open","severity":"urgent","port":8080}]`))
	if len(items) != 1 || items[0].Severity != "moderate" || items[0].Port != 8080 {
		t.Fatalf("unknown severity: %+v", items)
	}
}
