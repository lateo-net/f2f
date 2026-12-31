package main

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"f2f/internal/client"
	"f2f/internal/index"
	"f2f/internal/protocol"
)

// generateCommunitySecret returns a random secret that satisfies validateSecret.
// 32 bytes of hex are 64 characters and include letters.
func generateCommunitySecret() (string, error) {
	for range 8 {
		var raw [32]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return "", err
		}
		secret := hex.EncodeToString(raw[:])
		if err := validateSecret(secret); err == nil {
			return secret, nil
		}
	}
	return "", fmt.Errorf("could not generate a community secret")
}

// storeCommunitySecrets replaces the current and previous secrets of one
// joined community and bumps the configuration generation so in-flight
// requests signed with the old secret are discarded.
func (c *Client) storeCommunitySecrets(cid, secret, previous string, generation int) error {
	c.mu.Lock()
	found := false
	for i := range c.config.Communities {
		if c.config.Communities[i].ID != cid {
			continue
		}
		c.config.Communities[i].Secret = secret
		c.config.Communities[i].PreviousSecret = previous
		c.config.Communities[i].SecretGeneration = generation
		found = true
		break
	}
	if !found {
		c.mu.Unlock()
		return fmt.Errorf("communauté inconnue")
	}
	c.configGeneration++
	if c.peerListOK == nil {
		c.peerListOK = make(map[string]bool)
	}
	c.peerListOK[cid] = false
	c.mu.Unlock()
	return c.saveConfig()
}

// maybeUpgradeCommunitySecret fetches the rekey blob when presence reports a
// newer generation, then stores the new secret and keeps the previous one.
func (c *Client) maybeUpgradeCommunitySecret(comm CommunityConfig, server string, reply client.PresenceReply) CommunityConfig {
	if !reply.SecretGenSet || reply.SecretGen <= comm.SecretGeneration {
		return comm
	}
	previous := comm.Secret
	if comm.PreviousSecret != "" && comm.SecretGeneration+1 < reply.SecretGen {
		previous = comm.PreviousSecret
	}
	plain, err := c.fetchRekeyBlob(server, comm.ID, previous)
	if err != nil {
		// The current secret may already be the one the server expects. A
		// member who joined with a fresh invitation has no previous secret.
		if comm.PreviousSecret != "" {
			plain, err = c.fetchRekeyBlob(server, comm.ID, comm.Secret)
		}
		if err != nil {
			log.Printf("community %s rekey unavailable", shortID(comm.ID))
			return comm
		}
		previous = comm.PreviousSecret
		if previous == "" {
			previous = comm.Secret
		}
	}
	if plain.Generation != reply.SecretGen {
		return comm
	}
	if err := validateSecret(plain.Secret); err != nil {
		return comm
	}
	if err := c.storeCommunitySecrets(comm.ID, plain.Secret, previous, plain.Generation); err != nil {
		log.Printf("community %s rekey store: %v", shortID(comm.ID), err)
		return comm
	}
	log.Printf("community %s secret updated automatically from_generation=%d to_generation=%d", shortID(comm.ID), comm.SecretGeneration, plain.Generation)
	comm.PreviousSecret = previous
	comm.Secret = plain.Secret
	comm.SecretGeneration = plain.Generation
	c.pushIndexes()
	return comm
}

// maybeRotateCommunitySecret rotates the secret when this client is the
// moderator and the server says the 32-day minimum has elapsed.
func (c *Client) maybeRotateCommunitySecret(comm CommunityConfig, server string, reply client.PresenceReply) {
	if !reply.SecretDueSet || !reply.SecretDue {
		return
	}
	c.mu.RLock()
	creator := c.creatorOf[comm.ID]
	c.mu.RUnlock()
	if !creator {
		return
	}
	if err := c.rotateCommunitySecret(comm, server); err != nil {
		log.Printf("community %s secret rotation: %v", shortID(comm.ID), err)
	}
}

// rotateCommunitySecret publishes a new community key, stores the rekey blob,
// then rewrites the wall and community items so a new member can read history.
func (c *Client) rotateCommunitySecret(comm CommunityConfig, server string) error {
	next, err := generateCommunitySecret()
	if err != nil {
		return err
	}
	communityKey, err := protocol.DeriveCommunityKey(comm.ID, next)
	if err != nil {
		return err
	}
	blob, err := encryptRekeyBlob(comm.Secret, next, comm.SecretGeneration+1)
	if err != nil {
		return err
	}
	canonicalKey := base64.StdEncoding.EncodeToString(communityKey.PublicKey)
	rekeyB64 := base64.StdEncoding.EncodeToString(blob)
	payload := "rotate|" + canonicalKey + "|" + strconv.Itoa(comm.SecretGeneration) + "|" + rekeyB64
	st, err := client.SignStampWithCommunity(comm.ID, payload, c.identity, comm.Secret)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]any{
		"community_id":         comm.ID,
		"community_public_key": canonicalKey,
		"community_signature":  st.CommunitySignature,
		"rekey_blob":           rekeyB64,
		"generation":           comm.SecretGeneration,
		"peer_id":              c.identity.ID,
		"timestamp":            st.Timestamp,
		"signature":            st.Signature,
		"public_key":           st.PublicKey,
	})
	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(server, "/")+"/v1/community/rotate", strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("rotate rejected: %s", strings.TrimSpace(string(msg)))
	}
	if err := c.storeCommunitySecrets(comm.ID, next, comm.Secret, comm.SecretGeneration+1); err != nil {
		return err
	}
	updated := comm
	updated.PreviousSecret = comm.Secret
	updated.Secret = next
	updated.SecretGeneration = comm.SecretGeneration + 1
	if err := c.rekeyCommunityWall(updated, server); err != nil {
		return err
	}
	if err := c.rekeyCommunityItems(updated, server); err != nil {
		return err
	}
	c.pushIndexes()
	log.Printf("community %s secret rotated", shortID(comm.ID))
	return nil
}

// fetchRekeyBlob downloads and opens the opaque rekey blob with secret.
func (c *Client) fetchRekeyBlob(server, cid, secret string) (rekeyPlain, error) {
	raw, err := c.signedCommunityGET(server, cid, secret, "/v1/community/rekey", "rekey", 8192)
	if err != nil {
		return rekeyPlain{}, err
	}
	var out struct {
		Generation int    `json:"generation"`
		RekeyBlob  string `json:"rekey_blob"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return rekeyPlain{}, err
	}
	blob, err := base64.StdEncoding.DecodeString(out.RekeyBlob)
	if err != nil || len(blob) == 0 {
		return rekeyPlain{}, fmt.Errorf("empty rekey blob")
	}
	plain, err := decryptRekeyBlob(secret, blob)
	if err != nil {
		return rekeyPlain{}, err
	}
	if plain.Generation != out.Generation {
		return rekeyPlain{}, fmt.Errorf("rekey generation mismatch")
	}
	return plain, nil
}

// rekeyCommunityWall decrypts every chain row with the previous secret and
// stores the bodies encrypted with the current secret.
func (c *Client) rekeyCommunityWall(comm CommunityConfig, server string) error {
	if comm.PreviousSecret == "" {
		return fmt.Errorf("previous secret missing")
	}
	raw, err := c.signedCommunityGET(server, comm.ID, comm.Secret, "/v1/community/wall-rekey", "wall-rekey-read", 96<<20)
	if err != nil {
		return err
	}
	var page struct {
		Tip     string `json:"tip"`
		Legacy  string `json:"legacy"`
		Records []struct {
			Hash string `json:"hash"`
			Body string `json:"body"`
		} `json:"records"`
	}
	if err := json.Unmarshal(raw, &page); err != nil {
		return err
	}
	legacyOut := ""
	if page.Legacy != "" {
		legacy, err := base64.StdEncoding.DecodeString(page.Legacy)
		if err != nil {
			return err
		}
		if len(legacy) > 0 {
			var msgs []ChatMsg
			if err := index.DecryptWall(comm.PreviousSecret, legacy, &msgs); err != nil {
				if err := index.DecryptWall(comm.Secret, legacy, &msgs); err != nil {
					return err
				}
			}
			rewritten, err := index.EncryptWall(comm.Secret, msgs)
			if err != nil {
				return err
			}
			legacyOut = base64.StdEncoding.EncodeToString(rewritten)
		}
	}
	records := make([]map[string]string, 0, len(page.Records))
	for _, rec := range page.Records {
		body, err := base64.StdEncoding.DecodeString(rec.Body)
		if err != nil || len(body) == 0 {
			return fmt.Errorf("bad wall rekey record")
		}
		var plain json.RawMessage
		if err := index.DecryptWall(comm.PreviousSecret, body, &plain); err != nil {
			if err := index.DecryptWall(comm.Secret, body, &plain); err != nil {
				return err
			}
		}
		rewritten, err := index.EncryptWall(comm.Secret, plain)
		if err != nil {
			return err
		}
		records = append(records, map[string]string{
			"hash": rec.Hash,
			"body": base64.StdEncoding.EncodeToString(rewritten),
		})
	}
	payload := "wall-rekey|" + page.Tip
	st, err := client.SignStampWithCommunity(comm.ID, payload, c.identity, comm.Secret)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]any{
		"community_id":        comm.ID,
		"community_signature": st.CommunitySignature,
		"peer_id":             c.identity.ID,
		"timestamp":           st.Timestamp,
		"signature":           st.Signature,
		"public_key":          st.PublicKey,
		"tip":                 page.Tip,
		"legacy":              legacyOut,
		"records":             records,
	})
	return c.postCommunityNoContent(server, "/v1/community/wall-rekey", body)
}

// rekeyCommunityItems rewrites poll, idea, and response ciphertexts.
func (c *Client) rekeyCommunityItems(comm CommunityConfig, server string) error {
	if comm.PreviousSecret == "" {
		return fmt.Errorf("previous secret missing")
	}
	raw, err := c.signedCommunityGET(server, comm.ID, comm.Secret, "/v1/community/item-rekey", "item-rekey-read", 8<<20)
	if err != nil {
		return err
	}
	var page struct {
		Items []struct {
			Kind string `json:"kind"`
			ID   string `json:"id"`
			Body string `json:"body"`
		} `json:"items"`
		Responses []struct {
			Kind         string `json:"kind"`
			ID           string `json:"id"`
			PeerID       string `json:"peer_id"`
			ResponseKind string `json:"response_kind"`
			Body         string `json:"body"`
		} `json:"responses"`
	}
	if err := json.Unmarshal(raw, &page); err != nil {
		return err
	}
	items := make([]map[string]string, 0, len(page.Items))
	for _, item := range page.Items {
		body, err := rewriteCommunityBlob(comm, item.Body)
		if err != nil {
			return err
		}
		items = append(items, map[string]string{"kind": item.Kind, "id": item.ID, "body": body})
	}
	responses := make([]map[string]string, 0, len(page.Responses))
	for _, rec := range page.Responses {
		body, err := rewriteCommunityBlob(comm, rec.Body)
		if err != nil {
			return err
		}
		responses = append(responses, map[string]string{
			"kind": rec.Kind, "id": rec.ID, "peer_id": rec.PeerID,
			"response_kind": rec.ResponseKind, "body": body,
		})
	}
	st, err := client.SignStampWithCommunity(comm.ID, "item-rekey", c.identity, comm.Secret)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]any{
		"community_id":        comm.ID,
		"community_signature": st.CommunitySignature,
		"peer_id":             c.identity.ID,
		"timestamp":           st.Timestamp,
		"signature":           st.Signature,
		"public_key":          st.PublicKey,
		"items":               items,
		"responses":           responses,
	})
	return c.postCommunityNoContent(server, "/v1/community/item-rekey", body)
}

// rewriteCommunityBlob opens one item ciphertext with either secret and seals
// it again with the current secret.
func rewriteCommunityBlob(comm CommunityConfig, encoded string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw) == 0 {
		return "", fmt.Errorf("bad community item blob")
	}
	var plain json.RawMessage
	if err := decryptWallAny(communitySecrets(comm), raw, &plain); err != nil {
		return "", err
	}
	rewritten, err := index.EncryptWall(comm.Secret, plain)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(rewritten), nil
}

// signedCommunityGET performs one signed community read and returns the body.
func (c *Client) signedCommunityGET(server, cid, secret, path, payload string, limit int64) ([]byte, error) {
	st, err := client.SignStampWithCommunity(cid, payload, c.identity, secret)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(strings.TrimRight(server, "/") + path)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("community_id", cid)
	q.Set("peer_id", c.identity.ID)
	q.Set("timestamp", strconv.FormatInt(st.Timestamp, 10))
	q.Set("signature", st.Signature)
	q.Set("public_key", st.PublicKey)
	q.Set("community_signature", st.CommunitySignature)
	u.RawQuery = q.Encode()
	resp, err := httpClient.Get(u.String())
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("response too large")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s", strings.TrimSpace(string(raw)))
	}
	return raw, nil
}

// postCommunityNoContent posts one JSON body and expects 204.
func (c *Client) postCommunityNoContent(server, path string, body []byte) error {
	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(server, "/")+path, strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("%s", strings.TrimSpace(string(msg)))
	}
	return nil
}

// retryWallRekey rewrites history when this moderator already rotated but a
// previous rekey did not finish. A wall that still opens only with the
// previous secret is rewritten with the current one.
func (c *Client) retryWallRekey(comm CommunityConfig, server string) {
	if comm.PreviousSecret == "" || comm.SecretGeneration < 1 {
		return
	}
	c.mu.RLock()
	creator := c.creatorOf[comm.ID]
	c.mu.RUnlock()
	if !creator {
		return
	}
	raw, err := c.signedCommunityGET(server, comm.ID, comm.Secret, "/v1/community/wall-rekey", "wall-rekey-read", 96<<20)
	if err != nil {
		return
	}
	var page struct {
		Records []struct {
			Body string `json:"body"`
		} `json:"records"`
	}
	if json.Unmarshal(raw, &page) != nil || len(page.Records) == 0 {
		return
	}
	body, err := base64.StdEncoding.DecodeString(page.Records[0].Body)
	if err != nil {
		return
	}
	var plain json.RawMessage
	if index.DecryptWall(comm.Secret, body, &plain) == nil {
		return
	}
	if index.DecryptWall(comm.PreviousSecret, body, &plain) != nil {
		return
	}
	if err := c.rekeyCommunityWall(comm, server); err != nil {
		log.Printf("community %s wall rekey retry: %v", shortID(comm.ID), err)
		return
	}
	if err := c.rekeyCommunityItems(comm, server); err != nil {
		log.Printf("community %s item rekey retry: %v", shortID(comm.ID), err)
	}
}

// secretWorkAfterPresence upgrades a late member and finishes an interrupted
// rewrite. Rotation itself waits until the moderator role is refreshed.
func (c *Client) secretWorkAfterPresence(comm CommunityConfig, server string, reply client.PresenceReply) CommunityConfig {
	comm = c.maybeUpgradeCommunitySecret(comm, server, reply)
	c.mu.RLock()
	if current, ok := c.communityByID(comm.ID); ok {
		comm = current
	}
	c.mu.RUnlock()
	c.retryWallRekey(comm, server)
	return comm
}

// noteSecretRotateDue remembers whether the last accepted presence allowed a
// rotation for this community.
func (c *Client) noteSecretRotateDue(cid string, reply client.PresenceReply) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.secretRotateDue == nil {
		c.secretRotateDue = make(map[string]bool)
	}
	c.secretRotateDue[cid] = reply.SecretDueSet && reply.SecretDue
}

// rotateDueCommunities lets the moderator rotate every community whose
// presence reply said the 32-day minimum has elapsed.
func (c *Client) rotateDueCommunities() {
	if !c.serverWorkAllowed() {
		return
	}
	c.mu.RLock()
	comms := append([]CommunityConfig(nil), c.config.Communities...)
	server := c.config.ServerURL
	due := c.secretRotateDue
	c.mu.RUnlock()
	for _, comm := range comms {
		if due == nil || !due[comm.ID] {
			continue
		}
		c.maybeRotateCommunitySecret(comm, server, client.PresenceReply{SecretDue: true, SecretDueSet: true})
	}
}
