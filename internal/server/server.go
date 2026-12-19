// Package server wires HTTP routes for the tic-tac-toe app.
package server

import (
	"log/slog"
	"net/http"
)

// Server is the root HTTP handler.
type Server struct {
	logger *slog.Logger
	mux    *http.ServeMux
}

// New builds a Server with all routes registered.
func New(logger *slog.Logger) *Server {
	s := &Server{logger: logger, mux: http.NewServeMux()}
	s.routes()
	return s
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /health", s.handleHealth)
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"status":"ok"}`))
}
