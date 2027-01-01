package protocol

// IndexRefreshHeader is set on an accepted presence when the server wants
// that client's encrypted file index for the community it just announced.
// The value is "1" when a stored copy is near expiry, and "2" when this
// client is present and has not sent an index yet. Any other value is ignored.
const IndexRefreshHeader = "X-F2f-Index-Refresh"

// IndexHeldHeader is "1" when the server still has this client's index and
// is not asking for a new copy. The blob may be an older list. A startup
// skips the upload only when the local fingerprint matches the last upload
// the server accepted.
const IndexHeldHeader = "X-F2f-Index-Held"

// WallRevHeader is the decimal revision of the community wall. It changes
// when a record is added or hidden. The ciphertext is not in the header.
const WallRevHeader = "X-F2f-Wall-Rev"

// SignalHeader is "1" when this peer has a queued signal, and "0" when the
// queue is empty. Clients that see the header poll only on "1", plus a slow
// safety read.
const SignalHeader = "X-F2f-Signal"

// ThemesHeader is the revision of uploaded theme versions. It changes when
// a theme is added, saved again, renamed, or removed. The stylesheets are
// not in the header. Shipped appearances are left out: the server rewrites them
// at startup, and that rewrite is not a new theme.
const ThemesHeader = "X-F2f-Themes"

// PollsCountHeader and IdeasCountHeader carry active community-item counts in
// an accepted presence response. They are metadata only: no item body or
// response ciphertext is included, and clients do not need a separate /count
// request to refresh them.
const PollsCountHeader = "X-F2f-Polls-Count"
const IdeasCountHeader = "X-F2f-Ideas-Count"
