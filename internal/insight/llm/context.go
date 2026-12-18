package llm

// BaseContextTokens is the model context window, in tokens, that the fixed
// input limits of the wiki and onboarding were sized for.
const BaseContextTokens = 32768

// ScaleToContext grows limit in proportion to a model context window larger
// than BaseContextTokens. An unknown window (0) or one no larger than
// BaseContextTokens keeps limit unchanged.
func ScaleToContext(limit, contextTokens int) int {
	if contextTokens <= BaseContextTokens {
		return limit
	}
	return int(int64(limit) * int64(contextTokens) / BaseContextTokens)
}
