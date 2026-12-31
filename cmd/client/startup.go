package main

import (
	"crypto/rand"
	"encoding/hex"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"time"

	"f2f/internal/client"
	"f2f/internal/files"
	"f2f/internal/protocol"
	"f2f/internal/session"
	"f2f/internal/update"
)

// NewClient creates a client with a fresh identity and default config.
func NewClient() (*Client, error) {
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		return nil, err
	}
	// A fresh UI instance ID lets an already open page detect a client restart.
	// It is deliberately independent of the persistent peer identity.
	var uiInstance [16]byte
	if _, err := rand.Read(uiInstance[:]); err != nil {
		return nil, err
	}
	return &Client{
		identity:       id,
		uiInstanceID:   hex.EncodeToString(uiInstance[:]),
		handshakeSlots: make(chan struct{}, maxPeerHandshakes),
		config: Config{
			ServerURL:     "http://localhost:8080",
			Communities:   []CommunityConfig{},
			SharedDirs:    []SharedDir{},
			DownloadDir:   defaultDownloadDir(),
			ListenAddr:    "0.0.0.0:0",
			Language:      "fr_FR",
			GitRemote:     defaultGitRemote,
			UpdateChannel: update.ChannelStable,
		},
		peers:                      make(map[string][]PeerView),
		knownPeers:                 make(map[string]map[string]KnownPeer),
		knownMembers:               make(map[string]map[string]time.Time),
		directoryEpoch:             make(map[string][]directoryEpochPeer),
		directoryPresent:           make(map[string]map[string]directoryPresence),
		directoryHeard:             make(map[string]map[string]directoryPresence),
		directoryReplyAt:           make(map[string]map[string]time.Time),
		directoryVouch:             make(map[string]map[string]map[string]bool),
		directoryQueryAt:           make(map[string]time.Time),
		lanPeers:                   make(map[string]lanHint),
		lanRates:                   make(map[string]lanSourceRate),
		peerMiss:                   make(map[string]map[string]int),
		peerListOK:                 make(map[string]bool),
		peerListAt:                 make(map[string]time.Time),
		serverSight:                make(map[string]map[string]time.Time),
		serverSightReplyAt:         make(map[string]time.Time),
		serverSightAskAt:           make(map[string]time.Time),
		admissionRefresh:           make(map[string]chan struct{}),
		admissionRefreshAt:         make(map[string]time.Time),
		dialRetryAt:                make(map[string]time.Time),
		directStop:                 make(map[string]string),
		directClosedAt:             make(map[string]time.Time),
		profiles:                   make(map[string]map[string]peerProfile),
		profileAt:                  make(map[string]map[string]time.Time),
		profileSent:                make(map[string]map[string]string),
		linkCommunity:              make(map[string]string),
		conns:                      make(map[string]*session.SecureConn),
		dialing:                    make(map[string]bool),
		relayMode:                  make(map[string]map[string]bool),
		muted:                      make(map[string]bool),
		chat:                       make(map[string][]ChatMsg),
		wall:                       make(map[string][]ChatMsg),
		communityItems:             make(map[communityItemScope][]communityItemUI),
		communityItemCounts:        make(map[communityItemScope]int),
		communityItemVotes:         make(map[communityItemScope][]communityItemVoteUI),
		communityItemReactions:     make(map[communityItemScope][]communityItemReactionUI),
		communityItemReports:       make(map[communityItemScope][]protocol.CommunityItemReport),
		communityItemArchiveLoaded: make(map[communityItemScope]bool),
		fileIdx:                    make(map[string]files.FileMeta),
		trigramIdx:                 make(map[string][]string),
		nameIdx:                    make(map[string][]files.FileMeta),
		downloads:                  make(map[string]*Download),
		uploads:                    make(map[string]*Download),
		searchResults:              make(map[string][]SearchHit),
		searchSeen:                 make(map[string]time.Time),
		wallLoading:                make(map[string]bool),
		wallSum:                    make(map[string][32]byte),
		creatorOf:                  make(map[string]bool),
		filterWords:                true,
		peerScores:                 make(map[string]int64),
		gitAutoWake:                make(chan struct{}, 1),
		pm:                         make(map[string][]ChatMsg),
		seenDeliveries:             make(map[string]time.Time),
	}, nil
}

// localUIAddr is the loopback address of the web interface.
const localUIAddr = "127.0.0.1:1337"

// launchBrowser starts the system opener. Tests replace it so they do not
// start a real browser.
var launchBrowser = openBrowser

// uiURL is the address of the local web interface.
// The access token is included when one has been stored.
func (c *Client) uiURL() string {
	c.mu.RLock()
	token := c.config.UIToken
	c.mu.RUnlock()
	if token == "" {
		return "http://" + localUIAddr + "/"
	}
	return "http://" + localUIAddr + "/?token=" + token
}

// openLocalUI opens the local web interface from the Windows or macOS tray menu.
// The log line names the action and omits the access token.
func (c *Client) openLocalUI() {
	log.Println("open UI")
	launchBrowser(c.uiURL())
}

// openBrowser asks the operating system to open url in the default browser.
// A missing opener is ignored: the address stays in the log and in f2f-ui.url.
func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "linux", "freebsd":
		cmd = exec.Command("xdg-open", url)
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		return
	}
	cmd.Stdout = nil
	cmd.Stderr = nil
	_ = cmd.Start() // best effort
}

// main starts the local client, its peer listener, and the web interface.
func main() {
	daemon := flag.Bool("daemon", false, "run in background with tray icon")
	debug := flag.Bool("debug", false, "log HTTP diagnostics and force avatar cache refresh")
	flag.Parse()
	debugLogging = *debug
	client.SetMutationDebug(*debug)

	c, err := NewClient()
	if err != nil {
		log.Fatal(err)
	}
	client.SetRejoin(c.rejoinCommunity)

	if err := c.loadConfig(); err != nil && !os.IsNotExist(err) {
		log.Printf("load config: %v", err)
	}
	c.loadStoredUpdatePolicy()
	c.loadProfiles()
	if err := c.loadChatOutbox(); err != nil {
		log.Printf("load pending chat messages: %v", err)
	}
	if err := c.loadKnownPeers(); err != nil {
		log.Printf("load known peers: %v", err)
	}
	if err := c.loadKnownMembers(); err != nil {
		log.Printf("load known members: %v", err)
	}
	if err := c.loadDirectoryEpoch(); err != nil {
		log.Printf("load directory epoch: %v", err)
	}
	c.ensureDownloadDir()

	args := flag.Args()
	if len(args) >= 2 {
		c.addCommunity(args[0], args[1])
		log.Printf("joined community %s", args[0])
	}

	c.fetchClientPorts()
	if err := c.startListener(); err != nil {
		log.Fatal(err)
	}
	c.logStartupConfig()
	log.Printf("listener OK, starting UI...")

	// UI first — never block on indexing or server contact before the user can see the URL
	mux := http.NewServeMux()
	mux.HandleFunc("/", c.handleUI)
	mux.HandleFunc("/voice", c.handleUI)
	mux.HandleFunc("/voice/config", c.handleUI)
	mux.HandleFunc("/voice/signals", c.handleUI)
	mux.HandleFunc("/voice/room", c.handleUI)
	mux.HandleFunc("/chat", c.handleUI)
	mux.HandleFunc("/wall", c.handleUI)
	mux.HandleFunc("/wall-delete", c.handleUI)
	mux.HandleFunc("/wall-ignore", c.handleUI)
	mux.HandleFunc("/wall-react", c.handleUI)
	mux.HandleFunc("/wall-report", c.handleUI)
	mux.HandleFunc("/community-items-create", c.handleUI)
	mux.HandleFunc("/community-items-action", c.handleUI)
	mux.HandleFunc("/community-items-report", c.handleUI)
	mux.HandleFunc("/community-items-vote", c.handleUI)
	mux.HandleFunc("/community-items-react", c.handleUI)
	mux.HandleFunc("/community-items-ignore", c.handleUI)
	mux.HandleFunc("/community-items-archives", c.handleUI)
	mux.HandleFunc("/community-items-refresh", c.handleUI)
	mux.HandleFunc("/send", c.handleUI)
	mux.HandleFunc("/manual", c.handleUI)
	mux.HandleFunc("/search", c.handleUI)
	mux.HandleFunc("/search-results", c.handleUI)
	mux.HandleFunc("/downloads", c.handleUI)
	mux.HandleFunc("/download", c.handleUI)
	mux.HandleFunc("/download-control", c.handleUI)
	mux.HandleFunc("/open-location", c.handleUI)
	mux.HandleFunc("/add-community", c.handleUI)
	mux.HandleFunc("/add-dir", c.handleUI)
	mux.HandleFunc("/download-dir", c.handleUI)
	mux.HandleFunc("/connect", c.handleUI)
	mux.HandleFunc("/invite-file", c.handleUI)
	mux.HandleFunc("/import-invite", c.handleUI)
	mux.HandleFunc("/mute", c.handleUI)
	mux.HandleFunc("/settings", c.handleUI)
	mux.HandleFunc("/nickname", c.handleUI)
	mux.HandleFunc("/description", c.handleUI)
	mux.HandleFunc("/index-pause", c.handleUI)
	mux.HandleFunc("/reindex", c.handleUI)
	mux.HandleFunc("/set-server", c.handleUI)
	mux.HandleFunc("/set-language", c.handleUI)
	mux.HandleFunc("/upload-template", c.handleUI)
	mux.HandleFunc("/set-template", c.handleUI)
	mux.HandleFunc("/templates", c.handleUI)
	mux.HandleFunc("/template-preview", c.handleUI)
	mux.HandleFunc("/template-ignore", c.handleUI)
	mux.HandleFunc("/git-update", c.handleUI)
	mux.HandleFunc("/git-auto", c.handleUI)
	mux.HandleFunc("/update-channel", c.handleUI)
	mux.HandleFunc("/backup-offer", c.handleUI)
	mux.HandleFunc("/backup-request", c.handleUI)
	mux.HandleFunc("/server-info", c.handleUI)
	mux.HandleFunc("/avatar", c.handleUI)
	mux.HandleFunc("/avatar-catalog", c.handleUI)
	mux.HandleFunc("/avatar-face", c.handleUI)
	mux.HandleFunc("/prepare-image", c.handleUI)
	mux.HandleFunc("/wall-older", c.handleUI)
	mux.HandleFunc("/bot", c.handleUI)
	mux.HandleFunc("/mod", c.handleUI)
	mux.HandleFunc("/leave", c.handleUI)
	mux.HandleFunc("/hook", c.handleUI)
	mux.HandleFunc("/mod-policy", c.handleUI)
	mux.HandleFunc("/wall-post", c.handleUI)
	mux.HandleFunc("/word-filter", c.handleUI)
	mux.HandleFunc("/terms-accept", c.handleUI)
	mux.HandleFunc("/transfer", c.handleUI)

	if err := c.ensureUIToken(); err != nil {
		log.Fatalf("cannot create UI access token: %v", err)
	}
	uiURL := c.uiURL()

	// Write next to the binary so it's easy to find
	urlPath := statePath("f2f-ui.url")
	if err := os.WriteFile(urlPath, []byte(uiURL+"\n"), 0600); err != nil {
		log.Printf("warning: cannot write %s: %v", urlPath, err)
	} else {
		log.Printf("URL written to %s", urlPath)
	}

	log.Printf("========================================")
	log.Printf("web UI: http://%s/", localUIAddr)
	log.Printf("========================================")
	log.Printf("peer_id=%s", c.identity.ID)

	uiLn, err := net.Listen("tcp", localUIAddr)
	if err != nil {
		log.Fatalf("cannot bind UI on %s: %v (port already in use?)", localUIAddr, err)
	}
	// Local walls must be in memory before the first sync, otherwise an empty
	// server answer is all the interface has.
	c.loadWalls()

	go http.Serve(uiLn, mux)

	if len(c.config.Communities) == 0 {
		openBrowser(uiURL)
	}

	// Background work after UI is up
	go c.gitAutoLoop()
	go c.heartbeatLoop()
	go c.signalLoop()
	go c.voiceLoop()
	go c.peerEventLoop()
	go c.lanDiscoveryLoop()
	go c.communityItemInitialRefresh()
	go c.watchSharedDirs()
	if c.loadIndex() {
		go func() {
			c.mu.RLock()
			incomplete := c.indexIncomplete
			c.mu.RUnlock()
			if incomplete && !c.indexPaused.Load() {
				c.reindexIncremental()
			}
			c.pushIndexesAtStart()
		}()
	} else if !c.indexPaused.Load() {
		go func() {
			c.reindex()
			c.pushIndexes()
		}()
	}

	if *daemon {
		runTray(c)
	} else {
		select {}
	}
}
