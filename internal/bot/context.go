package bot

import (
	"strings"
	"unicode/utf8"
)

// promptRunesPerToken estimates tokens from text length.
// The estimate is not a tokenizer. A later refusal still leads to another
// reduction, using the window Ollama actually loaded.
const promptRunesPerToken = 4

// answerReserveDivisor keeps one quarter of the loaded window for the reply.
const answerReserveDivisor = 4

// minAnswerTokens is the smallest reply reserve kept when the window is known.
const minAnswerTokens = 256

// minDocRunes is the shortest documentation passage kept while compacting.
const minDocRunes = 256

// PromptParts is the assistant prompt before it is rendered.
// History and documentation can be shortened without dropping the current question.
type PromptParts struct {
	Community     string
	History       []string
	UserMsg       string
	Documentation string
	Expert        bool
}

// CompactResult is a prompt that was fitted to a known window.
type CompactResult struct {
	Parts          PromptParts
	DroppedHistory bool
	ShortenedDocs  bool
}

// Render builds the prompt sent to the model.
func (p PromptParts) Render() string {
	history := strings.Join(p.History, "\n")
	if p.Expert {
		return BuildExpertPrompt(p.Community, history, p.UserMsg, p.Documentation)
	}
	return BuildPrompt(p.Community, history, p.UserMsg, p.Documentation)
}

// EstimateTokens returns a conservative token count for text.
func EstimateTokens(text string) int {
	n := utf8.RuneCountInString(text)
	if n <= 0 {
		return 0
	}
	return (n + promptRunesPerToken - 1) / promptRunesPerToken
}

// PromptBudget is the token room left for the prompt after the reply reserve.
// A window of zero means Ollama has not reported a loaded context yet.
func PromptBudget(window int) int {
	if window <= 0 {
		return 0
	}
	reserve := window / answerReserveDivisor
	if reserve < minAnswerTokens {
		reserve = minAnswerTokens
	}
	if reserve >= window {
		reserve = window / 2
	}
	budget := window - reserve
	if budget < 1 {
		return 1
	}
	return budget
}

// FitPrompt shortens history, then documentation, until the prompt fits the window.
// The current question and the assistant instructions stay. ok is false when even
// that reduced prompt is still larger than the budget.
func FitPrompt(parts PromptParts, window int) (CompactResult, bool) {
	result := CompactResult{Parts: parts}
	budget := PromptBudget(window)
	if budget <= 0 {
		return result, true
	}
	if EstimateTokens(result.Parts.Render()) <= budget {
		return result, true
	}
	for len(result.Parts.History) > 0 && EstimateTokens(result.Parts.Render()) > budget {
		result.Parts.History = result.Parts.History[1:]
		result.DroppedHistory = true
	}
	if EstimateTokens(result.Parts.Render()) <= budget {
		return result, true
	}
	if shorter := firstDocSection(result.Parts.Documentation); shorter != result.Parts.Documentation {
		result.Parts.Documentation = shorter
		result.ShortenedDocs = true
	}
	for EstimateTokens(result.Parts.Render()) > budget {
		docs := strings.TrimSpace(result.Parts.Documentation)
		runes := utf8.RuneCountInString(docs)
		if runes <= minDocRunes {
			break
		}
		next := runes / 2
		if next < minDocRunes {
			next = minDocRunes
		}
		result.Parts.Documentation = trimDocRunes(docs, next)
		result.ShortenedDocs = true
	}
	if EstimateTokens(result.Parts.Render()) > budget {
		return result, false
	}
	return result, true
}

// ForceCompact drops the older half of the history and keeps one short documentation section.
// It is used when Ollama refused the prompt and the loaded window is still unknown.
func ForceCompact(parts PromptParts) CompactResult {
	result := CompactResult{Parts: parts}
	if n := len(result.Parts.History); n > 0 {
		result.Parts.History = result.Parts.History[n/2:]
		result.DroppedHistory = true
	}
	if shorter := firstDocSection(result.Parts.Documentation); shorter != strings.TrimSpace(result.Parts.Documentation) {
		result.Parts.Documentation = shorter
		result.ShortenedDocs = true
	}
	docs := strings.TrimSpace(result.Parts.Documentation)
	if utf8.RuneCountInString(docs) > minDocRunes*2 {
		result.Parts.Documentation = trimDocRunes(docs, minDocRunes*2)
		result.ShortenedDocs = true
	}
	return result
}

// firstDocSection keeps the first guide passage when the excerpt contains two.
func firstDocSection(docs string) string {
	docs = strings.TrimSpace(docs)
	if docs == "" {
		return docs
	}
	if i := strings.Index(docs, "\n\n## "); i >= 0 {
		return strings.TrimSpace(docs[:i])
	}
	return docs
}

// trimDocRunes cuts a passage to at most n runes, preferably at a line break.
func trimDocRunes(text string, n int) string {
	if n <= 0 || utf8.RuneCountInString(text) <= n {
		return text
	}
	runes := []rune(text)
	cut := string(runes[:n])
	if i := strings.LastIndex(cut, "\n"); i >= n/2 {
		return strings.TrimSpace(cut[:i])
	}
	return strings.TrimSpace(cut)
}

// ContextNotice is the French warning shown when the prompt or the reply was reduced.
func ContextNotice(compact CompactResult, cut bool, cannotFit bool) string {
	if cannotFit {
		return "La question et les consignes ne tiennent pas dans le contexte du modèle. Raccourcis la question ou utilise /clear."
	}
	var lines []string
	if compact.DroppedHistory {
		lines = append(lines, "Le contexte a été réduit : les tours les plus anciens ne sont plus envoyés au modèle.")
	}
	if compact.ShortenedDocs {
		lines = append(lines, "Le contexte a été réduit : un passage de documentation plus court a été envoyé.")
	}
	if cut {
		lines = append(lines, "La réponse a été coupée : la fenêtre de contexte du modèle était pleine.")
	}
	return strings.Join(lines, "\n")
}
