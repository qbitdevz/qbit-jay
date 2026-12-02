//go:build eval

package eval

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// M4.1 option (a): protocol-only expansion. The agent reads the mem_search
// description and writes a better query. E2 simulates that step with a fixture
// generated once by an LLM, like the E2 queries themselves.

// AgentFixturePath holds the agent expansions of the Spanish E2 queries.
var AgentFixturePath = filepath.Join("testdata", "m41_agent_expansions.json")

// Description texts of mem_search. D0 is what the tool says today
// (internal/mcp/mcp.go); the others are the candidates.
const (
	// DescCurrent is the description as shipped.
	DescCurrent = "Search your persistent memory across all sessions. Use this to find past decisions, bugs fixed, patterns used, files changed, or any context from previous coding sessions."

	// DescExpand is the text the simulated agent followed for the "original
	// plus English terms" variants (A1, A2): the current description plus one
	// sentence.
	DescExpand = DescCurrent + ` Memories are mostly written in English. If your query is in another language, also add the English equivalents and a few synonyms of its key terms, and pass match_mode "any".`

	// DescExpandCompact says the same in fewer words by tightening the
	// existing sentence instead of appending to it.
	DescExpandCompact = `Search persistent memory for past decisions, bugs, patterns, files, context. Memories are in English: if your query is not, add English terms and synonyms and use match_mode "any".`

	// DescExpandKeywords is DescExpand plus an instruction to search with
	// keywords: the protocol the "k" variants (a1k, a2k) simulate.
	DescExpandKeywords = DescCurrent + ` Memories are mostly written in English. Search with keywords, not sentences. If your query is in another language, also add the English equivalents and a few synonyms of its key terms, and pass match_mode "any".`

	// DescExpandKeywordsCompact is DescExpandKeywords with the existing sentence tightened.
	DescExpandKeywordsCompact = `Search persistent memory for past decisions, bugs, patterns, files. Use keywords. Memories are in English: if your query is not, add English terms and synonyms and use match_mode "any".`

	// DescTranslate is the text for the "English only" variant (A3): the agent
	// rewrites the query in English instead of adding to it.
	DescTranslate = DescCurrent + ` Memories are in English: write the query in English (translate its key terms).`

	// DescTranslateCompact is DescTranslate with the existing sentence tightened.
	DescTranslateCompact = `Search persistent memory across sessions for past decisions, bugs, patterns, files, context. Memories are in English: write the query in English.`
)

// AgentProcedure documents how the expansions were produced.
const AgentProcedure = "One pass by an LLM (Claude, the coding agent of task M4.1-T1) over the 231 Spanish queries of the E2 fixture, " +
	"acting as an agent that has just read DescExpand: for each query it wrote the English equivalents of the key terms " +
	"('english', faithful translation, no invented content) and, when natural, one to three synonyms ('synonyms'). " +
	"It saw only the query text. It had not read any memory text, the corpus generator or its lexicon, and did not look at " +
	"any search result. Not regenerated or tuned afterwards."

// AgentExpansion is the agent's expansion of one Spanish E2 query.
type AgentExpansion struct {
	Mem      string `json:"mem"`
	Kind     string `json:"kind"`
	English  string `json:"english"`
	Synonyms string `json:"synonyms,omitempty"`
}

// AgentFixture is stored in testdata with a fingerprint over everything that
// defines it, so a change to the E2 queries, the description text or an
// expansion is detected.
type AgentFixture struct {
	Procedure     string            `json:"procedure"`
	Descriptions  map[string]string `json:"descriptions"`
	E2QueriesHash string            `json:"e2_queries_sha256"`
	Fingerprint   string            `json:"fingerprint"`
	Expansions    []AgentExpansion  `json:"expansions"`
}

func e2QueriesHash(f *Fixture) string {
	h := sha256.New()
	for _, q := range f.Queries {
		fmt.Fprintf(h, "%s|%s|%s|%s\n", q.Mem, q.Lang, q.Kind, q.Query)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (a *AgentFixture) fingerprint() string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\n%s\n", a.Procedure, a.E2QueriesHash)
	for _, k := range SortedKeys(a.Descriptions) {
		fmt.Fprintf(h, "%s=%s\n", k, a.Descriptions[k])
	}
	for _, e := range a.Expansions {
		fmt.Fprintf(h, "%s|%s|%s|%s\n", e.Mem, e.Kind, e.English, e.Synonyms)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func agentDescriptions() map[string]string {
	return map[string]string{"current": DescCurrent, "expand": DescExpand, "expand_compact": DescExpandCompact,
		"expand_keywords": DescExpandKeywords, "expand_keywords_compact": DescExpandKeywordsCompact,
		"translate": DescTranslate, "translate_compact": DescTranslateCompact}
}

// LoadAgentFixture reads the fixture and checks the fingerprint and that it
// still matches the E2 queries and the description text.
func LoadAgentFixture(f *Fixture) (*AgentFixture, error) {
	data, err := os.ReadFile(AgentFixturePath)
	if err != nil {
		return nil, err
	}
	var a AgentFixture
	if err := json.Unmarshal(data, &a); err != nil {
		return nil, fmt.Errorf("parse %s: %w", AgentFixturePath, err)
	}
	if got := e2QueriesHash(f); got != a.E2QueriesHash {
		return nil, fmt.Errorf("the E2 queries changed (%s != %s): the agent expansions must be regenerated", got, a.E2QueriesHash)
	}
	for k, v := range agentDescriptions() {
		if a.Descriptions[k] != v {
			return nil, fmt.Errorf("description %q in the fixture differs from the code", k)
		}
	}
	if got := a.fingerprint(); got != a.Fingerprint {
		return nil, fmt.Errorf("agent fixture fingerprint %s != stored %s", got, a.Fingerprint)
	}
	return &a, nil
}

// ParseAgentLines builds the fixture from "idk|english|synonyms" lines, where
// id is the memory number and k is s(ame), k(w) or c(ross).
func ParseAgentLines(raw string, f *Fixture) (*AgentFixture, error) {
	kinds := map[byte]string{'s': KindSame, 'k': KindKW, 'c': KindCross}
	a := &AgentFixture{Procedure: AgentProcedure, Descriptions: agentDescriptions(), E2QueriesHash: e2QueriesHash(f)}
	want := map[string]bool{}
	for _, q := range f.Queries {
		if q.Lang == "es" {
			want[q.Mem+"|"+q.Kind] = true
		}
	}
	for n, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		p := strings.Split(line, "|")
		if len(p) != 3 || len(p[0]) < 2 {
			return nil, fmt.Errorf("line %d: want id|english|synonyms", n+1)
		}
		kind, ok := kinds[p[0][len(p[0])-1]]
		if !ok {
			return nil, fmt.Errorf("line %d: unknown kind in %q", n+1, p[0])
		}
		key := "m" + p[0][:len(p[0])-1]
		if !want[key+"|"+kind] {
			return nil, fmt.Errorf("line %d: %s %s is not a Spanish E2 query (or repeated)", n+1, key, kind)
		}
		delete(want, key+"|"+kind)
		a.Expansions = append(a.Expansions, AgentExpansion{Mem: key, Kind: kind, English: strings.TrimSpace(p[1]), Synonyms: strings.TrimSpace(p[2])})
	}
	if len(want) != 0 {
		return nil, fmt.Errorf("%d Spanish queries have no expansion", len(want))
	}
	a.Fingerprint = a.fingerprint()
	return a, nil
}

// Lookup returns the expansion of a query, if it is a Spanish one.
func (a *AgentFixture) Lookup(q FixtureQuery) (AgentExpansion, bool) {
	for _, e := range a.Expansions {
		if e.Mem == q.Mem && e.Kind == q.Kind {
			return e, q.Lang == "es"
		}
	}
	return AgentExpansion{}, false
}
