// Package server wires HTTP routes for the tic-tac-toe app.
package server

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/AlexxxTr/agentic-tic-tac-toe/internal/store"
)

//go:embed templates/*.html
var templateFS embed.FS

// staticFS holds our CSS/JS and the vendored htmx + ws extension (npm
// htmx.org / htmx-ext-ws dist/*.min.js; update with `make update-htmx` /
// `make update-htmx-ws`). Asset URLs carry a content hash, so they can be
// cached forever.
//
//go:embed static
var staticFS embed.FS

// assetVersions maps a static file name to a short hash of its content.
// Computed once at package init from the embedded FS.
var assetVersions = func() map[string]string {
	m := make(map[string]string)
	entries, err := fs.ReadDir(staticFS, "static")
	if err != nil {
		return m
	}
	for _, e := range entries {
		if b, err := fs.ReadFile(staticFS, "static/"+e.Name()); err == nil {
			m[e.Name()] = contentHash(b)
		}
	}
	return m
}()

// contentHash is the cache-busting token: first 8 hex chars of SHA-256.
func contentHash(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:4])
}

// asset returns the URL of a static file with a content-hash query
// (e.g. "/static/app.css?v=1a2b3c4d"), so it can be cached forever.
func asset(name string) string {
	u := "/static/" + name
	if v := assetVersions[strings.TrimPrefix(name, "/")]; v != "" {
		u += "?v=" + v
	}
	return u
}

// templateFuncs are available to every page template.
var templateFuncs = template.FuncMap{"asset": asset}

// parseTemplates parses the named files from templateFS with templateFuncs.
func parseTemplates(files ...string) *template.Template {
	return template.Must(template.New("").Funcs(templateFuncs).ParseFS(templateFS, files...))
}

// Effective defaults for Options (also logged at startup).
const (
	DefaultCleanupInterval = time.Minute
	DefaultIdleTimeout     = sessionTTL
)

// Options configures a Server. Zero values are valid.
type Options struct {
	// Now returns the current time; defaults to time.Now.
	Now func() time.Time
	// CookieSecure sets the Secure flag on the session cookie.
	CookieSecure bool
	// CleanupInterval is how often idle games and expired sessions are
	// deleted; defaults to one minute, negative disables the background job.
	CleanupInterval time.Duration
	// IdleTimeout is how long a game may go without updates (and without a
	// valid player session) before it is deleted; defaults to sessionTTL.
	IdleTimeout time.Duration
}

// Server is the root HTTP handler.
type Server struct {
	logger  *slog.Logger
	store   *store.Store
	opts    Options
	mux     *http.ServeMux
	handler http.Handler // mux wrapped in the middleware chain
	pages   map[string]*template.Template
	hub     *hub
	stop    context.CancelFunc // stops the cleanup goroutine
	bg      sync.WaitGroup
}

// New builds a Server with all routes registered.
func New(logger *slog.Logger, st *store.Store, opts Options) *Server {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.CleanupInterval == 0 {
		opts.CleanupInterval = DefaultCleanupInterval
	}
	if opts.IdleTimeout == 0 {
		opts.IdleTimeout = DefaultIdleTimeout
	}
	s := &Server{
		logger: logger,
		store:  st,
		opts:   opts,
		mux:    http.NewServeMux(),
		pages:  make(map[string]*template.Template),
		hub:    newHub(),
	}
	s.pages["game"] = parseTemplates("templates/base.html", "templates/game.html", "templates/board.html")
	s.pages["error"] = parseTemplates("templates/base.html", "templates/error.html")
	s.pages["landing"] = parseTemplates("templates/base.html", "templates/landing.html")
	s.routes()
	s.handler = s.middleware(s.mux)
	if opts.CleanupInterval >= 0 {
		var ctx context.Context
		ctx, s.stop = context.WithCancel(context.Background())
		s.bg.Add(1)
		go s.cleanupLoop(ctx, opts.CleanupInterval)
	}
	return s
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /health", s.handleHealth)
	s.mux.HandleFunc("GET /{$}", s.handleIndex)
	s.mux.HandleFunc("POST /new", s.handleNew)
	s.mux.HandleFunc("GET /g/{id}", s.handleGame)
	s.mux.HandleFunc("GET /g/{id}/board", s.handleBoard)
	s.mux.HandleFunc("POST /g/{id}/move", s.handleMove)
	s.mux.HandleFunc("POST /g/{id}/rematch", s.handleRematch)
	s.mux.HandleFunc("GET /g/{id}/ws", s.handleWS)
	s.mux.Handle("GET /static/", cacheForever(http.FileServerFS(staticFS)))
	s.mux.HandleFunc("GET /error/{reason}", s.handleError)
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"status":"ok"}`))
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, page string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := s.pages[page].ExecuteTemplate(w, "base", data); err != nil {
		s.log(r.Context()).Error("render", "page", page, "err", err)
	}
}

// renderBoard writes the board fragment alone (HTMX swaps it into #board).
func (s *Server) renderBoard(w http.ResponseWriter, r *http.Request, v boardView) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := s.pages["game"].ExecuteTemplate(w, "board", v); err != nil {
		s.log(r.Context()).Error("render board", "err", err)
	}
}

func cacheForever(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		h.ServeHTTP(w, r)
	})
}

func (s *Server) internalError(w http.ResponseWriter, r *http.Request, msg string, err error) {
	s.log(r.Context()).Error(msg, "err", err)
	http.Error(w, "internal server error", http.StatusInternalServerError)
}

func redirect(w http.ResponseWriter, r *http.Request, path string) {
	http.Redirect(w, r, path, http.StatusSeeOther)
}
