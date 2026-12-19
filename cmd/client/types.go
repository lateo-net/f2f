package main

import (
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"f2f/internal/files"
	"f2f/internal/protocol"
	"f2f/internal/session"

	"golang.org/x/time/rate"
)

type CommunityConfig struct {
	Name   string `json:"name"`
	Secret string `json:"secret"`
	ID     string `json:"id"`
}

type SharedDir struct {
	Path      string `json:"path"`
	Community string `json:"community,omitempty"` // empty = all communities; otherwise restricted to this community name or ID
}

// serverHTTPTimeout is how long the client waits for a short server reply.
// Shared hosting and the public internet often answer GET /v1/info in more
// than three seconds. A tighter wait marked the link down while the server
// was still answering. The client cap stays above this wait.
const serverHTTPTimeout = 16 * time.Second

// httpClient is used for all server calls. Timeout avoids hanging the UI.
var httpClient = &http.Client{Timeout: 32 * time.Second}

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
	RecentPeers       map[string]string `json:"recent_peers"`
	Avatar            string            `json:"avatar"`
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
	IndexPaused       bool              `json:"index_paused,omitempty"`
	GitRemote         string            `json:"git_remote,omitempty"`
	GitBranch         string            `json:"git_branch,omitempty"`
	GitAutoCheck      bool              `json:"git_auto_check,omitempty"`
	GitAutoInstall    bool              `json:"git_auto_install,omitempty"`
	PersistChatOutbox bool              `json:"persist_chat_outbox,omitempty"`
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
	mu               sync.RWMutex
	identity         *protocol.PeerIdentity
	config           Config
	peers            map[string][]PeerView
	profiles         map[string]peerProfile // peer -> name and picture, kept after they leave
	profileAt        map[string]time.Time   // peer -> last profile accepted
	profileSent      map[string]string      // peer -> hash of the profile last sent
	linkCommunity    map[string]string      // peer -> community used to reach them
	profileRev       uint64                 // bumps when a stored name or picture changes
	templateDropKey  string                 // last duplicate set already sent to the server
	templateStamp    string                 // id and stylesheet hash of the appearance on screen
	templateCheckMu  sync.Mutex             // one active-theme check at a time
	themeRev         string                 // last theme-version revision already compared
	themeRevWanted   string                 // latest revision the server announced
	themeRevBusy     bool                   // one theme-version read at a time
	sawThemeRev      bool                   // server announced a theme revision
	themeListAsked   bool                   // startup theme list request already logged
	themeRevLogged   bool                   // startup theme revision already logged
	templateListMu   sync.Mutex             // one remote theme-list read at a time
	templateListBusy bool                   // a theme-list read is already running
	templateListDone chan struct{}          // closed when that read finishes
	templateListBody []byte                 // last theme-list reply, reused by a waiting caller
	conns            map[string]*session.SecureConn
	dialing          map[string]bool // community + peer keys currently being connected
	relayMode        map[string]bool
	muted            map[string]bool
	chat             map[string][]ChatMsg
	wall             map[string][]ChatMsg
	fileIdx          map[string]files.FileMeta
	trigramIdx       map[string][]string // trigram -> file names
	downloads        map[string]*Download
	uploads          map[string]*Download
	searchResults    map[string][]SearchHit
	networkIdx       map[string][]networkFile // community id -> names from the server index
	networkIdxAt     map[string]time.Time
	chatOutbox       []ChatDelivery
	seenDeliveries   map[string]time.Time
	outboxSaveMu     sync.Mutex
	indexPushMu      sync.Mutex           // serializes the record of what was last uploaded
	indexRefreshAt   map[string]time.Time // community|kind -> last upload started because the server asked
	wallAnnounced    map[string]string    // community -> wall revision last seen on presence
	wallSynced       map[string]string    // community -> revision of the last successful download
	sawWallRev       bool                 // presence carried a wall revision
	signalWait       map[string]bool      // community -> server has a signal queued
	signalBusy       map[string]bool      // community -> a signal read is already running
	sawSignalHint    bool                 // presence carried the signal flag
	searchStatus     string
	searchQuery      string
	searchKind       string
	searchUntil      time.Time
	searchSeen       map[string]time.Time
	lastUISearch     time.Time
	lastGitUpdate    time.Time
	lastGitCheck     time.Time
	gitCheckNote     string
	gitCheckStatus   string
	gitInstallAt     time.Time
	gitInstallRetry  bool
	gitAutoWake      chan struct{}
	peerScores       map[string]int64
	rateGlobal       *rate.Limiter
	rateGlobalBps    int64 // byte rate of rateGlobal; rebuilt when the cap changes
	ratePerPeer      map[string]*rate.Limiter
	ln               net.Listener
	listenMu         sync.Mutex          // serializes the peer listener bind and a later rebind
	clientPorts      protocol.PortRanges // empty: the server has not restricted peer ports
	peerEventsHold   bool                // server keeps GET /v1/peer-events open; false until /v1/info says so
	pm               map[string][]ChatMsg
	serverOK         bool
	serverDetail     string
	serverChecked    time.Time
	serverLink       string // server address of the last /v1/info probe, for the link log
	serverLatency    time.Duration
	reviewReported   bool
	ollamaOn         bool // server has an Ollama-compatible endpoint configured
	ollamaUp         bool // that endpoint has answered
	ollamaExpert     bool // server administrator configured an optional expert profile
	moderator        bool
	creatorOf        map[string]bool
	modPolicy        map[string]communityPolicy
	wallModOnly      map[string]bool     // community -> members cannot publish
	wallBanned       map[string]bool     // community -> this client cannot publish
	wallBannedPeers  map[string][]string // community -> peers whose posting privilege is revoked
	wallAuthor       map[string]string   // community -> moderator peer id
	filterWords      bool                // server default for chat word lists; true until /v1/info says otherwise
	wordFilter       map[string]string   // community -> explicit "on" or "off"; absent follows filterWords
	hookOn           map[string]bool     // last pull: the server still has a workflow address
	hookPulling      atomic.Bool
	indexMemory      string
	indexMemoryPct   int
	indexJobs        int
	indexStarted     time.Time
	indexPaused      atomic.Bool
	wallLoading      map[string]bool
	wallRev          map[string]uint64   // local edits since the process started
	wallAck          map[string]uint64   // revision last confirmed by a server exchange
	wallUp           map[string]bool     // last finished exchange succeeded
	wallSeen         map[string]bool     // an exchange has finished at least once
	wallPushN        map[string]int      // uploads still in flight
	wallSentRev      map[string]uint64   // revision of the last accepted upload
	wallSentSum      map[string][32]byte // ciphertext hash of that upload
	wallHasOlder     map[string]bool     // community -> messages exist before the ones shown
	wallSum          map[string][32]byte // last downloaded tip hash, so an unchanged wall stays quiet
	wallTip          map[string]string   // community -> chain tip the next append must name
	wallQueue        map[string][]wallJob
	wallReports      map[string][]wallReport // community -> newest reports first; local only
	wallSeeded       map[string]bool         // local history already copied onto an empty chain
	wallFlush        sync.Mutex              // one wall upload at a time, including the synchronous leave push
	lastWallReact    time.Time
	termsHash        string // hex SHA-256 from the last /v1/info that also returned a matching text
	termsText        string // public terms for termsHash; empty when the server publishes none
	serverVer        string // last server version logged after an accepted presence
}

type Download struct {
	Name     string `json:"name"`
	PeerID   string `json:"peer_id"`
	Offset   int64  `json:"offset"`
	Total    int64  `json:"total"`
	Speed    int64  `json:"speed"`  // bytes/s over the last speed window; 0 until the first window closes
	Status   string `json:"status"` // "queued", "active", "paused", "done", "error"
	Path     string `json:"path"`
	Started  int64  `json:"started"`
	LastData int64  `json:"last_data"`
	// speedAt and speedOff open the current measurement window.
	// lastByte is the arrival time of the latest block, used to hide a stale speed.
	speedAt  time.Time
	speedOff int64
	lastByte time.Time
	// End is the exclusive offset of a partial request. Zero means read through EOF.
	End int64 `json:"-"`
	// Length is the upload range. Zero means through EOF.
	Length int64 `json:"-"`
	// LocalPath is the file an upload reads. It is not sent to the browser.
	LocalPath string `json:"-"`
	// QueuedAt orders the waiting list. A paused transfer is skipped, not a roadblock.
	QueuedAt int64 `json:"-"`
	// Gen identifies one send of an upload. A newer GET retires the previous send.
	Gen int64 `json:"-"`
}

type SearchHit struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	Hash   string `json:"hash"`
	PeerID string `json:"peer_id"`
	Local  bool   `json:"local,omitempty"`
	Seen   bool   `json:"seen,omitempty"` // copied from a recent server index, not a live offer
	Path   string `json:"path,omitempty"` // only set for a file indexed on this computer
}

type ChatMsg struct {
	From           string              `json:"from"`
	Name           string              `json:"name,omitempty"` // nickname at send time; wall readers keep it offline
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
	PeerID   string `json:"peer_id"`
	Endpoint string `json:"endpoint"`
	Name     string `json:"name,omitempty"`
	LastSeen int64  `json:"last_seen"`
}
