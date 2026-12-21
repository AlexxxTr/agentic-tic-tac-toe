package server

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"regexp"
)

// inlineScriptRe finds the one inline <script> in base.html (no src attribute).
var inlineScriptRe = regexp.MustCompile(`(?s)<script>(.*?)</script>`)

// cspHeader is the Content-Security-Policy of every response. The inline
// pre-paint theme script in base.html is allowed by hash, computed from the
// template source so the two cannot drift apart (a template action inside
// that script would make the hash wrong; security_test.go checks the
// rendered page).
var cspHeader = func() string {
	src, err := templateFS.ReadFile("templates/base.html")
	if err != nil {
		panic(err)
	}
	m := inlineScriptRe.FindSubmatch(src)
	if m == nil {
		panic("server: inline script not found in templates/base.html")
	}
	return buildCSP(scriptHash(m[1]))
}()

func scriptHash(script []byte) string {
	sum := sha256.Sum256(script)
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

func buildCSP(hash string) string {
	return "default-src 'self'; script-src 'self' " + hash +
		"; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'" +
		"; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
}

// securityHeaders sets the defensive headers on every response.
func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", cspHeader)
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
		next.ServeHTTP(w, r)
	})
}

// crossOrigin rejects cross-origin unsafe requests (Sec-Fetch-Site / Origin
// check from the standard library) with 403.
func (s *Server) crossOrigin(next http.Handler) http.Handler {
	cop := http.NewCrossOriginProtection()
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.log(r.Context()).Warn("cross-origin request rejected", "method", r.Method, "path", r.URL.Path,
			"origin", r.Header.Get("Origin"), "sec_fetch_site", r.Header.Get("Sec-Fetch-Site"))
		http.Error(w, "cross-origin request rejected", http.StatusForbidden)
	}))
	return cop.Handler(next)
}
