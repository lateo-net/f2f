package client

import (
	"errors"
	"fmt"
	"testing"
)

// TestHTTPStatusPreservesCodeAndText checks that wrapping does not hide either
// the status code or the original error message.
func TestHTTPStatusPreservesCodeAndText(t *testing.T) {
	err := newHTTPStatusError(429, errors.New("rate limited"))
	if got, ok := HTTPStatus(err); !ok || got != 429 {
		t.Fatalf("HTTPStatus = %d, %v", got, ok)
	}
	if err.Error() != "rate limited" {
		t.Fatalf("error text changed: %q", err.Error())
	}
	wrapped := fmt.Errorf("request failed: %w", err)
	if got, ok := HTTPStatus(wrapped); !ok || got != 429 {
		t.Fatalf("wrapped HTTPStatus = %d, %v", got, ok)
	}
}
