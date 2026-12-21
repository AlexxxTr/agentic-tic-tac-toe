package server

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"runtime/debug"
	"strings"
	"time"
)

// middleware wraps the whole mux, outermost first: access log (so 403/429/500
// answers are logged too), security headers, panic recovery, cross-origin
// check. TLS, HSTS, rate and body limits belong to the Traefik proxy.
func (s *Server) middleware(next http.Handler) http.Handler {
	return s.accessLog(s.securityHeaders(s.recoverPanic(s.crossOrigin(next))))
}

// accessLog gives every request an ID (X-Request-ID header and the
// request-scoped logger in the context) and logs one "http request" line
// after the handler returns. Only the path is logged, never the query.
func (s *Server) accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := newRequestID()
		w.Header().Set("X-Request-ID", id)
		ctx := context.WithValue(r.Context(), loggerKey{}, s.logger.With("request_id", id))
		rw := &respWriter{ResponseWriter: w}
		next.ServeHTTP(rw, r.WithContext(ctx))

		status := rw.status
		if status == 0 {
			status = http.StatusOK
		}
		level := slog.LevelInfo
		switch {
		case status >= http.StatusInternalServerError:
			level = slog.LevelError
		case strings.HasPrefix(r.URL.Path, "/static/"):
			level = slog.LevelDebug
		}
		s.logger.Log(ctx, level, "http request",
			"method", r.Method, "path", r.URL.Path, "status", status, "bytes", rw.bytes,
			"duration_ms", time.Since(start).Milliseconds(), "request_id", id)
	})
}

// recoverPanic turns a handler panic into a logged 500. http.ErrAbortHandler
// is re-panicked: it is net/http's own way to abort a response silently.
func (s *Server) recoverPanic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if v == http.ErrAbortHandler {
				panic(v)
			}
			s.log(r.Context()).Error("panic", "method", r.Method, "path", r.URL.Path,
				"panic", fmt.Sprint(v), "stack", string(debug.Stack()))
			if rw, ok := w.(*respWriter); ok && rw.status != 0 {
				return // a response (or a hijacked connection) is already out
			}
			http.Error(w, "internal server error", http.StatusInternalServerError)
		}()
		next.ServeHTTP(w, r)
	})
}

// newRequestID returns 8 random bytes as hex.
func newRequestID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// respWriter records the status and byte count of a response. It keeps the
// optional interfaces (Flusher, Hijacker) so websockets keep working, and
// exposes the wrapped writer through Unwrap for http.ResponseController.
type respWriter struct {
	http.ResponseWriter
	status int // 0 until the header is written
	bytes  int64
}

func (w *respWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *respWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(p)
	w.bytes += int64(n)
	return n, err
}

func (w *respWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		if w.status == 0 {
			w.status = http.StatusOK
		}
		f.Flush()
	}
}

// Hijack hands the connection to the caller (websocket upgrade); it is
// logged as 101 Switching Protocols.
func (w *respWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, http.ErrNotSupported
	}
	conn, rw, err := h.Hijack()
	if err == nil {
		w.status = http.StatusSwitchingProtocols
	}
	return conn, rw, err
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (w *respWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
