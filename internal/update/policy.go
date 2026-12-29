package update

import (
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"unicode/utf8"
)

const (
	SourceForge  = "forge"
	SourceCustom = "custom"

	ChannelStable   = "stable"
	ChannelUnstable = "unstable"
	ChannelDev      = "dev"

	ForgeGitHub  = "github"
	ForgeForgejo = "forgejo"

	DefaultGitHubURL = "https://github.com/lateo-net/f2f"
	DefaultBranch    = "main"

	maxURLRunes         = 300
	maxRedirectURLRunes = 2048
	maxBranchRunes      = 80
)

// Policy is the update rule published by the community server.
// AutoCheck and AutoInstall stay nil when the administrator left the boxes free.
// An empty Channel means the administrator left the channel free.
type Policy struct {
	Enabled     bool   `json:"enabled"`
	AutoCheck   *bool  `json:"auto_check,omitempty"`
	AutoInstall *bool  `json:"auto_install,omitempty"`
	Source      string `json:"source"`
	Channel     string `json:"channel,omitempty"`
	Forge       string `json:"forge,omitempty"`
	URL         string `json:"url"`
	Branch      string `json:"branch,omitempty"`
	AllowHTTP   bool   `json:"allow_http"`
}

// Config is the administrator JSON object. Nil pointers mean the key was omitted.
type Config struct {
	Enabled     *bool  `json:"enabled,omitempty"`
	AutoCheck   *bool  `json:"auto_check,omitempty"`
	AutoInstall *bool  `json:"auto_install,omitempty"`
	Source      string `json:"source,omitempty"`
	Channel     string `json:"channel,omitempty"`
	Forge       string `json:"forge,omitempty"`
	URL         string `json:"url,omitempty"`
	Branch      string `json:"branch,omitempty"`
	AllowHTTP   *bool  `json:"allow_http,omitempty"`
}

// DefaultPolicy is the safe rule when the administrator left client_updates unset.
// lan means the community server itself is on the LAN, not the client.
// An Internet server publishes the public GitHub source. A LAN server leaves
// the ForgeJo URL empty until the administrator sets it.
func DefaultPolicy(lan bool) Policy {
	p := Policy{
		Enabled:   true,
		Source:    SourceForge,
		AllowHTTP: false,
	}
	if lan {
		p.Forge = ForgeForgejo
		return p
	}
	p.Forge = ForgeGitHub
	p.URL = DefaultGitHubURL
	return p
}

// NormalizeServer turns administrator JSON into the local server update rule.
// The default channel is stable. The dev channel is refused. Client check
// boxes are ignored: the server never installs itself.
func NormalizeServer(cfg *Config, lan bool) (Policy, error) {
	var cleaned *Config
	if cfg != nil {
		copy := *cfg
		copy.AutoCheck = nil
		copy.AutoInstall = nil
		copy.Branch = ""
		cleaned = &copy
	}
	p, err := Normalize(cleaned, lan)
	if err != nil {
		return Policy{}, err
	}
	p.AutoCheck = nil
	p.AutoInstall = nil
	p.Branch = ""
	if p.Channel == "" {
		p.Channel = ChannelStable
	}
	if p.Channel != ChannelStable && p.Channel != ChannelUnstable {
		return Policy{}, fmt.Errorf("canal de mise à jour refusé")
	}
	if err := Validate(p); err != nil {
		return Policy{}, err
	}
	return p, nil
}

// Normalize turns administrator JSON into a published policy.
// lan is true when the community server is on the LAN.
func Normalize(cfg *Config, lan bool) (Policy, error) {
	p := DefaultPolicy(lan)
	if cfg == nil {
		return p, Validate(p)
	}
	if cfg.Enabled != nil {
		p.Enabled = *cfg.Enabled
	}
	if cfg.AutoCheck != nil {
		v := *cfg.AutoCheck
		p.AutoCheck = &v
	}
	if cfg.AutoInstall != nil {
		v := *cfg.AutoInstall
		p.AutoInstall = &v
	}
	if s := strings.TrimSpace(cfg.Source); s != "" {
		p.Source = s
	}
	if s := strings.TrimSpace(cfg.Channel); s != "" {
		p.Channel = s
	}
	if s := strings.TrimSpace(cfg.Forge); s != "" {
		p.Forge = s
	}
	if cfg.URL != "" || p.Source == SourceCustom {
		p.URL = strings.TrimSpace(cfg.URL)
	}
	if s := strings.TrimSpace(cfg.Branch); s != "" {
		p.Branch = s
	}
	if cfg.AllowHTTP != nil {
		p.AllowHTTP = *cfg.AllowHTTP
	}
	if p.Source == SourceCustom {
		p.Forge = ""
	}
	if p.Channel == ChannelDev && p.Branch == "" {
		p.Branch = DefaultBranch
	}
	if p.Channel != "" && p.Channel != ChannelDev {
		p.Branch = ""
	}
	if err := Validate(p); err != nil {
		return Policy{}, err
	}
	return p, nil
}

// Validate checks a published or stored policy.
// An enabled policy with an empty URL is allowed: updates stay inactive until
// the administrator provides the address.
func Validate(p Policy) error {
	switch p.Source {
	case SourceForge, SourceCustom:
	default:
		return fmt.Errorf("source de mise à jour refusée")
	}
	switch p.Channel {
	case "", ChannelStable, ChannelUnstable, ChannelDev:
	default:
		return fmt.Errorf("canal de mise à jour refusé")
	}
	if p.Source == SourceCustom && p.Channel == ChannelDev {
		return fmt.Errorf("le canal dev demande la source forge")
	}
	if p.Source == SourceForge {
		switch p.Forge {
		case ForgeGitHub, ForgeForgejo:
		default:
			return fmt.Errorf("forge refusée")
		}
	}
	if p.AutoInstall != nil && *p.AutoInstall {
		if p.AutoCheck == nil || !*p.AutoCheck {
			return fmt.Errorf("l'installation automatique demande la vérification automatique")
		}
	}
	if p.Branch != "" && !validBranch(p.Branch) {
		return fmt.Errorf("branche refusée")
	}
	if strings.TrimSpace(p.URL) == "" {
		return nil
	}
	return ValidateURL(p)
}

// ValidateURL checks the imposed address against the source rules.
// Custom hosts must already be literal private or LAN addresses, or a name
// that the client will resolve later. A public literal IP is refused here.
func ValidateURL(p Policy) error {
	raw := strings.TrimSpace(p.URL)
	if raw == "" || utf8.RuneCountInString(raw) > maxURLRunes {
		return fmt.Errorf("adresse de mise à jour refusée")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("adresse de mise à jour refusée")
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !p.AllowHTTP {
			return fmt.Errorf("adresse de mise à jour refusée")
		}
	default:
		return fmt.Errorf("adresse de mise à jour refusée")
	}
	host := u.Hostname()
	if host == "" || strings.Contains(host, "..") {
		return fmt.Errorf("adresse de mise à jour refusée")
	}
	if ip := net.ParseIP(host); ip != nil {
		addr, ok := netip.AddrFromSlice(ip)
		if !ok {
			return fmt.Errorf("adresse de mise à jour refusée")
		}
		if p.Source == SourceCustom && !LANAddr(addr) {
			return fmt.Errorf("la source personnalisée demande une adresse privée ou LAN")
		}
		return nil
	}
	if p.Source == SourceForge && !strings.Contains(host, ".") {
		return fmt.Errorf("adresse de mise à jour refusée")
	}
	return nil
}

// Active reports whether the client may contact the update source.
func (p Policy) Active() bool {
	return p.Enabled && strings.TrimSpace(p.URL) != ""
}

// ManifestURL is the signed manifest for a binary channel.
// GitHub serves the latest stable file at /releases/latest/download/.
// ForgeJo serves it at /releases/download/latest/. Both serve unstable
// at /releases/download/unstable/.
func (p Policy) ManifestURL() (string, error) {
	if p.Channel != ChannelStable && p.Channel != ChannelUnstable {
		return "", fmt.Errorf("canal binaire attendu")
	}
	base := strings.TrimRight(strings.TrimSpace(p.URL), "/")
	if p.Source == SourceCustom {
		return base + "/" + p.Channel + "/manifest.json", nil
	}
	if p.Channel == ChannelUnstable {
		return base + "/releases/download/unstable/manifest.json", nil
	}
	if p.Forge == ForgeForgejo {
		return base + "/releases/download/latest/manifest.json", nil
	}
	return base + "/releases/latest/download/manifest.json", nil
}

// GitRemote is the repository URL used by the dev channel.
func (p Policy) GitRemote() string {
	raw := strings.TrimRight(strings.TrimSpace(p.URL), "/")
	if raw == "" {
		return ""
	}
	if strings.HasSuffix(raw, ".git") {
		return raw
	}
	return raw + ".git"
}

// GitBranch returns the imposed branch, or main.
func (p Policy) GitBranch() string {
	if validBranch(p.Branch) {
		return p.Branch
	}
	return DefaultBranch
}

// ParsePolicy reads a client_updates object from GET /v1/info.
func ParsePolicy(raw json.RawMessage) (Policy, error) {
	var p Policy
	if err := json.Unmarshal(raw, &p); err != nil {
		return Policy{}, err
	}
	if err := Validate(p); err != nil {
		return Policy{}, err
	}
	if p.Channel == ChannelDev && p.Branch == "" {
		p.Branch = DefaultBranch
	}
	return p, nil
}

// ValidChannel reports a channel the client may select.
func ValidChannel(channel string) bool {
	switch channel {
	case ChannelStable, ChannelUnstable, ChannelDev:
		return true
	default:
		return false
	}
}

// ChannelOrDefault returns channel when it is valid, otherwise stable.
func ChannelOrDefault(channel string) string {
	if ValidChannel(channel) {
		return channel
	}
	return ChannelStable
}

// validBranch accepts the same branch names as the former Git settings.
func validBranch(branch string) bool {
	if branch == "" || utf8.RuneCountInString(branch) > maxBranchRunes {
		return false
	}
	if strings.Contains(branch, "..") || strings.HasPrefix(branch, "/") || strings.HasSuffix(branch, "/") {
		return false
	}
	for _, part := range strings.Split(branch, "/") {
		if part == "" || strings.HasPrefix(part, "-") {
			return false
		}
		for _, r := range part {
			switch {
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			default:
				return false
			}
		}
	}
	return true
}
