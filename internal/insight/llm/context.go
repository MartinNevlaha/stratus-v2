package llm

// BaseContextTokens is the model context window, in tokens, that the fixed
// input limits of the wiki and onboarding were sized for.
const BaseContextTokens = 32768

// MaxContextTokens is the largest context window Stratus accepts.
const MaxContextTokens = 4194304

// ScaleToContext grows limit in proportion to a model context window larger
// than BaseContextTokens. An unknown window (0) or one no larger than
// BaseContextTokens keeps limit unchanged; a window above MaxContextTokens
// (a hand-edited .stratus.json) counts as MaxContextTokens.
func ScaleToContext(limit, contextTokens int) int {
	if contextTokens <= BaseContextTokens {
		return limit
	}
	contextTokens = min(contextTokens, MaxContextTokens)
	return int(int64(limit) * int64(contextTokens) / BaseContextTokens)
}
