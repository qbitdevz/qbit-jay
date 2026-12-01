package store

import (
	"context"
	"database/sql"
	"math"
	"path"
	"sort"
	"strings"
	"time"
	"unicode"
)

// Reasons attached to the observations a ContextRanker selects. They travel in
// the structured (JSON) forms of the context; the agent text never carries
// them because a reason on every bullet would add bytes to the injection.
const (
	ReasonBranch    = "rama"
	ReasonFile      = "archivo modificado"
	ReasonODD       = "espejo ODD"
	ReasonQuery     = "consulta"
	ReasonSubfolder = "subcarpeta"
	ReasonRecent    = "reciente"
)

// ContextSignals are the cheap, local hints of the moment a ranker may use.
// Every field is optional; the zero value means "no signal".
type ContextSignals struct {
	// Branch is the git branch name as reported (empty when detached or
	// unknown). It is informational: ranking uses the tokens and the slug.
	Branch string
	// SubfolderPath is the working directory relative to the repository root,
	// slash separated (informational, like Branch).
	SubfolderPath string
	// BranchTokens are the significant tokens of the git branch name.
	BranchTokens []string
	// BranchSlug is the branch name without its type prefix
	// (feat/website-v2 -> website-v2), matched as a whole against topic keys.
	BranchSlug string
	// Subfolder holds the tokens of the working directory relative to the
	// repository root.
	Subfolder []string
	// ModifiedFiles are repo-relative paths from `git status --porcelain`.
	ModifiedFiles []string
	// Query is free text from the caller (mem_context `query`, GET /context `query`).
	Query string
}

// Active reports whether any caller-provided signal is present.
func (g ContextSignals) Active() bool {
	return len(g.BranchTokens) > 0 || g.BranchSlug != "" || len(g.Subfolder) > 0 ||
		len(g.ModifiedFiles) > 0 || strings.TrimSpace(g.Query) != ""
}

// ContextItem describes one observation injected into the context and why.
type ContextItem struct {
	ID     int64  `json:"id"`
	SyncID string `json:"sync_id,omitempty"`
	Type   string `json:"type"`
	Title  string `json:"title"`
	Reason string `json:"reason"`
}

// ContextReport receives the structured view of a rendered context. Only the
// observations that made it into the returned text are listed, and only when
// the ranker attached reasons (the upstream default does not).
type ContextReport struct {
	Items []ContextItem `json:"items,omitempty"`

	// Ranker is the name of the ranker that selected the observations
	// ("recency" when ContextOptions.Ranker is nil).
	Ranker string `json:"ranker,omitempty"`
	// Computed reports whether a ranker ran and attached reasons. False means
	// reasons were not computed (upstream's default path), which an empty Items
	// then does not tell apart from "nothing to inject".
	Computed bool `json:"computed"`
	// ObservationBytes is the size of the "### Recent Observations" bullets that
	// are present in the returned text.
	ObservationBytes int `json:"observation_bytes"`
	// BudgetBytes is the byte budget the selection was held to: what the recency
	// window would use, plus bytes freed by omitted empty sessions. A ranker that
	// does not report one is judged against its own selection.
	BudgetBytes int `json:"budget_bytes"`
	// BudgetSource says where BudgetBytes comes from: BudgetSourceRanker when
	// the ranker reported it, BudgetSourceUsed when none did (recency) and the
	// budget is just the bytes used, so a meter against it would always read
	// 100 % and mean nothing.
	BudgetSource string `json:"budget_source"`
}

// Values of ContextReport.BudgetSource.
const (
	BudgetSourceRanker = "ranker"
	BudgetSourceUsed   = "used"
)

// RankOutcome lets a ranker report facts about its selection that the list
// itself does not carry.
type RankOutcome struct {
	BudgetBytes int
}

// ContextRankRequest is what a ranker needs to choose the unpinned
// observations of a context.
type ContextRankRequest struct {
	Project string
	Scope   string
	// SessionID restricts the pool to one session (compaction context).
	SessionID string
	// Limit is the number of observations upstream would render.
	Limit   int
	Compact bool
	Signals ContextSignals
	// FreedBytes are bytes the caller saved elsewhere in the same context
	// (empty sessions omitted); a ranker may spend them on relevant memories
	// but never more.
	FreedBytes int
	// Outcome, when non-nil, receives the ranker's own facts (see RankOutcome).
	Outcome *RankOutcome
}

// RankedObservation is a selected observation and its reason.
type RankedObservation struct {
	Observation
	Reason string
}

// ContextRanker picks the unpinned observations a context renders. It is the
// seam where upstream chooses the most recent rows.
type ContextRanker interface {
	Name() string
	// OmitEmptySessions reports whether "Recent Sessions" should skip sessions
	// with no observations and no summary (H13).
	OmitEmptySessions() bool
	Select(ctx context.Context, s *Store, req ContextRankRequest) ([]RankedObservation, error)
}

// RecencyContextRanker is upstream's behavior: the most recent unpinned
// observations, nothing else.
type RecencyContextRanker struct {
	// Label tags every item "reciente" so a structured report can list them.
	// Unset, the ranker carries no reasons, like upstream.
	Label bool
}

func (RecencyContextRanker) Name() string            { return "recency" }
func (RecencyContextRanker) OmitEmptySessions() bool { return false }

func (r RecencyContextRanker) Select(ctx context.Context, s *Store, req ContextRankRequest) ([]RankedObservation, error) {
	obs, err := s.baselineObservations(ctx, req, req.Compact)
	if err != nil {
		return nil, err
	}
	out := make([]RankedObservation, len(obs))
	for i, o := range obs {
		out[i] = RankedObservation{Observation: o}
		if r.Label {
			out[i].Reason = ReasonRecent
		}
	}
	return out, nil
}

// RelevanceContextRanker is the qbit-jay ranker: recent observations plus
// memories that match the signals of the moment, ordered by a combined score
// and cut to the same byte budget recency would have used.
type RelevanceContextRanker struct {
	// Now is the clock of the "active ODD mirror" window. Nil means time.Now.
	// Tests and the evaluator set it to replay a past moment.
	Now func() time.Time
}

func (RelevanceContextRanker) Name() string            { return "relevance" }
func (RelevanceContextRanker) OmitEmptySessions() bool { return true }

func (r RelevanceContextRanker) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// ContextRankerByName resolves a configured ranker name. Unknown or empty
// names select the default, recency (upstream's behavior); relevance is opt-in.
func ContextRankerByName(name string) ContextRanker {
	if strings.EqualFold(strings.TrimSpace(name), "relevance") {
		return RelevanceContextRanker{}
	}
	return RecencyContextRanker{}
}

// baselineObservations is upstream's selection: the most recent unpinned
// observations of the project/scope, or of the session for compaction.
func (s *Store) baselineObservations(ctx context.Context, req ContextRankRequest, compact bool) ([]Observation, error) {
	if req.SessionID != "" {
		project, _ := NormalizeProject(req.Project)
		return s.compactionObservations(ctx, req.SessionID, project, false, req.Limit)
	}
	return s.recentUnpinnedObservations(ctx, req.Project, req.Scope, req.Limit, compact)
}

const (
	// mirrorActiveWindow is how recently an ODD mirror (odd/*/tasks) must have
	// been updated to count as active. It is the single definition: the SQL
	// cutoff in recentAndMirrorObservations is computed from it and passed as a
	// parameter, and the scorer compares against it, so the two cannot drift.
	// DOCS.md and docs/qbit/CONTEXT-RANKING.md say "14 days"; change them with it.
	mirrorActiveWindow    = 14 * 24 * time.Hour
	relevanceCandidateCap = 30
	// maxCandidateTerms bounds the lookup terms of one candidate query.
	maxCandidateTerms = 6
	// candidateWindowRows is how many of the project's newest memories the
	// signal lookups examine. Reading more costs time in proportion; older
	// memories stay reachable through search.
	candidateWindowRows  = 500
	relevanceSessionPool = 200
	maxSignalTokens      = 12
	maxContentScanBytes  = 4000

	signalHitTopic       = 2.0
	signalHitTitle       = 1.5
	signalHitContent     = 0.75
	signalCapBranch      = 5.0
	signalCapSubfolder   = 2.0
	signalCapQuery       = 6.0
	signalFullPath       = 4.0
	signalBaseName       = 2.5
	signalMirror         = 1.5
	signalSubfolderScale = 0.6
	signalQueryScale     = 1.5
	signalQueryPhrase    = 2.0
	signalBranchSlug     = 2.0

	// signalQueryMinBodyTokens is how many distinct query tokens must appear in
	// a memory's body, with none in its title or topic key, for the query to count.
	signalQueryMinBodyTokens = 2
)

var contextStopTokens = map[string]bool{
	"feat": true, "fix": true, "feature": true, "bugfix": true, "hotfix": true, "chore": true,
	"refactor": true, "docs": true, "test": true, "tests": true, "main": true, "master": true,
	"develop": true, "dev": true, "release": true, "wip": true, "the": true, "and": true,
	"for": true, "with": true, "from": true, "into": true, "que": true, "los": true,
	"las": true, "una": true, "por": true, "con": true, "para": true, "del": true, "src": true,
	"internal": true, "cmd": true, "pkg": true, "lib": true,
}

// ContextTokens splits free text (a branch name, a path, a query) into
// lowercase alphanumeric tokens of at least three runes, dropping generic
// words. Order is kept and duplicates are removed.
func ContextTokens(text string) []string {
	var out []string
	seen := map[string]bool{}
	fields := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	for _, f := range fields {
		if len([]rune(f)) < 3 || contextStopTokens[f] || seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
		if len(out) >= maxSignalTokens {
			break
		}
	}
	return out
}

const (
	sigQuery = iota
	sigFile
	sigBranch
	sigODD
	sigSubfolder
)

var sigReasons = [5]string{ReasonQuery, ReasonFile, ReasonBranch, ReasonODD, ReasonSubfolder}

type rankCandidate struct {
	obs     Observation
	inBase  bool
	recency float64
	scores  [5]float64 // query, file, branch, odd, subfolder
	total   float64
	sig     float64
	reason  string
	size    int
}

func bulletSize(obs Observation, compact bool) int {
	var b strings.Builder
	writeObservationBullet(&b, obs, compact)
	return b.Len()
}

// Select implements ContextRanker. Candidates are the recent observations
// upstream would render plus bounded matches for the signals. Each gets
// recency + signal scores; the best are kept under the byte budget of the
// recency selection (plus bytes the caller freed), so relevant memories take
// the place of the least relevant recent ones and never grow the context.
func (r RelevanceContextRanker) Select(ctx context.Context, s *Store, req ContextRankRequest) ([]RankedObservation, error) {
	limit := req.Limit
	if limit <= 0 {
		limit = s.cfg.MaxContextResults
	}
	req.Limit = limit
	now := r.now()
	var base, mirrors []Observation
	var err error
	if req.SessionID == "" {
		base, mirrors, err = s.recentAndMirrorObservations(ctx, req, now)
	} else {
		// Compaction context (one session's own memories): upstream's
		// selection. compact is passed false because baselineObservations
		// ignores it for a session (compactionObservations has no compact
		// form) and the compaction text always renders the 300-character
		// previews. There is no ODD-mirror lookup on this path.
		base, err = s.baselineObservations(ctx, req, false)
	}
	if err != nil {
		return nil, err
	}
	baseBytes := 0
	for _, o := range base {
		baseBytes += bulletSize(o, req.Compact)
	}

	extras := s.relevanceCandidates(ctx, req, mirrors)
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	cands := make([]*rankCandidate, 0, len(base)+len(extras))
	seen := map[int64]bool{}
	for _, o := range base {
		seen[o.ID] = true
		cands = append(cands, &rankCandidate{obs: o, inBase: true})
	}
	for _, o := range extras {
		if seen[o.ID] {
			continue
		}
		seen[o.ID] = true
		cands = append(cands, &rankCandidate{obs: o})
	}

	// Recency position over the whole pool (newest first).
	byAge := append([]*rankCandidate(nil), cands...)
	sort.SliceStable(byAge, func(i, j int) bool {
		if byAge[i].obs.CreatedAt != byAge[j].obs.CreatedAt {
			return byAge[i].obs.CreatedAt > byAge[j].obs.CreatedAt
		}
		return byAge[i].obs.ID > byAge[j].obs.ID
	})
	matcher := newSignalMatcher(req.Signals, now)
	for pos, c := range byAge {
		c.recency = 1 / (1 + float64(pos)/float64(limit))
		matcher.score(c)
		c.size = bulletSize(c.obs, req.Compact)
	}

	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].total != cands[j].total {
			return cands[i].total > cands[j].total
		}
		if cands[i].obs.CreatedAt != cands[j].obs.CreatedAt {
			return cands[i].obs.CreatedAt > cands[j].obs.CreatedAt
		}
		return cands[i].obs.ID > cands[j].obs.ID
	})

	// Bytes freed by the caller (empty sessions) are spent on extra relevant
	// memories, sized in average bullets of the recent window.
	extraSlots := 0
	if req.FreedBytes > 0 && len(base) > 0 {
		if avg := baseBytes / len(base); avg > 0 {
			extraSlots = req.FreedBytes / avg
		}
	}
	budget := baseBytes + req.FreedBytes
	if req.Outcome != nil {
		req.Outcome.BudgetBytes = budget
	}
	// Relevance may replace at most half of the recent window, so a noisy
	// signal cannot wipe out recency.
	nonRecentCap := limit / 2
	if queryOnlyEvidence(req.Signals) {
		// A free-text query is one uncorroborated source: with no branch,
		// folder or file signal to agree with it, it may replace fewer.
		nonRecentCap = limit / 4
	}
	if nonRecentCap < 1 {
		nonRecentCap = 1
	}

	var out []RankedObservation
	used, nonRecent, plain := 0, 0, 0
	for _, c := range cands {
		if used+c.size > budget {
			continue
		}
		if len(out) >= limit+extraSlots {
			break
		}
		if c.sig <= 0 && plain >= limit {
			continue // spare slots are only for relevant memories
		}
		if !c.inBase {
			if c.sig <= 0 || nonRecent >= nonRecentCap {
				continue
			}
			nonRecent++
		}
		if c.sig <= 0 {
			plain++
		}
		used += c.size
		out = append(out, RankedObservation{Observation: c.obs, Reason: c.reason})
	}
	return out, nil
}

// recentAndMirrorObservations reads, in one statement, upstream's recent window
// (the same rows and order recentUnpinnedObservations returns) and the active
// ODD mirrors of the project. Every statement costs a fixed amount to prepare
// and run, and the mirror lookup is the one query the ranker always makes, so
// it shares the recent window's statement instead of adding a round trip.
// Mirrors are the memories under odd/*/tasks updated within mirrorActiveWindow
// of now, plus the mirror the branch names (feat/website-v2 ->
// odd/website-v2/tasks) whatever its age. The topic-key range lets SQLite use
// idx_obs_topic and touch only odd/ rows; the LIKE keeps the exact shape.
func (s *Store) recentAndMirrorObservations(ctx context.Context, req ContextRankRequest, now time.Time) (recent, mirrors []Observation, err error) {
	project, _ := NormalizeProject(req.Project)
	limit := req.Limit
	if limit <= 0 {
		limit = s.cfg.MaxContextResults
	}
	scoped := ""
	var scopeArgs []any
	if project != "" {
		scoped += " AND LOWER(o.project) = ?"
		scopeArgs = append(scopeArgs, project)
	}
	if req.Scope != "" {
		scoped += " AND o.scope = ?"
		scopeArgs = append(scopeArgs, normalizeScope(req.Scope))
	}
	cutoff := now.Add(-mirrorActiveWindow).UTC().Format("2006-01-02 15:04:05")
	branchMirror := ""
	if slug := strings.ToLower(strings.TrimSpace(req.Signals.BranchSlug)); slug != "" {
		branchMirror = "odd/" + slug + "/tasks"
	}
	// k is the sort key of each part (the column upstream orders it by), so the
	// outer ORDER BY keeps every part in the order its own query produced.
	query := `
		SELECT ` + observationSelectColumns + `, k, src FROM (
			SELECT *, datetime(created_at) AS k, 0 AS src FROM (
				SELECT o.* FROM observations o
				WHERE o.deleted_at IS NULL AND o.pinned = 0` + scoped + `
				ORDER BY datetime(o.created_at) DESC, o.id DESC LIMIT ?)
			UNION ALL
			SELECT *, datetime(updated_at) AS k, 1 AS src FROM (
				SELECT o.* FROM observations o INDEXED BY idx_obs_topic
				WHERE o.deleted_at IS NULL AND o.pinned = 0` + scoped + `
				AND o.topic_key >= 'odd/' AND o.topic_key < 'odd0' AND o.topic_key LIKE 'odd/%/tasks'
				AND (datetime(o.updated_at) >= ? OR o.topic_key = ?)
				ORDER BY datetime(o.updated_at) DESC, o.id DESC LIMIT ?))
		ORDER BY src, k DESC, id DESC`
	args := append(append([]any{}, scopeArgs...), limit)
	args = append(args, scopeArgs...)
	args = append(args, cutoff, branchMirror, relevanceCandidateCap)

	rows, err := s.queryContextSection(ctx, s.db, query, args...)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var o Observation
		var k sql.NullString
		var src int
		if err = scanObservationRow(rowsWithExtra{rows, []any{&k, &src}}, &o); err != nil {
			return nil, nil, err
		}
		if src == 0 {
			recent = append(recent, o)
		} else {
			mirrors = append(mirrors, o)
		}
	}
	return recent, mirrors, rows.Err()
}

// rowsWithExtra lets scanObservationRow read a row that carries extra trailing
// columns.
type rowsWithExtra struct {
	rowScanner
	extra []any
}

func (r rowsWithExtra) Scan(dest ...any) error {
	return r.rowScanner.Scan(append(dest, r.extra...)...)
}

// relevanceCandidates gathers non-baseline memories that may match a signal.
// Every source is bounded and every query is skipped when its signal is absent:
// with no git or query signal nothing is looked up here; the active ODD mirrors
// arrive with the recent window (recentAndMirrorObservations). There is no full-text search: ranking
// every match of the trigram index cost more than the rest of the context. A
// failing source only means fewer candidates (down to plain recency).
// Cancellation is checked by the caller.
func (s *Store) relevanceCandidates(ctx context.Context, req ContextRankRequest, mirrors []Observation) []Observation {
	var out []Observation
	add := func(obs []Observation) {
		for _, o := range obs {
			if !o.Pinned && o.DeletedAt == nil {
				out = append(out, o)
			}
		}
	}
	if !req.Signals.Active() && req.SessionID != "" {
		return nil // compaction pool is the session's own rows; nothing to promote
	}
	if req.SessionID != "" {
		project, _ := NormalizeProject(req.Project)
		if obs, err := s.compactionObservations(ctx, req.SessionID, project, false, relevanceSessionPool); err == nil {
			add(obs)
		}
		return out
	}

	add(mirrors) // read together with the recent window, see recentAndMirrorObservations

	// Title and topic-key matches among the newest memories of the project.
	// The caller's query is searched on its own so the noisier git signals
	// (branch, folder, file names) cannot crowd it out. Only titles and topic
	// keys are searched: a token there says what the memory is about, while one
	// in its body is incidental (and costlier to find), so body-only matches are
	// not promoted. The lookup is bounded to candidateWindowRows rows, which
	// keeps its cost independent of how large the store grows.
	var gitTerms []string
	gitTerms = append(gitTerms, req.Signals.BranchTokens...)
	gitTerms = append(gitTerms, req.Signals.Subfolder...)
	gitTerms = append(gitTerms, fileStems(req.Signals.ModifiedFiles)...)
	var groups [][]string
	for _, terms := range [][]string{
		signalLookupTerms(ContextTokens(req.Signals.Query), ""),
		signalLookupTerms(ContextTokens(strings.Join(gitTerms, " ")), req.Signals.BranchSlug),
	} {
		if len(terms) > 0 {
			groups = append(groups, terms)
		}
	}
	if len(groups) > 0 {
		if obs, err := s.recentTitleMatches(ctx, req, groups, relevanceCandidateCap); err == nil {
			add(obs)
		}
	}
	return out
}

// signalLookupTerms picks at most maxCandidateTerms lookup terms from the tokens
// and the branch slug (as a whole), longest first: a long word is rarer and
// more specific than a short one. Ties keep their order.
func signalLookupTerms(tokens []string, slug string) []string {
	terms := make([]string, 0, len(tokens)+1)
	terms = append(terms, tokens...)
	if slug = strings.ToLower(strings.TrimSpace(slug)); len([]rune(slug)) >= 3 {
		terms = append(terms, slug)
	}
	sort.SliceStable(terms, func(i, j int) bool { return len([]rune(terms[i])) > len([]rune(terms[j])) })
	if len(terms) > maxCandidateTerms {
		terms = terms[:maxCandidateTerms]
	}
	return terms
}

// recentTitleMatches returns, newest first, the unpinned memories among the
// newest candidateWindowRows of the request's project/scope whose title or
// topic key contains any term of a group, at most limit per group (the groups
// are the query and the git signals, kept apart so one cannot crowd out the
// other). One statement reads the window once for all groups. The window is cut
// by id before the text test, so the work is bounded by the window, not by the
// store.
func (s *Store) recentTitleMatches(ctx context.Context, req ContextRankRequest, groups [][]string, limit int) ([]Observation, error) {
	project, _ := NormalizeProject(req.Project)
	window := `SELECT id, title || ' ' || ifnull(topic_key, '') AS hay FROM observations WHERE deleted_at IS NULL AND pinned = 0`
	var args []any
	if project != "" {
		window += " AND LOWER(project) = ?"
		args = append(args, project)
	}
	if req.Scope != "" {
		window += " AND scope = ?"
		args = append(args, normalizeScope(req.Scope))
	}
	window += " ORDER BY id DESC LIMIT ?"
	args = append(args, candidateWindowRows)

	// LIKE is case-insensitive for ASCII, so the haystack is joined once per
	// row and each term costs a single comparison.
	parts := make([]string, 0, len(groups))
	for _, terms := range groups {
		conds := make([]string, 0, len(terms))
		for _, t := range terms {
			conds = append(conds, "hay LIKE ? ESCAPE '\\'")
			args = append(args, "%"+escapeLIKE(t)+"%")
		}
		args = append(args, limit)
		parts = append(parts, `SELECT id FROM (SELECT id FROM w WHERE `+strings.Join(conds, " OR ")+` ORDER BY id DESC LIMIT ?)`)
	}
	// Only id and a short haystack are read for the window; full rows are
	// fetched for the matches.
	query := `WITH w AS MATERIALIZED (` + window + `)
		SELECT ` + observationSelectColumns + ` FROM observations o WHERE o.id IN (` + strings.Join(parts, " UNION ") + `)
		ORDER BY o.id DESC`
	return s.queryContextObservations(ctx, s.db, query, args, false)
}

// queryOnlyEvidence reports whether the free-text query is the only active
// signal.
func queryOnlyEvidence(g ContextSignals) bool {
	return strings.TrimSpace(g.Query) != "" && len(g.BranchTokens) == 0 && g.BranchSlug == "" &&
		len(g.Subfolder) == 0 && len(g.ModifiedFiles) == 0
}

func fileStems(files []string) []string {
	out := make([]string, 0, len(files))
	for _, f := range files {
		base := path.Base(strings.ReplaceAll(f, "\\", "/"))
		out = append(out, strings.TrimSuffix(base, path.Ext(base)))
	}
	return out
}

type signalMatcher struct {
	branch, subfolder, query []string
	slug, phrase             string
	files                    []string
	now                      time.Time
}

func newSignalMatcher(g ContextSignals, now time.Time) *signalMatcher {
	m := &signalMatcher{now: now, slug: strings.ToLower(strings.TrimSpace(g.BranchSlug))}
	m.branch = lowerAll(g.BranchTokens, maxSignalTokens)
	m.subfolder = lowerAll(g.Subfolder, maxSignalTokens)
	m.query = ContextTokens(g.Query)
	if q := strings.ToLower(strings.TrimSpace(g.Query)); len([]rune(q)) >= 4 && len(q) <= 200 {
		m.phrase = q
	}
	for _, f := range g.ModifiedFiles {
		f = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(f), "\\", "/"))
		if f != "" && len(m.files) < 30 {
			m.files = append(m.files, f)
		}
	}
	return m
}

func lowerAll(in []string, max int) []string {
	var out []string
	for _, v := range in {
		if v = strings.ToLower(strings.TrimSpace(v)); v != "" && len(out) < max {
			out = append(out, v)
		}
	}
	return out
}

func tokenHits(tokens []string, title, topic, content string) float64 {
	sum := 0.0
	for _, t := range tokens {
		switch {
		case strings.Contains(topic, t):
			sum += signalHitTopic
		case strings.Contains(title, t):
			sum += signalHitTitle
		case strings.Contains(content, t):
			sum += signalHitContent
		}
	}
	return sum
}

// queryScore scores a memory against the free-text query. A natural-language
// query is full of words that appear everywhere, so evidence has to be strong
// enough to move a memory: a query token in the title or topic key (what the
// memory is about), the whole query verbatim, or at least two distinct query
// tokens in the body. A single token found only in the body scores nothing.
// Title and topic-key hits weigh more than body hits.
func (m *signalMatcher) queryScore(title, topic, content string) float64 {
	sum, strong, body := 0.0, 0, 0
	for _, t := range m.query {
		switch {
		case strings.Contains(topic, t):
			sum += signalHitTopic
			strong++
		case strings.Contains(title, t):
			sum += signalHitTitle
			strong++
		case strings.Contains(content, t):
			sum += signalHitContent
			body++
		}
	}
	sum *= signalQueryScale
	if m.phrase != "" && (strings.Contains(title, m.phrase) || strings.Contains(content, m.phrase)) {
		sum += signalQueryPhrase
		strong++
	}
	if strong == 0 && body < signalQueryMinBodyTokens {
		return 0
	}
	return math.Min(sum, signalCapQuery)
}

func (m *signalMatcher) score(c *rankCandidate) {
	title := strings.ToLower(c.obs.Title)
	topic := ""
	if c.obs.TopicKey != nil {
		topic = strings.ToLower(*c.obs.TopicKey)
	}
	content := c.obs.Content
	if len(content) > maxContentScanBytes {
		content = truncateUTF8Prefix(content, maxContentScanBytes)
	}
	content = strings.ToLower(content)

	branch := tokenHits(m.branch, title, topic, content)
	if m.slug != "" && (strings.Contains(topic, m.slug) || strings.Contains(title, m.slug)) {
		branch += signalBranchSlug
	}
	c.scores[sigBranch] = math.Min(branch, signalCapBranch)
	c.scores[sigSubfolder] = math.Min(tokenHits(m.subfolder, title, topic, content)*signalSubfolderScale, signalCapSubfolder)

	c.scores[sigQuery] = m.queryScore(title, topic, content)

	file := 0.0
	hay := title + "\n" + topic + "\n" + content
	for _, f := range m.files {
		if strings.Contains(hay, f) {
			file = signalFullPath
			break
		}
		if base := path.Base(f); len(base) >= 4 && strings.Contains(hay, base) && file < signalBaseName {
			file = signalBaseName
		}
	}
	c.scores[sigFile] = file

	if strings.HasPrefix(topic, "odd/") && strings.HasSuffix(topic, "/tasks") {
		if t, err := parseObservationTime(c.obs.UpdatedAt); err == nil && m.now.Sub(t) <= mirrorActiveWindow {
			c.scores[sigODD] = signalMirror
		}
	}

	best, bestIdx := 0.0, -1
	for i, v := range c.scores {
		c.sig += v
		if v > best {
			best, bestIdx = v, i
		}
	}
	c.total = c.recency + c.sig
	c.reason = ReasonRecent
	if bestIdx >= 0 {
		c.reason = sigReasons[bestIdx]
	}
}
