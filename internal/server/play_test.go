package server

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

type hxResult struct {
	result
	hxRedirect string
}

func (e *env) do(c *http.Client, method, path, cell string, hx bool) hxResult {
	e.t.Helper()
	var body io.Reader
	if method == http.MethodPost {
		body = strings.NewReader(url.Values{"cell": {cell}}.Encode())
	}
	req, err := http.NewRequest(method, e.ts.URL+path, body)
	if err != nil {
		e.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if hx {
		req.Header.Set("HX-Request", "true")
	}
	resp, err := c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	return hxResult{result{resp.StatusCode, resp.Header.Get("Location"), string(b), resp.Cookies()}, resp.Header.Get("HX-Redirect")}
}

// move posts an HTMX move and expects a 200 board fragment.
func (e *env) move(c *http.Client, path, cell string) string {
	e.t.Helper()
	r := e.do(c, http.MethodPost, path+"/move", cell, true)
	if r.status != http.StatusOK || !strings.HasPrefix(r.body, `<div id="board">`) {
		e.t.Fatalf("POST %s/move cell=%s = %d:\n%s", path, cell, r.status, r.body)
	}
	return r.body
}

func (e *env) board(c *http.Client, path string) string {
	e.t.Helper()
	r := e.do(c, http.MethodGet, path+"/board", "", true)
	if r.status != http.StatusOK || !strings.HasPrefix(r.body, `<div id="board">`) {
		e.t.Fatalf("GET %s/board = %d:\n%s", path, r.status, r.body)
	}
	return r.body
}

var (
	cellRe    = regexp.MustCompile(`<button [^>]*data-cell="(\d)"[^>]*>([XO]?)</button>`)
	winRe     = regexp.MustCompile(`class="cell win" data-cell="(\d)"`)
	enabledRe = regexp.MustCompile(`<button type="submit"[^>]*>`)
)

// cells returns the board in the fragment as a 9-char string ('.' = empty).
func cells(t *testing.T, html string) string {
	t.Helper()
	m := cellRe.FindAllStringSubmatch(html, -1)
	if len(m) != 9 {
		t.Fatalf("found %d cells, want 9:\n%s", len(m), html)
	}
	var b strings.Builder
	for i, c := range m {
		if c[1] != string(rune('0'+i)) {
			t.Fatalf("cell %d out of order", i)
		}
		if c[2] == "" {
			b.WriteByte('.')
		} else {
			b.WriteString(c[2])
		}
	}
	return b.String()
}

func winCells(html string) string {
	var s string
	for _, m := range winRe.FindAllStringSubmatch(html, -1) {
		s += m[1]
	}
	return s
}

func canMove(html string) bool {
	for _, b := range enabledRe.FindAllString(html, -1) {
		if !strings.Contains(b, " disabled") {
			return true
		}
	}
	return false
}

var statusRe = regexp.MustCompile(`<p id="status" class="status" data-state="([a-z-]+)" aria-live="polite">([^<]*)</p>`)

// wantStatus asserts the status banner text and returns its data-state.
func wantStatus(t *testing.T, html, status string) string {
	t.Helper()
	m := statusRe.FindStringSubmatch(html)
	if m == nil || m[2] != status {
		t.Fatalf("status %q not found in:\n%s", status, html)
	}
	return m[1]
}

func wantState(t *testing.T, html, status, state string) {
	t.Helper()
	if got := wantStatus(t, html, status); got != state {
		t.Fatalf("status %q has data-state %q, want %q", status, got, state)
	}
}

func (e *env) version(path string) int64 {
	e.t.Helper()
	g, err := e.store.GetGame(context.Background(), strings.TrimPrefix(path, "/g/"))
	if err != nil {
		e.t.Fatal(err)
	}
	return g.Version
}

func TestPlayXWins(t *testing.T) {
	e := newEnv(t)
	x, o := e.client(), e.client()
	path := e.newGame(x)
	e.wantRole(o, path, "O")

	wantStatus(t, e.board(x, path), "Your turn")
	ob := e.board(o, path)
	wantStatus(t, ob, "Opponent&#39;s turn")
	if canMove(ob) {
		t.Fatal("O must not be able to move first")
	}

	for i, m := range []struct {
		c    *http.Client
		cell string
	}{{x, "0"}, {o, "3"}, {x, "1"}, {o, "4"}} {
		b := e.move(m.c, path, m.cell)
		wantStatus(t, b, "Opponent&#39;s turn")
		if canMove(b) {
			t.Fatalf("move %d: mover can still move", i)
		}
		other := o
		if m.c == o {
			other = x
		}
		if b := e.board(other, path); !canMove(b) {
			t.Fatalf("move %d: other player cannot move", i)
		}
	}
	xb := e.move(x, path, "2")
	if got := cells(t, xb); got != "XXXOO...." {
		t.Fatalf("board = %s", got)
	}
	wantStatus(t, xb, "You won!")
	ob = e.board(o, path)
	wantStatus(t, ob, "You lost")
	for _, b := range []string{xb, ob} {
		if w := winCells(b); w != "012" {
			t.Fatalf("winning cells = %q, want 012", w)
		}
		if canMove(b) {
			t.Fatal("no moves allowed after game over")
		}
	}
	// The finished game no longer binds the browser.
	if r := e.get(x, "/"); r.location == path {
		t.Fatal("/ should start a new game after a win")
	}
}

func TestPlayDraw(t *testing.T) {
	e := newEnv(t)
	x, o := e.client(), e.client()
	path := e.newGame(x)
	e.wantRole(o, path, "O")
	var b string
	for i, cell := range []string{"0", "1", "2", "4", "3", "5", "7", "6", "8"} {
		p := x
		if i%2 == 1 {
			p = o
		}
		b = e.move(p, path, cell)
	}
	if got := cells(t, b); got != "XOXXOOOXX" {
		t.Fatalf("board = %s", got)
	}
	wantStatus(t, b, "Draw")
	wantStatus(t, e.board(o, path), "Draw")
	if winCells(b) != "" {
		t.Fatal("draw has no winning line")
	}
}

func TestMoveErrors(t *testing.T) {
	e := newEnv(t)
	x, o := e.client(), e.client()
	path := e.newGame(x)
	e.wantRole(o, path, "O")

	check := func(c *http.Client, cell, msg string) {
		t.Helper()
		before := e.version(path)
		b := e.move(c, path, cell)
		if !strings.Contains(b, `role="alert">`+msg+`</p>`) {
			t.Fatalf("cell=%q: want error %q in:\n%s", cell, msg, b)
		}
		if e.version(path) != before {
			t.Fatalf("cell=%q: rejected move changed the game", cell)
		}
	}
	check(o, "4", "Not your turn")
	for _, bad := range []string{"9", "-1", "abc", ""} {
		check(x, bad, "Invalid cell")
	}
	if b := e.move(x, path, "4"); strings.Contains(b, `role="alert"`) {
		t.Fatalf("valid move shows an error:\n%s", b)
	}
	check(x, "0", "Not your turn")
	check(o, "4", "That cell is already taken")
	e.finish(path)
	check(o, "8", "The game is over")
}

func TestMoveForbidden(t *testing.T) {
	e := newEnv(t)
	x, o, third, stranger, other := e.client(), e.client(), e.client(), e.client(), e.client()
	path := e.newGame(x)
	e.wantRole(o, path, "O")
	e.wantRedirect(e.get(third, path), "/error/full")
	e.newGame(other)

	for name, c := range map[string]*http.Client{"third": third, "stranger": stranger, "other-game": other} {
		r := e.do(c, http.MethodPost, path+"/move", "0", true)
		if r.status != http.StatusForbidden || r.hxRedirect != "/" {
			t.Errorf("%s: POST move = %d HX-Redirect=%q, want 403 /", name, r.status, r.hxRedirect)
		}
		if r := e.do(c, http.MethodPost, path+"/move", "0", false); r.status != http.StatusForbidden {
			t.Errorf("%s: non-HX POST move = %d, want 403", name, r.status)
		}
		if r := e.do(c, http.MethodGet, path+"/board", "", true); r.status != http.StatusForbidden {
			t.Errorf("%s: GET board = %d, want 403", name, r.status)
		}
	}
	if v := e.version(path); v != 1 {
		t.Fatalf("forbidden moves changed the game (version %d)", v)
	}
}

func TestNonHXMoveRedirects(t *testing.T) {
	e := newEnv(t)
	x, o := e.client(), e.client()
	path := e.newGame(x)
	e.wantRole(o, path, "O")
	e.wantRedirect(e.do(x, http.MethodPost, path+"/move", "4", false).result, path)
	// Rule errors also just redirect back for plain form posts.
	e.wantRedirect(e.do(x, http.MethodPost, path+"/move", "5", false).result, path)
	if got := cells(t, e.wantRole(x, path, "X").body); got != "....X...." {
		t.Fatalf("board = %s", got)
	}
}

func TestXWaitsForOToJoin(t *testing.T) {
	e := newEnv(t)
	x, o := e.client(), e.client()
	path := e.newGame(x)
	b := e.board(x, path)
	wantStatus(t, b, "Waiting for opponent to join")
	if canMove(b) || strings.Contains(b, "Playing X") {
		t.Fatalf("X can play before O joined:\n%s", b)
	}

	// A forced move is rejected (HTMX and plain form) and changes nothing.
	b = e.move(x, path, "4")
	if !strings.Contains(b, "Wait for your opponent to join") || cells(t, b) != "........." {
		t.Fatalf("early move not rejected:\n%s", b)
	}
	wantStatus(t, b, "Waiting for opponent to join")
	e.wantRedirect(e.do(x, http.MethodPost, path+"/move", "4", false).result, path)
	if v := e.version(path); v != 1 {
		t.Fatalf("early moves changed the game (version %d)", v)
	}

	// Once O is in, X may move and O sees it.
	page := e.wantRole(o, path, "O").body
	wantStatus(t, page, "Opponent&#39;s turn")
	xb := e.board(x, path)
	wantStatus(t, xb, "Your turn")
	if !canMove(xb) || strings.Contains(xb, "Wait for your opponent") {
		t.Fatalf("X cannot move after O joined:\n%s", xb)
	}
	b = e.move(x, path, "4")
	if strings.Contains(b, `role="alert"`) || cells(t, b) != "....X...." {
		t.Fatalf("move after join failed:\n%s", b)
	}
	wantStatus(t, e.board(o, path), "Your turn")
}

func TestBoardFragmentAndStatic(t *testing.T) {
	e := newEnv(t)
	x := e.client()
	path := e.newGame(x)
	page := e.wantRole(x, path, "X").body
	id := strings.TrimPrefix(path, "/g/")
	for _, want := range []string{
		`<script src="` + asset("htmx-2.0.11.min.js") + `" defer></script>`,
		`<div id="board">`,
		`<form method="post" action="/g/` + id + `/move" hx-post="/g/` + id + `/move" hx-target="#board" hx-swap="outerHTML">`,
		`aria-label="Place X in row 1, column 2"`,
		`name="cell" value="8"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("game page lacks %q", want)
		}
	}
	if b := e.board(x, path); strings.Contains(b, "<html") || cells(t, b) != "........." {
		t.Fatalf("bad fragment:\n%s", b)
	}

	resp, err := http.Get(e.ts.URL + "/static/htmx-2.0.11.min.js")
	if err != nil {
		t.Fatal(err)
	}
	want, err := staticFS.ReadFile("static/htmx-2.0.11.min.js")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK ||
		!strings.HasPrefix(resp.Header.Get("Content-Type"), "text/javascript") ||
		!strings.Contains(resp.Header.Get("Cache-Control"), "max-age=31536000") ||
		string(body) != string(want) {
		t.Fatalf("static htmx: %d %q %q", resp.StatusCode, resp.Header.Get("Content-Type"), resp.Header.Get("Cache-Control"))
	}
}

func TestMovePersistsAndSlidesSession(t *testing.T) {
	e := newEnv(t)
	x, o := e.client(), e.client()
	path := e.newGame(x)
	e.wantRole(o, path, "O")

	e.clock.Advance(50 * time.Minute)
	r := e.do(x, http.MethodPost, path+"/move", "6", true)
	if r.status != http.StatusOK || len(r.cookies) != 1 || r.cookies[0].MaxAge != 3600 {
		t.Fatalf("move should refresh the cookie: %d %v", r.status, r.cookies)
	}
	e.clock.Advance(40 * time.Minute) // 90m after join, 40m after the move
	if got := cells(t, e.wantRole(x, path, "X").body); got != "......X.." {
		t.Fatalf("board after reload = %s", got)
	}
	// O was idle for 90 minutes: its session expired, so it lost the seat.
	if r := e.do(o, http.MethodPost, path+"/move", "0", true); r.status != http.StatusForbidden {
		t.Fatalf("expired O move = %d, want 403", r.status)
	}
}
