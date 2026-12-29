//go:build linux

package main

import (
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"

	"f2f/internal/update"
)

// prepareClientUpdates applies defaults, JSON, and environment overrides.
// An invalid policy disables client updates and is logged; the server still starts.
func prepareClientUpdates(cfg *Config) update.Policy {
	policy, err := update.Normalize(cfg.ClientUpdates, cfg.AllowPrivate)
	if err != nil {
		log.Printf("client updates: ignored (%v)", err)
		policy = update.DefaultPolicy(cfg.AllowPrivate)
		policy.Enabled = false
		policy.URL = ""
		return policy
	}
	if err := applyClientUpdatesEnv(&policy); err != nil {
		log.Printf("client updates: ignored (%v)", err)
		policy.Enabled = false
		policy.URL = ""
		return policy
	}
	if err := update.Validate(policy); err != nil {
		log.Printf("client updates: ignored (%v)", err)
		policy.Enabled = false
		policy.URL = ""
	}
	return policy
}

// applyClientUpdatesEnv overlays F2F_CLIENT_UPDATE_* variables.
// A missing variable leaves the JSON value. A present boolean is imposed.
func applyClientUpdatesEnv(policy *update.Policy) error {
	if v, ok := os.LookupEnv("F2F_CLIENT_UPDATES"); ok {
		enabled, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("invalid F2F_CLIENT_UPDATES %q", v)
		}
		policy.Enabled = enabled
	}
	if v, ok := os.LookupEnv("F2F_CLIENT_UPDATE_SOURCE"); ok {
		policy.Source = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv("F2F_CLIENT_UPDATE_CHANNEL"); ok {
		policy.Channel = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv("F2F_CLIENT_UPDATE_FORGE"); ok {
		policy.Forge = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv("F2F_CLIENT_UPDATE_URL"); ok {
		policy.URL = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv("F2F_CLIENT_UPDATE_BRANCH"); ok {
		policy.Branch = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv("F2F_CLIENT_UPDATE_ALLOW_HTTP"); ok {
		enabled, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("invalid F2F_CLIENT_UPDATE_ALLOW_HTTP %q", v)
		}
		policy.AllowHTTP = enabled
	}
	if v, ok := os.LookupEnv("F2F_CLIENT_UPDATE_AUTO_CHECK"); ok {
		enabled, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("invalid F2F_CLIENT_UPDATE_AUTO_CHECK %q", v)
		}
		policy.AutoCheck = &enabled
	}
	if v, ok := os.LookupEnv("F2F_CLIENT_UPDATE_AUTO_INSTALL"); ok {
		enabled, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("invalid F2F_CLIENT_UPDATE_AUTO_INSTALL %q", v)
		}
		policy.AutoInstall = &enabled
	}
	if policy.Source == update.SourceCustom {
		policy.Forge = ""
	}
	if policy.Channel == update.ChannelDev && policy.Branch == "" {
		policy.Branch = update.DefaultBranch
	}
	if policy.Channel != "" && policy.Channel != update.ChannelDev {
		policy.Branch = ""
	}
	return nil
}

// publishedClientUpdates is the policy sent by GET /v1/info.
// A server built without startup still publishes the safe default.
func (s *Server) publishedClientUpdates() update.Policy {
	if s.clientUpdates.Source == "" {
		return update.DefaultPolicy(s.allowPrivate)
	}
	return s.clientUpdates
}

// prepareServerUpdates applies defaults, JSON, and environment overrides.
// An invalid policy disables server updates and is logged; the server still starts.
func prepareServerUpdates(cfg *Config) update.Policy {
	policy, err := update.NormalizeServer(cfg.ServerUpdates, cfg.AllowPrivate)
	if err != nil {
		log.Printf("server updates: ignored (%v)", err)
		policy = disabledServerUpdates(cfg.AllowPrivate)
		return policy
	}
	if err := applyServerUpdatesEnv(&policy); err != nil {
		log.Printf("server updates: ignored (%v)", err)
		policy.Enabled = false
		policy.URL = ""
		return policy
	}
	if err := update.Validate(policy); err != nil {
		log.Printf("server updates: ignored (%v)", err)
		policy.Enabled = false
		policy.URL = ""
	}
	return policy
}

// disabledServerUpdates is the safe rule after an invalid server policy.
func disabledServerUpdates(lan bool) update.Policy {
	policy, err := update.NormalizeServer(nil, lan)
	if err != nil {
		policy = update.DefaultPolicy(lan)
		policy.Channel = update.ChannelStable
	}
	policy.Enabled = false
	policy.URL = ""
	policy.AutoCheck = nil
	policy.AutoInstall = nil
	policy.Branch = ""
	return policy
}

// applyServerUpdatesEnv overlays F2F_SERVER_UPDATE_* variables.
// A missing variable leaves the JSON value. Client check boxes are ignored.
func applyServerUpdatesEnv(policy *update.Policy) error {
	if v, ok := os.LookupEnv("F2F_SERVER_UPDATES"); ok {
		enabled, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("invalid F2F_SERVER_UPDATES %q", v)
		}
		policy.Enabled = enabled
	}
	if v, ok := os.LookupEnv("F2F_SERVER_UPDATE_SOURCE"); ok {
		policy.Source = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv("F2F_SERVER_UPDATE_CHANNEL"); ok {
		policy.Channel = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv("F2F_SERVER_UPDATE_FORGE"); ok {
		policy.Forge = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv("F2F_SERVER_UPDATE_URL"); ok {
		policy.URL = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv("F2F_SERVER_UPDATE_ALLOW_HTTP"); ok {
		enabled, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("invalid F2F_SERVER_UPDATE_ALLOW_HTTP %q", v)
		}
		policy.AllowHTTP = enabled
	}
	if policy.Source == update.SourceCustom {
		policy.Forge = ""
	}
	policy.AutoCheck = nil
	policy.AutoInstall = nil
	policy.Branch = ""
	if policy.Channel == "" {
		policy.Channel = update.ChannelStable
	}
	if policy.Channel != update.ChannelStable && policy.Channel != update.ChannelUnstable {
		return fmt.Errorf("canal de mise à jour refusé")
	}
	return nil
}

// formatServerUpdates is the startup line for the local server update rule.
func formatServerUpdates(p update.Policy) string {
	if !p.Enabled {
		return "server updates disabled"
	}
	url := p.URL
	if url == "" {
		url = "none"
	}
	http := "https"
	if p.AllowHTTP {
		http = "http allowed"
	}
	forge := p.Forge
	if forge == "" {
		forge = "-"
	}
	channel := p.Channel
	if channel == "" {
		channel = update.ChannelStable
	}
	return fmt.Sprintf("server updates on source %s channel %s forge %s url %s %s",
		p.Source, channel, forge, url, http)
}

// formatClientUpdates is the startup line for the imposed client policy.
func formatClientUpdates(p update.Policy) string {
	if !p.Enabled {
		return "client updates disabled"
	}
	url := p.URL
	if url == "" {
		url = "none"
	}
	check := "free"
	if p.AutoCheck != nil {
		check = strconv.FormatBool(*p.AutoCheck)
	}
	install := "free"
	if p.AutoInstall != nil {
		install = strconv.FormatBool(*p.AutoInstall)
	}
	http := "https"
	if p.AllowHTTP {
		http = "http allowed"
	}
	forge := p.Forge
	if forge == "" {
		forge = "-"
	}
	channel := p.Channel
	if channel == "" {
		channel = "free"
	}
	return fmt.Sprintf("client updates on source %s channel %s forge %s url %s check %s install %s %s",
		p.Source, channel, forge, url, check, install, http)
}
