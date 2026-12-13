package main

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/time/rate"
)

const maxModerateRunes = 4000

// validModerateText accepts the prose a client asks the model to judge.
// The cap matches the wall prose. A missing encoding or a NUL is refused.
func validModerateText(text string) bool {
	return utf8.ValidString(text) && !strings.ContainsRune(text, 0) &&
		strings.TrimSpace(text) != "" && utf8.RuneCountInString(text) <= maxModerateRunes
}

// modelSaysNo reports a refusal from the model.
// The prompt asks for YES or NO. A French model often answers NON.
// The word must be whole: NOTICE and NOT are not a refusal.
func modelSaysNo(reply string) bool {
	for _, field := range strings.Fields(reply) {
		field = strings.TrimFunc(field, func(r rune) bool {
			return !unicode.IsLetter(r)
		})
		switch strings.ToUpper(field) {
		case "NO", "NON":
			return true
		}
	}
	return false
}

// allowModerate bounds POST /v1/moderate-text.
// One request every two seconds per address, with a burst of four,
// leaves room for a wall post and still stops one address from keeping the model busy.
// This budget is not the index budget.
func (s *Server) allowModerate(ip string) bool {
	s.mu.Lock()
	if s.modTextLimit == nil {
		s.modTextLimit = map[string]*rate.Limiter{}
	}
	lim, ok := s.modTextLimit[ip]
	if !ok {
		lim = rate.NewLimiter(rate.Every(2*time.Second), 4)
		s.modTextLimit[ip] = lim
	}
	s.mu.Unlock()
	return lim.Allow()
}
