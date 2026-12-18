package main

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/time/rate"
)

const maxModerateRunes = 4096

// validModerateText accepts the prose a client asks the model to judge.
// The cap matches the wall prose. A missing encoding or a NUL is refused.
func validModerateText(text string) bool {
	return utf8.ValidString(text) && !strings.ContainsRune(text, 0) &&
		strings.TrimSpace(text) != "" && utf8.RuneCountInString(text) <= maxModerateRunes
}

// moderateVerdictTail is appended after the administrator's rule.
// It fixes the polarity (YES means the message is allowed) and tells a small
// model not to invent bans that the rule does not state. Doubt stays allowed.
const moderateVerdictTail = "Applique uniquement cette règle. N'ajoute aucune autre interdiction. En cas de doute, YES. Réponds par un seul mot : YES si le message respecte la règle, NO s'il la viole clairement."

// modelSaysNo reports a refusal from the first word of the reply.
// The prompt asks for one word, YES or NO. A French model often answers NON.
// Only that first word counts: a later NON, or NOTICE and NOT, is not a refusal.
// An empty or unclear reply is allowed.
func modelSaysNo(reply string) bool {
	reply = strings.TrimSpace(reply)
	if reply == "" {
		return false
	}
	field := reply
	if i := strings.IndexAny(reply, " \t\r\n"); i >= 0 {
		field = reply[:i]
	}
	field = strings.TrimFunc(field, func(r rune) bool {
		return !unicode.IsLetter(r)
	})
	switch strings.ToUpper(field) {
	case "NO", "NON":
		return true
	default:
		return false
	}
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
