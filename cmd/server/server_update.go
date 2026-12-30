//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"f2f/internal/update"
	"f2f/internal/version"
)

const (
	serverCheckTimeout = 32 * time.Second
	serverApplyTimeout = 160 * time.Second
)

var (
	serverUpdateExecutable = currentServerExecutable
	fetchUpdateManifest    = update.FetchManifest
	fetchUpdateServer      = update.FetchServer
	serverUpdateRunning    = serverProcessRunning
	syncInstalledConfig    = runInstalledConfigSync
)

// runServerUpdate dispatches check, apply, or rollback.
// These commands load the local config and do not need the admin socket.
func runServerUpdate(args []string, configPath string) error {
	if len(args) != 1 {
		return errors.New("usage : update check|apply|rollback")
	}
	cfg := loadAdminConfig(configPath)
	policy := prepareServerUpdates(&cfg)
	controlPath, err := serverControlPath(configPath, cfg)
	if err != nil {
		return err
	}
	switch args[0] {
	case "check":
		return checkServerUpdate(policy, controlPath)
	case "apply":
		return applyServerUpdate(policy, controlPath, configPath)
	case "rollback":
		return rollbackServerUpdate(controlPath)
	default:
		return errors.New("usage : update check|apply|rollback")
	}
}

// serverControlPath is the same path the running server uses for its admin file.
func serverControlPath(configPath string, cfg Config) (string, error) {
	controlPath := configPath
	if strings.TrimSpace(controlPath) == "" {
		controlPath = cfg.DB
	}
	return filepath.Abs(controlPath)
}

// checkServerUpdate reads the signed manifest and compares its commit.
func checkServerUpdate(policy update.Policy, controlPath string) error {
	if _, err := update.ServerFile(runtime.GOOS, runtime.GOARCH); err != nil {
		return err
	}
	if !policy.Enabled {
		return errors.New("mises à jour du serveur désactivées")
	}
	if !policy.Active() {
		return errors.New("adresse de mise à jour absente")
	}
	ctx, cancel := context.WithTimeout(context.Background(), serverCheckTimeout)
	defer cancel()
	manifest, err := fetchUpdateManifest(ctx, policy)
	if err != nil {
		return err
	}
	if err := acceptServerManifestSeq(controlPath, policy.Channel, manifest.Seq); err != nil {
		return err
	}
	if err := saveServerManifestSeq(controlPath, policy.Channel, manifest.Seq); err != nil {
		return err
	}
	if serverCommitCurrent(manifest.Commit) {
		fmt.Printf("déjà à jour\n%s %s\n", manifest.Commit, manifest.Date)
		return nil
	}
	fmt.Printf("mise à jour disponible\n%s %s\n", manifest.Commit, manifest.Date)
	return nil
}

// applyServerUpdate downloads the signed server, keeps .prev, and leaves restart to the administrator.
func applyServerUpdate(policy update.Policy, controlPath, configPath string) error {
	if _, err := update.ServerFile(runtime.GOOS, runtime.GOARCH); err != nil {
		return err
	}
	if serverUpdateRunning(controlPath) {
		return errors.New("arrête le serveur avant de remplacer le binaire")
	}
	if !policy.Enabled {
		return errors.New("mises à jour du serveur désactivées")
	}
	if !policy.Active() {
		return errors.New("adresse de mise à jour absente")
	}
	exe, err := serverUpdateExecutable()
	if err != nil {
		return err
	}
	if ephemeralServerDir(filepath.Dir(exe)) {
		return errors.New("binaire temporaire, installation refusée")
	}
	ctx, cancel := context.WithTimeout(context.Background(), serverApplyTimeout)
	defer cancel()
	manifest, err := fetchUpdateManifest(ctx, policy)
	if err != nil {
		return err
	}
	if err := acceptServerManifestSeq(controlPath, policy.Channel, manifest.Seq); err != nil {
		return err
	}
	if serverCommitCurrent(manifest.Commit) {
		fmt.Printf("déjà à jour\n%s %s\n", manifest.Commit, manifest.Date)
		return nil
	}
	body, err := fetchUpdateServer(ctx, policy, manifest, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return err
	}
	if err := replaceServerBinary(exe, body); err != nil {
		return err
	}
	if err := saveServerManifestSeq(controlPath, policy.Channel, manifest.Seq); err != nil {
		fmt.Printf("séquence de mise à jour non enregistrée : %v\n", err)
	}
	fmt.Println("binaire mis à jour. Sauvegarde la base, puis redémarre le serveur.")
	if err := syncInstalledConfig(exe, configPath); err != nil {
		fmt.Printf("configuration non synchronisée : %v\n", err)
	}
	return nil
}

// runInstalledConfigSync asks the newly installed binary to complete the JSON file.
func runInstalledConfigSync(exe, configPath string) error {
	if strings.TrimSpace(configPath) == "" {
		return nil
	}
	cmd := exec.Command(exe, "-config", configPath, "config", "sync")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// rollbackServerUpdate restores the previous binary kept beside the current one.
func rollbackServerUpdate(controlPath string) error {
	if serverUpdateRunning(controlPath) {
		return errors.New("arrête le serveur avant de revenir au binaire précédent")
	}
	exe, err := serverUpdateExecutable()
	if err != nil {
		return err
	}
	if ephemeralServerDir(filepath.Dir(exe)) {
		return errors.New("binaire temporaire, retour arrière refusé")
	}
	if err := restoreServerBinary(exe); err != nil {
		return err
	}
	fmt.Println("binaire précédent restauré. Restaure la sauvegarde de la base si le schéma a changé, puis redémarre le serveur.")
	return nil
}

// serverSeqPath is the last accepted manifest sequence, beside the control file.
func serverSeqPath(controlPath string) string {
	return controlPath + ".update-seq"
}

// acceptServerManifestSeq refuses a signed manifest older than the last accepted one.
func acceptServerManifestSeq(controlPath, channel string, seq int64) error {
	if seq <= 0 {
		return errors.New("séquence du manifeste refusée")
	}
	if seq < loadServerManifestSeq(controlPath, channel) {
		return errors.New("manifeste trop ancien")
	}
	return nil
}

// loadServerManifestSeq returns the last accepted sequence for channel, or 0.
func loadServerManifestSeq(controlPath, channel string) int64 {
	b, err := os.ReadFile(serverSeqPath(controlPath))
	if err != nil {
		return 0
	}
	var stored map[string]int64
	if json.Unmarshal(b, &stored) != nil {
		return 0
	}
	return stored[channel]
}

// saveServerManifestSeq records the accepted sequence for channel.
func saveServerManifestSeq(controlPath, channel string, seq int64) error {
	stored := map[string]int64{}
	if b, err := os.ReadFile(serverSeqPath(controlPath)); err == nil {
		_ = json.Unmarshal(b, &stored)
	}
	if stored == nil {
		stored = map[string]int64{}
	}
	if seq > stored[channel] {
		stored[channel] = seq
	}
	b, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	return os.WriteFile(serverSeqPath(controlPath), b, 0600)
}

// serverCommitCurrent reports whether this process already carries the published commit.
// The version string is a log hint, not a proof of the binary.
func serverCommitCurrent(commit string) bool {
	local := version.Current()
	fields := strings.Fields(local)
	if len(fields) == 0 || fields[0] == "unknown" || commit == "" {
		return false
	}
	return strings.HasPrefix(local, commit) || strings.HasPrefix(commit, fields[0])
}

// currentServerExecutable returns the resolved path of this process.
func currentServerExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return exe, nil
}

// ephemeralServerDir reports a directory that will not exist on the next process start.
func ephemeralServerDir(dir string) bool {
	s := filepath.ToSlash(dir)
	return strings.Contains(s, "/go-build") || strings.Contains(s, "/go-cache/")
}

// serverProcessRunning reports whether the local admin endpoint still answers.
func serverProcessRunning(controlPath string) bool {
	if _, err := os.Stat(adminInfoPath(controlPath)); err != nil {
		return false
	}
	_, err := callAdmin(controlPath, adminRequest{Command: "ps"})
	return err == nil
}

// replaceServerBinary writes the verified body, keeps the current file as .prev, and installs the new one.
func replaceServerBinary(exe string, body []byte) error {
	mode := os.FileMode(0755)
	if info, err := os.Stat(exe); err == nil {
		mode = info.Mode().Perm()
		if mode&0111 == 0 {
			mode |= 0700
		}
	}
	next := exe + ".next"
	if err := os.WriteFile(next, body, mode); err != nil {
		return err
	}
	prev := exe + ".prev"
	_ = os.Remove(prev)
	if err := os.Rename(exe, prev); err != nil {
		_ = os.Remove(next)
		return err
	}
	if err := os.Rename(next, exe); err != nil {
		_ = os.Rename(prev, exe)
		return err
	}
	return nil
}

// restoreServerBinary swaps the current executable with the kept .prev file.
func restoreServerBinary(exe string) error {
	prev := exe + ".prev"
	if _, err := os.Stat(prev); err != nil {
		return errors.New("binaire précédent absent")
	}
	held := exe + ".rollback"
	_ = os.Remove(held)
	if err := os.Rename(exe, held); err != nil {
		return err
	}
	if err := os.Rename(prev, exe); err != nil {
		_ = os.Rename(held, exe)
		return err
	}
	if err := os.Rename(held, prev); err != nil {
		return err
	}
	return nil
}
