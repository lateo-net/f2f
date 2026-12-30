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

// logFileReceive writes one incoming file transfer. Without debug, the line
// names the sender and omits the filename.
func logFileReceive(peerID, name, detail string) {
	if debugLogging {
		if detail != "" {
			log.Printf("download %s from %s %s", name, shortID(peerID), detail)
			return
		}
		log.Printf("download %s from %s", name, shortID(peerID))
		return
	}
	log.Printf("Réception de fichier depuis %s", shortID(peerID))
}

// logFileSend writes one outgoing file transfer. Without debug, the line
// names the recipient and omits the filename.
func logFileSend(peerID, name string) {
	if debugLogging {
		log.Printf("upload %s to %s", name, shortID(peerID))
		return
	}
	log.Printf("Envoi de fichier vers %s", shortID(peerID))
}

// logFileNote writes a transfer remark that may include a filename.
// Without debug, the filename is omitted and the rest of the line is kept.
func logFileNote(debugLine, plainLine string) {
	if debugLogging {
		log.Print(debugLine)
		return
	}
	log.Print(plainLine)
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
