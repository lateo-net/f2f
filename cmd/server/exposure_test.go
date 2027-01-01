//go:build linux

package main

import (
	"errors"
	"testing"
)

// TestListenTCPPortReadsTheConfiguredPort checks the default form, a loopback
// address, and a unix socket.
func TestListenTCPPortReadsTheConfiguredPort(t *testing.T) {
	port, unix, err := listenTCPPort(":8080")
	if err != nil || unix || port != 8080 {
		t.Fatalf("default listen: %d %v %v", port, unix, err)
	}
	port, unix, err = listenTCPPort("127.0.0.1:8080")
	if err != nil || unix || port != 8080 {
		t.Fatalf("loopback listen: %d %v %v", port, unix, err)
	}
	_, unix, err = listenTCPPort("unix:/tmp/f2f.sock")
	if err != nil || !unix {
		t.Fatalf("unix listen: %v %v", unix, err)
	}
}

// TestFirewallRuleParsers checks the nftables and iptables readings used when
// the process can list the rules.
func TestFirewallRuleParsers(t *testing.T) {
	blocked, known := iptablesRulesBlock("-P INPUT DROP\n-A INPUT -p tcp --dport 22 -j ACCEPT\n", 8080)
	if !known || !blocked {
		t.Fatalf("drop policy: blocked=%v known=%v", blocked, known)
	}
	blocked, known = iptablesRulesBlock("-P INPUT DROP\n-A INPUT -p tcp --dport 8080 -j ACCEPT\n", 8080)
	if !known || blocked {
		t.Fatalf("accepted port: blocked=%v known=%v", blocked, known)
	}
	blocked, known = iptablesRulesBlock("-P INPUT ACCEPT\n", 8080)
	if !known || blocked {
		t.Fatalf("accept policy: blocked=%v known=%v", blocked, known)
	}
	blocked, known = nftRulesBlock("table inet filter {\n chain input {\n  type filter hook input priority 0; policy drop;\n  tcp dport 22 accept\n }\n}\n", 8080)
	if !known || !blocked {
		t.Fatalf("nft drop: blocked=%v known=%v", blocked, known)
	}
	blocked, known = nftRulesBlock("table inet filter {\n chain input {\n  type filter hook input priority 0; policy drop;\n  tcp dport 8080 accept\n }\n}\n", 8080)
	if !known || blocked {
		t.Fatalf("nft open: blocked=%v known=%v", blocked, known)
	}
}

// TestFirewallDeniedRecognizesMissingPrivileges checks the graceful privilege error.
func TestFirewallDeniedRecognizesMissingPrivileges(t *testing.T) {
	if !firewallDenied(errors.New("exit status 4"), "Operation not permitted") {
		t.Fatal("permission failure was not recognized")
	}
	if firewallDenied(errors.New("exit status 1"), "no") {
		t.Fatal("a closed port was treated as a privilege error")
	}
}

// TestExposureCodesStayModeratorWarnings checks the deployment warnings and
// that a privilege failure becomes its own code.
func TestExposureCodesStayModeratorWarnings(t *testing.T) {
	s := &Server{listenAddr: ":8080", allowLoopback: true}
	prev := inspectFirewallPort
	inspectFirewallPort = func(port int) firewallPort {
		return firewallPort{port: port, denied: true}
	}
	t.Cleanup(func() { inspectFirewallPort = prev })
	codes, port := s.computeExposure()
	if port != 8080 {
		t.Fatalf("port %d", port)
	}
	joined := exposureSignature(codes)
	want := "high:" + exposureListenPublic + ",high:" + exposureNoProxy + ",moderate:" + exposureFirewallDenied + ",moderate:" + exposureAllowLoopback + ",moderate:" + exposureNoWhitelist + ",moderate:" + exposureClientPortsAny
	if joined != want {
		t.Fatalf("codes %s", joined)
	}
}

// TestPublicListenRaisesProxySeverity checks that a loopback listen keeps the
// missing-proxy warning moderate, while a public listen raises it.
func TestPublicListenRaisesProxySeverity(t *testing.T) {
	prev := inspectFirewallPort
	inspectFirewallPort = func(port int) firewallPort {
		return firewallPort{port: port, known: true, blocked: true}
	}
	t.Cleanup(func() { inspectFirewallPort = prev })

	local, _ := (&Server{listenAddr: "127.0.0.1:8080"}).computeExposure()
	if got := exposureSeverity(local, exposureNoProxy); got != exposureModerate {
		t.Fatalf("loopback proxy severity %q", got)
	}
	if exposureSeverity(local, exposureListenPublic) != "" {
		t.Fatal("loopback listen was treated as public")
	}

	public, _ := (&Server{listenAddr: ":8080"}).computeExposure()
	if got := exposureSeverity(public, exposureListenPublic); got != exposureHigh {
		t.Fatalf("public listen severity %q", got)
	}
	if got := exposureSeverity(public, exposureNoProxy); got != exposureHigh {
		t.Fatalf("public proxy severity %q", got)
	}
}

// TestOllamaURLLocalKeepsTheEndpointOnThisMachine checks the loopback reading
// used by the remote-endpoint warning. The warning itself names no address.
func TestOllamaURLLocalKeepsTheEndpointOnThisMachine(t *testing.T) {
	if !ollamaURLLocal("http://127.0.0.1:11434") || !ollamaURLLocal("http://localhost:11434") {
		t.Fatal("a loopback endpoint was treated as remote")
	}
	if ollamaURLLocal("http://192.168.10.41:11434") || ollamaURLLocal("not a url") {
		t.Fatal("a remote or invalid endpoint was treated as local")
	}
}

// exposureSeverity returns the severity of one warning code, or empty.
func exposureSeverity(items []exposureItem, code string) string {
	for _, item := range items {
		if item.Code == code {
			return item.Severity
		}
	}
	return ""
}
