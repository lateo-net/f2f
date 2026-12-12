package i18n

import (
	"embed"
	"encoding/json"
	"sync"
)

//go:embed locales/*.json
var localeFS embed.FS

var (
	mu       sync.RWMutex
	locales  = map[string]map[string]string{}
	fallback = "fr_FR"
)

func init() {
	load("fr_FR")
	load("en_US")
}

func load(lang string) {
	b, err := localeFS.ReadFile("locales/" + lang + ".json")
	if err != nil {
		return
	}
	var m map[string]string
	if json.Unmarshal(b, &m) == nil {
		mu.Lock()
		locales[lang] = m
		mu.Unlock()
	}
}

// T returns the translation for key in the given language.
// Falls back to French, then to the key itself.
func T(lang, key string) string {
	mu.RLock()
	defer mu.RUnlock()
	if m, ok := locales[lang]; ok {
		if v, ok := m[key]; ok {
			return v
		}
	}
	if m, ok := locales[fallback]; ok {
		if v, ok := m[key]; ok {
			return v
		}
	}
	return key
}

// Available returns the list of supported languages.
func Available() []string {
	return []string{"fr_FR", "en_US"}
}

// Dict returns a copy of the strings for lang.
// Keys missing from that language are filled from French.
func Dict(lang string) map[string]string {
	mu.RLock()
	defer mu.RUnlock()
	out := map[string]string{}
	for k, v := range locales[fallback] {
		out[k] = v
	}
	if lang != fallback {
		for k, v := range locales[lang] {
			out[k] = v
		}
	}
	return out
}
