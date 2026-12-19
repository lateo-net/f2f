package main

import (
	"log"
	"strings"
	"unicode"
)

var debugLogging bool

// debugHTTPf writes an HTTP diagnostic only when the client debug flag is enabled.
func debugHTTPf(format string, args ...any) {
	if debugLogging {
		log.Printf("http: "+format, args...)
	}
}

// responseSummary returns a short, single-line response excerpt for error logs.
func responseSummary(body []byte) string {
	text := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, string(body))
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	if len(runes) > 256 {
		text = string(runes[:256]) + "..."
	}
	return text
}
