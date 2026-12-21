package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestSecurityHeaders(t *testing.T) {
	e := newEnv(t)
	for _, path := range []string{"/", "/health", "/static/app.css", "/error/full", "/nope"} {
		resp, err := http.Get(e.ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		h := resp.Header
		for k, want := range map[string]string{
			"X-Frame-Options":        "DENY",
			"X-Content-Type-Options": "nosniff",
			"Referrer-Policy":        "same-origin",
		} {
			if got := h.Get(k); got != want {
				t.Errorf("%s: %s = %q, want %q", path, k, got, want)
			}
		}
		csp := h.Get("Content-Security-Policy")
		for _, d := range []string{"default-src 'self'", "object-src 'none'", "base-uri 'none'",
			"form-action 'self'", "frame-ancestors 'none'", "script-src 'self' 'sha256-"} {
			if !strings.Contains(csp, d) {
				t.Errorf("%s: CSP lacks %q: %s", path, d, csp)
			}
		}
		if h.Get("Permissions-Policy") == "" {
			t.Errorf("%s: no Permissions-Policy", path)
		}
		if h.Get("Strict-Transport-Security") != "" {
			t.Errorf("%s: app must leave HSTS to the proxy", path)
		}
	}
}

// The inline script in every rendered page must be allowed by the CSP hash:
// editing it without the hash following would break the theme script.
func TestCSPHashMatchesInlineScripts(t *testing.T) {
	e := newEnv(t)
	x := e.client()
	path := e.newGame(x)
	inline := regexp.MustCompile(`(?s)<script>(.*?)</script>`)
	for _, p := range []string{"/", path, "/error/not-found"} {
		c := x
		if p == "/" {
			c = e.client() // x has a game and would be redirected
		}
		resp, err := c.Get(e.ts.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		body := string(b)
		scripts := inline.FindAllStringSubmatch(body, -1)
		if len(scripts) != 1 {
			t.Fatalf("%s: %d inline scripts, want exactly 1", p, len(scripts))
		}
		want := scriptHash([]byte(scripts[0][1]))
		if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self' "+want+";") {
			t.Errorf("%s: CSP %q does not allow inline script hash %s", p, csp, want)
		}
	}
	if strings.Contains(cspHeader, "unsafe-eval") || strings.Contains(cspHeader, "script-src 'self' 'unsafe-inline'") {
		t.Errorf("CSP too permissive for scripts: %s", cspHeader)
	}
}

func TestCrossOriginPostRejected(t *testing.T) {
	e := newEnv(t)
	do := func(hdr map[string]string) int {
		req, _ := http.NewRequest(http.MethodPost, e.ts.URL+"/new", nil)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := e.client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	for name, hdr := range map[string]map[string]string{
		"foreign origin":  {"Origin": "https://evil.example"},
		"cross-site":      {"Sec-Fetch-Site": "cross-site"},
		"same-site (sub)": {"Sec-Fetch-Site": "same-site"},
	} {
		if got := do(hdr); got != http.StatusForbidden {
			t.Errorf("%s: POST /new = %d, want 403", name, got)
		}
	}
	evs := e.events("cross-origin request rejected")
	if len(evs) != 3 {
		t.Fatalf("%d cross-origin log lines, want 3", len(evs))
	}
	wantFields(t, evs[0], map[string]string{"level": "WARN", "path": "/new", "method": "POST"})

	for name, hdr := range map[string]map[string]string{
		"same origin":   {"Origin": e.ts.URL, "Sec-Fetch-Site": "same-origin"},
		"no headers":    nil,
		"browser nav":   {"Sec-Fetch-Site": "none"},
		"fetch same":    {"Sec-Fetch-Site": "same-origin"},
		"origin == url": {"Origin": e.ts.URL},
	} {
		if got := do(hdr); got != http.StatusSeeOther {
			t.Errorf("%s: POST /new = %d, want 303", name, got)
		}
	}
	// Safe methods are never blocked.
	req, _ := http.NewRequest(http.MethodGet, e.ts.URL+"/", nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	resp, err := e.client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("cross-site GET / = %d, want 200", resp.StatusCode)
	}
}

func TestWSConnectionCap(t *testing.T) {
	e := newEnv(t)
	x, o := e.client(), e.client()
	path := e.newGame(x)
	e.wantRole(o, path, "O")
	for range maxWSPerSession {
		e.openWS(x, path)
	}
	conn, resp, err := e.dialWS(x, path)
	if err == nil {
		_ = conn.CloseNow()
		t.Fatal("extra connection accepted")
	}
	if resp == nil || resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("extra connection: %v, want 429", resp)
	}
	ev := e.wantEvent("ws rejected")
	wantFields(t, ev, map[string]string{"level": "WARN", "game_id": strings.TrimPrefix(path, "/g/")})
	wantNoSessionLeak(t, e.logs.String(), e.sessionCookie(x))
	// The cap is per session: the opponent is unaffected.
	e.openWS(o, path)
}

// Server read/write timeouts must not kill an established websocket.
func TestWSSurvivesServerTimeouts(t *testing.T) {
	e := newEnvCfg(t, Options{}, func(ts *httptest.Server) {
		ts.Config.ReadTimeout = 200 * time.Millisecond
		ts.Config.WriteTimeout = 200 * time.Millisecond
	})
	x, o := e.client(), e.client()
	path := e.newGame(x)
	e.wantRole(o, path, "O")
	ows := e.openWS(o, path)
	readMsg(t, ows) // snapshot

	time.Sleep(700 * time.Millisecond) // well past both timeouts
	e.move(x, path, "4")
	msg := readMsg(t, ows)
	if got := cells(t, msg); got != "....X...." {
		t.Fatalf("O sees %q after the timeouts", got)
	}
}
