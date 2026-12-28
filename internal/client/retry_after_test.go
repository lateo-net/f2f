package client

import (
	"net/http"
	"testing"
	"time"
)

// TestRetryAfterDurationParsesSecondsDatesAndCaps checks both header forms and
// the safety cap on automatic waits.
func TestRetryAfterDurationParsesSecondsDatesAndCaps(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	header := http.Header{}
	header.Set("Retry-After", "12")
	if got, ok := RetryAfterDuration(header, now); !ok || got != 12*time.Second {
		t.Fatalf("seconds delay = %s, %v", got, ok)
	}
	header.Set("Retry-After", now.Add(30*time.Second).Format(http.TimeFormat))
	if got, ok := RetryAfterDuration(header, now); !ok || got != 30*time.Second {
		t.Fatalf("date delay = %s, %v", got, ok)
	}
	header.Set("Retry-After", "999999")
	if got, ok := RetryAfterDuration(header, now); !ok || got != maxRetryAfter {
		t.Fatalf("capped delay = %s, %v", got, ok)
	}
	header.Set("Retry-After", "not-a-date")
	if _, ok := RetryAfterDuration(header, now); ok {
		t.Fatal("invalid Retry-After was accepted")
	}
	header.Del("Retry-After")
	if _, ok := RetryAfterDuration(header, now); ok {
		t.Fatal("missing Retry-After was accepted")
	}
}
