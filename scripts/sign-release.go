// sign-release writes a signed update manifest from the local builds.
//
//	go run scripts/sign-release.go -channel stable -dir builds
//
// The private key stays off the repository. The default path is
// ~/.config/f2f/release-ed25519.key, or F2F_RELEASE_KEY.
package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// main writes the signed manifest and the flat client and Linux server binaries.
func main() {
	channel := flag.String("channel", "stable", "stable or unstable")
	dir := flag.String("dir", "builds", "directory produced by scripts/build.sh")
	out := flag.String("out", "", "output directory; default is dir/release-<channel>")
	flag.Parse()
	if *channel != "stable" && *channel != "unstable" {
		fmt.Fprintln(os.Stderr, "channel must be stable or unstable")
		os.Exit(1)
	}
	if *out == "" {
		*out = filepath.Join(*dir, "release-"+*channel)
	}
	if err := os.MkdirAll(*out, 0755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	commit, date := gitStamp()
	files := map[string]fileDigest{}
	for _, item := range append(clientBins(), serverBins()...) {
		src := filepath.Join(*dir, item.platform, item.local)
		body, err := os.ReadFile(src)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		sum := sha256.Sum256(body)
		files[item.published] = fileDigest{SHA256: hex.EncodeToString(sum[:]), Size: int64(len(body))}
		if err := os.WriteFile(filepath.Join(*out, item.published), body, 0755); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	manifest, err := json.Marshal(map[string]any{
		"channel": *channel,
		"commit":  commit,
		"date":    date,
		"seq":     time.Now().Unix(),
		"files":   files,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	manifest = append(manifest, '\n')
	if err := os.WriteFile(filepath.Join(*out, "manifest.json"), manifest, 0644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	sig, err := signManifest(manifest)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.WriteFile(filepath.Join(*out, "manifest.json.sig"), sig, 0644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(*out)
}

type fileDigest struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type clientBin struct {
	platform  string
	local     string
	published string
}

// clientBins lists the client files copied under the flat release names.
func clientBins() []clientBin {
	return []clientBin{
		{"linux-amd64", "f2f-client", "f2f-client-linux-amd64"},
		{"linux-arm64", "f2f-client", "f2f-client-linux-arm64"},
		{"windows-amd64", "f2f-client.exe", "f2f-client-windows-amd64.exe"},
		{"freebsd-amd64", "f2f-client", "f2f-client-freebsd-amd64"},
		{"freebsd-arm64", "f2f-client", "f2f-client-freebsd-arm64"},
		{"darwin-amd64", "f2f-client", "f2f-client-darwin-amd64"},
		{"darwin-arm64", "f2f-client", "f2f-client-darwin-arm64"},
	}
}

// serverBins lists the Linux server files copied under the flat release names.
// Only Linux servers are published. The server is supported on Linux.
func serverBins() []clientBin {
	return []clientBin{
		{"linux-amd64", "f2f-server", "f2f-server-linux-amd64"},
		{"linux-arm64", "f2f-server", "f2f-server-linux-arm64"},
	}
}

// gitStamp returns the short commit and the commit date used by the version string.
func gitStamp() (string, string) {
	commit := strings.TrimSpace(runGit("rev-parse", "--short=8", "HEAD"))
	date := strings.TrimSpace(runGit("log", "-1", "--format=%cs"))
	if commit == "" {
		commit = "unknown"
	}
	if date == "" {
		date = time.Now().UTC().Format("2006-01-02")
	}
	return commit, date
}

// runGit reads one git value from the repository.
func runGit(args ...string) string {
	cmd := exec.Command("git", args...)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return string(out)
}

// signManifest signs the exact manifest bytes with the off-repo Ed25519 key.
func signManifest(body []byte) ([]byte, error) {
	path := os.Getenv("F2F_RELEASE_KEY")
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		path = filepath.Join(home, ".config", "f2f", "release-ed25519.key")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	key, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(key) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("clé de release illisible")
	}
	return ed25519.Sign(ed25519.PrivateKey(key), body), nil
}
