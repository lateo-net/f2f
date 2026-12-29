//go:build linux

package main

import "golang.org/x/time/rate"

const (
	// maxLimiterEntries bounds each per-key rate-limiter map. A full map refuses
	// new keys instead of evicting a limiter and accidentally restoring its burst.
	maxLimiterEntries = 4096
	// maxCreateCountEntries bounds the per-address daily creation counters.
	maxCreateCountEntries = 4096
	// maxVerSeenEntries bounds rejected-presence log suppression keys.
	maxVerSeenEntries = 1024
	// maxInfoNextEntries bounds peer-specific host-read deadlines.
	maxInfoNextEntries = 1024
	// maxWallFetchEntries bounds address/community wall-reload counters.
	maxWallFetchEntries = 2048
	// maxHookOKEntries bounds community-specific accepted-hook counters.
	maxHookOKEntries = 4096
)

// boundedLimiter returns the limiter already stored for key, or creates one if
// the map has room. The caller must serialize access to bucket. A nil value is
// not a live limiter and may be replaced; a full map never causes a live entry
// to be deleted or reset. Consequently, existing keys always retain their
// limiter and new keys at capacity are refused.
func boundedLimiter(bucket *map[string]*rate.Limiter, key string, limit rate.Limit, burst int) (*rate.Limiter, bool) {
	if *bucket == nil {
		*bucket = make(map[string]*rate.Limiter)
	}
	lim, exists := (*bucket)[key]
	if exists && lim != nil {
		return lim, true
	}
	if !exists && len(*bucket) >= maxLimiterEntries {
		return nil, false
	}
	lim = rate.NewLimiter(limit, burst)
	(*bucket)[key] = lim
	return lim, true
}
