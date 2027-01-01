//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"

	"f2f/internal/update"
)

const maxConfigFileBytes = 128 << 10

// configSyncResult describes one pass over the administrator JSON.
type configSyncResult struct {
	Added   []string
	Unknown []string
	Wrote   bool
}

// syncConfigAtStartup completes a writable config and never blocks startup.
func syncConfigAtStartup(path string) {
	if strings.TrimSpace(path) == "" {
		return
	}
	result, err := syncConfigFile(path, false)
	if err != nil {
		log.Printf("config sync: %v", err)
		return
	}
	logConfigSync(result)
}

// runConfigCommand dispatches the local configuration commands.
// sync writes missing keys. show and safety only read the effective values.
func runConfigCommand(args []string, configPath string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage : config sync | config show | config safety")
	}
	switch args[0] {
	case "sync":
		return runConfigSync(args, configPath)
	case "show":
		return runConfigShow(configPath)
	case "safety":
		return runConfigSafety(configPath)
	default:
		return fmt.Errorf("usage : config sync | config show | config safety")
	}
}

// runConfigSync is the admin command that writes missing keys when the file is writable.
func runConfigSync(args []string, configPath string) error {
	if len(args) != 1 || args[0] != "sync" {
		return fmt.Errorf("usage : config sync")
	}
	if strings.TrimSpace(configPath) == "" {
		return fmt.Errorf("config sync demande -config")
	}
	result, err := syncConfigFile(configPath, true)
	if err != nil {
		return err
	}
	logConfigSync(result)
	if len(result.Added) == 0 {
		fmt.Println("configuration déjà complète")
		return nil
	}
	fmt.Printf("paramètres ajoutés : %s\n", strings.Join(result.Added, ", "))
	return nil
}

// logConfigSync writes the keys added or ignored by one sync pass.
func logConfigSync(result configSyncResult) {
	if len(result.Unknown) > 0 {
		log.Printf("config: ignored unknown keys: %s", strings.Join(result.Unknown, ", "))
	}
	if len(result.Added) == 0 {
		return
	}
	if result.Wrote {
		log.Printf("config: added missing keys: %s", strings.Join(result.Added, ", "))
		return
	}
	log.Printf("config: missing keys not written: %s", strings.Join(result.Added, ", "))
}

// syncConfigFile adds missing known keys and leaves unknown keys in place.
// requireWrite is true for the admin command. Startup only logs a refused write.
func syncConfigFile(path string, requireWrite bool) (configSyncResult, error) {
	info, err := os.Stat(path)
	if err != nil {
		return configSyncResult{}, err
	}
	if info.Size() <= 0 || info.Size() > maxConfigFileBytes {
		return configSyncResult{}, fmt.Errorf("fichier de configuration trop grand ou vide")
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return configSyncResult{}, err
	}
	merged, result, err := completeConfigJSON(body)
	if err != nil {
		return configSyncResult{}, err
	}
	if len(result.Added) == 0 {
		return result, nil
	}
	if err := writeCompletedConfig(path, body, merged, info.Mode().Perm()); err != nil {
		if requireWrite {
			return result, err
		}
		return result, nil
	}
	result.Wrote = true
	return result, nil
}

// completeConfigJSON returns the completed document and the keys it would add.
func completeConfigJSON(body []byte) ([]byte, configSyncResult, error) {
	obj, err := parseOrderedObject(body)
	if err != nil {
		return nil, configSyncResult{}, fmt.Errorf("configuration illisible")
	}
	lan := configBool(obj, "allow_private")
	defaults := configFileDefaults(lan)
	var added, unknown []string
	for _, key := range obj.keys {
		if _, ok := defaults.vals[key]; !ok {
			unknown = append(unknown, key)
		}
	}
	for _, key := range defaults.keys {
		if _, ok := obj.vals[key]; ok {
			continue
		}
		obj.keys = append(obj.keys, key)
		obj.vals[key] = defaults.vals[key]
		added = append(added, key)
	}
	nestedAdded, nestedUnknown, err := completeNestedUpdates(obj, lan)
	if err != nil {
		return nil, configSyncResult{}, err
	}
	added = append(added, nestedAdded...)
	unknown = append(unknown, nestedUnknown...)
	sort.Strings(unknown)
	out, err := obj.indent()
	if err != nil {
		return nil, configSyncResult{}, err
	}
	return out, configSyncResult{Added: added, Unknown: unknown}, nil
}

// completeNestedUpdates adds missing keys inside client_updates and server_updates.
// A free client channel and the free check boxes stay omitted.
func completeNestedUpdates(obj *orderedObject, lan bool) ([]string, []string, error) {
	var added, unknown []string
	clientAdded, clientUnknown, err := completeNestedObject(obj, "client_updates", clientUpdateDefaults(lan), clientUpdateKnown(), clientUpdateSkip())
	if err != nil {
		return nil, nil, err
	}
	serverAdded, serverUnknown, err := completeNestedObject(obj, "server_updates", serverUpdateDefaults(lan), serverUpdateKnown(), nil)
	if err != nil {
		return nil, nil, err
	}
	added = append(added, clientAdded...)
	added = append(added, serverAdded...)
	unknown = append(unknown, clientUnknown...)
	unknown = append(unknown, serverUnknown...)
	return added, unknown, nil
}

// completeNestedObject fills one nested object when the parent key is already present.
func completeNestedObject(parent *orderedObject, name string, defaults *orderedObject, known, skip map[string]bool) ([]string, []string, error) {
	raw, ok := parent.vals[name]
	if !ok {
		return nil, nil, nil
	}
	child, err := parseOrderedObject(raw)
	if err != nil {
		return nil, nil, nil
	}
	var added, unknown []string
	for _, key := range child.keys {
		if !known[key] {
			unknown = append(unknown, name+"."+key)
		}
	}
	for _, key := range defaults.keys {
		if skip[key] {
			continue
		}
		if _, ok := child.vals[key]; ok {
			continue
		}
		child.keys = append(child.keys, key)
		child.vals[key] = defaults.vals[key]
		added = append(added, name+"."+key)
	}
	compact, err := child.compact()
	if err != nil {
		return nil, nil, err
	}
	parent.vals[name] = compact
	return added, unknown, nil
}

// configFileDefaults is the reference object written for missing top-level keys.
func configFileDefaults(lan bool) *orderedObject {
	cfg := loadConfig("")
	obj := newOrderedObject()
	obj.set("listen", cfg.Listen)
	obj.set("db", cfg.DB)
	obj.set("ollama_url", cfg.OllamaURL)
	obj.set("ollama_model", cfg.OllamaModel)
	obj.set("ollama_expert_model", "")
	obj.set("ollama_decision_model", "")
	obj.set("ollama_transcribe_model", cfg.OllamaTranscribeModel)
	obj.set("ollama_num_ctx", cfg.OllamaNumCtx)
	obj.set("ollama_expert_num_ctx", cfg.OllamaExpertNumCtx)
	obj.set("ollama_decision_num_ctx", cfg.OllamaDecisionNumCtx)
	obj.set("ollama_transcribe_num_ctx", cfg.OllamaTranscribeNumCtx)
	obj.set("mod_level", "off")
	obj.set("mod_prompt", cfg.ModPrompt)
	obj.set("index_ttl_hours", cfg.IndexTTLHours)
	obj.set("max_clients", cfg.MaxClients)
	obj.set("max_index_kib", cfg.MaxIndexKiB)
	obj.set("max_wall_record_kib", cfg.MaxWallRecordKiB)
	obj.set("max_wall_chain_kib", cfg.MaxWallChainKiB)
	obj.set("max_wall_records", cfg.MaxWallRecords)
	obj.set("metrics_interval_minutes", cfg.MetricsIntervalMinutes)
	obj.set("allow_create", cfg.AllowCreate)
	obj.set("community_items", cfg.CommunityItems)
	obj.set("silence_minutes", cfg.SilenceMinutes)
	obj.set("review_reported", cfg.ReviewReported)
	obj.set("filter_words", cfg.FilterWords)
	obj.set("allow_private", cfg.AllowPrivate)
	obj.set("allow_loopback", cfg.AllowLoopback)
	obj.set("allow_hooks", cfg.AllowHooks)
	obj.set("allow_transcribe", cfg.AllowTranscribe)
	obj.set("allow_files", cfg.AllowFiles)
	obj.set("persist_indexes", cfg.PersistIndexes)
	obj.set("blocklist", cfg.Blocklist)
	obj.set("auto_bluetack_level1", cfg.AutoBluetackL1)
	obj.set("terms", cfg.Terms)
	obj.set("proxy_token", "")
	obj.setRaw("blocklists", []byte("[]"))
	obj.setRaw("ip_whitelist", []byte("[]"))
	obj.setRaw("client_ports", []byte("[]"))
	obj.set("voice_room_metadata", cfg.VoiceRoomMetadata)
	obj.setRaw("theme_moderators", []byte("[]"))
	obj.setRaw("client_updates", mustCompact(clientUpdateDefaults(lan)))
	obj.setRaw("server_updates", mustCompact(serverUpdateDefaults(lan)))
	return obj
}

// clientUpdateDefaults is the omitted client policy, without a locked channel.
func clientUpdateDefaults(lan bool) *orderedObject {
	policy := update.DefaultPolicy(lan)
	obj := newOrderedObject()
	obj.set("enabled", policy.Enabled)
	obj.set("source", policy.Source)
	obj.set("forge", policy.Forge)
	obj.set("url", policy.URL)
	obj.set("allow_http", policy.AllowHTTP)
	return obj
}

// serverUpdateDefaults is the omitted local server update rule.
func serverUpdateDefaults(lan bool) *orderedObject {
	policy, err := update.NormalizeServer(nil, lan)
	if err != nil {
		policy = update.DefaultPolicy(lan)
		policy.Channel = update.ChannelStable
	}
	obj := newOrderedObject()
	obj.set("enabled", policy.Enabled)
	obj.set("source", policy.Source)
	obj.set("channel", policy.Channel)
	obj.set("forge", policy.Forge)
	obj.set("url", policy.URL)
	obj.set("allow_http", policy.AllowHTTP)
	return obj
}

// clientUpdateKnown lists the nested client-update keys this binary understands.
func clientUpdateKnown() map[string]bool {
	return map[string]bool{
		"enabled": true, "auto_check": true, "auto_install": true, "source": true,
		"channel": true, "forge": true, "url": true, "branch": true, "allow_http": true,
	}
}

// clientUpdateSkip keeps free client choices omitted.
func clientUpdateSkip() map[string]bool {
	return map[string]bool{"auto_check": true, "auto_install": true, "channel": true, "branch": true}
}

// serverUpdateKnown lists the nested server-update keys this binary understands.
func serverUpdateKnown() map[string]bool {
	return map[string]bool{
		"enabled": true, "source": true, "channel": true, "forge": true, "url": true, "allow_http": true,
	}
}

// writeCompletedConfig keeps the previous JSON beside the completed file.
func writeCompletedConfig(path string, previous, next []byte, mode os.FileMode) error {
	if mode == 0 {
		mode = 0600
	}
	tmp := path + ".sync"
	if err := os.WriteFile(tmp, next, mode); err != nil {
		return err
	}
	if err := os.WriteFile(path+".prev", previous, mode); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// configBool reads one boolean key from a raw object.
func configBool(obj *orderedObject, key string) bool {
	raw, ok := obj.vals[key]
	if !ok {
		return false
	}
	var value bool
	_ = json.Unmarshal(raw, &value)
	return value
}

// orderedObject keeps JSON keys in their original order.
type orderedObject struct {
	keys []string
	vals map[string]json.RawMessage
}

// newOrderedObject creates an empty ordered object.
func newOrderedObject() *orderedObject {
	return &orderedObject{vals: map[string]json.RawMessage{}}
}

// set stores one marshaled value and appends the key when it is new.
func (o *orderedObject) set(key string, value any) {
	raw, err := json.Marshal(value)
	if err != nil {
		raw = []byte("null")
	}
	o.setRaw(key, raw)
}

// setRaw stores one raw value and appends the key when it is new.
func (o *orderedObject) setRaw(key string, raw json.RawMessage) {
	if _, ok := o.vals[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.vals[key] = append(json.RawMessage(nil), raw...)
}

// parseOrderedObject reads one JSON object and keeps its key order.
func parseOrderedObject(body []byte) (*orderedObject, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return nil, fmt.Errorf("objet attendu")
	}
	obj := newOrderedObject()
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, fmt.Errorf("clé attendue")
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, err
		}
		obj.setRaw(key, raw)
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	return obj, nil
}

// compact writes the object on one line, with keys in order.
func (o *orderedObject) compact() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, key := range o.keys {
		if i > 0 {
			buf.WriteByte(',')
		}
		name, err := json.Marshal(key)
		if err != nil {
			return nil, err
		}
		buf.Write(name)
		buf.WriteByte(':')
		buf.Write(o.vals[key])
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// indent writes the object with two-space indentation and a trailing newline.
func (o *orderedObject) indent() ([]byte, error) {
	compact, err := o.compact()
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, compact, "", "  "); err != nil {
		return nil, err
	}
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

// mustCompact marshals one nested default object.
func mustCompact(obj *orderedObject) []byte {
	raw, err := obj.compact()
	if err != nil {
		return []byte("{}")
	}
	return raw
}
