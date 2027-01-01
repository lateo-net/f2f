package main

import (
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"f2f/internal/client"
	"f2f/internal/files"
	"f2f/internal/protocol"
	"f2f/internal/session"
	"f2f/internal/update"

	"golang.org/x/time/rate"
)

type CommunityConfig struct {
	Name             string `json:"name"`
	Secret           string `json:"secret"`
	PreviousSecret   string `json:"previous_secret,omitempty"`
	SecretGeneration int    `json:"secret_generation,omitempty"`
	ID               string `json:"id"`
}

type SharedDir struct {
	Path      string `json:"path"`
	Community string `json:"community,omitempty"` // empty = all communities; otherwise restricted to this community name or ID
}

// VoiceICEServer describes one optional browser STUN/TURN endpoint. Credentials
// stay in the private client configuration and are returned only to the
// authenticated local voice configuration endpoint.
type VoiceICEServer struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username,omitempty"`
	Credential string   `json:"credential,omitempty"`
}

// serverHTTPTimeout is how long the client waits for a short server reply.
// Shared hosting and the public internet often answer GET /v1/info in more
// than three seconds. A tighter wait marked the link down while the server
// was still answering. The client cap stays above this wait.
const serverHTTPTimeout = 16 * time.Second

// httpClient is used for all server calls. Timeout avoids hanging the UI.
var httpClient = &http.Client{
	Timeout:   32 * time.Second,
	Transport: client.WrapServerTransport(http.DefaultTransport),
}

// communityItemHTTPTimeout allows large signed list responses to finish on a
// slow LAN without raising the timeout used by short server calls.
const communityItemHTTPTimeout = 64 * time.Second

// communityItemHTTPClient keeps the community-item timeout above the global
// client cap while sharing the same transport and retry behavior.
var communityItemHTTPClient = &http.Client{
	Timeout:   communityItemHTTPTimeout,
	Transport: httpClient.Transport,
}

// wallHTTPTimeout gives paged wall downloads the same slow-LAN headroom as
// community-item reads without changing short server calls.
const wallHTTPTimeout = 64 * time.Second

// wallHTTPClient is used only for wall chain reads; writes retain the short
// client behavior and are never held behind a background refresh.
var wallHTTPClient = &http.Client{
	Timeout:   wallHTTPTimeout,
	Transport: httpClient.Transport,
}

// maxBotStreamPreview bounds repeated cumulative snapshots sent to the browser.
const maxBotStreamPreview = 16 << 10

type BackupOffer struct {
	Community string `json:"community"`
	QuotaGB   int    `json:"quota_gb"` // space offered
	UsedGB    int    `json:"used_gb"`
}

type BackupJob struct {
	Path      string `json:"path"`
	Community string `json:"community"`
	Status    string `json:"status"` // "pending", "syncing", "ok"
}

type Config struct {
	ServerURL         string            `json:"server_url"`
	Communities       []CommunityConfig `json:"communities"`
	SharedDirs        []SharedDir       `json:"shared_dirs"`
	DownloadDir       string            `json:"download_dir,omitempty"`
	ShareDownloads    bool              `json:"share_downloads,omitempty"`
	ListenAddr        string            `json:"listen_addr"`
	PublicEndpoint    string            `json:"public_endpoint,omitempty"` // optional port-forwarded public host:port
	Avatar            string            `json:"avatar"`
	AvatarPick        string            `json:"avatar_pick,omitempty"`
	UIToken           string            `json:"ui_token"`
	HookTokens        map[string]string `json:"hook_tokens,omitempty"` // community id -> workflow token; same sensitivity as the community secret
	PeerID            string            `json:"peer_id,omitempty"`
	PrivateKey        string            `json:"private_key,omitempty"` // hex Ed25519 private key; same file as the community secrets
	RateLimitGlobal   int64             `json:"rate_limit_global"`
	RateLimitPerPeer  int64             `json:"rate_limit_per_peer"`
	IndexPollSeconds  int               `json:"index_poll_seconds"`
	Language          string            `json:"language"`
	TemplateID        string            `json:"template_id"`
	Nickname          string            `json:"nickname,omitempty"`
	Description       string            `json:"description,omitempty"`
	IndexPaused       bool              `json:"index_paused,omitempty"`
	GitRemote         string            `json:"git_remote,omitempty"`
	GitBranch         string            `json:"git_branch,omitempty"`
	GitAutoCheck      bool              `json:"git_auto_check,omitempty"`
	GitAutoInstall    bool              `json:"git_auto_install,omitempty"`
	UpdateChannel     string            `json:"update_channel,omitempty"` // canal choisi seulement si l'administrateur l'a laissé libre
	PersistChatOutbox bool              `json:"persist_chat_outbox,omitempty"`
	VoiceICEServers   []VoiceICEServer  `json:"voice_ice_servers,omitempty"`
	MaxDownloads      int               `json:"max_downloads,omitempty"`  // 0 means defaultMaxDownloads
	MaxUploads        int               `json:"max_uploads,omitempty"`    // 0 means defaultMaxUploads
	UploadMBps        int               `json:"upload_mbps,omitempty"`    // 0 means unlimited; a set cap is mebibytes per second, at least 1
	TermsAccepted     string            `json:"terms_accepted,omitempty"` // hex SHA-256 of the server terms this user accepted
	// Experimental distributed backup
	BackupOffers []BackupOffer `json:"backup_offers,omitempty"`
	BackupJobs   []BackupJob   `json:"backup_jobs,omitempty"`
}

// Client is the main f2f peer.
// It maintains presence, P2P connections, file transfers (including multi-source
// with automatic source switching and peer scoring), chat/wall, and a local web UI.
type Client struct {
	mu       sync.RWMutex
	identity *protocol.PeerIdentity
	config   Config
	// handshakeSlots bounds incoming peer handshakes. A full channel closes the new socket.
	handshakeSlots chan struct{}
	// configGeneration changes when the server or community list changes.
	// Asynchronous requests carry this value so a late response cannot be
	// published into a later leave/rejoin or server configuration.
	configGeneration uint64
	// serverConfigMu serializes server URL changes with /v1/info probes.
	// A probe therefore cannot finish after a different server is installed.
	serverConfigMu sync.Mutex
	// invalidShares marks loaded share roots that failed the current policy.
	// Nil means that no configuration-load validation has been performed.
	invalidShares      map[string]bool
	peers              map[string][]PeerView
	knownPeers         map[string]map[string]KnownPeer // community -> peer -> endpoint hints, never an admission list
	knownMembers       map[string]map[string]time.Time // community -> peer -> last observation, capped at 24 hours
	knownMembersSaveMu sync.Mutex
	directoryEpoch     map[string][]directoryEpochPeer         // community -> last successful server list
	directorySeen      time.Time                               // last successful server list
	directoryPresent   map[string]map[string]directoryPresence // community -> peer -> directory presence
	directoryHeard     map[string]map[string]directoryPresence // community -> peer -> presence collected by a local directory
	directoryReplyAt   map[string]map[string]time.Time         // community -> directory -> last accepted reply
	directoryVouch     map[string]map[string]map[string]bool   // community -> directory -> vouched peer
	directoryQueryAt   map[string]time.Time                    // community|peer -> last accepted directory query
	directorySaveMu    sync.Mutex
	lanPeers           map[string]lanHint              // peer -> local reachability hint, never an admission list
	lanRates           map[string]lanSourceRate        // discovery source -> recent datagram count
	lanMu              sync.Mutex                      // protects lanRates separately from c.mu
	peerMiss           map[string]map[string]int       // community -> peer -> consecutive server lists that omitted the peer
	peerListOK         map[string]bool                 // community -> last full peer list was accepted
	peerListAt         map[string]time.Time            // community -> time that list was accepted
	serverSeenAt       time.Time                       // last successful GET /v1/info
	serverOutageSince  time.Time                       // first failed probe when this run never saw the server
	serverSight        map[string]map[string]time.Time // community -> peer -> announced server sighting
	serverSightReplyAt map[string]time.Time            // community|peer -> last accepted sight reply
	serverSightAskAt   map[string]time.Time            // community|peer -> last sight query sent
	admissionRefresh   map[string]chan struct{}        // community -> in-flight incoming admission reload
	admissionRefreshAt map[string]time.Time            // community -> last incoming admission reload
	dialRetryAt        map[string]time.Time            // community|peer -> next automatic direct dial
	directStop         map[string]string               // community|peer -> compatibility claim that already failed the handshake
	directClosedAt     map[string]time.Time            // community|peer -> last owned direct session close
	knownPeersSaveMu   sync.Mutex
	profiles           map[string]map[string]peerProfile // community -> peer -> name and picture
	profileAt          map[string]map[string]time.Time   // community -> peer -> last profile accepted
	profileSent        map[string]map[string]string      // community -> peer -> hash of the profile last sent
	linkCommunity      map[string]string                 // peer -> community used to reach them
	profileRev         uint64                            // bumps when a stored name or picture changes
	templateDropKey    string                            // last duplicate set already sent to the server
	templateStamp      string                            // id and stylesheet hash of the appearance on screen
	templateCheckMu    sync.Mutex                        // one active-theme check at a time
	templateServerMu   sync.Mutex                        // theme refresh versus server replacement
	themeServer        string                            // server that owns the current theme revision
	themeGeneration    uint64                            // increments when the server URL is replaced
	themeRev           string                            // last theme-version revision already compared
	themeRevWanted     string                            // latest revision the server announced
	themeRevBusy       bool                              // one theme-version read at a time
	sawThemeRev        bool                              // server announced a theme revision
	themeListAsked     bool                              // startup theme list request already logged
	themeRevLogged     bool                              // startup theme revision already logged
	templateListMu     sync.Mutex                        // one remote theme-list read at a time
	templateListBusy   bool                              // a theme-list read is already running
	templateListDone   chan struct{}                     // closed when that read finishes
	templateListBody   []byte                            // last theme-list reply, reused by a waiting caller
	conns              map[string]*session.SecureConn
	dialing            map[string]bool            // community + peer keys currently being connected
	relayMode          map[string]map[string]bool // community -> peer -> relay fallback
	muted              map[string]bool
	chat               map[string][]ChatMsg
	wall               map[string][]ChatMsg
	fileIdx            map[string]files.FileMeta
	trigramIdx         map[string][]string         // trigram -> file names
	nameIdx            map[string][]files.FileMeta // file name -> rows, including distinct hashes
	downloads          map[string]*Download
	uploads            map[string]*Download
	// downloadWriteMu serializes partial-file writes and final renames. A
	// multi-source file has several peers writing different ranges, so its
	// completion check and rename must not overlap an in-flight chunk write.
	downloadWriteMu  sync.Mutex
	downloadGroupSeq uint64
	// downloadPathSalt is random per process. It prevents a restart from
	// resurrecting a deterministic partial name left by an earlier process.
	downloadPathSalt string
	// downloadPathSeq gives each single-source partial file a distinct local
	// name. Multi-source rows share their generated group identifier instead.
	downloadPathSeq        uint64
	searchResults          map[string][]SearchHit
	networkIdx             map[string][]networkFile // community id -> names from the server index
	networkIdxAt           map[string]time.Time
	chatOutbox             []ChatDelivery
	seenDeliveries         map[string]time.Time
	outboxSaveMu           sync.Mutex
	indexPushMu            sync.Mutex             // serializes the record of what was last uploaded
	indexPostLocks         map[string]*sync.Mutex // one in-flight POST per community
	indexPostSeq           map[string]uint64      // newest scheduled POST for each community
	indexPostPaceMu        sync.Mutex             // serializes index POSTs and spaces them across communities
	indexPostLast          map[string]time.Time   // last POST start per server, guarded by indexPostPaceMu
	indexPostCommunityLast map[string]time.Time   // last POST per server/community, guarded by indexPostPaceMu
	indexPostLimited       map[string]bool        // communities waiting for a paced retry after 429
	indexRefreshAt         map[string]time.Time   // server/generation/community|kind -> last requested upload
	wallAnnounced          map[string]string      // community -> wall revision last seen on presence
	wallSynced             map[string]string      // community -> revision of the last successful download
	sawWallRev             bool                   // presence carried a wall revision
	signalWait             map[string]bool        // community -> server has a signal queued
	signalBusy             map[string]bool        // community -> a signal read is already running
	sawSignalHint          bool                   // presence carried the signal flag
	searchStatus           string
	searchQuery            string
	searchKind             string
	searchGeneration       uint64 // invalidates local and asynchronous results from an older search
	// searchPeerGeneration records which UI generation asked each direct peer
	// for results. A late response from an older request is not accepted.
	searchPeerGeneration map[string]uint64
	searchUntil          time.Time
	searchSeen           map[string]time.Time
	lastUISearch         time.Time
	lastGitUpdate        time.Time
	lastGitCheck         time.Time
	gitCheckForce        bool // prochain contrôle même si le précédent date de moins de deux minutes
	gitCheckNote         string
	gitCheckStatus       string
	gitInstallAt         time.Time
	gitInstallRetry      bool
	gitAutoWake          chan struct{}
	peerScores           map[string]int64
	rateGlobal           *rate.Limiter
	rateGlobalBps        int64 // byte rate of rateGlobal; rebuilt when the cap changes
	ratePerPeer          map[string]*rate.Limiter
	ln                   net.Listener
	listenMu             sync.Mutex          // serializes the peer listener bind and a later rebind
	clientPorts          protocol.PortRanges // empty: the server has not restricted peer ports
	peerEventsHold       bool                // server keeps GET /v1/peer-events open; false until /v1/info says so
	pm                   map[string][]ChatMsg
	// voice holds ephemeral browser metadata. It is protected by its own
	// mutex and is never persisted to disk.
	voice                  voiceClientState
	serverOK               bool
	serverResumeAt         time.Time // background server calls wait until this instant after a return
	serverResumeGen        uint64    // cancels a catch-up when the server drops or returns again
	indexPushPending       bool      // an index upload was deferred while the server was unreachable
	serverHTTPStatus       int       // last HTTP error status, distinct from a network failure
	serverInfoMu           sync.Mutex
	serverInfoKey          serverInfoCacheKey
	serverInfoAt           time.Time
	serverInfoCached       serverInfoResult
	serverInfoErr          error
	serverInfoValid        bool
	communityItemsDisabled bool
	serverDetail           string
	serverChecked          time.Time
	serverLink             string // server address of the last /v1/info probe, for the link log
	serverLatency          time.Duration
	reviewReported         bool
	ollamaOn               bool   // server has an Ollama-compatible endpoint configured
	ollamaUp               bool   // that endpoint has answered
	botPeer                string // server bot identity; reports it signs use this peer id
	ollamaExpert           bool   // server administrator configured an optional expert profile
	voiceTranscribe        bool   // server accepts a session recording for transcription
	moderator              bool
	themeModerator         bool // administrator listed this peer in theme_moderators
	creatorOf              map[string]bool
	secretRotateDue        map[string]bool // community -> the server allows a secret rotation
	modPolicy              map[string]communityPolicy
	wallModOnly            map[string]bool     // community -> members cannot publish
	wallBanned             map[string]bool     // community -> this client cannot publish
	wallBannedPeers        map[string][]string // community -> peers whose posting privilege is revoked
	wallAuthor             map[string]string   // community -> moderator peer id
	filterWords            bool                // server default for chat word lists; true until /v1/info says otherwise
	maxIndexBytes          int64               // published index blob cap; 0 until /v1/info sends one
	maxWallRecordBytes     int                 // published wall record cap; 0 until /v1/info sends one
	maxWallChainBytes      int64               // published wall chain cap; 0 until /v1/info sends one
	maxWallRecords         int                 // published wall record count; 0 until /v1/info sends one
	maxClients             int                 // published community client cap; 0 until /v1/info sends one
	wordFilter             map[string]string   // community -> explicit "on" or "off"; absent follows filterWords
	hookOn                 map[string]bool     // last pull: the server still has a workflow address
	hookPulling            atomic.Bool
	indexMemory            string
	indexMemoryPct         int
	exposure               []client.ExposureItem // moderator-only deployment warnings from the server
	exposurePort           int                   // listen port named by the exposure warning
	hooksDisabled          bool                  // administrator turned forge webhooks off
	filesDisabled          bool                  // administrator turned file search and sharing off
	// indexIncomplete is true when the current in-memory index is not known to
	// be a complete, validated snapshot. Publication fails closed until a full
	// or incremental pass completes successfully.
	indexIncomplete  bool
	indexPassMu      sync.Mutex // serializes full and incremental index passes
	indexJobs        int
	indexStarted     time.Time
	indexHashed      atomic.Int64 // files hashed in the current pass
	indexPaused      atomic.Bool
	indexFullPending atomic.Bool // one requested full pass is running or waiting
	// downloadIndexPending means a finished shared download already started
	// an index refresh. downloadIndexAgain asks that refresh to run once more.
	downloadIndexPending atomic.Bool
	downloadIndexAgain   atomic.Bool
	wallLoading          map[string]bool
	wallRev              map[string]uint64   // local edits since the process started
	wallAck              map[string]uint64   // revision last confirmed by a server exchange
	wallUp               map[string]bool     // last finished exchange succeeded
	wallSeen             map[string]bool     // an exchange has finished at least once
	wallPushN            map[string]int      // uploads still in flight
	wallSentRev          map[string]uint64   // revision of the last accepted upload
	wallSentSum          map[string][32]byte // ciphertext hash of that upload
	wallHasOlder         map[string]bool     // community -> messages exist before the ones shown
	wallSum              map[string][32]byte // last downloaded tip hash, so an unchanged wall stays quiet
	wallTip              map[string]string   // community -> chain tip the next append must name
	wallQueue            map[string][]wallJob
	wallReports          map[string][]wallReport // community -> newest reports first; local only
	// Community items are decrypted only in this client. The server returns
	// ciphertext and metadata; archives have a separate loaded flag so a normal
	// refresh never fetches them.
	communityItems             map[communityItemScope][]communityItemUI
	communityItemCounts        map[communityItemScope]int
	communityItemVotes         map[communityItemScope][]communityItemVoteUI
	communityItemReactions     map[communityItemScope][]communityItemReactionUI
	communityItemReports       map[communityItemScope][]protocol.CommunityItemReport
	communityItemArchiveLoaded map[communityItemScope]bool
	communityItemSyncN         map[communityItemScope]int  // exchanges still in flight
	communityItemSyncSeen      map[communityItemScope]bool // an exchange has finished at least once
	communityItemSyncUp        map[communityItemScope]bool // last finished exchange succeeded
	communityItemRefreshMu     sync.Mutex
	communityItemEditMu        sync.Mutex
	communityItemRefreshTail   chan struct{} // last queued refresh completion; guarded by communityItemEditMu
	sawCommunityItemCounts     bool
	wallSeeded                 map[string]bool // local history already copied onto an empty chain
	wallFlush                  sync.Mutex      // one wall upload or local wall edit at a time
	wallSyncMu                 sync.Mutex      // serializes wall downloads with community leave
	lastWallReact              time.Time
	termsHash                  string // hex SHA-256 from the last /v1/info that also returned a matching text
	termsText                  string // public terms for termsHash; empty when the server publishes none
	serverVer                  string // last server version announced by /v1/info or an accepted presence
	serverCompatBad            bool   // last successful /v1/info omitted compat or published another number
	updatePolicy               update.Policy
	updatePolicyOK             bool
	updatePolicyStale          bool
	updatePolicyServer         string

	// profileAnnounceMu serializes avatar changes with profile payload snapshots.
	profileAnnounceMu        sync.Mutex
	avatarAnnounceTimer      *time.Timer
	avatarAnnounceGeneration uint64
	avatarAnnouncePending    bool // suppresses profile sends during the avatar debounce

	// uiInstanceID changes whenever a new client process starts.
	uiInstanceID string
}

// relayModeFor reports whether peerID is in relay fallback for communityID.
// The caller must hold c.mu for reading or writing. Relay state is partitioned
// by community because one peer can belong to several communities.
func (c *Client) relayModeFor(peerID, communityID string) bool {
	return peerID != "" && communityID != "" && c.relayMode[communityID][peerID]
}

// setRelayModeLocked marks one community's relay fallback for a peer.
// The caller must hold c.mu for writing.
func (c *Client) setRelayModeLocked(peerID, communityID string) {
	if peerID == "" || communityID == "" {
		return
	}
	if c.relayMode == nil {
		c.relayMode = map[string]map[string]bool{}
	}
	byPeer := c.relayMode[communityID]
	if byPeer == nil {
		byPeer = map[string]bool{}
		c.relayMode[communityID] = byPeer
	}
	byPeer[peerID] = true
}

// clearRelayModeLocked clears one community's relay fallback for a peer.
// The caller must hold c.mu for writing.
func (c *Client) clearRelayModeLocked(peerID, communityID string) {
	byPeer := c.relayMode[communityID]
	if byPeer == nil {
		return
	}
	delete(byPeer, peerID)
	if len(byPeer) == 0 {
		delete(c.relayMode, communityID)
	}
}

// clearRelayModeForPeerLocked removes every fallback flag for a peer after its
// only direct session disappears. Another community can then dial it again.
// The caller must hold c.mu for writing.
func (c *Client) clearRelayModeForPeerLocked(peerID string) {
	for communityID := range c.relayMode {
		c.clearRelayModeLocked(peerID, communityID)
	}
}

// noteDialFailureLocked records a failed dial without disabling a healthy
// session for the same peer and community. It returns true when that session
// already exists; callers then skip the relay fallback for this attempt.
// The caller must hold c.mu for writing.
func (c *Client) noteDialFailureLocked(peerID, communityID string) bool {
	if c.conns[peerID] != nil && c.linkCommunity[peerID] == communityID {
		c.clearRelayModeLocked(peerID, communityID)
		return true
	}
	c.setRelayModeLocked(peerID, communityID)
	return false
}

// setLinkCommunityLocked records the community used for a direct/profile path.
// It never changes the metadata of an installed direct connection:
// the connection's community is what makes its frames safe to route. The caller
// must hold c.mu for writing.
func (c *Client) setLinkCommunityLocked(peerID, communityID string) {
	if peerID == "" || communityID == "" {
		return
	}
	if _, direct := c.conns[peerID]; direct {
		return
	}
	if c.linkCommunity == nil {
		c.linkCommunity = make(map[string]string)
	}
	c.linkCommunity[peerID] = communityID
}

// installDirectConnLocked atomically installs one direct connection for a peer.
// A peer may have only one direct link at a time; a second community must use
// its encrypted relay path instead of replacing the first community's session.
// The caller must hold c.mu for writing.
func (c *Client) installDirectConnLocked(peerID, communityID string, sec *session.SecureConn) bool {
	if peerID == "" || communityID == "" || sec == nil {
		return false
	}
	if _, exists := c.conns[peerID]; exists {
		return false
	}
	if c.conns == nil {
		c.conns = make(map[string]*session.SecureConn)
	}
	if c.linkCommunity == nil {
		c.linkCommunity = make(map[string]string)
	}
	// Set the community before publishing the connection, so no other goroutine
	// can observe a direct session with stale or missing routing metadata.
	c.linkCommunity[peerID] = communityID
	c.conns[peerID] = sec
	c.clearRelayModeLocked(peerID, communityID)
	c.noteKnownMemberLocked(communityID, peerID, time.Now())
	return true
}

// peerAdmittedLocked reports whether peerID is in the current server-provided
// member list for communityID. The caller must hold c.mu for reading or writing.
func (c *Client) peerAdmittedLocked(peerID, communityID string) bool {
	if peerID == "" || communityID == "" {
		return false
	}
	for _, peer := range c.peers[communityID] {
		if peer.PeerID == peerID {
			return true
		}
	}
	return false
}

// peerCurrentlyAdmitted rechecks admission without holding c.mu during network
// I/O. Callers use it immediately before a relay send.
func (c *Client) peerCurrentlyAdmitted(peerID, communityID string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.peerAdmittedLocked(peerID, communityID)
}

// installAdmittedDirectConnLocked installs a new direct session only while a
// full server list is fresh and the peer is currently listed as a member of
// the session's community. Existing sessions use directMessageCurrentLocked
// instead, so a failed refresh does not tear them down.
// The caller must hold c.mu for writing.
func (c *Client) installAdmittedDirectConnLocked(peerID, communityID string, sec *session.SecureConn) bool {
	if !c.newSessionAllowedLocked(peerID, communityID) {
		return false
	}
	return c.installDirectConnLocked(peerID, communityID, sec)
}

// revokeDirectConnLocked removes the direct session owned by communityID and
// returns it so the caller can close it after releasing c.mu.
// The caller must hold c.mu for writing.
func (c *Client) revokeDirectConnLocked(peerID, communityID string) *session.SecureConn {
	if c.linkCommunity[peerID] != communityID {
		return nil
	}
	sec := c.conns[peerID]
	delete(c.conns, peerID)
	c.clearRelayModeForPeerLocked(peerID)
	return sec
}

// removeDirectConnLocked removes only the connection that this message loop
// owns. An older loop must not delete a replacement installed by a new handshake.
// It reports whether this loop actually removed a session, so its cleanup cannot
// interrupt downloads belonging to a replacement. The caller holds c.mu for writing.
func (c *Client) removeDirectConnLocked(peerID, communityID string, sec *session.SecureConn) bool {
	if c.conns[peerID] != sec || c.linkCommunity[peerID] != communityID {
		return false
	}
	delete(c.conns, peerID)
	c.clearRelayModeForPeerLocked(peerID)
	return true
}

// directConnForCommunityLocked returns a live direct session only when its
// routing metadata and the sender's current admission agree on communityID.
// The caller must hold c.mu for reading or writing.
func (c *Client) directConnForCommunityLocked(peerID, communityID string) *session.SecureConn {
	if peerID == "" || communityID == "" || c.linkCommunity[peerID] != communityID || c.relayModeFor(peerID, communityID) {
		return nil
	}
	if !c.peerAdmittedLocked(peerID, communityID) {
		return nil
	}
	return c.conns[peerID]
}

// directMessageCurrentLocked reports whether this message loop still owns the
// direct session and the peer is currently admitted to its community.
// The caller must hold c.mu for reading or writing.
func (c *Client) directMessageCurrentLocked(peerID, communityID string, sec *session.SecureConn) bool {
	return sec != nil && c.conns[peerID] == sec && c.directConnForCommunityLocked(peerID, communityID) == sec
}

// directFrameAllowedLocked reports whether a frame may use the supplied direct
// session. A nil session is the compatibility path for relay frames and focused
// tests; network direct dispatch always supplies the session that carried it.
// The caller holds c.mu for reading or writing.
func (c *Client) directFrameAllowedLocked(peerID, communityID string, sec *session.SecureConn) bool {
	return sec == nil || c.directMessageCurrentLocked(peerID, communityID, sec)
}

// transferConnectionKey namespaces a peer by community. The unqualified form
// is retained for old queue tests whose rows have no community stamp.
func transferConnectionKey(peerID, communityID string) string {
	if communityID == "" {
		return peerID
	}
	return communityID + "|" + peerID
}

type Download struct {
	CommunityID string `json:"community_id,omitempty"`
	Name        string `json:"name"`
	Hash        string `json:"hash,omitempty"`
	PeerID      string `json:"peer_id"`
	Sources     int    `json:"sources,omitempty"` // merged multi-source row; omitted for one source
	Offset      int64  `json:"offset"`
	Total       int64  `json:"total"`
	Speed       int64  `json:"speed"`  // bytes/s over the last speed window; 0 until the first window closes
	Status      string `json:"status"` // "queued", "active", "paused", "done", "error"
	Path        string `json:"path"`
	Started     int64  `json:"started"`
	LastData    int64  `json:"last_data"`
	// speedAt and speedOff open the current measurement window.
	// lastByte is the arrival time of the latest block, used to hide a stale speed.
	speedAt  time.Time
	speedOff int64
	lastByte time.Time
	// End is the exclusive offset of a partial request. Zero means read through EOF.
	End int64 `json:"-"`
	// Start is the first byte of that range. A single-source row starts at 0.
	Start int64 `json:"-"`
	// Group joins the per-peer rows of one multi-source download. Empty for an
	// ordinary single-source row; it is local state and is never sent to the UI.
	Group string `json:"-"`
	// GroupSize is the number of source rows in that logical download. It lets
	// completion fail closed if history trimming ever removes a required row.
	GroupSize int `json:"-"`
	// RangeDone means this source has delivered its complete range while the
	// other sources are still pending. The row is paused locally and occupies no
	// transfer slot; it is not a completed file until the whole group finishes.
	RangeDone bool `json:"-"`
	// Length is the upload range. Zero means through EOF.
	Length int64 `json:"-"`
	// LocalPath is the file an upload reads. It is not sent to the browser.
	LocalPath string `json:"-"`
	// LocalRoot and LocalName identify the configured share and relative file
	// used for a no-follow open. They are local state, never browser data.
	LocalRoot string `json:"-"`
	LocalName string `json:"-"`
	// LocalMtime and LocalHash pin the metadata and content checked when the
	// upload was queued. They are local state, never browser data.
	LocalMtime int64  `json:"-"`
	LocalHash  string `json:"-"`
	// QueuedAt orders the waiting list. A paused transfer is skipped, not a roadblock.
	QueuedAt int64 `json:"-"`
	// Gen identifies one send of an upload. A newer GET retires the previous send.
	Gen int64 `json:"-"`
}

type SearchHit struct {
	CommunityID string `json:"community_id,omitempty"`
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	Hash        string `json:"hash"`
	PeerID      string `json:"peer_id"`
	Local       bool   `json:"local,omitempty"`
	Seen        bool   `json:"seen,omitempty"` // copied from a recent server index, not a live offer
	Path        string `json:"path,omitempty"` // only set for a file indexed on this computer
}

type ChatMsg struct {
	From           string              `json:"from"`
	CommunityID    string              `json:"community_id,omitempty"` // community that owns this message; empty for global local bot history
	Name           string              `json:"name,omitempty"`         // nickname at send time; wall readers keep it offline
	NameHostile    bool                `json:"name_hostile,omitempty"` // historical name needed reception sanitization
	Text           string              `json:"text"`
	TS             int64               `json:"ts"`
	PM             bool                `json:"pm"`
	Peer           string              `json:"peer,omitempty"`
	Reported       bool                `json:"reported,omitempty"`
	Reports        int                 `json:"reports,omitempty"`
	Reactions      map[string][]string `json:"reactions,omitempty"` // emoji shortcode -> peer ids
	Pending        bool                `json:"pending,omitempty"`   // shown locally, not yet in the server chain
	Rec            string              `json:"rec,omitempty"`       // server record hash, when this post was appended
	DeliveryID     string              `json:"delivery_id,omitempty"`
	DeliveryStatus string              `json:"delivery_status,omitempty"`
}

type PeerView struct {
	PeerID         string   `json:"peer_id"`
	Endpoint       string   `json:"endpoint"`
	PublicEndpoint string   `json:"public_endpoint,omitempty"`
	PublicIP       string   `json:"public_ip,omitempty"`
	Name           string   `json:"name,omitempty"`
	NameHostile    bool     `json:"-"` // presence name needed reception sanitization
	LastSeen       int64    `json:"last_seen"`
	Version        string   `json:"-"`
	Compat         int      `json:"-"`
	CompatKnown    bool     `json:"-"` // false when the server omitted the claim
	KnownEndpoints []string `json:"-"` // hints from the encrypted cache, used only after fresh admission
}
