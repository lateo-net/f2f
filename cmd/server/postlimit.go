//go:build linux

package main

import (
	"net/http"
)

const (
	// postRequestsPerSecond is a conservative global budget for public POST
	// requests. It is separate from the write limiter so a wall append does not
	// spend the same tokens twice.
	postRequestsPerSecond = 8.0
	// postRequestBurst absorbs a normal client catching up without permitting an
	// unbounded hostile burst.
	postRequestBurst = 64
)

// allowPost consumes one token from the per-address public POST budget.
func (s *Server) allowPost(ip string) bool {
	return s.allowNamed(&s.postLimiter, ip, postRequestsPerSecond, postRequestBurst)
}

// limitPosts applies the global POST budget before routing. It therefore also
// covers unknown paths and malformed bodies, which never reach a handler's own
// validation or rate-limit check.
func (s *Server) limitPosts(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && !s.allowPost(clientIP(r)) {
			debugHTTPf("POST %s refused reason=post_rate_limit", debugRoute(r.URL.Path))
			http.Error(w, "rate limit", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}
