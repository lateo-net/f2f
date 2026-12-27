package protocol

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

// Community item kinds and actions used by polls and the idea box.
const (
	CommunityItemPoll         = "poll"
	CommunityItemIdea         = "idea"
	CommunityItemArchive      = "archive"
	CommunityItemDelete       = "delete"
	CommunityItemReportAction = "report"
	CommunityItemIgnoreAction = "ignore"
	CommunityItemVote         = "vote"
	CommunityItemReaction     = "react"
)

// MaxCommunityItemPollOptions is the maximum number of options in one poll.
// Sixteen keeps the option count within the powers-of-two/eights theme.
const MaxCommunityItemPollOptions = 16

// CommunityItem is one opaque community item. Body is ciphertext produced by
// the owning client; the server never needs to decrypt it.
type CommunityItem struct {
	ID          string
	Kind        string
	Creator     string
	Body        []byte
	Anonymous   bool
	CreatedAt   int64
	ArchivedAt  int64
	DeletedAt   int64
	ReportCount int
}

// CommunityItemView is the wire representation returned to clients. Anonymous
// ideas have an empty Creator so their author is not disclosed to other members.
type CommunityItemView struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Creator     string `json:"creator,omitempty"`
	Body        string `json:"body"`
	Anonymous   bool   `json:"anonymous,omitempty"`
	Mine        bool   `json:"mine,omitempty"`
	CreatedAt   int64  `json:"created_at"`
	ArchivedAt  int64  `json:"archived_at,omitempty"`
	ReportCount int    `json:"report_count,omitempty"`
}

// CommunityItemReport is one signed report of an opaque community item.
// The server stores no report text: the item body remains client-encrypted.
type CommunityItemReport struct {
	ItemID string `json:"item_id"`
	Kind   string `json:"kind"`
	PeerID string `json:"peer_id"`
	At     int64  `json:"at"`
}

// CommunityItemResponse is one opaque vote or reaction. Body is ciphertext
// produced by the member's client; the server never sees the choice or emoji.
type CommunityItemResponse struct {
	ItemID string
	Kind   string
	PeerID string
	Body   []byte
	At     int64
}

// CommunityItemResponseView is the wire representation of one response.
type CommunityItemResponseView struct {
	ItemID string `json:"item_id"`
	Kind   string `json:"kind"`
	PeerID string `json:"peer_id"`
	Body   string `json:"body"`
	At     int64  `json:"at"`
}

// ValidCommunityItemKind reports whether kind identifies a supported item.
func ValidCommunityItemKind(kind string) bool {
	return kind == CommunityItemPoll || kind == CommunityItemIdea
}

// ValidCommunityItemAction reports whether action is a supported state change.
func ValidCommunityItemAction(action string) bool {
	return action == CommunityItemArchive || action == CommunityItemDelete
}

// ValidCommunityItemResponseKind reports whether a response kind belongs to an
// item kind: polls accept votes and ideas accept reactions.
func ValidCommunityItemResponseKind(kind, response string) bool {
	return (kind == CommunityItemPoll && response == CommunityItemVote) ||
		(kind == CommunityItemIdea && response == CommunityItemReaction)
}

// ValidCommunityItemID reports whether id is a canonical server-generated item
// identifier: 16 random bytes encoded as 32 lowercase hexadecimal characters.
func ValidCommunityItemID(id string) bool {
	if len(id) != 32 {
		return false
	}
	decoded, err := hex.DecodeString(id)
	if err != nil || len(decoded) != 16 {
		return false
	}
	return hex.EncodeToString(decoded) == id
}

// CommunityItemCreatePayload returns the exact bytes signed when creating an
// item. Only a hash of the ciphertext is signed, keeping signatures and logs
// small while binding the request to the exact encrypted body.
func CommunityItemCreatePayload(kind string, anonymous bool, body []byte) string {
	sum := sha256.Sum256(body)
	return fmt.Sprintf("community-item-create-v1|%s|anonymous=%t|sha256=%s", kind, anonymous, hex.EncodeToString(sum[:]))
}

// CommunityItemActionPayload returns the exact bytes signed for an archive or
// delete action on one item.
func CommunityItemActionPayload(kind, id, action string) string {
	return fmt.Sprintf("community-item-%s-v1|%s|%s", action, kind, id)
}

// CommunityItemReadPayload returns the exact bytes signed for an active or
// archived item list. Archives therefore require a distinct, explicit read.
func CommunityItemReadPayload(kind string, archived bool) string {
	return fmt.Sprintf("community-item-read-v1|%s|archived=%t", kind, archived)
}

// CommunityItemCountPayload signs a lightweight active-item count read. It
// returns no item body or response ciphertext.
func CommunityItemCountPayload(kind string) string {
	return fmt.Sprintf("community-item-count-v1|%s", kind)
}

// CommunityItemReportPayload binds a report to one item in one community.
// It contains no ciphertext or report text.
func CommunityItemReportPayload(kind, id string) string {
	return fmt.Sprintf("community-item-report-v1|%s|%s", kind, id)
}

// CommunityItemReportsPayload signs a moderator-only report list read.
func CommunityItemReportsPayload(kind string) string {
	return fmt.Sprintf("community-item-reports-v1|%s", kind)
}

// CommunityItemIgnorePayload signs a moderator request to dismiss reports.
// The item itself remains stored; a later report can be listed again.
func CommunityItemIgnorePayload(kind, id string) string {
	return fmt.Sprintf("community-item-ignore-v1|%s|%s", kind, id)
}

// CommunityItemResponsePayload binds one encrypted vote or reaction to an item.
// The response kind and item kind are both signed to prevent cross-route replay.
func CommunityItemResponsePayload(kind, id, response string) string {
	return fmt.Sprintf("community-item-%s-v1|%s|%s", response, kind, id)
}

// CommunityItemResponsesPayload signs an active or archived response-list read.
func CommunityItemResponsesPayload(kind, response string, archived bool) string {
	return fmt.Sprintf("community-item-responses-v1|%s|%s|archived=%t", kind, response, archived)
}
