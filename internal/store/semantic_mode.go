package store

import "strings"

// M4 (S6): opt-in semantic search. QBIT_JAY_SEMANTIC=off|auto selects whether
// mem_search appends, behind the results the lexical search (and the M4.1
// tiers) returned, memories whose embedding is close to the query. Off is the
// default and the store then behaves exactly as without this feature: no model
// is read, no goroutine starts, the reserved embedding columns are never
// written and no search result changes.

// SemanticMode selects whether the store embeds memories and searches them by
// meaning.
type SemanticMode string

const (
	// SemanticOff (the zero value) never reads a model and never writes an
	// embedding. It is the library default and qbit-jay's default.
	SemanticOff SemanticMode = ""
	// SemanticAuto uses the installed model: the semantic append at search and,
	// where Config.SemanticBackground is set, the background embedder. With no
	// model installed it behaves exactly as off and says so once in the log.
	SemanticAuto SemanticMode = "auto"
)

// ParseSemanticMode maps the value of QBIT_JAY_SEMANTIC: only "auto" (any case,
// surrounding spaces ignored) turns the feature on. Empty, "off" and any other
// value are off, so a typo never starts a model download-sized feature.
func ParseSemanticMode(v string) SemanticMode {
	if strings.EqualFold(strings.TrimSpace(v), "auto") {
		return SemanticAuto
	}
	return SemanticOff
}
