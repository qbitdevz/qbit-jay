package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

func pageGet(t *testing.T, srv *Server, target string) (int, string, http.Header) {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", target, nil)
	req.Host = "127.0.0.1" // the page only answers loopback host names
	srv.Handler().ServeHTTP(w, req)
	return w.Code, w.Body.String(), w.Header()
}

func pageEnv(t *testing.T, ranker string) {
	t.Helper()
	t.Setenv("QBIT_JAY_CONTEXT_RANKER", ranker)
	t.Setenv("ENGRAM_CONTEXT_RANKER", "")
	t.Setenv("QBIT_JAY_HTTP_TOKEN", "")
}

func TestDashboardContextPopulatedPreviewsRelevanceOverRecencyDefault(t *testing.T) {
	pageEnv(t, "")
	srv := New(rankHTTPStore(t), 0)
	q := url.Values{"project": {"alpha"}, "ranker": {"relevance"}, "query": {"stripe webhook"}}
	code, body, h := pageGet(t, srv, "/dashboard/context?"+q.Encode())
	if code != 200 || !strings.HasPrefix(h.Get("Content-Type"), "text/html") {
		t.Fatalf("status %d type %q", code, h.Get("Content-Type"))
	}
	for _, want := range []string{
		"Session context", "Injection order", "Stripe webhook secret rotation",
		`class="reason signal">consulta`, // the query reason, as the backend spells it
		`class="reason recent">reciente`,
		"preview · configured: recency", // clearly labelled preview
		"memories injected", "Bytes injected", "of ",
		"This is a preview",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("page lacks %q", want)
		}
	}
	if !regexp.MustCompile(`class="num">01<`).MatchString(body) {
		t.Fatal("rows must be numbered in injection order")
	}
	if strings.Contains(body, "<script") || strings.Contains(body, "http://") || strings.Contains(body, "https://") {
		t.Fatal("the page must not load scripts or remote resources")
	}
	if got := h.Get("Content-Security-Policy"); !strings.Contains(got, "default-src 'none'") {
		t.Fatalf("CSP = %q", got)
	}
	if h.Get("Cache-Control") != "no-store" {
		t.Fatal("the page must not be cached")
	}
}

func TestDashboardContextDefaultShowsConfiguredRecency(t *testing.T) {
	pageEnv(t, "")
	srv := New(rankHTTPStore(t), 0)
	code, body, _ := pageGet(t, srv, "/dashboard/context?project=alpha&query=stripe")
	if code != 200 {
		t.Fatalf("status %d", code)
	}
	if strings.Contains(body, "Stripe webhook secret rotation") {
		t.Fatal("the recency default must not let the query pull the old memory in")
	}
	if strings.Contains(body, "preview ·") || !strings.Contains(body, "Recency reads no signals") || !strings.Contains(body, "ranker=relevance") {
		t.Fatalf("recency must say so and offer the relevance preview:\n%s", body)
	}
	if !strings.Contains(body, "none active") {
		t.Fatal("recency has no active signal")
	}
	// Opted-in relevance is the configured ranker, so it is not a preview.
	pageEnv(t, "relevance")
	_, body, _ = pageGet(t, srv, "/dashboard/context?project=alpha&query="+url.QueryEscape("stripe webhook"))
	if !strings.Contains(body, "Stripe webhook secret rotation") || strings.Contains(body, "preview ·") {
		t.Fatal("configured relevance ranks with the query and is not labelled a preview")
	}
}

func TestDashboardContextEmptyAndIdleStates(t *testing.T) {
	pageEnv(t, "")
	cfg, err := store.DefaultConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.DataDir = t.TempDir()
	s, err := store.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.CreateSession("e", "emptyproj", ""); err != nil {
		t.Fatal(err)
	}
	srv := New(s, 0)
	code, body, _ := pageGet(t, srv, "/dashboard/context?project=emptyproj")
	if code != 200 || !strings.Contains(body, "Nothing to inject yet") || strings.Contains(body, "Injection order") {
		t.Fatalf("empty state: %d\n%s", code, body)
	}

	// Several projects and none chosen: idle, not an error.
	if err := s.CreateSession("e2", "other", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddObservation(store.AddObservationParams{SessionID: "e2", Project: "other", Scope: "project", Type: "note", Title: "x", Content: "y"}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSession("e3", "third", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddObservation(store.AddObservationParams{SessionID: "e3", Project: "third", Scope: "project", Type: "note", Title: "x", Content: "y"}); err != nil {
		t.Fatal(err)
	}
	code, body, _ = pageGet(t, srv, "/dashboard/context")
	if code != 200 || !strings.Contains(body, "Choose a project to preview") {
		t.Fatalf("idle state: %d", code)
	}
	if !strings.Contains(body, ">other</option>") {
		t.Fatal("project selector lacks the known project")
	}
	// A project without memories is not in the list but stays selected.
	_, body, _ = pageGet(t, srv, "/dashboard/context?project=emptyproj")
	if !strings.Contains(body, ">emptyproj</option>") {
		t.Fatal("the chosen project must stay in the selector")
	}
}

func TestDashboardContextGitFallbackNotice(t *testing.T) {
	pageEnv(t, "relevance")
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir()) // git cannot be found: the deterministic failure
	srv := New(rankHTTPStore(t), 0)
	q := url.Values{"project": {"alpha"}, "cwd": {repo}}
	code, body, _ := pageGet(t, srv, "/dashboard/context?"+q.Encode())
	if code != 200 || !strings.Contains(body, `data-notice="fallback"`) || !strings.Contains(body, "Git signals unavailable.") || !strings.Contains(body, "git is not installed") {
		t.Fatalf("fallback notice missing: %d\n%s", code, body)
	}
	if !strings.Contains(body, "Injection order") || !strings.Contains(body, "reciente") {
		t.Fatal("the list still shows, as recency")
	}
	// The JSON carries the same facts (G2).
	body2 := rankGet(t, srv.store, "/context?reasons=true&project=alpha&cwd="+url.QueryEscape(repo))
	rep, _ := body2["report"].(map[string]any)
	if rep == nil || rep["fallback"] != true || !strings.Contains(rep["fallback_reason"].(string), "git is not installed") {
		t.Fatalf("report = %v", body2["report"])
	}
}

func TestDashboardContextNotARepoAndNoCwdAreInformational(t *testing.T) {
	pageEnv(t, "relevance")
	srv := New(rankHTTPStore(t), 0)
	_, body, _ := pageGet(t, srv, "/dashboard/context?project=alpha")
	if !strings.Contains(body, `data-notice="no-cwd"`) || strings.Contains(body, `data-notice="fallback"`) {
		t.Fatal("no working directory is a note, not a failure")
	}
	_, body, _ = pageGet(t, srv, "/dashboard/context?project=alpha&cwd="+url.QueryEscape(t.TempDir()))
	if !strings.Contains(body, `data-notice="not-repo"`) || strings.Contains(body, `data-notice="fallback"`) {
		t.Fatal("a directory outside a repository is a note, not a failure")
	}
}

func TestDashboardContextErrorStates(t *testing.T) {
	pageEnv(t, "")
	srv := New(rankHTTPStore(t), 0)
	old := contextHistoryFormatter
	t.Cleanup(func() { contextHistoryFormatter = old })
	contextHistoryFormatter = func(context.Context, *store.Store, string, string, store.ContextOptions) (string, error) {
		return "", errors.New("store unavailable <b>")
	}
	code, body, _ := pageGet(t, srv, "/dashboard/context?project=alpha")
	if code != 500 || !strings.Contains(body, `role="alert"`) || !strings.Contains(body, "Could not load the context.") || !strings.Contains(body, "Try again") {
		t.Fatalf("error state: %d\n%s", code, body)
	}
	if strings.Contains(body, "unavailable <b>") || !strings.Contains(body, "store unavailable &lt;b&gt;") {
		t.Fatal("error text must be escaped")
	}
	contextHistoryFormatter = old
	code, body, _ = pageGet(t, srv, "/dashboard/context?project=nope")
	if code != 404 || !strings.Contains(body, "Unknown project.") {
		t.Fatalf("unknown project: %d", code)
	}
}

func TestDashboardContextEscapesInput(t *testing.T) {
	pageEnv(t, "")
	srv := New(rankHTTPStore(t), 0)
	_, body, _ := pageGet(t, srv, "/dashboard/context?project=alpha&cwd="+url.QueryEscape(`"><script>alert(1)</script>`)+"&query="+url.QueryEscape(`<img src=x onerror=alert(1)>`))
	if strings.Contains(body, "<script>alert") || strings.Contains(body, "<img src=x") {
		t.Fatal("form values must be escaped")
	}
}

func TestContextReasonsReportFields(t *testing.T) {
	pageEnv(t, "relevance")
	s := rankHTTPStore(t)
	body := rankGet(t, s, "/context?project=alpha&reasons=true&query="+url.QueryEscape("stripe webhook"))
	rep, ok := body["report"].(map[string]any)
	if !ok {
		t.Fatalf("report missing: %v", body)
	}
	for _, k := range []string{"ranker", "configured_ranker", "computed", "item_count", "bytes_used", "budget_bytes", "context_bytes", "fallback", "git", "signals", "reason_counts"} {
		if _, ok := rep[k]; !ok {
			t.Fatalf("report lacks %q: %v", k, rep)
		}
	}
	used, budget := rep["bytes_used"].(float64), rep["budget_bytes"].(float64)
	if rep["ranker"] != "relevance" || rep["computed"] != true || used <= 0 || used > budget {
		t.Fatalf("G1/G4 fields: %v", rep)
	}
	if sig := rep["signals"].(map[string]any); sig["query"] != "stripe webhook" {
		t.Fatalf("G3 signals: %v", sig)
	}
	if counts := rep["reason_counts"].(map[string]any); counts["consulta"] != float64(1) {
		t.Fatalf("reason counts: %v", counts)
	}
	// Without reasons=true nothing is added.
	if plain := rankGet(t, s, "/context?project=alpha"); len(plain) != 1 {
		t.Fatalf("default response must stay {context}: %v", plain)
	}
}

func TestContextReportDefaultRecencyIsNotComputed(t *testing.T) {
	pageEnv(t, "")
	s := rankHTTPStore(t)
	body := rankGet(t, s, "/context?project=alpha&reasons=true")
	if _, has := body["items"]; has {
		t.Fatal("recency default carries no items")
	}
	rep := body["report"].(map[string]any)
	if rep["computed"] != false || rep["ranker"] != "recency" || rep["item_count"] != float64(0) {
		t.Fatalf("an empty items list must be distinguishable from nothing to inject: %v", rep)
	}
}

func TestDashboardContextLeavesOtherRoutesAlone(t *testing.T) {
	pageEnv(t, "")
	srv := New(rankHTTPStore(t), 0)
	for _, target := range []string{"/context?project=alpha", "/health", "/observations/recent?project=alpha", "/sessions/recent?project=alpha"} {
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, httptest.NewRequest("GET", target, nil))
		if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
			t.Fatalf("%s -> %d %s", target, w.Code, w.Header().Get("Content-Type"))
		}
		if w.Header().Get("Content-Security-Policy") != "" {
			t.Fatalf("%s must not gain the page's headers", target)
		}
	}
	// Only the exact page path is registered, and only for GET.
	if code, _, _ := pageGet(t, srv, "/dashboard/"); code != 404 {
		t.Fatalf("/dashboard/ -> %d, want 404", code)
	}
	if code, _, _ := pageGet(t, srv, "/dashboard/context/extra"); code != 404 {
		t.Fatalf("/dashboard/context/extra -> %d, want 404", code)
	}
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, httptest.NewRequest("POST", "/dashboard/context", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST -> %d, want 405", w.Code)
	}
}

func TestDashboardContextAccessPolicy(t *testing.T) {
	pageEnv(t, "")
	t.Setenv("QBIT_JAY_HTTP_TOKEN", "secret")
	srv := New(rankHTTPStore(t), 0)
	// GET /context stays open under a configured token (only writes and
	// exports need it); the page shows more (signals, file names) and does
	// not follow it: it needs the token (see the token test).
	ctxCode, _, _ := pageGet(t, srv, "/context?project=alpha")
	pageCode, _, _ := pageGet(t, srv, "/dashboard/context?project=alpha")
	if ctxCode != 200 || pageCode != http.StatusUnauthorized {
		t.Fatalf("/context -> %d (want 200), page -> %d (want 401)", ctxCode, pageCode)
	}
	// A session-owned server requires its bearer token for every route.
	owned := New(rankHTTPStore(t), 0)
	owned.SetSessionOwnedToken("owned-token")
	if code, _, _ := pageGet(t, owned, "/dashboard/context?project=alpha"); code != http.StatusUnauthorized {
		t.Fatalf("session-owned page without token -> %d, want 401", code)
	}
	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/dashboard/context?project=alpha", nil)
	req.Host = "127.0.0.1"
	req.Header.Set("Authorization", "Bearer owned-token")
	owned.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("session-owned page with token -> %d", w.Code)
	}
}

// M3 review follow-ups: access policy and the cost of the default path.

func dashGet(t *testing.T, srv *Server, target, host, bearer string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", target, nil)
	if host != "" {
		req.Host = host
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	return w
}

func TestDashboardContextRequiresTheBearerTokenWhenConfigured(t *testing.T) {
	pageEnv(t, "")
	t.Setenv("QBIT_JAY_HTTP_TOKEN", "secret")
	srv := New(rankHTTPStore(t), 7437)
	for _, c := range []struct {
		name, bearer string
		want         int
	}{{"none", "", 401}, {"wrong", "nope", 401}, {"right", "secret", 200}} {
		if got := dashGet(t, srv, "/dashboard/context?project=alpha", "127.0.0.1:7437", c.bearer).Code; got != c.want {
			t.Fatalf("%s token -> %d, want %d", c.name, got, c.want)
		}
	}
	// Unset token keeps the page open (zero-config).
	t.Setenv("QBIT_JAY_HTTP_TOKEN", "")
	if got := dashGet(t, srv, "/dashboard/context?project=alpha", "127.0.0.1:7437", "").Code; got != 200 {
		t.Fatalf("no token configured -> %d, want 200", got)
	}
}

func TestDashboardContextRejectsNonLoopbackHosts(t *testing.T) {
	pageEnv(t, "")
	srv := New(rankHTTPStore(t), 7437)
	for _, host := range []string{
		"evil.example", "evil.example:7437", "127.0.0.1.evil.example:7437", "localhost.evil.example:7437",
		"127.0.0.1:9999", "localhost:80", "10.0.0.5:7437", "[::2]:7437", "",
	} {
		w := dashGet(t, srv, "/dashboard/context?project=alpha", host, "")
		if w.Code != 403 { // an empty host stays httptest's example.com
			t.Fatalf("Host %q -> %d, want 403", host, w.Code)
		}
		if strings.Contains(w.Body.String(), "Session context") {
			t.Fatalf("Host %q got the page", host)
		}
	}
	for _, host := range []string{"127.0.0.1:7437", "localhost:7437", "LOCALHOST:7437", "[::1]:7437", "127.0.0.2:7437"} {
		if got := dashGet(t, srv, "/dashboard/context?project=alpha", host, "").Code; got != 200 {
			t.Fatalf("Host %q -> %d, want 200", host, got)
		}
	}
	// The host check is for the page only; /context keeps its policy.
	if got := dashGet(t, srv, "/context?project=alpha", "evil.example", "").Code; got != 200 {
		t.Fatalf("/context with a foreign Host -> %d, want it unchanged (200)", got)
	}
}

func TestDashboardContextHostUsesTheBoundPort(t *testing.T) {
	pageEnv(t, "")
	srv := New(rankHTTPStore(t), 0)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	srv.listener = ln
	port := ln.Addr().(*net.TCPAddr).Port
	if got := dashGet(t, srv, "/dashboard/context?project=alpha", fmt.Sprintf("127.0.0.1:%d", port), "").Code; got != 200 {
		t.Fatalf("bound port -> %d", got)
	}
	if got := dashGet(t, srv, "/dashboard/context?project=alpha", fmt.Sprintf("127.0.0.1:%d", port+1), "").Code; got != 403 {
		t.Fatalf("other port -> %d, want 403", got)
	}
}

func TestContextReasonsReportNeedsTheTokenButPlainContextStaysOpen(t *testing.T) {
	pageEnv(t, "relevance")
	t.Setenv("QBIT_JAY_HTTP_TOKEN", "secret")
	srv := New(rankHTTPStore(t), 0)
	decode := func(w *httptest.ResponseRecorder) map[string]any {
		t.Helper()
		if w.Code != 200 {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		var m map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	plain := decode(dashGet(t, srv, "/context?project=alpha", "", ""))
	if len(plain) != 1 || plain["context"] == "" {
		t.Fatalf("the default read stays open and upstream-shaped: %v", plain)
	}
	q := "/context?project=alpha&reasons=true&cwd=" + url.QueryEscape(t.TempDir())
	for _, token := range []string{"", "wrong"} {
		body := decode(dashGet(t, srv, q, "", token))
		if _, has := body["report"]; has {
			t.Fatalf("report must not be served with token %q", token)
		}
		if body["report_withheld"] != true {
			t.Fatalf("a withheld report must be signalled with token %q: %v", token, body)
		}
	}
	withToken := decode(dashGet(t, srv, q, "", "secret"))
	if _, has := withToken["report"]; !has {
		t.Fatal("report must be served with the token")
	}
	if _, has := withToken["report_withheld"]; has {
		t.Fatal("report_withheld must be absent when the report is served")
	}
	// No token configured: unchanged, open.
	t.Setenv("QBIT_JAY_HTTP_TOKEN", "")
	if _, has := decode(dashGet(t, srv, q, "", ""))["report"]; !has {
		t.Fatal("zero-config keeps the report open")
	}
}

func TestContextDefaultPathComputesNoReport(t *testing.T) {
	for _, ranker := range []string{"", "relevance"} {
		pageEnv(t, ranker)
		s := rankHTTPStore(t)
		srv := New(s, 0)
		prev := contextHistoryFormatter
		var seen []store.ContextOptions
		contextHistoryFormatter = func(ctx context.Context, st *store.Store, project, scope string, opts store.ContextOptions) (string, error) {
			seen = append(seen, opts)
			return prev(ctx, st, project, scope, opts)
		}
		w := dashGet(t, srv, "/context?project=alpha", "", "")
		contextHistoryFormatter = prev
		if len(seen) != 1 || seen[0].Report != nil {
			t.Fatalf("ranker %q: the default path must not ask the store for a report", ranker)
		}
		// Byte-identical to the same store call without any report.
		want, err := s.FormatContextWithOptions("alpha", "", store.ContextOptions{
			MaxBytes: seen[0].MaxBytes, Ranker: seen[0].Ranker, Signals: seen[0].Signals,
		})
		if err != nil {
			t.Fatal(err)
		}
		var body map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || len(body) != 1 || body["context"] != want {
			t.Fatalf("ranker %q: default body differs from the plain store call (%v)", ranker, err)
		}
	}
	// reasons=true still asks for it.
	pageEnv(t, "relevance")
	srv := New(rankHTTPStore(t), 0)
	prev := contextHistoryFormatter
	defer func() { contextHistoryFormatter = prev }()
	asked := false
	contextHistoryFormatter = func(ctx context.Context, st *store.Store, project, scope string, opts store.ContextOptions) (string, error) {
		asked = opts.Report != nil
		return prev(ctx, st, project, scope, opts)
	}
	dashGet(t, srv, "/context?project=alpha&reasons=true", "", "")
	if !asked {
		t.Fatal("reasons=true must ask for the report")
	}
}

func TestDashboardContextShowsNoMeterWithoutARankerBudget(t *testing.T) {
	pageEnv(t, "")
	srv := New(rankHTTPStore(t), 0)
	_, body, _ := pageGet(t, srv, "/dashboard/context?project=alpha")
	if strings.Contains(body, `role="meter"`) || regexp.MustCompile(`>\d+%<`).MatchString(body) || !strings.Contains(body, "Recency has no budget") {
		t.Fatalf("recency reports no budget, so the page must not draw a full meter:\n%s", body)
	}
	_, body, _ = pageGet(t, srv, "/dashboard/context?project=alpha&ranker=relevance")
	if !strings.Contains(body, `role="meter"`) || strings.Contains(body, "Recency has no budget") {
		t.Fatal("the relevance ranker reports its budget, so the meter stays")
	}
	// The JSON report carries the marker.
	pageEnv(t, "")
	rep := rankGet(t, srv.store, "/context?project=alpha&reasons=true")["report"].(map[string]any)
	if rep["budget_source"] != "used" {
		t.Fatalf("budget_source = %v", rep["budget_source"])
	}
	pageEnv(t, "relevance")
	rep = rankGet(t, srv.store, "/context?project=alpha&reasons=true")["report"].(map[string]any)
	if rep["budget_source"] != "ranker" {
		t.Fatalf("budget_source = %v", rep["budget_source"])
	}
}
