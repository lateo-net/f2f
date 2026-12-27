package main

import (
	"errors"
	"net/http"

	"f2f/internal/protocol"
)

// communityItemUIRequest is the small JSON contract between the local page and
// the client. Plaintext is accepted only by this loopback UI, never forwarded
// to the server by the request helpers.
type communityItemUIRequest struct {
	Community string   `json:"community"`
	Kind      string   `json:"kind"`
	ID        string   `json:"id"`
	Action    string   `json:"action"`
	Text      string   `json:"text"`
	Title     string   `json:"title"`
	Options   []string `json:"options"`
	Anonymous bool     `json:"anonymous"`
	Vote      *int     `json:"vote"`
	Emoji     string   `json:"emoji"`
	On        *bool    `json:"on"`
}

// writeCommunityItemUIError preserves useful server statuses while keeping
// configuration and local validation errors distinct.
func writeCommunityItemUIError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	var serverErr *communityItemServerError
	if errors.As(err, &serverErr) {
		status = serverErr.Status
	}
	if errors.Is(err, errCommunityItemConfigChanged) {
		status = http.StatusConflict
	}
	if err.Error() == "not moderator" || err.Error() == "unknown community" {
		status = http.StatusForbidden
	}
	http.Error(w, err.Error(), status)
}

// handleCommunityItemsCreateUI creates a poll or idea from the local page.
func (c *Client) handleCommunityItemsCreateUI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req communityItemUIRequest
	if err := decodeJSON(r, 128<<10, &req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	comm, server, generation, err := c.communityItemMutationSnapshot(req.Community, req.Kind, "", "")
	if err != nil {
		writeCommunityItemUIError(w, err)
		return
	}
	if err := c.createCommunityItem(comm, server, generation, req.Kind, req.Text, req.Title, req.Options, req.Anonymous); err != nil {
		writeCommunityItemUIError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleCommunityItemsActionUI archives or deletes one item.
func (c *Client) handleCommunityItemsActionUI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req communityItemUIRequest
	if err := decodeJSON(r, 16<<10, &req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	comm, server, generation, err := c.communityItemMutationSnapshot(req.Community, req.Kind, req.ID, req.Action)
	if err != nil {
		writeCommunityItemUIError(w, err)
		return
	}
	if err := c.communityItemAction(comm, server, generation, req.Kind, req.ID, req.Action); err != nil {
		writeCommunityItemUIError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleCommunityItemsReportUI records one report from the local page.
func (c *Client) handleCommunityItemsReportUI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req communityItemUIRequest
	if err := decodeJSON(r, 16<<10, &req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	comm, server, generation, err := c.communityItemMutationSnapshot(req.Community, req.Kind, req.ID, "")
	if err != nil {
		writeCommunityItemUIError(w, err)
		return
	}
	if err := c.reportCommunityItem(comm, server, generation, req.Kind, req.ID); err != nil {
		writeCommunityItemUIError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleCommunityItemsIgnoreUI asks the moderator to dismiss one item's reports.
func (c *Client) handleCommunityItemsIgnoreUI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req communityItemUIRequest
	if err := decodeJSON(r, 16<<10, &req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	comm, server, generation, err := c.communityItemMutationSnapshot(req.Community, req.Kind, req.ID, "")
	if err != nil {
		writeCommunityItemUIError(w, err)
		return
	}
	if err := c.ignoreCommunityItemReports(comm, server, generation, req.Kind, req.ID); err != nil {
		writeCommunityItemUIError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleCommunityItemsVoteUI records or withdraws one poll vote.
func (c *Client) handleCommunityItemsVoteUI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req communityItemUIRequest
	if err := decodeJSON(r, 16<<10, &req); err != nil || req.Kind != protocol.CommunityItemPoll || req.Vote == nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	comm, server, generation, err := c.communityItemMutationSnapshot(req.Community, protocol.CommunityItemPoll, req.ID, "")
	if err != nil {
		writeCommunityItemUIError(w, err)
		return
	}
	if err := c.voteCommunityItem(comm, server, generation, req.ID, *req.Vote); err != nil {
		writeCommunityItemUIError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleCommunityItemsReactUI records or withdraws one idea reaction.
func (c *Client) handleCommunityItemsReactUI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req communityItemUIRequest
	if err := decodeJSON(r, 16<<10, &req); err != nil || req.Kind != protocol.CommunityItemIdea || req.On == nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	comm, server, generation, err := c.communityItemMutationSnapshot(req.Community, protocol.CommunityItemIdea, req.ID, "")
	if err != nil {
		writeCommunityItemUIError(w, err)
		return
	}
	if err := c.reactCommunityItem(comm, server, generation, req.ID, req.Emoji, *req.On); err != nil {
		writeCommunityItemUIError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleCommunityItemsArchivesUI explicitly loads one archive view.
func (c *Client) handleCommunityItemsArchivesUI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req communityItemUIRequest
	if err := decodeJSON(r, 4096, &req); err != nil || !protocol.ValidCommunityItemKind(req.Kind) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	comm, server, generation, ok := c.communityItemConfigSnapshot(req.Community)
	if !ok {
		http.Error(w, "unknown community", http.StatusForbidden)
		return
	}
	if err := c.refreshCommunityItemArchives(comm, server, generation, req.Kind); err != nil {
		writeCommunityItemUIError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleCommunityItemsRefreshUI refreshes active items and counts on tab entry.
func (c *Client) handleCommunityItemsRefreshUI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req communityItemUIRequest
	if err := decodeJSON(r, 4096, &req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if err := c.refreshCommunityItemsForKey(req.Community); err != nil {
		writeCommunityItemUIError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// communityItemState returns a JSON-friendly snapshot. Active counts come from
// the server response; archive keys exist only after an explicit load.
// The caller holds c.mu for reading.
func (c *Client) communityItemState() map[string]map[string]any {
	out := make(map[string]map[string]any)
	entry := func(cid string) map[string]any {
		if out[cid] == nil {
			out[cid] = make(map[string]any)
		}
		return out[cid]
	}
	for scope, items := range c.communityItems {
		key := scope.Kind
		if scope.Archived {
			key += "_archives"
			entry(scope.Community)[scope.Kind+"_archives_loaded"] = true
		}
		entry(scope.Community)[key] = items
	}
	// Counts have their own lightweight refresh path and must be visible even
	// before the corresponding full item list has been downloaded.
	for scope, count := range c.communityItemCounts {
		key := scope.Kind + "_count"
		if scope.Archived {
			key = scope.Kind + "_archives_count"
		}
		entry(scope.Community)[key] = count
	}
	for scope, votes := range c.communityItemVotes {
		key := "poll_votes"
		if scope.Archived {
			key += "_archives"
		}
		entry(scope.Community)[key] = votes
	}
	for scope, reactions := range c.communityItemReactions {
		key := "idea_reactions"
		if scope.Archived {
			key += "_archives"
		}
		entry(scope.Community)[key] = reactions
	}
	for scope, reports := range c.communityItemReports {
		entry(scope.Community)[scope.Kind+"_reports"] = reports
	}
	return out
}
