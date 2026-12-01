package store

import (
	"context"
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
type RecencyContextRanker struct{}

func (RecencyContextRanker) Name() string            { return "recency" }
func (RecencyContextRanker) OmitEmptySessions() bool { return false }

func (RecencyContextRanker) Select(ctx context.Context, s *Store, req ContextRankRequest) ([]RankedObservation, error) {
	obs, err := s.baselineObservations(ctx, req, req.Compact)
	if err != nil {
		return nil, err
	}
	out := make([]RankedObservation, len(obs))
	for i, o := range obs {
		out[i] = RankedObservation{Observation: o}
	}
	return out, nil
}

// RelevanceContextRanker is the qbit-jay ranker: recent observations plus
// memories that match the signals of the moment, ordered by a combined score
// and cut to the same byte budget recency would have used.
type RelevanceContextRanker struct{}

func (RelevanceContextRanker) Name() string            { return "relevance" }
func (RelevanceContextRanker) OmitEmptySessions() bool { return true }

// ContextRankerByName resolves a configured ranker name. Unknown or empty
// names select the default (relevance).
func ContextRankerByName(name string) ContextRanker {
	if strings.EqualFold(strings.TrimSpace(name), "recency") {
		return RecencyContextRanker{}
	}
	return RelevanceContextRanker{}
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
	mirrorActiveWindow    = 14 * 24 * time.Hour
	relevanceCandidateCap = 30
	relevanceSessionPool  = 200
	maxSignalTokens       = 12
	maxContentScanBytes   = 4000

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
func (RelevanceContextRanker) Select(ctx context.Context, s *Store, req ContextRankRequest) ([]RankedObservation, error) {
	limit := req.Limit
	if limit <= 0 {
		limit = s.cfg.MaxContextResults
	}
	req.Limit = limit
	base, err := s.baselineObservations(ctx, req, false)
	if err != nil {
		return nil, err
	}
	baseBytes := 0
	for _, o := range base {
		baseBytes += bulletSize(o, req.Compact)
	}

	extras := s.relevanceCandidates(ctx, req)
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
	matcher := newSignalMatcher(req.Signals, time.Now())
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
	// Relevance may replace at most half of the recent window, so a noisy
	// signal cannot wipe out recency.
	nonRecentCap := limit / 2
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

// relevanceCandidates gathers non-baseline memories that may match a signal.
// Every source is bounded; a failing source only means fewer candidates (down
// to plain recency). Cancellation is checked by the caller.
func (s *Store) relevanceCandidates(ctx context.Context, req ContextRankRequest) []Observation {
	var out []Observation
	add := func(obs []Observation) {
		for _, o := range obs {
			if !o.Pinned && o.DeletedAt == nil {
				out = append(out, o)
			}
		}
	}
	if req.SessionID != "" {
		project, _ := NormalizeProject(req.Project)
		if obs, err := s.compactionObservations(ctx, req.SessionID, project, false, relevanceSessionPool); err == nil {
			add(obs)
		}
		return out
	}

	// Active ODD mirrors of the project.
	if obs, err := s.scopedContextObservations(ctx, req,
		`o.topic_key LIKE 'odd/%/tasks' AND datetime(o.updated_at) >= datetime('now', ?)`,
		[]any{"-14 days"}, "datetime(o.updated_at) DESC, o.id DESC", relevanceCandidateCap); err == nil {
		add(obs)
	}

	// Topic keys that carry a branch/query token (feat/website-v2 <-> odd/website-v2/tasks).
	tokenSrc := []string{req.Signals.BranchSlug, strings.Join(req.Signals.BranchTokens, " "), req.Signals.Query}
	tokens := ContextTokens(strings.Join(tokenSrc, " "))
	if slug := strings.ToLower(strings.TrimSpace(req.Signals.BranchSlug)); slug != "" {
		tokens = append([]string{slug}, tokens...)
	}
	if len(tokens) > 6 {
		tokens = tokens[:6]
	}
	if len(tokens) > 0 {
		var conds []string
		var args []any
		for _, t := range tokens {
			conds = append(conds, `LOWER(o.topic_key) LIKE ? ESCAPE '\'`)
			args = append(args, "%"+escapeLIKE(t)+"%")
		}
		if obs, err := s.scopedContextObservations(ctx, req, "("+strings.Join(conds, " OR ")+")", args,
			"datetime(o.updated_at) DESC, o.id DESC", relevanceCandidateCap); err == nil {
			add(obs)
		}
	}

	// Full-text candidates. The caller's query is searched on its own so the
	// noisier git signals (branch, folder, file names) cannot crowd it out.
	var gitTerms []string
	gitTerms = append(gitTerms, req.Signals.BranchTokens...)
	gitTerms = append(gitTerms, req.Signals.Subfolder...)
	gitTerms = append(gitTerms, fileStems(req.Signals.ModifiedFiles)...)
	for _, src := range [][]string{{req.Signals.Query}, gitTerms} {
		terms := ContextTokens(strings.Join(src, " "))
		if len(terms) == 0 {
			continue
		}
		res, err := s.SearchContext(ctx, strings.Join(terms, " "), SearchOptions{
			Project: req.Project, Scope: req.Scope, Limit: relevanceCandidateCap, MatchMode: "any",
		})
		if err != nil {
			continue
		}
		for _, r := range res {
			add([]Observation{r.Observation})
		}
	}
	return out
}

func fileStems(files []string) []string {
	out := make([]string, 0, len(files))
	for _, f := range files {
		base := path.Base(strings.ReplaceAll(f, "\\", "/"))
		out = append(out, strings.TrimSuffix(base, path.Ext(base)))
	}
	return out
}

// scopedContextObservations runs a bounded unpinned-observation query for the
// request's project/scope with one extra condition.
func (s *Store) scopedContextObservations(ctx context.Context, req ContextRankRequest, cond string, condArgs []any, order string, limit int) ([]Observation, error) {
	project, _ := NormalizeProject(req.Project)
	query := `SELECT ` + observationSelectColumns + ` FROM observations o WHERE o.deleted_at IS NULL AND o.pinned = 0 AND ` + cond
	args := append([]any{}, condArgs...)
	if project != "" {
		query += " AND LOWER(o.project) = ?"
		args = append(args, project)
	}
	if req.Scope != "" {
		query += " AND o.scope = ?"
		args = append(args, normalizeScope(req.Scope))
	}
	query += " ORDER BY " + order + " LIMIT ?"
	args = append(args, limit)
	return s.queryContextObservations(ctx, s.db, query, args, false)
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

	q := tokenHits(m.query, title, topic, content) * signalQueryScale
	if m.phrase != "" && (strings.Contains(title, m.phrase) || strings.Contains(content, m.phrase)) {
		q += signalQueryPhrase
	}
	c.scores[sigQuery] = math.Min(q, signalCapQuery)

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
