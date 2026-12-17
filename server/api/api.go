// Package api is the JSON API the web app talks to.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"

	"github.com/digimago/alloy-canvas/catalog"
	"github.com/digimago/alloy-canvas/server/core"
)

// Handler serves the API under /api/ and the web app everywhere else.
// Requests about a project name it with ?project=<id> (optional when the
// workspace holds one project). Only requests addressed to localhost,
// 127.0.0.1, [::1] or one of hosts are answered (see guard).
func Handler(ws *core.Workspace, ui fs.FS, hosts ...string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/projects", func(w http.ResponseWriter, r *http.Request) {
		list, err := ws.Projects()
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, map[string]any{"projects": list, "readOnly": ws.ReadOnly})
	})
	var muxMu sync.Mutex
	muxes := map[*core.Project]http.Handler{}
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		p, err := ws.Project(r.URL.Query().Get("project"))
		if err != nil {
			fail(w, err)
			return
		}
		muxMu.Lock()
		h := muxes[p]
		if h == nil {
			h = projectRoutes(p)
			muxes[p] = h
		}
		muxMu.Unlock()
		h.ServeHTTP(w, r)
	})
	// Revalidated by ETag: a new build may ship a corrected catalog for the same Alloy version.
	catalogTag := `"` + core.Hash(catalog.Raw()) + `"`
	// Alloy's standard library: names, arguments, deprecated names.
	// Relabel rule actions: what each does, which fields it uses.
	mux.HandleFunc("GET /api/relabel", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, core.RelabelActions)
	})
	mux.HandleFunc("GET /api/stdlib", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, core.Stdlib)
	})
	mux.HandleFunc("GET /api/catalog", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", catalogTag)
		w.Header().Set("Cache-Control", "no-cache")
		if r.Header.Get("If-None-Match") == catalogTag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(catalog.Raw())
	})
	// Tries an expression on sample log lines; needs no project and keeps nothing.
	mux.HandleFunc("POST /api/regex", func(w http.ResponseWriter, r *http.Request) {
		var t core.RegexTest
		if !readJSON(w, r, &t) {
			return
		}
		switch t.Mode {
		case core.RegexFirst, core.RegexAll, core.RegexRelabel:
		default:
			fail(w, &core.EditError{Msg: "mode must be first, all or relabel"})
			return
		}
		writeJSON(w, core.TestRegex(t))
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.Handle("/", spa(ui))
	return guard(securityHeaders(mux), hosts)
}

// projectRoutes serves the API about one project.
func projectRoutes(p *core.Project) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/project", func(w http.ResponseWriter, r *http.Request) {
		files, err := p.Files()
		if err != nil {
			fail(w, err)
			return
		}
		dirs, err := p.Dirs()
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, map[string]any{
			"name":     p.Name,
			"alloy":    catalog.AlloyVersion,
			"files":    files,
			"dirs":     dirs,
			"readOnly": p.ReadOnly,
		})
	})
	mux.HandleFunc("GET /api/open", func(w http.ResponseWriter, r *http.Request) {
		m, err := p.Open(r.URL.Query().Get("path"))
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, m)
	})
	mux.HandleFunc("GET /api/expand", func(w http.ResponseWriter, r *http.Request) {
		m, err := p.Expand(r.URL.Query().Get("path"))
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, m)
	})
	// Edits answer with the new model of the opened path and the changes made
	// (with the text before, for undo on the client).
	respond := func(w http.ResponseWriter, open string, changes []core.Change) {
		m, err := p.Open(open)
		if err != nil {
			fail(w, err)
			return
		}
		if changes == nil {
			changes = []core.Change{}
		}
		writeJSON(w, map[string]any{"model": m, "changes": changes})
	}
	mux.HandleFunc("POST /api/apply", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Open string            `json:"open"`
			Ops  []core.Op         `json:"ops"`
			Base map[string]string `json:"base"`
		}
		if !readJSON(w, r, &req) {
			return
		}
		changes, err := p.ApplyOps(req.Ops, req.Base)
		if err != nil {
			fail(w, err)
			return
		}
		respond(w, req.Open, changes)
	})
	mux.HandleFunc("PUT /api/files", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Open  string           `json:"open"`
			Files []core.FileWrite `json:"files"`
		}
		if !readJSON(w, r, &req) {
			return
		}
		changes, err := p.WriteFiles(req.Files)
		if err != nil {
			fail(w, err)
			return
		}
		respond(w, req.Open, changes)
	})
	mux.HandleFunc("PUT /api/layout", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			File   string      `json:"file"`
			Layout core.Layout `json:"layout"`
		}
		if !readJSON(w, r, &req) {
			return
		}
		if err := p.SaveLayout(req.File, req.Layout); err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /api/create", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Path string `json:"path"`
			Kind string `json:"kind"` // "file" or "folder"
		}
		if !readJSON(w, r, &req) {
			return
		}
		path, err := p.Create(req.Path, req.Kind == "folder")
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, map[string]any{"path": path})
	})
	mux.HandleFunc("POST /api/rename", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			From string `json:"from"`
			To   string `json:"to"`
		}
		if !readJSON(w, r, &req) {
			return
		}
		res, err := p.Rename(req.From, req.To)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, res)
	})
	mux.HandleFunc("GET /api/delete", func(w http.ResponseWriter, r *http.Request) {
		refs, err := p.DeleteReferences(r.URL.Query().Get("path"))
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, map[string]any{"references": refs})
	})
	mux.HandleFunc("POST /api/delete", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Path       string `json:"path"`
			RemoveRefs bool   `json:"removeRefs"`
		}
		if !readJSON(w, r, &req) {
			return
		}
		refs, err := p.Delete(req.Path, req.RemoveRefs)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, map[string]any{"removed": refs})
	})
	mux.HandleFunc("POST /api/validate", func(w http.ResponseWriter, r *http.Request) {
		v, err := p.Validate(r.Context())
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, v)
	})
	// Runs sample lines through one loki.process block with the alloy binary;
	// keeps nothing (the sample and the generated config live in a temp dir).
	mux.HandleFunc("POST /api/run", func(w http.ResponseWriter, r *http.Request) {
		var req core.PipelineRunRequest
		if !readJSON(w, r, &req) {
			return
		}
		run, err := p.RunPipeline(r.Context(), req)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, run)
	})
	mux.HandleFunc("GET /api/git", func(w http.ResponseWriter, r *http.Request) {
		st, err := p.GitStatus(r.Context())
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, st)
	})
	mux.HandleFunc("POST /api/deploy", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Message string `json:"message"`
		}
		if !readJSON(w, r, &req) {
			return
		}
		res, err := p.Deploy(r.Context(), req.Message)
		var de *core.DeployError
		if errors.As(err, &de) {
			// 409 with what happened, so the dialog can show it.
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": de.Msg, "committed": de.Committed, "validation": de.Validation})
			return
		}
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, res)
	})
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		fail(w, os.ErrNotExist)
	})
	return mux
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Warn("write response", "err", err)
	}
}

// readJSON decodes a request body (max 8 MiB); it answers 400 itself.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		// Also keeps simple cross-site form posts out.
		fail(w, &core.EditError{Msg: "Content-Type must be application/json"})
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		fail(w, &core.EditError{Msg: "bad request: " + err.Error()})
		return false
	}
	return true
}

func fail(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError
	var editErr *core.EditError
	switch {
	case errors.As(err, &editErr):
		code = http.StatusBadRequest
	case errors.Is(err, core.ErrConflict):
		code = http.StatusConflict
	case errors.Is(err, context.Canceled):
		code = 499 // the client went away
	case errors.Is(err, core.ErrReadOnly):
		code = http.StatusForbidden
	case errors.Is(err, core.ErrNoProject):
		code = http.StatusNotFound
	case errors.Is(err, os.ErrExist):
		code = http.StatusConflict
	case errors.Is(err, core.ErrOutside):
		code = http.StatusBadRequest
	case errors.Is(err, os.ErrNotExist):
		code = http.StatusNotFound
	case strings.Contains(err.Error(), "not an .alloy file"):
		code = http.StatusBadRequest
	}
	if code == http.StatusInternalServerError {
		slog.Error("request failed", "err", err)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	msg := err.Error()
	if errors.Is(err, os.ErrNotExist) {
		msg = "not found" // don't echo absolute paths
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// spa serves static files and falls back to index.html for client routes.
func spa(ui fs.FS) http.Handler {
	files := http.FileServerFS(ui)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name != "" {
			if _, err := fs.Stat(ui, name); err == nil {
				files.ServeHTTP(w, r)
				return
			}
		}
		index, err := fs.ReadFile(ui, "index.html")
		if err != nil {
			http.Error(w, "web app not built: run `make build`, or `make dev` for development", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(index)
	})
}

// csp allows only the app's own scripts and requests. Inline styles are
// needed by CodeMirror and React Flow; the favicon is a data: URL.
const csp = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; " +
	"connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// guard keeps other web sites out of the editor, which has no login:
//   - the Host header must name this machine (or one of hosts), so a site
//     that points its own name at 127.0.0.1 (DNS rebinding) gets nothing;
//   - requests that change something must come from the editor's own page,
//     not another site (Sec-Fetch-Site, else Origin against Host).
func guard(h http.Handler, hosts []string) http.Handler {
	allowed := map[string]bool{"localhost": true, "127.0.0.1": true, "::1": true}
	for _, x := range hosts {
		if x = strings.ToLower(strings.TrimSpace(x)); x != "" {
			allowed[x] = true
		}
	}
	cop := http.NewCrossOriginProtection()
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "cross-site request refused"})
	}))
	inner := cop.Handler(h)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !allowed[requestHost(r.Host)] {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusMisdirectedRequest)
			_, _ = io.WriteString(w, "alloy-canvas answers only on localhost or 127.0.0.1 (add other names with -hosts)\n")
			return
		}
		inner.ServeHTTP(w, r)
	})
}

// requestHost is the Host header without port and brackets, in lower case.
func requestHost(hostport string) string {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	return strings.ToLower(strings.TrimSuffix(host, "."))
}

func securityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", csp)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		h.ServeHTTP(w, r)
	})
}
