//go:build linux

package main

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestDebugHTTPHandlerLogsSafeRouteAndStatus checks that debug access logs omit query strings and hook tokens.
func TestDebugHTTPHandlerLogsSafeRouteAndStatus(t *testing.T) {
	var output bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&output)
	defer log.SetOutput(previous)

	handler := debugHTTPHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	req := httptest.NewRequest(http.MethodPost, "/v1/hook/private-token?secret=query-value", nil)
	handler.ServeHTTP(httptest.NewRecorder(), req)

	got := output.String()
	for _, want := range []string{"POST /v1/hook/:token", "status=429", "duration="} {
		if !strings.Contains(got, want) {
			t.Fatalf("log %q does not contain %q", got, want)
		}
	}
	for _, secret := range []string{"private-token", "query-value"} {
		if strings.Contains(got, secret) {
			t.Fatalf("log contains sensitive value %q: %s", secret, got)
		}
	}
}
