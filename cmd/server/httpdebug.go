//go:build linux

package main

import (
	"log"
	"net/http"
	"strings"
	"time"
)

var debugLogging bool

// debugHTTPHandler logs request method, a query-free route, status, and duration.
func debugHTTPHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		recorder := &debugResponseWriter{ResponseWriter: w}
		next.ServeHTTP(recorder, r)
		status := recorder.status
		if status == 0 {
			status = http.StatusOK
		}
		log.Printf("http: %s %s status=%d duration=%s", r.Method, debugRoute(r.URL.Path), status, time.Since(started).Round(time.Millisecond))
	})
}

// debugRoute returns a URL path safe for diagnostics, without query strings or hook tokens.
func debugRoute(path string) string {
	if strings.HasPrefix(path, "/v1/hook/") {
		return "/v1/hook/:token"
	}
	return path
}

type debugResponseWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

// WriteHeader records and forwards the first response status.
func (w *debugResponseWriter) WriteHeader(status int) {
	if !w.wroteHeader {
		w.status = status
		w.wroteHeader = true
	}
	w.ResponseWriter.WriteHeader(status)
}

// Write sends the response body and records the implicit success status.
func (w *debugResponseWriter) Write(body []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(body)
}

// Flush forwards a streaming flush when the underlying writer supports it.
func (w *debugResponseWriter) Flush() {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// Unwrap exposes the original writer to http.ResponseController.
func (w *debugResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// debugHTTPf writes an HTTP diagnostic only when server debug logging is enabled by the caller.
func debugHTTPf(format string, args ...any) {
	if debugLogging {
		log.Printf("http: "+format, args...)
	}
}
