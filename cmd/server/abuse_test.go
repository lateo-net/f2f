//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"f2f/internal/bot"
	"f2f/internal/storage"
	"f2f/internal/version"
)

// TestIndexLevelWarnsBeforeFull checks the 80% warning and the full refusal line.
func TestIndexLevelWarnsBeforeFull(t *testing.T) {
	if level, pct := indexLevel(79, 100); level != "ok" || pct != 79 {
		t.Fatalf("79%%: %s %d", level, pct)
	}
	if level, pct := indexLevel(80, 100); level != "high" || pct != 80 {
		t.Fatalf("80%%: %s %d", level, pct)
	}
	if level, pct := indexLevel(100, 100); level != "full" || pct != 100 {
		t.Fatalf("100%%: %s %d", level, pct)
	}
}

// resetBotResourceCachesForTest prevents one status test from reusing another
// test's resource, Ollama, or SMART snapshots.
func resetBotResourceCachesForTest() {
	resourceStatusCache.mu.Lock()
	resourceStatusCache.value = ""
	resourceStatusCache.updated = time.Time{}
	resourceStatusCache.mu.Unlock()
	ollamaStatusCache.mu.Lock()
	ollamaStatusCache.value = ""
	ollamaStatusCache.updated = time.Time{}
	ollamaStatusCache.mu.Unlock()
	smartStatusCache.mu.Lock()
	smartStatusCache.value = smartSnapshot{}
	smartStatusCache.updated = time.Time{}
	smartStatusCache.mu.Unlock()
}

// TestBotMemorySuggestsPersistWhenHigh checks the reminder shown to the creator
// when in-memory indexes approach the RAM budget.
func TestBotMemorySuggestsPersistWhenHigh(t *testing.T) {
	prevA := readAvailableRAM
	prevT := readTotalRAM
	readAvailableRAM = func() int64 { return 100 }
	readTotalRAM = func() int64 { return 1000 }
	t.Cleanup(func() {
		readAvailableRAM = prevA
		readTotalRAM = prevT
	})
	s := &Server{indexBytes: 80}
	got := s.botIndexMemory()
	if !strings.Contains(got, "Mémoire vive disponible : 100 octets") {
		t.Fatalf("reply should keep the creator-only available-RAM figure, got %q", got)
	}
	if !strings.Contains(got, "100 octets\nIndex de fichiers : 80 octets en mémoire (8 % de la mémoire utilisée)") {
		t.Fatalf("reply should give index bytes on the next line, got %q", got)
	}
	if !strings.Contains(got, "persist_indexes") {
		t.Fatalf("high memory should mention permanent indexes, got %q", got)
	}
	s.persistIndexes = true
	if strings.Contains(s.botIndexMemory(), "persist_indexes") {
		t.Fatal("permanent indexes are already on; no reminder")
	}
}

// TestBotMemoryReservedToCreator checks that only the community creator
// receives the index memory figures.
func TestBotMemoryReservedToCreator(t *testing.T) {
	s := &Server{
		communities: map[string]*Community{
			"cid": {creator: "alice"},
		},
	}
	status := s.handleBotMessage("cid", "alice", "/status", "")
	if !strings.Contains(status, "| Serveur | OK —") || !strings.Contains(status, "Mémoire vive") {
		t.Fatalf("creator status: %q", status)
	}
	if member := s.handleBotMessage("cid", "bob", "/status", ""); strings.Contains(member, "Mémoire vive") {
		t.Fatalf("member status leaked RAM: %q", member)
	}
	s.botMemory = map[string][]string{}
	if mem := s.handleBotMessage("cid", "alice", "/memory", ""); strings.Contains(mem, "Mémoire vive") {
		t.Fatalf("/memory should no longer answer: %q", mem)
	}
	help := s.handleBotMessage("cid", "alice", "/help", "")
	if strings.Contains(help, "/memory") || strings.Contains(help, "/files") || !strings.Contains(help, "/diag") {
		t.Fatalf("help: %q", help)
	}
	if !strings.Contains(help, "Commandes disponibles") {
		t.Fatalf("empty language should stay French: %q", help)
	}
	list := s.handleBotMessage("cid", "alice", "/info api", "")
	if !strings.Contains(list, "/v1/presence") || !strings.Contains(list, "/v1/bot") {
		t.Fatalf("/info api: %q", list)
	}
	if member := s.handleBotMessage("cid", "bob", "/info api", ""); !strings.Contains(member, "/v1/presence") {
		t.Fatalf("member /info api: %q", member)
	}
}

// TestBotStatusReportsHostPressure checks load, low disk, and failed services.
// The reply must not include a path or the raw failure text.
func TestBotStatusReportsHostPressure(t *testing.T) {
	resetBotResourceCachesForTest()
	prevL, prevD := readLoad, readDisk
	t.Cleanup(func() {
		readLoad, readDisk = prevL, prevD
	})
	readLoad = func() (float64, int, bool) { return 4, 2, true }
	readDisk = func(string) (int64, int64, bool) { return 200 << 20, 10 << 30, true }
	dir := t.TempDir()
	st, err := storage.Open(filepath.Join(dir, "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	ol := bot.New("http://ollama.internal:11434", "llama")
	ol.NoteFailure("dial tcp ollama.internal:11434: connection refused")
	s := &Server{
		dataDir:    dir,
		store:      st,
		ollama:     ol,
		blockFails: 1,
	}
	got := s.handleBotMessage("cid", "bob", "/status", "")
	for _, want := range []string{"Charge moyenne | crit (4.0 sur 2 cœurs)", "Disque | crit (98 %)", "Endpoint compatible Ollama | en échec", "base de données", "listes de blocage"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
	if strings.Contains(got, "10.0 Gio") || strings.Contains(got, "restants") {
		t.Fatalf("crit disk should show its coarse percentage, not capacity or remaining bytes, got %q", got)
	}
	if strings.Contains(got, dir) || strings.Contains(got, "ollama.internal") || strings.Contains(got, "connection refused") {
		t.Fatalf("status leaked a path or a raw error: %q", got)
	}
	if strings.Contains(got, "Mémoire vive") {
		t.Fatalf("member status leaked RAM: %q", got)
	}

	readLoad = func() (float64, int, bool) { return 0.2, 4, true }
	readDisk = func(string) (int64, int64, bool) { return 20 << 30, 40 << 30, true }
	prevA, prevT := readAvailableRAM, readTotalRAM
	readAvailableRAM = func() int64 { return 8 << 30 }
	readTotalRAM = func() int64 { return 16 << 30 }
	t.Cleanup(func() {
		readAvailableRAM, readTotalRAM = prevA, prevT
	})
	quiet := &Server{
		dataDir: dir,
		communities: map[string]*Community{
			"cid": {creator: "alice"},
		},
	}
	resetBotResourceCachesForTest()
	creator := quiet.handleBotMessage("cid", "alice", "/status", "")
	if !strings.Contains(creator, "Charge moyenne | ok") || !strings.Contains(creator, "Disque | ok") || !strings.Contains(creator, "Mémoire vive disponible") || strings.Contains(creator, "restants") {
		t.Fatalf("quiet host: %q", creator)
	}
	readLoad = func() (float64, int, bool) { return 3.5, 2, true }
	readDisk = func(string) (int64, int64, bool) { return 6 << 30, 40 << 30, true }
	readAvailableRAM = func() int64 { return 3 << 30 }
	readTotalRAM = func() int64 { return 16 << 30 }
	resetBotResourceCachesForTest()
	warned := quiet.handleBotMessage("cid", "alice", "/status", "")
	if !strings.Contains(warned, "Charge moyenne | warn") || !strings.Contains(warned, "Disque | warn") || !strings.Contains(warned, "Mémoire vive disponible") || strings.Contains(warned, "restants") {
		t.Fatalf("warn should stay coarse, got %q", warned)
	}
	if !strings.Contains(creator, "Services | aucun échec.") || !strings.Contains(creator, "Mémoire vive") {
		t.Fatalf("creator status: %q", creator)
	}
	if !strings.Contains(creator, "| Indicateur | Valeur |") || !strings.Contains(creator, "| Serveur | OK — "+version.Current()) {
		t.Fatalf("version row: %q", creator)
	}
	memAt, svcAt := strings.Index(creator, "Mémoire vive"), strings.Index(creator, "Services")
	if memAt < 0 || svcAt < 0 || memAt > svcAt {
		t.Fatalf("memory should precede services: %q", creator)
	}
	if strings.Contains(strings.Split(creator, "\n")[0], "Ollama") || !strings.Contains(creator, "\n| Endpoint compatible Ollama | désactivé |") {
		t.Fatalf("ollama should be its own line: %q", creator)
	}
	resetBotResourceCachesForTest()
	if member := quiet.handleBotMessage("cid", "bob", "/status", ""); !strings.Contains(member, "Charge moyenne | warn") || strings.Contains(member, "Mémoire vive") {
		t.Fatalf("member status: %q", member)
	}
}

// TestBotHelpFollowsLanguage checks that /help uses the UI locale and ignores anything else.
func TestBotHelpFollowsLanguage(t *testing.T) {
	s := &Server{}
	en := s.handleBotMessage("cid", "alice", "/help", "en_US")
	if !strings.Contains(en, "Available commands") || strings.Contains(en, "Commandes disponibles") {
		t.Fatalf("english help: %q", en)
	}
	if strings.Contains(en, "/memory") || strings.Contains(en, "/files") || !strings.Contains(en, "/diag") {
		t.Fatalf("english help commands: %q", en)
	}
	fr := s.handleBotMessage("cid", "alice", "help", "fr_FR")
	if !strings.Contains(fr, "Commandes disponibles") || strings.Contains(fr, "Available commands") {
		t.Fatalf("french help: %q", fr)
	}
	if got := botLanguage(strings.Repeat("x", 17)); got != "" {
		t.Fatalf("oversized language should be dropped, got %q", got)
	}
	if unknown := s.handleBotMessage("cid", "alice", "/help", "de_DE"); !strings.Contains(unknown, "Commandes disponibles") {
		t.Fatalf("unknown language: %q", unknown)
	}
	s.botMemory = map[string][]string{}
	plain := s.handleBotMessage("cid", "alice", "bonjour", "fr_FR")
	if !strings.Contains(plain, "/help") || strings.Contains(plain, "questions simples") {
		t.Fatalf("fallback should only point at /help, got %q", plain)
	}
	why := s.handleBotMessage("cid", "alice", "pourquoi le partage est refusé", "fr_FR")
	if strings.Contains(why, "Diagnostic") {
		t.Fatalf("a question must not become a diagnostic: %q", why)
	}
	s.botMemory[botStateKey("cid", "alice")] = []string{"User: secret ancien", "Bot: oui"}
	s.botMemory[botStateKey("cid", "bob")] = []string{"User: reste"}
	if got := s.handleBotMessage("cid", "alice", "/clear", "fr_FR"); got != "" {
		t.Fatalf("/clear should not answer: %q", got)
	}
	if _, ok := s.botMemory[botStateKey("cid", "alice")]; ok {
		t.Fatal("/clear should drop this peer's assistant memory")
	}
	if len(s.botMemory[botStateKey("cid", "bob")]) != 1 || s.botMemory[botStateKey("cid", "bob")][0] != "User: reste" {
		t.Fatal("/clear should leave another peer's context in place")
	}
	// A reply that started before /clear must not rebuild the context.
	s.botMemory[botStateKey("cid", "alice")] = []string{"User: secret ancien"}
	epoch := s.botEpoch[botStateKey("cid", "alice")]
	s.forgetAssistantContext("cid", "alice")
	if s.keepBotReply("cid", "alice", "je m'en souviens", epoch) {
		t.Fatal("an in-flight reply should not restore a cleared context")
	}
	if _, ok := s.botMemory[botStateKey("cid", "alice")]; ok {
		t.Fatal("the cleared context should stay empty")
	}
	next := s.handleBotMessage("cid", "alice", "nouveau sujet", "fr_FR")
	if strings.Contains(next, "secret") {
		t.Fatalf("the next reply should not quote the cleared turn: %q", next)
	}
	kept := strings.Join(s.botMemory[botStateKey("cid", "alice")], "\n")
	if strings.Contains(kept, "secret") || strings.Contains(kept, "oui") || !strings.Contains(kept, "nouveau sujet") {
		t.Fatalf("the next prompt context should be only the new turn, got %q", kept)
	}
}

// TestBotContextIsScopedByCommunity verifies that clearing one community's
// assistant history cannot erase another community's context for the same peer.
func TestBotContextIsScopedByCommunity(t *testing.T) {
	s := &Server{}
	s.rememberUserTurn("cid-a", "alice", "secret")
	s.rememberUserTurn("cid-b", "alice", "public")
	s.forgetAssistantContext("cid-a", "alice")
	if _, ok := s.botMemory[botStateKey("cid-a", "alice")]; ok {
		t.Fatal("cleared community context was retained")
	}
	got := s.botMemory[botStateKey("cid-b", "alice")]
	if len(got) != 1 || got[0] != "User: public" {
		t.Fatalf("other community context changed: %v", got)
	}
}

// TestBotDiagReportsFreshness counts a recent heartbeat and a late one.
func TestBotDiagReportsFreshness(t *testing.T) {
	now := time.Now().Unix()
	s := &Server{
		communities: map[string]*Community{
			"cid": {peers: map[string]*PeerInfo{
				"alicealice": {PeerID: "alicealice", Endpoint: "10.0.0.2:9", LastSeen: now - 2},
				"bobbobbobb": {PeerID: "bobbobbobb", Endpoint: "10.0.0.3:9", LastSeen: now - 40},
			}},
		},
	}
	got := s.botDiag("cid", "alicealice")
	if !strings.Contains(got, "| Indicateur | Valeur |") || !strings.Contains(got, "10.0.0.2:9") || !strings.Contains(got, "il y a 2 s") {
		t.Fatalf("self: %q", got)
	}
	if !strings.Contains(got, "1 récente(s), 1 en retard") {
		t.Fatalf("counts: %q", got)
	}
}

// TestIsCreatorUsesStoredRow checks the creator memory text against the database
// when the community has not been loaded into memory yet.
func TestIsCreatorUsesStoredRow(t *testing.T) {
	st, err := storage.Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.CreateCommunity("cid", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := st.SetCreator("cid", "alice"); err != nil {
		t.Fatal(err)
	}
	s := &Server{store: st}
	if !s.isCreator("cid", "alice") {
		t.Fatal("stored creator should be recognized")
	}
	if s.isCreator("cid", "bob") {
		t.Fatal("another peer is not the creator")
	}
	if got := s.handleBotMessage("cid", "alice", "/status", ""); !strings.Contains(got, "Mémoire vive") {
		t.Fatalf("creator reply: %q", got)
	}
}

// TestIndexBudgetFollowsAvailableRAM checks the half-of-available formula.
func TestIndexBudgetFollowsAvailableRAM(t *testing.T) {
	if got := indexBudget(1000, 0); got != 500 {
		t.Fatalf("fresh budget = %d", got)
	}
	// Once 400 bytes are held, a mock OS that still reports 1000 leaves room,
	// but not enough for another 400.
	if got := indexBudget(1000, 400); got != 700 {
		t.Fatalf("budget with indexes held = %d", got)
	}
}

// TestPutIndexFollowsRAMAndClientCap checks that one community stores at most
// one index per allowed client, and that the bytes stay inside the RAM budget.
func TestPutIndexFollowsRAMAndClientCap(t *testing.T) {
	prev := readAvailableRAM
	readAvailableRAM = func() int64 { return 1000 }
	t.Cleanup(func() { readAvailableRAM = prev })

	s := &Server{maxClients: 2}
	c := &Community{indexes: map[string][]byte{}, indexTS: map[string]int64{}}
	if code := s.putIndex(c, "cid", "a", bytes.Repeat([]byte{1}, 400)); code != 0 {
		t.Fatalf("400 bytes should fit in a 500-byte budget, got %d", code)
	}
	if code := s.putIndex(c, "cid", "b", bytes.Repeat([]byte{2}, 400)); code == 0 {
		t.Fatal("a second 400-byte index should exceed the RAM budget")
	}
	if code := s.putIndex(c, "cid", "a", []byte{9}); code != 0 {
		t.Fatalf("replacing a smaller index should fit, got %d", code)
	}
	s.indexBytes = 0
	c.indexes = map[string][]byte{}
	c.indexTS = map[string]int64{}
	for _, peer := range []string{"a", "b"} {
		if code := s.putIndex(c, "cid", peer, []byte{1}); code != 0 {
			t.Fatalf("index for %s should fit, got %d", peer, code)
		}
	}
	if code := s.putIndex(c, "cid", "c", []byte{1}); code == 0 {
		t.Fatal("a third client should be refused when two are allowed")
	}
}

// TestLeaveOpensClaimAndTransfer checks that a member can leave without
// clearing the role, that only the creator can hand it to someone online,
// and that /claim works once the creator has left.
func TestLeaveOpensClaimAndTransfer(t *testing.T) {
	st, err := storage.Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	const (
		cid   = "abcdef0123456789"
		alice = "aaaaaaaaaaaaaaaa"
		bob   = "bbbbbbbbbbbbbbbb"
		carol = "cccccccccccccccc"
		dave  = "dddddddddddddddd"
	)
	if err := st.CreateCommunity(cid, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := st.SetCreator(cid, alice); err != nil {
		t.Fatal(err)
	}
	ok, err := st.PutFileIndex(cid, alice, []byte("idx"), 8)
	if err != nil || !ok {
		t.Fatalf("put index ok %v err %v", ok, err)
	}
	s := &Server{store: st, communities: map[string]*Community{}}
	c, err := s.loadCommunity(cid)
	if err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	c.peers[alice] = &PeerInfo{PeerID: alice, LastSeen: time.Now().Unix()}
	c.peers[bob] = &PeerInfo{PeerID: bob, LastSeen: time.Now().Unix()}
	c.peers[dave] = &PeerInfo{PeerID: dave, LastSeen: time.Now().Unix()}
	c.indexes[alice] = []byte("idx")
	c.banned[carol] = true
	c.mu.Unlock()
	s.indexBytes = 3

	if err := s.leavePeer(cid, dave); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetCreator(cid); got != alice {
		t.Fatalf("a member leaving should keep the creator, got %q", got)
	}
	if err := s.leavePeer(cid, carol); err != nil {
		t.Fatalf("a banned member should still be able to leave: %v", err)
	}
	if err := s.transferCreator(cid, bob, alice); err == nil {
		t.Fatal("a member must not transfer the role")
	}
	if err := s.transferCreator(cid, alice, carol); err == nil {
		t.Fatal("an offline peer must not receive the role")
	}
	if err := s.transferCreator(cid, alice, bob); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetCreator(cid); got != bob {
		t.Fatalf("creator after transfer: %q", got)
	}
	if err := s.leavePeer(cid, bob); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetCreator(cid); got != "" {
		t.Fatalf("creator should be open after they leave, got %q", got)
	}
	if reply := s.botClaim(cid, alice); !strings.Contains(reply, "Tu es maintenant") {
		t.Fatalf("claim: %q", reply)
	}
	if reply := s.botClaim(cid, bob); !strings.Contains(reply, "déjà un modérateur") {
		t.Fatalf("second claim: %q", reply)
	}
	if err := s.leavePeer(cid, alice); err != nil {
		t.Fatal(err)
	}
	if s.indexBytes != 0 {
		t.Fatalf("index bytes after the owner leaves: %d", s.indexBytes)
	}
	got, err := st.FileIndex(cid, alice)
	if err != nil || got != nil {
		t.Fatalf("stored index should be gone: blob=%q err=%v", got, err)
	}
}

// TestPeerJoinPushesOnce checks that a first presence and a rename are pushed,
// and that a heartbeat with the same endpoint and name is not.
func TestPeerJoinPushesOnce(t *testing.T) {
	const (
		cid  = "abcdef0123456789"
		peer = "aaaaaaaaaaaaaaaa"
	)
	c := &Community{peers: map[string]*PeerInfo{}, peerWake: make(chan struct{})}
	s := &Server{communities: map[string]*Community{cid: c}}
	s.notePeer(c, cid, &PeerInfo{PeerID: peer, Endpoint: "10.0.0.1:1", Name: "Ada"})
	s.notePeer(c, cid, &PeerInfo{PeerID: peer, Endpoint: "10.0.0.1:1", Name: "Ada", LastSeen: 2})
	c.mu.Lock()
	events, reset := peerEventsSince(c, 0)
	seq := c.peerSeq
	c.mu.Unlock()
	if reset || seq != 1 || len(events) != 1 || !events[0].Online || events[0].Name != "Ada" {
		t.Fatalf("seq %d reset %v events %+v", seq, reset, events)
	}
	s.notePeer(c, cid, &PeerInfo{PeerID: peer, Endpoint: "10.0.0.1:1", Name: "Bea"})
	c.mu.Lock()
	events, reset = peerEventsSince(c, 1)
	if reset || len(events) != 1 || events[0].Name != "Bea" {
		c.mu.Unlock()
		t.Fatalf("rename %+v reset %v", events, reset)
	}
	c.peerLog = c.peerLog[len(c.peerLog)-1:]
	c.peerLog[0].Seq = 50
	_, reset = peerEventsSince(c, 1)
	c.mu.Unlock()
	if !reset {
		t.Fatal("a gap in the event log should ask for a full reload")
	}
}

// TestAllowIndexBurstThenRefuses checks the budget of the index endpoint.
func TestAllowIndexBurstThenRefuses(t *testing.T) {
	s := &Server{}
	for i := 0; i < 8; i++ {
		if !s.allowIndex("192.0.2.1") {
			t.Fatalf("request %d should pass the burst", i)
		}
	}
	if s.allowIndex("192.0.2.1") {
		t.Fatal("the request past the burst should be refused")
	}
	if !s.allowIndex("192.0.2.2") {
		t.Fatal("another address should have its own budget")
	}
}

// TestAllowIndexPostThenReplace checks that uploads are budgeted apart from downloads,
// and that one member cannot replace the same community index without a pause.
func TestAllowIndexPostThenReplace(t *testing.T) {
	s := &Server{}
	for i := 0; i < indexPostBurst; i++ {
		if !s.allowIndexPost("192.0.2.1") {
			t.Fatalf("upload %d should pass the burst", i)
		}
	}
	if s.allowIndexPost("192.0.2.1") {
		t.Fatal("an upload past the burst should be refused")
	}
	if !s.allowIndexPost("192.0.2.2") {
		t.Fatal("another address should have its own upload budget")
	}
	if !s.allowIndex("192.0.2.1") {
		t.Fatal("a download should keep the separate fetch budget")
	}
	for i := 0; i < indexReplaceBurst; i++ {
		if !s.allowIndexReplace("peer", "cid") {
			t.Fatalf("replacement %d should pass", i)
		}
	}
	if s.allowIndexReplace("peer", "cid") {
		t.Fatal("a further replacement should wait")
	}
	if !s.allowIndexReplace("peer", "other") {
		t.Fatal("another community should have its own replacement budget")
	}
	if s.allowIndexReplace("", "cid") {
		t.Fatal("an empty member should be refused")
	}
}

// TestSameIndexRefreshesTimeWithoutCopying checks that an identical blob
// does not grow the stored bytes and still moves the receipt time.
func TestSameIndexRefreshesTimeWithoutCopying(t *testing.T) {
	s := &Server{}
	blob := []byte{1, 2, 3}
	c := &Community{indexes: map[string][]byte{"a": append([]byte(nil), blob...)}, indexTS: map[string]int64{"a": 10}}
	s.indexBytes = int64(len(blob))
	if !s.sameIndex(c, "cid", "a", blob) {
		t.Fatal("identical bytes should be recognized")
	}
	s.touchIndex(c, "cid", "a")
	if s.indexBytes != int64(len(blob)) || c.indexTS["a"] < time.Now().Unix()-2 {
		t.Fatalf("bytes %d time %d", s.indexBytes, c.indexTS["a"])
	}
	if s.sameIndex(c, "cid", "a", []byte{9}) {
		t.Fatal("a different blob should not match")
	}

	st, err := storage.Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	disk := &Server{store: st, persistIndexes: true}
	ok, err := st.PutFileIndex("cid", "peer", blob, 8)
	if err != nil || !ok {
		t.Fatalf("put index ok %v err %v", ok, err)
	}
	if !disk.sameIndex(nil, "cid", "peer", blob) {
		t.Fatal("stored bytes should match")
	}
	if err := st.TouchFileIndex("cid", "peer"); err != nil {
		t.Fatal(err)
	}
	got, err := st.FileIndex("cid", "peer")
	if err != nil || !bytes.Equal(got, blob) {
		t.Fatalf("blob after touch: %v %v", got, err)
	}
	if disk.sameIndex(nil, "cid", "peer", []byte{9}) {
		t.Fatal("a different stored blob should not match")
	}
}

// TestReadBodyStopsPastMax checks that an oversized body is flagged
// without being returned as a successful read.
func TestReadBodyStopsPastMax(t *testing.T) {
	b, tooBig, err := readBody(strings.NewReader("abcdef"), 4)
	if err != nil {
		t.Fatal(err)
	}
	if !tooBig || b != nil {
		t.Fatalf("got tooBig=%v len=%d", tooBig, len(b))
	}
	b, tooBig, err = readBody(strings.NewReader("ab"), 4)
	if err != nil || tooBig || string(b) != "ab" {
		t.Fatalf("short body: %q tooBig=%v err=%v", b, tooBig, err)
	}
}

// TestDecodeCappedJSONRejectsUnreadSuffix checks that a valid JSON prefix
// cannot hide trailing data or push a request past its body limit.
func TestDecodeCappedJSONRejectsUnreadSuffix(t *testing.T) {
	var dst map[string]any
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"x":1}garbage`))
	if err := decodeCappedJSON(req, 1024, &dst); err == nil {
		t.Fatal("JSON with a trailing suffix was accepted")
	}
	req = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"x":1}`+strings.Repeat(" ", 16)))
	if err := decodeCappedJSON(req, 8, &dst); err == nil {
		t.Fatal("oversized JSON body was accepted")
	}
}

// TestStartupConfigIsLogged checks that startup names the effective settings
// and does not print the moderation prompt.
func TestStartupConfigIsLogged(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	cfg := Config{
		Listen:                 ":8080",
		DB:                     "f2f.db",
		MetricsIntervalMinutes: defaultMetricsIntervalMinutes,
		ModPrompt:              "secret policy text",
		AllowCreate:            true,
		AllowPrivate:           true,
		Blocklists:             []string{"http://example.invalid/list"},
	}
	logStartupConfig(cfg, "off", 32, nil, false)
	got := buf.String()
	for _, want := range []string{
		"[config] listen :8080",
		"[config] peer events 16s",
		"[config] database f2f.db",
		"[config] metrics f2f.db.metrics",
		"[config] metrics interval 16 min",
		"[config] text moderation off",
		"[config] community creation allowed",
		"[config] reported-wall review off",
		"[config] private ranges allowed",
		"[config] client ports any",
		"[config] file indexes in memory, up to half the available RAM, 32 per community",
		"[config] size limits index 32768 KiB, wall record 768 KiB, wall chain 49152 KiB, wall records 4096, wall read burst 40, wall reload log 72",
		"[config] local blocklist none",
		"[config] extra blocklists 1",
		"[config] bluetack level1 off",
		"[config] terms none",
		"[config] client updates on source forge channel free forge forgejo url none check free install free https",
		"[config] server updates on source forge channel stable forge forgejo url none https",
		"[config] ollama not configured",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
	if strings.Contains(got, "secret policy") {
		t.Fatalf("prompt leaked: %q", got)
	}
	open := strings.Index(got, configBanner)
	listen := strings.Index(got, "[config] listen :8080")
	ollama := strings.Index(got, "[config] ollama not configured")
	closeAt := strings.LastIndex(got, strings.Repeat("=", len(configBanner)))
	if open < 0 || listen < open || ollama < listen || closeAt < ollama {
		t.Fatalf("configuration is not a closed block: %q", got)
	}
	buf.Reset()
	cfg.PersistIndexes = true
	cfg.AllowCreate = false
	cfg.AllowPrivate = false
	cfg.ReviewReported = true
	cfg.Blocklist = "/etc/f2f/blocklist.txt"
	cfg.AutoBluetackL1 = true
	cfg.Terms = "secret terms wording"
	logStartupConfig(cfg, "ban", 8, nil, false)
	got = buf.String()
	for _, want := range []string{
		"[config] community creation disabled",
		"[config] reported-wall review on",
		"[config] private ranges blocked",
		"[config] file indexes on disk, 8 per community",
		"[config] local blocklist /etc/f2f/blocklist.txt",
		"[config] bluetack level1 on",
		"[config] text moderation ban via keywords",
		"[config] terms set",
		"[config] server updates on source forge channel stable forge github url https://github.com/lateo-net/f2f https",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
	if strings.Contains(got, "secret terms") {
		t.Fatalf("terms leaked: %q", got)
	}
}

// TestOllamaStartupLog checks the three startup lines: absent, answering, and down.
func TestOllamaStartupLog(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	logOllamaStartup(bot.New("", "gemma4:e4b"))
	if !strings.Contains(buf.String(), "[config] ollama not configured") {
		t.Fatalf("missing URL: %q", buf.String())
	}
	buf.Reset()

	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tags" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"models": []map[string]string{{"name": "gemma4:e4b"}}})
	}))
	defer okSrv.Close()
	logOllamaStartup(bot.New(okSrv.URL, "gemma4:e4b"))
	if !strings.Contains(buf.String(), "[config] ollama ok (") || !strings.Contains(buf.String(), "model gemma4:e4b") {
		t.Fatalf("healthy: %q", buf.String())
	}
	buf.Reset()
	logStartupConfig(Config{Listen: ":9", DB: "d"}, "warn", 1, bot.New(okSrv.URL, "gemma4:e4b"), true)
	got := buf.String()
	modAt := strings.Index(got, "[config] text moderation warn via endpoint compatible Ollama")
	okAt := strings.Index(got, "[config] ollama ok (")
	endAt := strings.LastIndex(got, strings.Repeat("=", len(configBanner)))
	if modAt < 0 || okAt < modAt || endAt < okAt {
		t.Fatalf("ollama moderation is outside the block: %q", got)
	}
	buf.Reset()

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer bad.Close()
	logOllamaStartup(bot.New(bad.URL, "gemma4:e4b"))
	if !strings.Contains(buf.String(), "[config] ollama not ready (") || strings.Contains(buf.String(), "[config] ollama ok") {
		t.Fatalf("down: %q", buf.String())
	}
}

// TestOllamaWatchNoticesStatusChange checks that a connector which answered
// at startup logs a later outage once, then the recovery once.
func TestOllamaWatchNoticesStatusChange(t *testing.T) {
	var up atomic.Bool
	up.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"models": []map[string]string{{"name": "gemma4:e4b"}}})
	}))
	defer srv.Close()
	s := &Server{ollama: bot.New(srv.URL, "gemma4:e4b")}
	// Start from the same healthy state as the production startup path. Without
	// this probe, a watcher begins with an unknown/down state and has no outage
	// transition to report when the test server is switched off.
	if !s.ollama.Healthy() {
		t.Fatal("fixture Ollama endpoint is not healthy")
	}
	prev := ollamaWatchInterval
	ollamaWatchInterval = 30 * time.Millisecond
	stop := make(chan struct{})
	t.Cleanup(func() {
		close(stop)
		ollamaWatchInterval = prev
	})
	var buf lockedLog
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	go s.watchOllama(stop)

	up.Store(false)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !strings.Contains(buf.String(), "ollama: not ready") {
		time.Sleep(15 * time.Millisecond)
	}
	if !strings.Contains(buf.String(), "ollama: not ready (") || s.ollama.LastError() == "" {
		t.Fatalf("down: log=%q err=%q", buf.String(), s.ollama.LastError())
	}
	buf.Reset()
	time.Sleep(80 * time.Millisecond)
	if strings.Contains(buf.String(), "ollama:") {
		t.Fatalf("outage repeated: %q", buf.String())
	}

	up.Store(true)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !strings.Contains(buf.String(), "ollama: ready again") {
		time.Sleep(15 * time.Millisecond)
	}
	if !strings.Contains(buf.String(), "ollama: ready again (") || s.ollama.LastError() != "" {
		t.Fatalf("up: log=%q err=%q", buf.String(), s.ollama.LastError())
	}
}

// lockedLog is a log sink the test can read while the watcher writes.
type lockedLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

// Write appends a log line. The mutex keeps the read in the test from racing.
func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

// String returns the text written so far.
func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// Reset drops the text written so far.
func (l *lockedLog) Reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.b.Reset()
}

// TestWallReloadSpamIsLogged checks that a normal reload is recorded once
// and a burst from one address is reported once, without the ciphertext.
func TestWallReloadSpamIsLogged(t *testing.T) {
	st, err := storage.Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := &Server{communities: map[string]*Community{}, store: st}
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	get := func() {
		s.noteWallFetch("cid", "192.0.2.8")
	}
	get()
	got := buf.String()
	if !strings.Contains(got, "wall reload cid from 192.0.2.8: 1 request in 1 min") || strings.Contains(got, "spam") {
		t.Fatalf("one reload should be visible, got %q", got)
	}
	buf.Reset()
	for i := 0; i < s.wallFetchLimit(); i++ {
		get()
	}
	got = buf.String()
	if !strings.Contains(got, "wall reload spam cid from 192.0.2.8:") {
		t.Fatalf("log: %q", got)
	}
	if strings.Contains(got, "blob") {
		t.Fatalf("spam log must not carry the wall: %q", got)
	}
	buf.Reset()
	get()
	if buf.Len() != 0 {
		t.Fatalf("spam already reported this minute: %q", buf.String())
	}
}
