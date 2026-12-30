package main

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"f2f/internal/protocol"
)

const (
	maxVoiceICEServers = 8
	maxVoiceICEURLs    = 32
)

// validateVoiceICEServers validates optional browser ICE configuration without
// contacting any external service.
func validateVoiceICEServers(servers []VoiceICEServer) error {
	if len(servers) > maxVoiceICEServers {
		return fmt.Errorf("too many voice ICE servers")
	}
	total := 0
	for _, server := range servers {
		if len(server.URLs) == 0 || len(server.URLs) > maxVoiceICEURLs {
			return fmt.Errorf("invalid voice ICE URL list")
		}
		total += len(server.URLs)
		if total > maxVoiceICEURLs {
			return fmt.Errorf("too many voice ICE URLs")
		}
		if len(server.Username) > 256 || len(server.Credential) > 1024 ||
			strings.ContainsAny(server.Username+server.Credential, "\r\n\t\x00") {
			return fmt.Errorf("invalid voice ICE credentials")
		}
		for _, raw := range server.URLs {
			if err := validateVoiceICEURL(raw); err != nil {
				return err
			}
		}
	}
	return nil
}

// validateVoiceICEURL accepts only STUN/TURN URL forms used by WebRTC.
func validateVoiceICEURL(raw string) error {
	if raw == "" || len(raw) > 512 || strings.ContainsAny(raw, "\r\n\t ") || strings.Contains(raw, "#") {
		return fmt.Errorf("invalid voice ICE URL")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid voice ICE URL")
	}
	if u.Scheme != "stun" && u.Scheme != "turn" && u.Scheme != "turns" {
		return fmt.Errorf("unsupported voice ICE scheme")
	}
	if u.User != nil || u.Fragment != "" || u.ForceQuery || u.Path != "" || strings.Contains(u.Opaque, "/") {
		return fmt.Errorf("voice ICE URL contains forbidden component")
	}
	host := u.Host
	if host == "" {
		host = u.Opaque
	}
	if host == "" || strings.Contains(host, "@") {
		return fmt.Errorf("voice ICE URL has no valid host")
	}
	parsed, err := url.Parse(u.Scheme + "://" + host)
	if err != nil || parsed.Hostname() == "" || parsed.Path != "" {
		return fmt.Errorf("voice ICE URL has no valid host")
	}
	if port := parsed.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return fmt.Errorf("invalid voice ICE port")
		}
	}
	if u.Scheme == "stun" {
		if u.RawQuery != "" {
			return fmt.Errorf("STUN URL cannot have a query")
		}
		return nil
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return fmt.Errorf("invalid voice ICE query")
	}
	for key, values := range query {
		if key != "transport" || len(values) != 1 || (values[0] != "udp" && values[0] != "tcp") {
			return fmt.Errorf("unsupported voice ICE query parameter")
		}
	}
	return nil
}

// copyVoiceICEServers returns a deep copy suitable for a local HTTP response.
func copyVoiceICEServers(servers []VoiceICEServer) []VoiceICEServer {
	out := make([]VoiceICEServer, len(servers))
	for i, server := range servers {
		out[i] = VoiceICEServer{
			URLs:       append([]string(nil), server.URLs...),
			Username:   server.Username,
			Credential: server.Credential,
		}
	}
	return out
}

// voiceMetadataOrHybrid returns a safe default for older server responses.
func voiceMetadataOrHybrid(mode string) string {
	if mode == "" {
		return protocol.VoiceMetadataHybrid
	}
	if !protocol.ValidVoiceMetadataMode(mode) {
		return protocol.VoiceMetadataClient
	}
	return mode
}
