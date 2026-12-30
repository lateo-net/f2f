package update

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	manifestTimeout = 16 * time.Second
	binaryTimeout   = 128 * time.Second
	maxSignature    = 128
)

var (
	errPublicCustom  = fmt.Errorf("la source personnalisée demande une adresse privée ou LAN")
	errResolveCustom = fmt.Errorf("adresse de mise à jour introuvable")
)

// FetchManifest downloads and verifies the signed manifest for policy.
func FetchManifest(ctx context.Context, p Policy) (Manifest, error) {
	raw, err := p.ManifestURL()
	if err != nil {
		return Manifest{}, err
	}
	body, err := fetchBytes(ctx, p, raw, MaxManifestBytes, manifestTimeout)
	if err != nil {
		return Manifest{}, err
	}
	sig, err := fetchBytes(ctx, p, raw+".sig", maxSignature, manifestTimeout)
	if err != nil {
		return Manifest{}, err
	}
	pub, err := EmbeddedPublicKey()
	if err != nil {
		return Manifest{}, err
	}
	if err := VerifyManifest(body, sig, pub); err != nil {
		return Manifest{}, err
	}
	return ParseManifest(body, p.Channel)
}

// FetchClient downloads the platform binary named by the manifest.
func FetchClient(ctx context.Context, p Policy, m Manifest, goos, goarch string) ([]byte, error) {
	return fetchNamed(ctx, p, m, ClientFile(goos, goarch))
}

// FetchServer downloads the Linux server binary named by the manifest.
func FetchServer(ctx context.Context, p Policy, m Manifest, goos, goarch string) ([]byte, error) {
	name, err := ServerFile(goos, goarch)
	if err != nil {
		return nil, err
	}
	return fetchNamed(ctx, p, m, name)
}

// fetchNamed downloads one manifest file and checks its size and SHA-256.
func fetchNamed(ctx context.Context, p Policy, m Manifest, name string) ([]byte, error) {
	file, ok := m.Files[name]
	if !ok {
		return nil, fmt.Errorf("binaire absent pour cette plateforme")
	}
	raw, err := binaryURL(p, name)
	if err != nil {
		return nil, err
	}
	body, err := fetchBytes(ctx, p, raw, int(file.Size), binaryTimeout)
	if err != nil {
		return nil, err
	}
	if int64(len(body)) != file.Size || FileDigest(body) != file.SHA256 {
		return nil, fmt.Errorf("empreinte du binaire refusée")
	}
	return body, nil
}

// binaryURL places the platform file next to the manifest.
func binaryURL(p Policy, name string) (string, error) {
	manifest, err := p.ManifestURL()
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(manifest, "manifest.json") + name, nil
}

// fetchBytes downloads one bounded object and follows redirects only when
// the next address still satisfies the policy.
func fetchBytes(ctx context.Context, p Policy, raw string, max int, timeout time.Duration) ([]byte, error) {
	if max <= 0 {
		return nil, fmt.Errorf("taille refusée")
	}
	if err := checkFetchURL(p, raw); err != nil {
		return nil, err
	}
	client := &http.Client{
		Timeout: timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 4 {
				return fmt.Errorf("trop de redirections")
			}
			return checkRedirectURL(p, req.URL.String())
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("téléchargement refusé")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(max)+1))
	if err != nil {
		return nil, err
	}
	if len(body) > max {
		return nil, fmt.Errorf("fichier trop grand")
	}
	return body, nil
}

// checkFetchURL applies scheme, custom LAN, and literal-address rules.
func checkFetchURL(p Policy, raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("adresse de mise à jour refusée")
	}
	check := p
	check.URL = raw
	if err := ValidateURL(check); err != nil {
		return err
	}
	if p.Source == SourceCustom {
		return HostLAN(u.Hostname())
	}
	return nil
}

// checkRedirectURL accepts the next download address.
// GitHub answers a release download with a signed query, and that address
// is longer than the administrator URL. The scheme and host rules stay.
func checkRedirectURL(p Policy, raw string) error {
	if strings.TrimSpace(raw) == "" || utf8.RuneCountInString(raw) > maxRedirectURLRunes {
		return fmt.Errorf("adresse de mise à jour refusée")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" {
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
	if p.Source == SourceCustom {
		return HostLAN(host)
	}
	if p.Source == SourceForge && !strings.Contains(host, ".") && net.ParseIP(host) == nil {
		return fmt.Errorf("adresse de mise à jour refusée")
	}
	if p.Source == SourceForge {
		return forgeRedirectHost(host)
	}
	return nil
}

// forgeRedirectHost refuses a forge redirect onto a local or private address.
// A literal IP is checked without DNS. A name is resolved, and every answer
// must be a public unicast address.
func forgeRedirectHost(host string) error {
	if ip := net.ParseIP(host); ip != nil {
		if forgePrivateIP(ip) {
			return fmt.Errorf("adresse de mise à jour refusée")
		}
		return nil
	}
	ips, err := net.LookupIP(host)
	if err != nil || len(ips) == 0 {
		return fmt.Errorf("adresse de mise à jour refusée")
	}
	for _, ip := range ips {
		if forgePrivateIP(ip) {
			return fmt.Errorf("adresse de mise à jour refusée")
		}
	}
	return nil
}

// forgePrivateIP reports loopback, private, link-local, and unspecified addresses.
func forgePrivateIP(ip net.IP) bool {
	return ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified()
}
