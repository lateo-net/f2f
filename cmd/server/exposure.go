//go:build linux

package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"f2f/internal/bot"
)

// exposureRefresh is how often the server rechecks the firewall.
// The moderator window can then follow a rule change without a restart.
const exposureRefresh = 128 * time.Second

// firewallWait bounds one firewall command. A missing tool must not stall startup.
const firewallWait = 2 * time.Second

// Exposure codes published only to a signed community moderator.
const (
	exposureListenPublic    = "listen_public"
	exposureNoProxy         = "no_proxy"
	exposurePortOpen        = "port_open"
	exposureFirewallDenied  = "firewall_denied"
	exposureFirewallUnknown = "firewall_unknown"
	exposureAllowLoopback   = "allow_loopback"
	exposureAllowPrivate    = "allow_private"
	exposureNoWhitelist     = "no_whitelist"
	exposureClientPortsAny  = "client_ports_any"
	exposureAllowCreate     = "allow_create"
	exposureTranscribeHTTP  = "transcribe_http"
	exposureUpdateHTTP      = "update_http"
	exposureOllamaRemote    = "ollama_remote"
	exposureReviewReported  = "review_reported"
)

// Severity labels follow the risk-analysis scale used in the moderator window.
const (
	exposureHigh     = "high"
	exposureModerate = "moderate"
	exposureLow      = "low"
)

// exposureItem is one moderator warning. Port is set only when the text names it.
type exposureItem struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Port     int    `json:"port,omitempty"`
}

// firewallPort is the last reading of whether the listen port is blocked.
type firewallPort struct {
	port    int
	blocked bool
	known   bool
	denied  bool
}

// runFirewallCommand starts a fixed firewall tool. Tests replace it.
// The arguments are chosen by this program, never by a request.
var runFirewallCommand = defaultRunFirewallCommand

// inspectFirewallPort is the firewall reading used by the moderator warning.
// Tests replace it so the result does not depend on the host firewall.
var inspectFirewallPort = inspectFirewall

// defaultRunFirewallCommand runs one firewall query and returns its combined output.
func defaultRunFirewallCommand(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), firewallWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// listenTCPPort returns the TCP port of a listen address.
// A unix socket has no port. A bare ":8080" listens on every interface.
func listenTCPPort(listen string) (port int, unix bool, err error) {
	listen = strings.TrimSpace(listen)
	if strings.HasPrefix(listen, "unix:") {
		return 0, true, nil
	}
	if strings.HasPrefix(listen, ":") {
		listen = "0.0.0.0" + listen
	}
	_, portText, err := net.SplitHostPort(listen)
	if err != nil {
		return 0, false, err
	}
	port, err = strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return 0, false, fmt.Errorf("listen port %q", portText)
	}
	return port, false, nil
}

// firewallDenied reports a command failure caused by missing privileges.
func firewallDenied(err error, output string) bool {
	if err == nil {
		return false
	}
	text := strings.ToLower(err.Error() + " " + output)
	return strings.Contains(text, "operation not permitted") ||
		strings.Contains(text, "permission denied") ||
		strings.Contains(text, "must be root") ||
		strings.Contains(text, "authorization failed") ||
		strings.Contains(text, "not authorized")
}

// inspectFirewall asks the host whether TCP port is blocked from outside.
// The reading is best-effort: firewalld, then nftables, then iptables.
// known is false when no tool could answer. denied is true when the failure is a privilege error.
func inspectFirewall(port int) firewallPort {
	state := firewallPort{port: port}
	if port < 1 {
		return state
	}
	if blocked, known, denied := firewalldBlocks(port); known || denied {
		state.blocked, state.known, state.denied = blocked, known, denied
		return state
	}
	if blocked, known, denied := nftBlocks(port); known || denied {
		state.blocked, state.known, state.denied = blocked, known, denied
		return state
	}
	blocked, known, denied := iptablesBlocks(port)
	state.blocked, state.known, state.denied = blocked, known, denied
	return state
}

// firewalldBlocks reads the default firewalld zone.
// A missing firewalld is not an error: the caller tries the next tool.
func firewalldBlocks(port int) (blocked, known, denied bool) {
	if _, err := exec.LookPath("firewall-cmd"); err != nil {
		return false, false, false
	}
	state, err := runFirewallCommand("firewall-cmd", "--state")
	if err != nil {
		if firewallDenied(err, state) {
			return false, false, true
		}
		return false, false, false
	}
	if !strings.Contains(strings.ToLower(state), "running") {
		return false, false, false
	}
	zoneOut, err := runFirewallCommand("firewall-cmd", "--get-default-zone")
	if err != nil {
		return false, false, firewallDenied(err, zoneOut)
	}
	zone := strings.TrimSpace(zoneOut)
	if zone == "" || strings.ContainsAny(zone, " \t\n/") {
		return false, false, false
	}
	targetOut, err := runFirewallCommand("firewall-cmd", "--zone="+zone, "--get-target")
	if err != nil {
		return false, false, firewallDenied(err, targetOut)
	}
	query, err := runFirewallCommand("firewall-cmd", "--zone="+zone, "--query-port="+strconv.Itoa(port)+"/tcp")
	if err != nil && !strings.Contains(strings.ToLower(query), "no") {
		return false, false, firewallDenied(err, query)
	}
	ports, err := runFirewallCommand("firewall-cmd", "--zone="+zone, "--list-ports")
	if err != nil {
		return false, false, firewallDenied(err, ports)
	}
	open := firewalldPortListed(ports, port) || strings.EqualFold(strings.TrimSpace(query), "yes")
	target := strings.ToUpper(strings.TrimSpace(targetOut))
	if target == "ACCEPT" || open {
		return false, true, false
	}
	return true, true, false
}

// firewalldPortListed reports whether a firewalld port list opens tcp port.
func firewalldPortListed(list string, port int) bool {
	want := strconv.Itoa(port) + "/tcp"
	for _, field := range strings.Fields(list) {
		if field == want || field == strconv.Itoa(port) {
			return true
		}
	}
	return false
}

// nftBlocks reads an nftables ruleset when the process can list it.
func nftBlocks(port int) (blocked, known, denied bool) {
	if _, err := exec.LookPath("nft"); err != nil {
		return false, false, false
	}
	out, err := runFirewallCommand("nft", "list", "ruleset")
	if err != nil {
		if firewallDenied(err, out) {
			return false, false, true
		}
		return false, false, false
	}
	blocked, known = nftRulesBlock(out, port)
	return blocked, known, false
}

// nftRulesBlock interprets an nft ruleset for one TCP port.
// An input policy of accept, or an accept rule for the port, means the port is open.
func nftRulesBlock(rules string, port int) (blocked, known bool) {
	lower := strings.ToLower(rules)
	if !strings.Contains(lower, "hook input") {
		return false, false
	}
	portText := strconv.Itoa(port)
	open := strings.Contains(lower, "tcp dport "+portText+" accept") ||
		strings.Contains(lower, "tcp dport "+portText+" counter accept")
	dropPolicy := strings.Contains(lower, "hook input") && strings.Contains(lower, "policy drop")
	acceptPolicy := strings.Contains(lower, "policy accept")
	if open || acceptPolicy && !dropPolicy {
		return false, true
	}
	if dropPolicy && !open {
		return true, true
	}
	return false, false
}

// iptablesBlocks reads IPv4 and IPv6 filter tables.
// The port stays open when either family accepts it.
func iptablesBlocks(port int) (blocked, known, denied bool) {
	v4Blocked, v4Known, v4Denied := iptablesFamilyBlocks("iptables", port)
	v6Blocked, v6Known, v6Denied := iptablesFamilyBlocks("ip6tables", port)
	if v4Denied || v6Denied {
		return false, false, true
	}
	if !v4Known && !v6Known {
		return false, false, false
	}
	if v4Known && !v4Blocked || v6Known && !v6Blocked {
		return false, true, false
	}
	return true, true, false
}

// iptablesFamilyBlocks reads one iptables command.
func iptablesFamilyBlocks(name string, port int) (blocked, known, denied bool) {
	if _, err := exec.LookPath(name); err != nil {
		return false, false, false
	}
	out, err := runFirewallCommand(name, "-S", "INPUT")
	if err != nil {
		if firewallDenied(err, out) {
			return false, false, true
		}
		return false, false, false
	}
	blocked, known = iptablesRulesBlock(out, port)
	return blocked, known, false
}

// iptablesRulesBlock interprets iptables -S INPUT for one TCP port.
func iptablesRulesBlock(rules string, port int) (blocked, known bool) {
	portText := strconv.Itoa(port)
	policyAccept := false
	policyDrop := false
	acceptPort := false
	dropPort := false
	for _, line := range strings.Split(rules, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "-P INPUT ACCEPT"):
			policyAccept = true
		case strings.HasPrefix(line, "-P INPUT DROP"), strings.HasPrefix(line, "-P INPUT REJECT"):
			policyDrop = true
		case strings.Contains(line, "--dport "+portText) && (strings.Contains(line, "-j ACCEPT") || strings.Contains(line, "-j accept")):
			acceptPort = true
		case strings.Contains(line, "--dport "+portText) && (strings.Contains(line, "-j DROP") || strings.Contains(line, "-j REJECT")):
			dropPort = true
		}
	}
	if acceptPort {
		return false, true
	}
	if dropPort || policyDrop {
		return true, true
	}
	if policyAccept {
		return false, true
	}
	return false, false
}

// exposureCodes lists the moderator warnings for the current deployment.
// The public info response never includes these warnings.
func (s *Server) exposureCodes() []exposureItem {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	codes := append([]exposureItem(nil), s.exposure...)
	s.mu.Unlock()
	return codes
}

// exposureListenPort returns the TCP port named in the last firewall reading.
func (s *Server) exposureListenPort() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	port := s.exposurePort
	s.mu.Unlock()
	return port
}

// refreshExposure rebuilds the moderator warnings and logs a change.
func (s *Server) refreshExposure() {
	codes, port := s.computeExposure()
	s.mu.Lock()
	changed := exposureSignature(s.exposure) != exposureSignature(codes) || s.exposurePort != port
	s.exposure = codes
	s.exposurePort = port
	s.mu.Unlock()
	if changed {
		if len(codes) == 0 {
			log.Printf("exposure: no moderator warning")
			return
		}
		log.Printf("exposure: %s", exposureSignature(codes))
	}
}

// exposureSignature joins warning codes so a log line changes only with the set.
func exposureSignature(items []exposureItem) string {
	parts := make([]string, 0, len(items))
	for _, item := range items {
		parts = append(parts, item.Severity+":"+item.Code)
	}
	return strings.Join(parts, ",")
}

// computeExposure decides which deployment warnings the moderator should see.
// A public listen address raises the severity of the proxy and firewall warnings.
func (s *Server) computeExposure() ([]exposureItem, int) {
	var codes []exposureItem
	local := listenIsLocalOnly(s.listenAddr)
	if !local && strings.TrimSpace(s.listenAddr) != "" {
		codes = append(codes, exposureItem{Code: exposureListenPublic, Severity: exposureHigh})
	}
	if !s.proxyConfigured {
		severity := exposureModerate
		if !local {
			severity = exposureHigh
		}
		codes = append(codes, exposureItem{Code: exposureNoProxy, Severity: severity})
	}
	port, unix, err := listenTCPPort(s.listenAddr)
	if err != nil {
		codes = append(codes, exposureItem{Code: exposureFirewallUnknown, Severity: exposureModerate})
	} else if !unix {
		reading := inspectFirewallPort(port)
		portSeverity := exposureModerate
		if !local {
			portSeverity = exposureHigh
		}
		switch {
		case reading.known && !reading.blocked:
			codes = append(codes, exposureItem{Code: exposurePortOpen, Severity: portSeverity, Port: port})
		case reading.denied:
			codes = append(codes, exposureItem{Code: exposureFirewallDenied, Severity: exposureModerate})
		case !reading.known:
			codes = append(codes, exposureItem{Code: exposureFirewallUnknown, Severity: exposureModerate})
		}
	}
	if s.allowLoopback {
		codes = append(codes, exposureItem{Code: exposureAllowLoopback, Severity: exposureModerate})
	}
	if s.allowPrivate {
		codes = append(codes, exposureItem{Code: exposureAllowPrivate, Severity: exposureModerate})
	}
	if s.ipWhitelist == nil {
		codes = append(codes, exposureItem{Code: exposureNoWhitelist, Severity: exposureModerate})
	}
	if len(s.clientPorts) == 0 {
		codes = append(codes, exposureItem{Code: exposureClientPortsAny, Severity: exposureModerate})
	}
	if s.allowCreate {
		codes = append(codes, exposureItem{Code: exposureAllowCreate, Severity: exposureLow})
	}
	if s.voiceTranscribeEnabled() && !s.proxyConfigured {
		codes = append(codes, exposureItem{Code: exposureTranscribeHTTP, Severity: exposureHigh})
	}
	if s.clientUpdates.AllowHTTP || s.serverAllowHTTP {
		codes = append(codes, exposureItem{Code: exposureUpdateHTTP, Severity: exposureModerate})
	}
	if ollamaEndpointRemote(s.ollama) || ollamaEndpointRemote(s.ollamaTranscribe) {
		codes = append(codes, exposureItem{Code: exposureOllamaRemote, Severity: exposureModerate})
	}
	if s.reviewReported {
		codes = append(codes, exposureItem{Code: exposureReviewReported, Severity: exposureLow})
	}
	return codes, port
}

// ollamaEndpointRemote reports whether a configured model endpoint leaves this machine.
// The warning names no address.
func ollamaEndpointRemote(c *bot.Connector) bool {
	return c != nil && c.Enabled() && !ollamaURLLocal(c.URL)
}

// ollamaURLLocal reports whether the compatible endpoint stays on this machine.
// The warning names no address.
func ollamaURLLocal(raw string) bool {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return false
	}
	host := parsed.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// watchExposure rechecks the firewall until the process exits.
func (s *Server) watchExposure() {
	s.refreshExposure()
	ticker := time.NewTicker(exposureRefresh)
	defer ticker.Stop()
	for range ticker.C {
		s.refreshExposure()
	}
}
