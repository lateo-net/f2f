//go:build linux

package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// clientIPContextKey carries the visitor address chosen by guardRequests.
// Handlers keep calling clientIP, which reads this value when it is set.
type clientIPContextKey struct{}

// tcpPeerIP is the address of the socket peer. It ignores every header.
// A unix-socket peer has no host:port form and yields an empty string.
func tcpPeerIP(r *http.Request) string {
	if r == nil {
		return ""
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return strings.Trim(host, "[]")
	}
	return strings.Trim(r.RemoteAddr, "[]")
}

// localProxyPeer reports a connection that can only come from this machine:
// loopback TCP, or the private unix socket used by the WSGI wrapper.
// An empty RemoteAddr is how Go names an unnamed unix peer.
func localProxyPeer(r *http.Request) bool {
	if r == nil {
		return false
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		addr := strings.TrimSpace(r.RemoteAddr)
		return addr == "" || addr == "@" || strings.HasPrefix(addr, "/")
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// tokenMatches compares the proxy token without leaking it through a
// length or content short-circuit. Both sides are hashed first so the
// comparison itself is always 32 bytes.
func tokenMatches(got, want string) bool {
	if want == "" {
		return false
	}
	sumGot := sha256.Sum256([]byte(got))
	sumWant := sha256.Sum256([]byte(want))
	return subtle.ConstantTimeCompare(sumGot[:], sumWant[:]) == 1
}

// resolveClientIP chooses the address that blocklists and rate limits see.
// trusted is set only when the local wrapper presented the configured token
// and a usable visitor address. reject is set when a token is configured and
// this local connection did not prove it: falling back to the socket address
// would treat every visitor as loopback, and ::1 is not in the bogon list.
// Headers on a non-local connection are ignored, so a client on the Internet
// cannot pick its own address.
func resolveClientIP(r *http.Request, token string) (ip string, trusted, reject bool) {
	direct := tcpPeerIP(r)
	if strings.TrimSpace(token) == "" || !localProxyPeer(r) {
		return direct, false, false
	}
	if tokenMatches(r.Header.Get("X-F2F-Proxy-Token"), token) {
		parsed := net.ParseIP(strings.TrimSpace(r.Header.Get("X-F2F-Client-IP")))
		if parsed != nil && !parsed.IsUnspecified() {
			if v4 := parsed.To4(); v4 != nil {
				return v4.String(), true, false
			}
			return parsed.String(), true, false
		}
	}
	return "", false, true
}

// observedPublicIP returns the normalized visitor IP known to the server.
// It is observation metadata only: the HTTP source port is not a P2P port and
// is never turned into a dial endpoint.
func observedPublicIP(r *http.Request) string {
	parsed := net.ParseIP(strings.Trim(clientIP(r), "[]"))
	if parsed == nil || parsed.IsUnspecified() {
		return ""
	}
	if v4 := parsed.To4(); v4 != nil {
		return v4.String()
	}
	return parsed.String()
}

// guardRequests applies the whitelist and the blocklist before any route.
// On /health it sets X-F2F-Proxy: accepted when the token matched, including
// when the forwarded address is itself blocked. The wrapper uses that header
// to tell a token mismatch from a blocked visitor. The token is never logged.
func guardRequests(s *Server, token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip, trusted, reject := resolveClientIP(r, token)
		if trusted && r.URL.Path == "/health" {
			w.Header().Set("X-F2F-Proxy", "accepted")
		}
		if reject || net.ParseIP(ip) == nil {
			http.Error(w, "blocked", http.StatusForbidden)
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), clientIPContextKey{}, ip))
		if s.ipWhitelist != nil && !s.ipWhitelist.Contains(ip) {
			http.Error(w, "IP address is not allowed", http.StatusForbidden)
			return
		}
		if s.bl != nil && s.bl.Contains(ip) {
			http.Error(w, "blocked", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// expandPath replaces $VAR, ${VAR} and a leading ~ in a config path.
// An unset variable becomes empty, matching os.ExpandEnv. The unix: prefix
// is kept so a socket path can live under the account home.
func expandPath(p string) string {
	p = os.ExpandEnv(p)
	if rest, ok := strings.CutPrefix(p, "unix:"); ok {
		return "unix:" + expandTilde(rest)
	}
	return expandTilde(p)
}

// expandTilde replaces a leading ~ with the account home directory.
func expandTilde(p string) string {
	if p != "~" && !strings.HasPrefix(p, "~/") {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	if p == "~" {
		return home
	}
	return filepath.Join(home, p[2:])
}

// expandConfigPaths expands listen, the database path and the local blocklist.
// Other fields are left alone so an Ollama URL is not rewritten.
func expandConfigPaths(cfg *Config) {
	cfg.Listen = expandPath(cfg.Listen)
	cfg.DB = expandPath(cfg.DB)
	cfg.Blocklist = expandPath(cfg.Blocklist)
}

// listenIsLocalOnly reports whether addr cannot accept a connection from
// another machine. A proxy token is refused on any wider listen address:
// the header is only meaningful for a peer that is already local, and a
// public listen would expose the process beside the WSGI wrapper.
func listenIsLocalOnly(addr string) bool {
	if strings.HasPrefix(addr, "unix:") {
		return strings.TrimPrefix(addr, "unix:") != ""
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
