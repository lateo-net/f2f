package client

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// httpStatusError preserves an HTTP status alongside the original error text.
// Callers can therefore distinguish a server response from a network failure.
type httpStatusError struct {
	status        int
	err           error
	retryAfter    time.Duration
	hasRetryAfter bool
}

// Error returns the original, already localized or diagnostic message.
func (e *httpStatusError) Error() string {
	if e.err != nil {
		return e.err.Error()
	}
	return fmt.Sprintf("HTTP %d", e.status)
}

// Unwrap preserves the original error for errors.Is and errors.As.
func (e *httpStatusError) Unwrap() error { return e.err }

// newHTTPStatusError wraps err without changing its visible text.
func newHTTPStatusError(status int, err error) error {
	if err == nil {
		err = fmt.Errorf("HTTP %d", status)
	}
	return &httpStatusError{status: status, err: err}
}

// HTTPStatus returns the HTTP status carried by err, if there is one.
func HTTPStatus(err error) (int, bool) {
	var target *httpStatusError
	if errors.As(err, &target) {
		return target.status, true
	}
	return 0, false
}

// HTTPRetryAfter returns the Retry-After delay carried by err, if present.
func HTTPRetryAfter(err error) (time.Duration, bool) {
	var target *httpStatusError
	if errors.As(err, &target) && target.hasRetryAfter {
		return target.retryAfter, true
	}
	return 0, false
}

// newHTTPStatusErrorFromResponse wraps an HTTP response error and preserves
// its Retry-After header when one is present.
func newHTTPStatusErrorFromResponse(resp *http.Response, err error) error {
	wrapped := &httpStatusError{status: resp.StatusCode, err: err}
	if delay, ok := RetryAfterDuration(resp.Header, time.Now()); ok {
		wrapped.retryAfter = delay
		wrapped.hasRetryAfter = true
	}
	return wrapped
}

// maxRetryAfter bounds an automatic wait requested by a server. A longer
// Retry-After is capped so a malformed or hostile header cannot stall a client.
const maxRetryAfter = 5 * time.Minute

// RetryAfterDuration parses Retry-After as delta-seconds or an HTTP date.
// The boolean is false when the header is absent or invalid. Delays are capped
// at maxRetryAfter for abuse prevention.
func RetryAfterDuration(header http.Header, now time.Time) (time.Duration, bool) {
	raw := strings.TrimSpace(header.Get("Retry-After"))
	if raw == "" {
		return 0, false
	}
	if seconds, err := strconv.Atoi(raw); err == nil {
		if seconds < 0 {
			return 0, false
		}
		delay := time.Duration(seconds) * time.Second
		if delay > maxRetryAfter {
			delay = maxRetryAfter
		}
		return delay, true
	}
	date, err := http.ParseTime(raw)
	if err != nil {
		return 0, false
	}
	delay := date.Sub(now)
	if delay < 0 {
		delay = 0
	}
	if delay > maxRetryAfter {
		delay = maxRetryAfter
	}
	return delay, true
}

// serverHTTPTimeout is how long a short signed read waits for the server.
// The public internet and shared hosting can take more than three seconds.
const serverHTTPTimeout = 16 * time.Second

// httpClient is a shared client with reasonable timeouts.
var httpClient = &http.Client{
	Timeout: 16 * time.Second,
	Transport: WrapServerTransport(&http.Transport{
		MaxIdleConns:        10,
		IdleConnTimeout:     30 * time.Second,
		TLSHandshakeTimeout: 5 * time.Second,
	}),
}

// peerEventClient waits for the server's 20-second peer-event poll.
// The shared short client would cut that wait short.
var peerEventClient = &http.Client{
	Timeout:   30 * time.Second,
	Transport: WrapRejoinTransport(http.DefaultTransport),
}

// replayRequestBody restores a request body before a retry when GetBody is
// available. A body that cannot be replayed is returned to the caller instead
// of being consumed and retried blindly.
func replayRequestBody(req *http.Request) error {
	if req.Body == nil {
		return nil
	}
	if req.GetBody == nil {
		return fmt.Errorf("request body cannot be replayed")
	}
	body, err := req.GetBody()
	if err != nil {
		return err
	}
	req.Body = body
	return nil
}

// DoWithRetry performs an HTTP request with exponential backoff for server
// errors and honors Retry-After on replayable 429 responses. maxAttempts
// includes the first try.
func DoWithRetry(req *http.Request, maxAttempts int) (*http.Response, error) {
	var lastErr error
	delay := 500 * time.Millisecond
	for i := 0; i < maxAttempts; i++ {
		if i > 0 {
			if err := replayRequestBody(req); err != nil {
				return nil, err
			}
		}
		resp, err := httpClient.Do(req)
		if err == nil && resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests {
			return resp, nil
		}
		if err == nil && resp.StatusCode == http.StatusTooManyRequests {
			retryAfter, present := RetryAfterDuration(resp.Header, time.Now())
			canReplay := req.Body == nil || req.GetBody != nil
			if !present || !canReplay || i >= maxAttempts-1 {
				return resp, nil
			}
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			if retryAfter <= 0 {
				retryAfter = 500 * time.Millisecond
			}
			time.Sleep(retryAfter)
			continue
		}
		if err == nil && resp.StatusCode >= 500 {
			if i >= maxAttempts-1 || (req.Body != nil && req.GetBody == nil) {
				return resp, nil
			}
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
