package server

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AlexxxTr/agentic-tic-tac-toe/internal/store"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// syncBuffer is a concurrency-safe log sink for tests.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type env struct {
	t     *testing.T
	ts    *httptest.Server
	srv   *Server
	store *store.Store
	clock *clock
	logs  *syncBuffer // JSON log lines written by the server
}

func newEnv(t *testing.T) *env { return newEnvOpts(t, Options{}) }

// newEnvOpts starts a server with the given options.
func newEnvOpts(t *testing.T, opts Options) *env {
	return newEnvCfg(t, opts, nil)
}

// newEnvCfg is newEnvOpts with a hook to adjust the unstarted test server.
func newEnvCfg(t *testing.T, opts Options, cfg func(*httptest.Server)) *env {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "ttt.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	clk := &clock{t: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	opts.Now = clk.Now
	logs := &syncBuffer{}
	// Debug level: the "move" event is Debug and must be captured too.
	srv := New(slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})), st, opts)
	ts := httptest.NewUnstartedServer(srv)
	if cfg != nil {
		cfg(ts)
	}
	ts.Start()
	t.Cleanup(ts.Close)
	t.Cleanup(srv.Close) // runs first: stops cleanup job, drops websockets
	return &env{t: t, ts: ts, srv: srv, store: st, clock: clk, logs: logs}
}

// client returns a browser-like client with its own cookie jar that does
// not follow redirects.
func (e *env) client() *http.Client {
	jar, err := cookiejar.New(nil)
	if err != nil {
		e.t.Fatal(err)
	}
	return &http.Client{
		Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

type result struct {
	status   int
	location string
	body     string
	cookies  []*http.Cookie
}

func (e *env) get(c *http.Client, path string) result {
	e.t.Helper()
	resp, err := c.Get(e.ts.URL + path)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	return result{resp.StatusCode, resp.Header.Get("Location"), string(b), resp.Cookies()}
}

func (e *env) wantRedirect(r result, loc string) {
	e.t.Helper()
	if r.status != http.StatusSeeOther || r.location != loc {
		e.t.Fatalf("got %d Location=%q, want 303 %q", r.status, r.location, loc)
	}
}

// post sends an empty POST (as the landing page's form does).
func (e *env) post(c *http.Client, path string) result {
	e.t.Helper()
	resp, err := c.Post(e.ts.URL+path, "application/x-www-form-urlencoded", nil)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	return result{resp.StatusCode, resp.Header.Get("Location"), string(b), resp.Cookies()}
}

// newGame presses "New game" (POST /new) and returns the game path it redirected to.
func (e *env) newGame(c *http.Client) string {
	e.t.Helper()
	r := e.post(c, "/new")
	if r.status != http.StatusSeeOther || !strings.HasPrefix(r.location, "/g/") {
		e.t.Fatalf("POST /new = %d %q, want 303 /g/...", r.status, r.location)
	}
	return r.location
}

func (e *env) wantRole(c *http.Client, path, role string) result {
	e.t.Helper()
	r := e.get(c, path)
	if r.status != http.StatusOK {
		e.t.Fatalf("GET %s = %d %q, want 200", path, r.status, r.location)
	}
	if !strings.Contains(r.body, "You are "+role) {
		e.t.Fatalf("GET %s: body lacks %q:\n%s", path, "You are "+role, r.body)
	}
	return r
}

func (e *env) finish(path string) {
	e.t.Helper()
	id := strings.TrimPrefix(path, "/g/")
	g, err := e.store.GetGame(context.Background(), id)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.store.UpdateGameState(context.Background(), id, "XXXOO....", "O", "x_won", g.Version, e.clock.Now()); err != nil {
		e.t.Fatal(err)
	}
}

func TestHealth(t *testing.T) {
	e := newEnv(t)
	r := e.get(e.client(), "/health")
	if r.status != http.StatusOK || r.body != `{"status":"ok"}` {
		t.Fatalf("GET /health = %d %q", r.status, r.body)
	}
	resp, err := http.Post(e.ts.URL+"/health", "text/plain", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST /health = %d, want 405", resp.StatusCode)
	}
}

func TestFirstVisitorGetsXAndCookie(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	r := e.post(c, "/new")
	if r.status != http.StatusSeeOther || !strings.HasPrefix(r.location, "/g/") {
		t.Fatalf("POST /new = %d %q", r.status, r.location)
	}
	if len(r.cookies) != 1 {
		t.Fatalf("got %d cookies, want 1", len(r.cookies))
	}
	ck := r.cookies[0]
	if ck.Name != cookieName || ck.Value == "" || !ck.HttpOnly || ck.SameSite != http.SameSiteLaxMode ||
		ck.MaxAge != 3600 || ck.Path != "/" || ck.Secure {
		t.Fatalf("bad cookie: %+v", ck)
	}
	page := e.wantRole(c, r.location, "X")
	for _, want := range []string{strings.TrimPrefix(r.location, "/g/"), "Waiting for opponent", `name="viewport"`, e.ts.URL + r.location} {
		if !strings.Contains(page.body, want) {
			t.Errorf("game page lacks %q", want)
		}
	}
}

func TestLandingWithoutGame(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	r := e.get(c, "/")
	if r.status != http.StatusOK {
		t.Fatalf("GET / = %d, want 200 landing", r.status)
	}
	for _, want := range []string{`<form method="post" action="/new">`, `<button id="new-game" type="submit"`, `href="` + asset("app.css") + `"`, `src="` + asset("app.js") + `"`, `id="theme-toggle"`} {
		if !strings.Contains(r.body, want) {
			t.Errorf("landing lacks %q", want)
		}
	}
	if len(r.cookies) != 0 {
		t.Error("landing must not create a session")
	}
}

func TestLandingAfterFinishedOrExpired(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	path := e.newGame(c)
	e.finish(path)
	if r := e.get(c, "/"); r.status != http.StatusOK || !strings.Contains(r.body, `id="new-game"`) {
		t.Fatalf("GET / after finished game = %d, want landing", r.status)
	}

	d := e.client()
	e.newGame(d)
	e.clock.Advance(61 * time.Minute)
	if r := e.get(d, "/"); r.status != http.StatusOK || !strings.Contains(r.body, `id="new-game"`) {
		t.Fatalf("GET / with expired session = %d, want landing", r.status)
	}
}

func TestIndexRedirectsOngoingGame(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	path := e.newGame(c)
	e.wantRedirect(e.get(c, "/"), path)
}

func TestPostNewReusesOngoingGame(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	path := e.newGame(c)
	e.wantRedirect(e.post(c, "/new"), path)
	e.wantRole(c, path, "X")
}

func TestNewRejectsGET(t *testing.T) {
	e := newEnv(t)
	if r := e.get(e.client(), "/new"); r.status != http.StatusMethodNotAllowed {
		t.Fatalf("GET /new = %d, want 405", r.status)
	}
}

func TestAssetFunc(t *testing.T) {
	e := newEnv(t)
	body, err := staticFS.ReadFile("static/app.css")
	if err != nil {
		t.Fatal(err)
	}
	want := "/static/app.css?v=" + contentHash(body)
	if got := asset("app.css"); got != want || !regexp.MustCompile(`^/static/app\.css\?v=[0-9a-f]{8}$`).MatchString(got) {
		t.Fatalf("asset(app.css) = %q, want %q", got, want)
	}
	if contentHash(body) == contentHash(append(body, '\n')) {
		t.Fatal("hash must change with content")
	}
	if got := asset("missing.css"); got != "/static/missing.css" {
		t.Fatalf("asset(missing) = %q", got)
	}
	resp, err := e.ts.Client().Get(e.ts.URL + want)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("GET %s = %d %q", want, resp.StatusCode, resp.Header.Get("Cache-Control"))
	}
}

func TestSecondGetsOThirdIsRejected(t *testing.T) {
	e := newEnv(t)
	x, o, third := e.client(), e.client(), e.client()
	path := e.newGame(x)

	r := e.wantRole(o, path, "O")
	if !strings.Contains(r.body, "Opponent joined") {
		t.Error("O page should say opponent joined")
	}
	if len(r.cookies) != 1 || r.cookies[0].Name != cookieName {
		t.Errorf("O should get a session cookie, got %v", r.cookies)
	}
	e.wantRedirect(e.get(third, path), "/error/full")

	// X now sees the opponent; both keep their seats on revisit.
	if r := e.wantRole(x, path, "X"); !strings.Contains(r.body, "Opponent joined") {
		t.Error("X page should say opponent joined")
	}
	e.wantRole(o, path, "O")
}

func TestRevisitKeepsSeat(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	path := e.newGame(c)
	e.wantRole(c, path, "X")
	e.wantRole(c, path, "X")
	e.wantRedirect(e.get(c, "/"), path)

	g, err := e.store.GetGame(context.Background(), strings.TrimPrefix(path, "/g/"))
	if err != nil {
		t.Fatal(err)
	}
	if g.OSession != "" {
		t.Fatal("revisit must not claim the O seat")
	}
}

func TestIndexAfterFinishedGameStartsNew(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	first := e.newGame(c)
	e.finish(first)
	second := e.newGame(c)
	if second == first {
		t.Fatal("expected a new game after the first finished")
	}
	e.wantRole(c, second, "X")
	e.wantRedirect(e.get(c, "/"), second)
}

func TestOtherGame(t *testing.T) {
	e := newEnv(t)
	a, b := e.client(), e.client()
	gameA := e.newGame(a)
	gameB := e.newGame(b)

	e.wantRedirect(e.get(a, gameB), "/error/other-game")
	r := e.get(a, "/error/other-game")
	if r.status != http.StatusOK || !strings.Contains(r.body, `href="`+gameA+`"`) {
		t.Fatalf("other-game page = %d, want link to %s:\n%s", r.status, gameA, r.body)
	}

	e.finish(gameA)
	e.wantRole(a, gameB, "O")
	e.wantRedirect(e.get(a, "/"), gameB)
}

func TestExpiredSessionIsNewVisitor(t *testing.T) {
	e := newEnv(t)
	x, o := e.client(), e.client()
	path := e.newGame(x)

	e.clock.Advance(61 * time.Minute)
	// The jar still sends the cookie (it uses the real clock); the server
	// must treat it as expired. X's seat is still taken, so this is O.
	e.wantRole(x, path, "O")
	e.wantRedirect(e.get(o, path), "/error/full")
}

func TestSlidingExpiry(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	path := e.newGame(c)

	e.clock.Advance(50 * time.Minute)
	r := e.wantRole(c, path, "X")
	if len(r.cookies) != 1 || r.cookies[0].MaxAge != 3600 {
		t.Fatalf("activity should refresh the cookie, got %v", r.cookies)
	}
	e.clock.Advance(40 * time.Minute) // 1h30 after creation, 40m after activity
	e.wantRole(c, path, "X")
	e.wantRedirect(e.get(c, "/"), path)
}

func TestNotFound(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	for _, p := range []string{"/g/zzzzzz", "/g/ABCDEF", "/g/abc", "/g/toolongid", "/g/ab-c_d"} {
		e.wantRedirect(e.get(c, p), "/error/not-found")
	}
	if len(c.Jar.Cookies(mustURL(t, e.ts.URL))) != 0 {
		t.Fatal("not-found must not create a session")
	}
}

func TestErrorPages(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	for _, reason := range []string{"full", "not-found", "other-game"} {
		r := e.get(c, "/error/"+reason)
		if r.status != http.StatusOK || !strings.Contains(r.body, `href="/"`) {
			t.Errorf("/error/%s = %d, body:\n%s", reason, r.status, r.body)
		}
	}
	if r := e.get(c, "/error/bogus"); r.status != http.StatusNotFound {
		t.Errorf("/error/bogus = %d, want 404", r.status)
	}
}

func mustURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}
