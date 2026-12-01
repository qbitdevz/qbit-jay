package server

import (
	"bytes"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/qbitdevz/qbit-jay/internal/localdash"
	projectpkg "github.com/qbitdevz/qbit-jay/internal/project"
	"github.com/qbitdevz/qbit-jay/internal/qbit/ctxrank"
	"github.com/qbitdevz/qbit-jay/internal/store"
)

// dashboardContextPath is the local session-context page (M3 T4, S5 web).
const dashboardContextPath = "/dashboard/context"

// requireLoopbackHost rejects requests whose Host header is not a loopback
// host name or address on the server's own port. A page that shows signals,
// file names and memory titles must not answer a DNS-rebinding page that
// reaches 127.0.0.1 under an attacker's host name.
func (s *Server) requireLoopbackHost(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.loopbackHost(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		h(w, r)
	}
}

// loopbackHost accepts localhost, 127.0.0.0/8 and ::1, with the server's port
// (the bound port once listening, else the configured one; unknown means any).
func (s *Server) loopbackHost(hostport string) bool {
	host, portStr := hostport, ""
	if h, p, err := net.SplitHostPort(hostport); err == nil {
		host, portStr = h, p
	} else if strings.HasPrefix(hostport, "[") && strings.HasSuffix(hostport, "]") {
		host = hostport[1 : len(hostport)-1]
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host != "localhost" {
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			return false
		}
	}
	want := s.port
	s.closeMu.Lock()
	if tcp, ok := s.listenerAddr().(*net.TCPAddr); ok {
		want = tcp.Port
	}
	s.closeMu.Unlock()
	if want == 0 {
		return true
	}
	got := 80
	if portStr != "" {
		p, err := strconv.Atoi(portStr)
		if err != nil {
			return false
		}
		got = p
	}
	return got == want
}

func (s *Server) listenerAddr() net.Addr {
	if s.listener == nil {
		return nil
	}
	return s.listener.Addr()
}

// handleDashboardContext renders what a session start would inject for a
// project and why. It is read-only and built from the same store and ranker
// code as GET /context, but it is stricter: it needs the bearer token when
// QBIT_JAY_HTTP_TOKEN is set (it shows signals, file names and git state) and
// only answers loopback Host headers (DNS rebinding). A session-owned server
// still requires its bearer token in Handler. The page runs no JavaScript and
// loads nothing from the network.
func (s *Server) handleDashboardContext(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	configured := ctxrank.RankerName()
	in := localdash.Input{
		Project: strings.TrimSpace(q.Get("project")),
		Cwd:     strings.TrimSpace(q.Get("cwd")),
		Query:   strings.TrimSpace(q.Get("query")),
		Ranker:  strings.ToLower(strings.TrimSpace(q.Get("ranker"))),
	}
	ranker := configured
	if in.Ranker == "relevance" || in.Ranker == "recency" {
		ranker = in.Ranker
	} else {
		in.Ranker = ""
	}
	view := localdash.ContextView{State: localdash.StateIdle, Input: in, Ranker: ranker, Configured: configured}

	projects, err := s.store.ListProjectNamesContext(r.Context())
	if err != nil {
		s.writeDashboardContext(r, w, http.StatusInternalServerError, failedView(view, "Could not list the projects.", err))
		return
	}
	view.Projects = projects
	if in.Project == "" && in.Cwd == "" {
		if len(projects) != 1 {
			s.writeDashboardContext(r, w, http.StatusOK, view)
			return
		}
		in.Project = projects[0]
		view.Input = in
	}

	// Resolve like GET /context does, minus a blank project parameter (an
	// untouched form field must not be an error).
	rq := url.Values{}
	if in.Project != "" {
		rq.Set("project", in.Project)
	}
	if in.Cwd != "" {
		rq.Set("cwd", in.Cwd)
	}
	rr := r.Clone(r.Context())
	rr.URL = &url.URL{Path: r.URL.Path, RawQuery: rq.Encode()}
	resolved, err := s.resolveRequestProject(rr, projectpkg.ResolutionCurrent, true)
	if err != nil {
		status := http.StatusInternalServerError
		title := "Could not resolve the project."
		var unknown *projectpkg.UnknownProjectError
		switch {
		case errors.As(err, &unknown):
			status, title = http.StatusNotFound, "Unknown project."
		case errors.Is(err, projectpkg.ErrInvalidProjectName), errors.Is(err, projectpkg.ErrAmbiguousProject):
			status, title = http.StatusBadRequest, "Could not pick a project."
		}
		s.writeDashboardContext(r, w, status, failedView(view, title, err))
		return
	}
	view.Project = resolved.Project
	if !containsString(view.Projects, resolved.Project) {
		// A project with no memories is not listed but must stay selectable.
		view.Projects = append(append([]string(nil), view.Projects...), resolved.Project)
	}

	var report store.ContextReport
	opts := store.ContextOptions{Report: &report}
	var git ctxrank.GitStatus
	if ranker == "relevance" {
		git = ctxrank.ApplyRanker(&opts, "relevance", in.Cwd, in.Query)
	} else {
		// Same selection as the default path; labelled so the page can list it.
		opts.Ranker = store.RecencyContextRanker{Label: true}
		git = ctxrank.GitStatus{State: ctxrank.GitOff}
	}
	text, err := contextHistoryFormatter(r.Context(), s.store, resolved.Project, r.URL.Query().Get("scope"), opts)
	if err != nil {
		s.writeDashboardContext(r, w, http.StatusInternalServerError, failedView(view, "Could not load the context.", err))
		return
	}
	view.Report = ctxrank.BuildReport(configured, opts, report, git, len(text))
	view.Items = report.Items
	view.State = localdash.StateOK
	if len(view.Items) == 0 {
		view.State = localdash.StateEmpty
	}
	s.writeDashboardContext(r, w, http.StatusOK, view)
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func failedView(v localdash.ContextView, title string, err error) localdash.ContextView {
	v.State = localdash.StateError
	v.ErrorTitle = title
	v.ErrorDetail = err.Error()
	return v
}

// writeDashboardContext renders the page into a buffer first, so a render
// failure becomes a clean 500 instead of a half-written document.
func (s *Server) writeDashboardContext(r *http.Request, w http.ResponseWriter, status int, v localdash.ContextView) {
	var buf bytes.Buffer
	if err := localdash.ContextPage(v).Render(r.Context(), &buf); err != nil {
		http.Error(w, "render failed", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
	// No script, no remote resource of any kind; the stylesheet is inline.
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src data:; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}
