package client

import (
	"io"
	"net/http"
	"time"
)

// serverHTTPTimeout is how long a short signed read waits for the server.
// The public internet and shared hosting can take more than three seconds.
const serverHTTPTimeout = 16 * time.Second

// httpClient is a shared client with reasonable timeouts.
var httpClient = &http.Client{
	Timeout: 16 * time.Second,
	Transport: &http.Transport{
		MaxIdleConns:        10,
		IdleConnTimeout:     30 * time.Second,
		TLSHandshakeTimeout: 5 * time.Second,
	},
}

// peerEventClient waits for the server's 20-second peer-event poll.
// The shared short client would cut that wait short.
var peerEventClient = &http.Client{Timeout: 30 * time.Second}

// DoWithRetry performs an HTTP request with simple exponential backoff.
// maxAttempts includes the first try.
func DoWithRetry(req *http.Request, maxAttempts int) (*http.Response, error) {
	var lastErr error
	delay := 500 * time.Millisecond
	for i := 0; i < maxAttempts; i++ {
		resp, err := httpClient.Do(req)
		if err == nil && resp.StatusCode < 500 {
			return resp, nil
		}
		if resp != nil {
			// A failed request may have a large error body. Bound the drain so
			// a malicious response cannot keep the retry path allocating.
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
		}
		lastErr = err
		if i < maxAttempts-1 {
			time.Sleep(delay)
			delay *= 2
			if delay > 8*time.Second {
				delay = 8 * time.Second
			}
		}
	}
	if lastErr == nil {
		lastErr = io.ErrUnexpectedEOF
	}
	return nil, lastErr
}
