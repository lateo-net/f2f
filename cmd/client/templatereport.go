package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/templates"
)

// templateReportLine is one theme report shown to the moderator.
// Uploader is the peer who signed the upload. A free-text author label is not kept.
type templateReportLine struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Peer     string `json:"peer"`
	Uploader string `json:"uploader,omitempty"`
	At       int64  `json:"at"`
}

// clipReportedIDs keeps valid uploaded theme ids from the public list.
// light and dark are not reports. The cap matches the server list.
func clipReportedIDs(ids []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, id := range ids {
		if !templates.ValidTemplateID(id) || seen[id] || len(out) >= 256 {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// clipTemplateReports keeps moderator lines that name a real theme and a peer.
// A stylesheet is never accepted. Times outside a sane unix range are dropped.
func clipTemplateReports(rows []templateReportLine) []templateReportLine {
	out := []templateReportLine{}
	for _, row := range rows {
		if !templates.ValidTemplateID(row.ID) || len(row.Peer) < 8 || len(row.Peer) > 128 || row.At <= 0 || row.At > 4_000_000_000 {
			continue
		}
		name := templates.CapitalizeName(row.Name)
		if name == "" {
			name = row.ID
		}
		if len([]rune(name)) > 200 {
			name = string([]rune(name)[:200])
		}
		out = append(out, templateReportLine{
			ID: row.ID, Name: name, Peer: row.Peer, Uploader: clipTemplateUploader(row.Uploader), At: row.At,
		})
		if len(out) >= 50 {
			break
		}
	}
	return out
}

// clipTemplateUploader keeps the peer who signed the upload.
// A nickname, a control character, or any other label is dropped.
// The page then says the user is unknown.
func clipTemplateUploader(s string) string {
	s = strings.TrimSpace(s)
	if templateUploaderID(s) {
		return s
	}
	return ""
}

// templateUploaderID reports whether s is a hex peer id.
func templateUploaderID(id string) bool {
	if len(id) < 8 || len(id) > 128 {
		return false
	}
	for _, r := range id {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'f', r >= 'A' && r <= 'F':
		default:
			return false
		}
	}
	return true
}

// signTemplate signs one global theme payload with this client's identity.
func (c *Client) signTemplate(payload string) (peer, pub, sig string, ts int64) {
	ts = time.Now().Unix()
	raw := c.identity.Sign(protocol.TemplateScope, c.identity.ID, ts, []byte(payload))
	return c.identity.ID,
		base64.StdEncoding.EncodeToString(c.identity.PublicKey),
		base64.StdEncoding.EncodeToString(raw),
		ts
}

// postTemplateAction sends one signed theme request and returns the status and body.
// The body is capped. A transport error is returned with status 0.
func (c *Client) postTemplateAction(server, path, payload string, id string) (int, []byte, error) {
	peer, pub, sig, ts := c.signTemplate(payload)
	body, err := json.Marshal(map[string]any{
		"id":         id,
		"peer_id":    peer,
		"timestamp":  ts,
		"signature":  sig,
		"public_key": pub,
	})
	if err != nil {
		return 0, nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	buf, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, buf, nil
}

// fetchTemplateReports asks the server for theme reports when this peer is a moderator.
// A refusal or an old server yields an empty list. The text of a theme is not requested.
func (c *Client) fetchTemplateReports(server string, moderator bool) []templateReportLine {
	if server == "" || !moderator {
		return []templateReportLine{}
	}
	code, buf, err := c.postTemplateAction(server, "/v1/templates/reports", protocol.TemplateReportsPayload(), "")
	if err != nil || code != http.StatusOK {
		if err != nil {
			log.Printf("template reports: %v", err)
		}
		return []templateReportLine{}
	}
	var body struct {
		Reports []templateReportLine `json:"reports"`
	}
	if json.Unmarshal(buf, &body) != nil {
		return []templateReportLine{}
	}
	return clipTemplateReports(body.Reports)
}

// handleTemplateReport forwards a theme report to the server.
// light and dark are refused here as well as on the server.
func (c *Client) handleTemplateReport(w http.ResponseWriter, r *http.Request) {
	c.forwardTemplateAction(w, r, "report")
}

// handleTemplateIgnore asks the server to drop the reports of one theme.
// The theme stays. A later report can list it again.
func (c *Client) handleTemplateIgnore(w http.ResponseWriter, r *http.Request) {
	c.forwardTemplateAction(w, r, "ignore")
}

// handleTemplateRemove asks the server to delete a reported theme.
// When the deleted theme is the one in use, the selection returns to light.
func (c *Client) handleTemplateRemove(w http.ResponseWriter, r *http.Request) {
	c.forwardTemplateAction(w, r, "remove")
}

// forwardTemplateAction posts a report, an ignore, or a removal.
// action is report, ignore, or remove. The caller is the local page.
// The server still checks the signature and the role.
func (c *Client) forwardTemplateAction(w http.ResponseWriter, r *http.Request, action string) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req); err != nil || !templates.ValidTemplateID(req.ID) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	c.mu.RLock()
	server := c.config.ServerURL
	mod := c.moderator
	c.mu.RUnlock()
	server = trimServer(server)
	if server == "" {
		http.Error(w, "no server", http.StatusBadGateway)
		return
	}
	path := "/v1/templates/report"
	payload := protocol.TemplateReportPayload(req.ID)
	switch action {
	case "ignore":
		if !mod {
			http.Error(w, "not moderator", http.StatusForbidden)
			return
		}
		path = "/v1/templates/ignore"
		payload = protocol.TemplateIgnorePayload(req.ID)
	case "remove":
		if !mod {
			http.Error(w, "not moderator", http.StatusForbidden)
			return
		}
		path = "/v1/templates/remove"
		payload = protocol.TemplateRemovePayload(req.ID)
	}
	code, buf, err := c.postTemplateAction(server, path, payload, req.ID)
	if err != nil {
		log.Printf("template action: %v", err)
		http.Error(w, "server unavailable", http.StatusBadGateway)
		return
	}
	if code != http.StatusOK {
		msg := string(bytes.TrimSpace(buf))
		if msg == "" {
			msg = http.StatusText(code)
		}
		http.Error(w, msg, code)
		return
	}
	if action == "remove" {
		c.mu.Lock()
		changed := c.config.TemplateID == req.ID
		if changed {
			c.config.TemplateID = "light"
		}
		c.mu.Unlock()
		if changed {
			if err := c.saveConfig(); err != nil {
				log.Printf("template selection: %v", err)
			}
		}
		dropCachedTemplate(req.ID)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(buf)
}

// handleTemplatePreview returns the small swatch of one uploaded theme.
// The server stores that swatch at the picture's own proportions. This route
// only forwards it. An older server, which has no such route, falls back to
// reading the colors here. The stylesheet is not copied into the page.
func (c *Client) handleTemplatePreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	id := r.URL.Query().Get("id")
	if !templates.ValidTemplateID(id) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	c.mu.RLock()
	server := c.config.ServerURL
	c.mu.RUnlock()
	p, ok := c.fetchTemplatePreview(trimServer(server), id)
	if !ok {
		color, ink, image := templates.Swatch(c.templateCSS(trimServer(server), id))
		p = templates.Preview{Color: color, Ink: ink, Image: image}
	}
	p = templates.CleanPreview(p)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(p)
}

// fetchTemplatePreview asks the server for one stored swatch.
// ok is false when the server cannot be asked or does not answer 200, so the
// caller can fall back. The body is capped. The stylesheet is not requested.
func (c *Client) fetchTemplatePreview(server, id string) (templates.Preview, bool) {
	if server == "" || id == "" {
		return templates.Preview{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server+"/v1/template/preview?id="+url.QueryEscape(id), nil)
	if err != nil {
		return templates.Preview{}, false
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return templates.Preview{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return templates.Preview{}, false
	}
	var p templates.Preview
	if json.NewDecoder(io.LimitReader(resp.Body, 96<<10)).Decode(&p) != nil {
		return templates.Preview{}, false
	}
	return p, true
}

// trimServer drops a trailing slash so a path can be joined.
func trimServer(server string) string {
	for len(server) > 1 && server[len(server)-1] == '/' {
		server = server[:len(server)-1]
	}
	return server
}
