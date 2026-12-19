// Package server wires HTTP routes for the tic-tac-toe app.
package server

import (
	"embed"
	"html/template"
	"log/slog"
	"net/http"
	"time"

	"github.com/AlexxxTr/agentic-tic-tac-toe/internal/store"
)

//go:embed templates/*.html
var templateFS embed.FS

// Options configures a Server. Zero values are valid.
type Options struct {
	// Now returns the current time; defaults to time.Now.
	Now func() time.Time
	// CookieSecure sets the Secure flag on the session cookie.
	CookieSecure bool
}

// Server is the root HTTP handler.
type Server struct {
	logger *slog.Logger
	store  *store.Store
	opts   Options
	mux    *http.ServeMux
	pages  map[string]*template.Template
}

// New builds a Server with all routes registered.
func New(logger *slog.Logger, st *store.Store, opts Options) *Server {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	s := &Server{
		logger: logger,
		store:  st,
		opts:   opts,
		mux:    http.NewServeMux(),
		pages:  make(map[string]*template.Template),
	}
	for _, name := range []string{"game", "error"} {
		s.pages[name] = template.Must(template.ParseFS(templateFS, "templates/base.html", "templates/"+name+".html"))
	}
	s.routes()
	return s
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /health", s.handleHealth)
	s.mux.HandleFunc("GET /{$}", s.handleIndex)
	s.mux.HandleFunc("GET /g/{id}", s.handleGame)
	s.mux.HandleFunc("GET /error/{reason}", s.handleError)
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"status":"ok"}`))
}

func (s *Server) render(w http.ResponseWriter, status int, page string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := s.pages[page].ExecuteTemplate(w, "base", data); err != nil {
		s.logger.Error("render", "page", page, "err", err)
	}
}

func (s *Server) internalError(w http.ResponseWriter, msg string, err error) {
	s.logger.Error(msg, "err", err)
	http.Error(w, "internal server error", http.StatusInternalServerError)
}

func redirect(w http.ResponseWriter, r *http.Request, path string) {
	http.Redirect(w, r, path, http.StatusSeeOther)
}
