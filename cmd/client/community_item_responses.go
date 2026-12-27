package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"

	"f2f/internal/index"
	"f2f/internal/protocol"
)

// communityItemResponsePath returns the explicit active or archived response
// endpoint for one item kind.
func communityItemResponsePath(kind, response string, archived bool) string {
	if kind == protocol.CommunityItemPoll && response == protocol.CommunityItemVote {
		if archived {
			return "/v1/community/polls/votes/archives"
		}
		return "/v1/community/polls/votes"
	}
	if kind == protocol.CommunityItemIdea && response == protocol.CommunityItemReaction {
		if archived {
			return "/v1/community/ideas/reactions/archives"
		}
		return "/v1/community/ideas/reactions"
	}
	return ""
}

// readCommunityItemVotes reads and decrypts the current votes for active or
// archived polls. Withdrawn votes are tombstones and are not displayed.
func (c *Client) readCommunityItemVotes(comm CommunityConfig, server string, archived bool) ([]communityItemVoteUI, error) {
	kind := protocol.CommunityItemPoll
	response := protocol.CommunityItemVote
	payload := protocol.CommunityItemResponsesPayload(kind, response, archived)
	status, buf, err := c.communityItemRequest(comm, server, http.MethodGet, communityItemResponsePath(kind, response, archived), payload, nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, communityItemStatusError(status, buf)
	}
	var body struct {
		Responses []protocol.CommunityItemResponseView `json:"responses"`
	}
	if err := json.Unmarshal(buf, &body); err != nil {
		return nil, errors.New("invalid community item votes response")
	}
	out := make([]communityItemVoteUI, 0, len(body.Responses))
	for _, rec := range body.Responses {
		if rec.Kind != kind || !protocol.ValidCommunityItemID(rec.ItemID) ||
			!protocol.ValidPeerIDHash(rec.PeerID) || rec.At <= 0 {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(rec.Body)
		if err != nil || len(raw) == 0 || len(raw) > maxCommunityItemEncryptedBody {
			continue
		}
		var plain communityItemVotePlain
		if err := index.DecryptWall(comm.Secret, raw, &plain); err != nil {
			debugHTTPf("community item vote could not be decrypted")
			continue
		}
		// -1 is the encrypted withdrawal marker; other values are option indexes.
		if plain.Vote < 0 || plain.Vote >= protocol.MaxCommunityItemPollOptions {
			continue
		}
		out = append(out, communityItemVoteUI{ItemID: rec.ItemID, PeerID: rec.PeerID, Vote: plain.Vote, At: rec.At})
	}
	return out, nil
}

// readCommunityItemReactions reads and decrypts current idea reactions. A
// reaction replaced by another emoji or withdrawn is not displayed.
func (c *Client) readCommunityItemReactions(comm CommunityConfig, server string, archived bool) ([]communityItemReactionUI, error) {
	kind := protocol.CommunityItemIdea
	response := protocol.CommunityItemReaction
	payload := protocol.CommunityItemResponsesPayload(kind, response, archived)
	status, buf, err := c.communityItemRequest(comm, server, http.MethodGet, communityItemResponsePath(kind, response, archived), payload, nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, communityItemStatusError(status, buf)
	}
	var body struct {
		Responses []protocol.CommunityItemResponseView `json:"responses"`
	}
	if err := json.Unmarshal(buf, &body); err != nil {
		return nil, errors.New("invalid community item reactions response")
	}
	out := make([]communityItemReactionUI, 0, len(body.Responses))
	for _, rec := range body.Responses {
		if rec.Kind != kind || !protocol.ValidCommunityItemID(rec.ItemID) ||
			!protocol.ValidPeerIDHash(rec.PeerID) || rec.At <= 0 {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(rec.Body)
		if err != nil || len(raw) == 0 || len(raw) > maxCommunityItemEncryptedBody {
			continue
		}
		var plain communityItemReactionPlain
		if err := index.DecryptWall(comm.Secret, raw, &plain); err != nil {
			debugHTTPf("community item reaction could not be decrypted")
			continue
		}
		if !plain.On || !wallEmojiOK(plain.Emoji) {
			continue
		}
		out = append(out, communityItemReactionUI{ItemID: rec.ItemID, PeerID: rec.PeerID, Emoji: plain.Emoji, On: true, At: rec.At})
	}
	return out, nil
}

// refreshCommunityItemResponses publishes one response list only while the
// originating server and community configuration are still current. The caller
// holds communityItemRefreshMu, just as for item reads.
func (c *Client) refreshCommunityItemResponses(comm CommunityConfig, server string, generation uint64, kind string, archived bool) error {
	scope := communityItemScope{Community: comm.ID, Kind: kind, Archived: archived}
	if kind == protocol.CommunityItemPoll {
		votes, err := c.readCommunityItemVotes(comm, server, archived)
		if err != nil {
			return err
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if !c.communityRequestCurrentLocked(comm, server, generation) {
			return errCommunityItemConfigChanged
		}
		if c.communityItemVotes == nil {
			c.communityItemVotes = make(map[communityItemScope][]communityItemVoteUI)
		}
		c.communityItemVotes[scope] = votes
		return nil
	}
	if kind != protocol.CommunityItemIdea {
		return errors.New("invalid community item response kind")
	}
	reactions, err := c.readCommunityItemReactions(comm, server, archived)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.communityRequestCurrentLocked(comm, server, generation) {
		return errCommunityItemConfigChanged
	}
	if c.communityItemReactions == nil {
		c.communityItemReactions = make(map[communityItemScope][]communityItemReactionUI)
	}
	c.communityItemReactions[scope] = reactions
	return nil
}

// voteCommunityItem encrypts and sends one vote. Vote -1 withdraws the current
// choice; another non-negative value replaces it.
func (c *Client) voteCommunityItem(comm CommunityConfig, server string, generation uint64, pollID string, vote int) error {
	if !protocol.ValidCommunityItemID(pollID) || vote < -1 || vote >= protocol.MaxCommunityItemPollOptions {
		return errors.New("invalid poll vote")
	}
	c.communityItemEditMu.Lock()
	defer c.communityItemEditMu.Unlock()
	c.mu.RLock()
	current := c.communityRequestCurrentLocked(comm, server, generation)
	c.mu.RUnlock()
	if !current {
		return errCommunityItemConfigChanged
	}
	blob, err := index.EncryptWall(comm.Secret, communityItemVotePlain{Vote: vote})
	if err != nil {
		return err
	}
	kind := protocol.CommunityItemPoll
	response := protocol.CommunityItemVote
	payload := protocol.CommunityItemResponsePayload(kind, pollID, response)
	status, responseBody, err := c.communityItemRequest(comm, server, http.MethodPost, "/v1/community/poll/vote", payload,
		map[string]any{"id": pollID, "body": base64.StdEncoding.EncodeToString(blob)})
	if err != nil {
		return err
	}
	if status != http.StatusNoContent {
		return communityItemStatusError(status, responseBody)
	}
	if err := c.refreshCommunityItems(comm, server, generation, kind); err != nil && !errors.Is(err, errCommunityItemConfigChanged) {
		debugHTTPf("community item vote refresh: %v", err)
	}
	return nil
}

// reactCommunityItem encrypts and sends one idea reaction. On false withdraws
// the current emoji; a different emoji replaces it.
func (c *Client) reactCommunityItem(comm CommunityConfig, server string, generation uint64, ideaID, emoji string, on bool) error {
	if !protocol.ValidCommunityItemID(ideaID) || !wallEmojiOK(emoji) {
		return errors.New("invalid idea reaction")
	}
	c.communityItemEditMu.Lock()
	defer c.communityItemEditMu.Unlock()
	c.mu.RLock()
	current := c.communityRequestCurrentLocked(comm, server, generation)
	c.mu.RUnlock()
	if !current {
		return errCommunityItemConfigChanged
	}
	blob, err := index.EncryptWall(comm.Secret, communityItemReactionPlain{Emoji: emoji, On: on})
	if err != nil {
		return err
	}
	kind := protocol.CommunityItemIdea
	response := protocol.CommunityItemReaction
	payload := protocol.CommunityItemResponsePayload(kind, ideaID, response)
	status, responseBody, err := c.communityItemRequest(comm, server, http.MethodPost, "/v1/community/idea/react", payload,
		map[string]any{"id": ideaID, "body": base64.StdEncoding.EncodeToString(blob)})
	if err != nil {
		return err
	}
	if status != http.StatusNoContent {
		return communityItemStatusError(status, responseBody)
	}
	if err := c.refreshCommunityItems(comm, server, generation, kind); err != nil && !errors.Is(err, errCommunityItemConfigChanged) {
		debugHTTPf("community item reaction refresh: %v", err)
	}
	return nil
}
