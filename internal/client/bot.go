package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"f2f/internal/protocol"
)

// defaultBotRequestTimeout is how long the client waits for the standard model.
const defaultBotRequestTimeout = 4 * time.Minute

// expertBotRequestTimeout is how long the client waits for the expert model.
const expertBotRequestTimeout = 8 * time.Minute
const maxBotReply = 8 << 20

type BotRequest struct {
	CommunityID string `json:"community_id"`
	PeerID      string `json:"peer_id"`
	Message     string `json:"message"`
	Language    string `json:"language,omitempty"`
	Profile     string `json:"profile,omitempty"` // default or admin-configured expert
	Timestamp   int64  `json:"timestamp"`
	Signature   string `json:"signature"`
	PublicKey   string `json:"public_key"`
}

// AskBot sends a message to the permanent server-side assistant and returns its reply.
// language is display-only (fr_FR or en_US) and is not covered by the signature.
func AskBot(serverURL, communityID, message, language string, id *protocol.PeerIdentity) (string, error) {
	return AskBotProfile(serverURL, communityID, message, language, "default", id)
}

// AskBotProfile requests the default model or the server's preconfigured expert model.
func AskBotProfile(serverURL, communityID, message, language, profile string, id *protocol.PeerIdentity) (string, error) {
	return postBot(serverURL, communityID, message, language, profile, id, 0)
}

// AskBotProfileStream receives model fragments while the signed request is running.
func AskBotProfileStream(serverURL, communityID, message, language, profile string, id *protocol.PeerIdentity, onChunk func(string) error) (string, error) {
	return AskBotProfileStreamContext(context.Background(), serverURL, communityID, message, language, profile, id, onChunk)
}

// AskBotProfileStreamContext lets a closed local UI request cancel its remote model generation.
func AskBotProfileStreamContext(parent context.Context, serverURL, communityID, message, language, profile string, id *protocol.PeerIdentity, onChunk func(string) error) (string, error) {
	return postBotStream(parent, serverURL, communityID, message, language, profile, id, onChunk)
}

// DropBotMemory asks the server to forget this peer's recent assistant turns.
// Those turns are the context the next model call would see.
// It tries twice. Each try uses the short server wait, so a dead server cannot hold the clear.
func DropBotMemory(serverURL, communityID, language string, id *protocol.PeerIdentity) error {
	var err error
	for try := 0; try < 2; try++ {
		_, err = postBot(serverURL, communityID, "/clear", language, "default", id, serverHTTPTimeout)
		if err == nil {
			return nil
		}
		if try == 0 {
			if status, ok := HTTPStatus(err); ok && status == http.StatusTooManyRequests {
				if delay, present := HTTPRetryAfter(err); present {
					if delay <= 0 {
						delay = 500 * time.Millisecond
					}
					time.Sleep(delay)
				}
			}
		}
	}
	return err
}

// postBot signs one assistant request and gives model calls time to finish.
// A shorter positive timeout is reserved for local commands such as /clear.
func postBot(serverURL, communityID, message, language, profile string, id *protocol.PeerIdentity, timeout time.Duration) (string, error) {
	ts := time.Now().Unix()
	pubB64 := base64.StdEncoding.EncodeToString(id.PublicKey)
	sig := id.Sign(communityID, id.ID, ts, []byte(message))

	body := BotRequest{
		CommunityID: communityID,
		PeerID:      id.ID,
		Message:     message,
		Language:    language,
		Profile:     profile,
		Timestamp:   ts,
		Signature:   base64.StdEncoding.EncodeToString(sig),
		PublicKey:   pubB64,
	}
	b, _ := json.Marshal(body)

	if timeout <= 0 {
		timeout = defaultBotRequestTimeout
		if profile == "expert" {
			timeout = expertBotRequestTimeout
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, serverURL+"/v1/bot", bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: timeout}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxBotReply+1))
	if err != nil {
		return "", err
	}
	if len(respBody) > maxBotReply {
		return "", fmt.Errorf("bot reply too large")
	}
	if resp.StatusCode != http.StatusOK {
		return "", newHTTPStatusErrorFromResponse(resp, fmt.Errorf("bot error: %s %s", resp.Status, respBody))
	}
	var out struct {
		Reply string `json:"reply"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		return "", err
	}
	return out.Reply, nil
}

// postBotStream signs a request and decodes the server's bounded NDJSON fragment stream.
func postBotStream(parent context.Context, serverURL, communityID, message, language, profile string, id *protocol.PeerIdentity, onChunk func(string) error) (string, error) {
	if id == nil {
		return "", fmt.Errorf("missing identity")
	}
	ts := time.Now().Unix()
	body := BotRequest{
		CommunityID: communityID,
		PeerID:      id.ID,
		Message:     message,
		Language:    language,
		Profile:     profile,
		Timestamp:   ts,
		Signature:   base64.StdEncoding.EncodeToString(id.Sign(communityID, id.ID, ts, []byte(message))),
		PublicKey:   base64.StdEncoding.EncodeToString(id.PublicKey),
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	timeout := defaultBotRequestTimeout
	if profile == "expert" {
		timeout = expertBotRequestTimeout
	}
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, serverURL+"/v1/bot", bytes.NewReader(encoded))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/x-ndjson")
	resp, err := (&http.Client{Timeout: timeout}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", newHTTPStatusErrorFromResponse(resp, fmt.Errorf("bot error: %s %s", resp.Status, msg))
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	var reply strings.Builder
	done := false
	for scanner.Scan() {
		var event struct {
			Chunk string `json:"chunk"`
			Done  bool   `json:"done"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			return reply.String(), fmt.Errorf("bad bot stream event: %w", err)
		}
		if event.Chunk != "" {
			if reply.Len()+len(event.Chunk) > maxBotReply {
				return reply.String(), fmt.Errorf("bot reply too large")
			}
			reply.WriteString(event.Chunk)
			if onChunk != nil {
				if err := onChunk(event.Chunk); err != nil {
					return reply.String(), err
				}
			}
		}
		if event.Done {
			done = true
			break
		}
	}
	if err := scanner.Err(); err != nil {
		return reply.String(), err
	}
	if !done {
		return reply.String(), fmt.Errorf("bot stream ended before completion")
	}
	return reply.String(), nil
}
