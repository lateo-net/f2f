//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const adminHelp = `Commandes admin :
  ls                 Lister les communautés persistées
  ps                 Lister les communautés actives et leurs membres
  rm <id>            Supprimer une communauté (--yes requis)
  stop               Arrêter gracieusement le serveur
  reload             Redémarrer gracieusement le serveur avec sa configuration
  update check       Comparer ce binaire au manifeste signé
  update apply       Télécharger et remplacer ce binaire, sans redémarrer
  update rollback    Revenir au binaire .prev
  config sync        Ajouter les paramètres manquants au fichier JSON
  config show        Afficher les valeurs actives de la configuration
  config safety      Indiquer la sûreté de la configuration
  metrics            Afficher les métriques de la dernière heure, 24 h, semaine et mois
  help               Afficher cette aide

Options globales : -config <fichier>, -debug. Place-les avant la sous-commande.
`

// runAdminCommand dispatches one admin subcommand. The boolean result tells
// main not to continue into normal server startup.
func runAdminCommand(args []string, configPath string) (bool, error) {
	if len(args) == 0 {
		return false, nil
	}
	command := args[0]
	if command == "help" {
		if len(args) != 1 {
			return true, errors.New("help takes no arguments")
		}
		fmt.Print(adminHelp)
		return true, nil
	}
	if command == "update" {
		return true, runServerUpdate(args[1:], configPath)
	}
	if command == "config" {
		return true, runConfigCommand(args[1:], configPath)
	}
	if command == "metrics" {
		return true, runMetricsCommand(args[1:], configPath)
	}
	if command != "ls" && command != "ps" && command != "rm" && command != "stop" && command != "reload" {
		return true, fmt.Errorf("unknown admin command %q", command)
	}

	cfg := loadAdminConfig(configPath)
	controlPath := configPath
	if strings.TrimSpace(controlPath) == "" {
		controlPath = cfg.DB
	}
	controlPath, err := filepath.Abs(controlPath)
	if err != nil {
		return true, err
	}
	switch command {
	case "ls":
		if len(args) != 1 {
			return true, errors.New("ls takes no arguments")
		}
		buf, err := adminList(controlPath)
		if err != nil {
			return true, err
		}
		return true, printAdminJSON(buf)
	case "ps":
		if len(args) != 1 {
			return true, errors.New("ps takes no arguments")
		}
		buf, err := callAdmin(controlPath, adminRequest{Command: "ps"})
		if err != nil {
			return true, err
		}
		return true, printAdminJSON(buf)
	case "rm":
		id, yes, force, err := parseRmArgs(args[1:])
		if err != nil {
			return true, err
		}
		buf, err := callAdmin(controlPath, adminRequest{Command: "rm", ID: id, Yes: yes, Force: force})
		if err != nil {
			return true, err
		}
		return true, printAdminJSON(buf)
	case "stop":
		if len(args) != 1 {
			return true, errors.New("stop takes no arguments")
		}
		if _, err := callAdmin(controlPath, adminRequest{Command: "stop"}); err != nil {
			return true, err
		}
		if err := waitForAdminFileRemoval(adminInfoPath(controlPath), 15*time.Second); err != nil {
			return true, err
		}
		fmt.Println("server stopped")
		return true, nil
	case "reload":
		if len(args) != 1 {
			return true, errors.New("reload takes no arguments")
		}
		marker := reloadMarkerPath(controlPath)
		if err := createReloadMarker(controlPath); err != nil {
			return true, err
		}
		keepMarker := false
		defer func() {
			if !keepMarker {
				_ = os.Remove(marker)
			}
		}()
		if _, err := callAdmin(controlPath, adminRequest{Command: "reload"}); err != nil {
			return true, err
		}
		// Once shutdown has been requested, keep the marker if waiting fails
		// so a second reload cannot start during the transition.
		keepMarker = true
		if err := waitForAdminFileRemoval(adminInfoPath(controlPath), 15*time.Second); err != nil {
			return true, err
		}
		serverArgs, err := serverArgsWithoutReload(os.Args[1:])
		if err != nil {
			// The old server is stopped, so the marker can be cleared.
			keepMarker = false
			return true, err
		}
		err = execServer(serverArgs)
		if err == nil {
			// Linux exec never returns on success. The new server removes the
			// marker during startup.
			keepMarker = true
		}
		return true, err
	}
	return false, nil
}

// loadAdminConfig resolves only the settings needed to locate the admin
// endpoint or open a read-only database fallback.
func loadAdminConfig(configPath string) Config {
	cfg := loadConfig(configPath)
	if value := os.Getenv("F2F_DB"); value != "" {
		cfg.DB = value
	}
	expandConfigPaths(&cfg)
	return cfg
}

// readAdminInfo reads and validates the loopback control endpoint description.
func readAdminInfo(controlPath string) (adminInfo, error) {
	b, err := os.ReadFile(adminInfoPath(controlPath))
	if err != nil {
		return adminInfo{}, err
	}
	var info adminInfo
	if err := json.Unmarshal(b, &info); err != nil || info.Token == "" {
		return adminInfo{}, errors.New("invalid admin info file")
	}
	host, _, err := net.SplitHostPort(info.Address)
	if err != nil {
		return adminInfo{}, errors.New("invalid admin address")
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return adminInfo{}, errors.New("admin endpoint is not loopback")
	}
	return info, nil
}

// callAdmin sends one authenticated request to the local admin endpoint.
func callAdmin(controlPath string, req adminRequest) ([]byte, error) {
	info, err := readAdminInfo(controlPath)
	if err != nil {
		return nil, fmt.Errorf("admin endpoint unavailable: %w", err)
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequest(http.MethodPost, "http://"+info.Address+"/admin", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("X-F2F-Admin-Token", info.Token)
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	buf, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		message := strings.TrimSpace(string(buf))
		if message == "" {
			message = resp.Status
		}
		return nil, fmt.Errorf("admin request failed: %s", message)
	}
	return buf, nil
}

// adminList asks the running server for a consistent community listing.
func adminList(controlPath string) ([]byte, error) {
	return callAdmin(controlPath, adminRequest{Command: "ls"})
}

// parseRmArgs parses the community ID and the two explicit safety flags.
func parseRmArgs(args []string) (id string, yes, force bool, err error) {
	for _, arg := range args {
		switch arg {
		case "--yes":
			yes = true
		case "--force":
			force = true
		default:
			if strings.HasPrefix(arg, "-") {
				return "", false, false, fmt.Errorf("unknown rm option %q", arg)
			}
			if id != "" {
				return "", false, false, errors.New("rm accepts one community id")
			}
			id = arg
		}
	}
	if id == "" {
		return "", false, false, errors.New("rm requires a community id")
	}
	if !yes {
		return "", false, false, errors.New("rm requires --yes")
	}
	return id, yes, force, nil
}

// printAdminJSON pretty-prints one admin response without logging secrets.
func printAdminJSON(buf []byte) error {
	var value any
	if err := json.Unmarshal(buf, &value); err != nil {
		return err
	}
	out, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(out))
	return nil
}

// waitForAdminFileRemoval waits until the old server has closed its stores and
// removed the control file, so a reload can safely start the replacement.
func waitForAdminFileRemoval(path string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		_, err := os.Stat(path)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if time.Now().After(deadline) {
			return errors.New("timed out waiting for server shutdown")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// serverArgsWithoutReload removes the reload subcommand while preserving the
// original global flags for the replacement server process.
func serverArgsWithoutReload(raw []string) ([]string, error) {
	if len(raw) == 0 || raw[len(raw)-1] != "reload" {
		return nil, errors.New("global flags must precede reload")
	}
	for _, arg := range raw[:len(raw)-1] {
		if arg == "reload" {
			return nil, errors.New("reload must appear only once")
		}
	}
	out := append([]string{}, raw[:len(raw)-1]...)
	return out, nil
}
