package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// wantNoSessionLeak fails if any raw session ID appears in the logs.
func wantNoSessionLeak(t *testing.T, logs string, raws ...string) {
	t.Helper()
	for _, raw := range raws {
		if raw != "" && strings.Contains(logs, raw) {
			t.Fatalf("raw session id leaked into logs:\n%s", logs)
		}
	}
}

// waitEvents polls until at least n events msg are logged (websocket events
// happen asynchronously) and returns them.
func (e *env) waitEvents(msg string, n int) []map[string]any {
	e.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		evs := e.events(msg)
		if len(evs) >= n || time.Now().After(deadline) {
			return evs
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// filterEvents keeps the events whose field key equals val.
func filterEvents(evs []map[string]any, key string, val any) []map[string]any {
	var out []map[string]any
	for _, ev := range evs {
		if ev[key] == val {
			out = append(out, ev)
		}
	}
	return out
}

// rawPost posts to path and returns the response (headers included).
func (e *env) rawPost(c *http.Client, path string) *http.Response {
	e.t.Helper()
	resp, err := c.Post(e.ts.URL+path, "application/x-www-form-urlencoded", nil)
	if err != nil {
		e.t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp
}

func TestAccessLog(t *testing.T) {
	e := newEnv(t)
	resp, err := http.Get(e.ts.URL + "/health?token=supersecret")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	rid := resp.Header.Get("X-Request-ID")
	if len(rid) != 16 {
		t.Fatalf("X-Request-ID = %q, want 16 hex chars", rid)
	}

	ev := e.wantEvent("http request")
	if ev["path"] != "/health" || ev["method"] != "GET" || ev["level"] != "INFO" ||
		ev["status"] != float64(200) || ev["request_id"] != rid {
		t.Fatalf("access line = %v, header id %s", ev, rid)
	}
	if _, ok := ev["duration_ms"]; !ok {
		t.Fatalf("no duration_ms: %v", ev)
	}
	if strings.Contains(e.logs.String(), "supersecret") || strings.Contains(e.logs.String(), "token=") {
		t.Fatalf("query string logged:\n%s", e.logs.String())
	}
}

func TestAccessLogStaticIsDebug(t *testing.T) {
	e := newEnv(t)
	resp, err := http.Get(e.ts.URL + "/static/app.css")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	ev := e.wantEvent("http request")
	if ev["level"] != "DEBUG" || ev["status"] != float64(200) {
		t.Fatalf("static line = %v", ev)
	}
}

func TestRequestIDPropagates(t *testing.T) {
	e := newEnv(t)
	x := e.client()
	resp := e.rawPost(x, "/new")
	rid := resp.Header.Get("X-Request-ID")

	created := e.wantEvent("game created")
	if created["request_id"] != rid {
		t.Fatalf("game created request_id = %v, want %s", created["request_id"], rid)
	}
	access := filterEvents(e.events("http request"), "request_id", rid)
	if len(access) != 1 || access[0]["path"] != "/new" || access[0]["status"] != float64(303) {
		t.Fatalf("access line for the request: %v", access)
	}
}

func TestRejectedJoinFull(t *testing.T) {
	e := newEnv(t)
	x, o, third := e.client(), e.client(), e.client()
	path := e.newGame(x)
	e.wantRole(o, path, "O")

	e.wantRedirect(e.get(third, path), "/error/full")
	ev := e.wantEvent("join rejected")
	wantFields(t, ev, map[string]string{"game_id": strings.TrimPrefix(path, "/g/"), "reason": "full", "level": "WARN"})
	if _, ok := ev["session"]; ok {
		t.Fatalf("visitor without a session must not get a session field: %v", ev)
	}
}

func TestRejectedJoinOtherGame(t *testing.T) {
	e := newEnv(t)
	a, b := e.client(), e.client()
	pathA := e.newGame(a)
	pathB := e.newGame(b)

	e.wantRedirect(e.get(a, pathB), "/error/other-game")
	ev := e.wantEvent("join rejected")
	wantFields(t, ev, map[string]string{
		"game_id": strings.TrimPrefix(pathB, "/g/"), "reason": "other_game",
		"other_game_id": strings.TrimPrefix(pathA, "/g/"),
		"session":       sessionTag(e.sessionCookie(a)),
	})
	wantNoSessionLeak(t, e.logs.String(), e.sessionCookie(a), e.sessionCookie(b))
}

func TestGameNotFound(t *testing.T) {
	e := newEnv(t)
	e.wantRedirect(e.get(e.client(), "/g/zzzzzz"), "/error/not-found")
	ev := e.wantEvent("game not found")
	wantFields(t, ev, map[string]string{"game_id": "zzzzzz", "level": "INFO"})
}

func TestRejectedMoves(t *testing.T) {
	e := newEnv(t)
	x, o, lonely := e.client(), e.client(), e.client()
	path := e.newGame(x)
	e.wantRole(o, path, "O")
	oTag := sessionTag(e.sessionCookie(o))

	lonelyPath := e.newGame(lonely)
	e.move(lonely, lonelyPath, "0") // no O yet

	e.move(x, path, "0")  // X plays
	e.move(x, path, "1")  // X again: not your turn
	e.move(o, path, "0")  // occupied
	e.move(o, path, "9")  // out of range
	e.move(o, path, "ab") // not a number

	wantReasons := []string{"opponent_absent", "not_your_turn", "cell_occupied", "cell_out_of_range", "invalid_cell"}
	evs := e.events("move rejected")
	if len(evs) != len(wantReasons) {
		t.Fatalf("move rejected logged %d times, want %d:\n%s", len(evs), len(wantReasons), e.logs.String())
	}
	for i, ev := range evs {
		if ev["reason"] != wantReasons[i] || ev["level"] != "WARN" {
			t.Fatalf("rejection %d = %v, want reason %s", i, ev, wantReasons[i])
		}
	}
	wantFields(t, evs[0], map[string]string{"game_id": strings.TrimPrefix(lonelyPath, "/g/"), "role": "X", "session": sessionTag(e.sessionCookie(lonely))})
	wantFields(t, evs[2], map[string]string{"game_id": strings.TrimPrefix(path, "/g/"), "role": "O", "session": oTag})
	if evs[2]["cell"] != float64(0) {
		t.Fatalf("cell = %v, want 0", evs[2]["cell"])
	}
	if _, ok := evs[4]["cell"]; ok {
		t.Fatalf("non-numeric cell must not be logged: %v", evs[4])
	}
	wantNoSessionLeak(t, e.logs.String(), e.sessionCookie(x), e.sessionCookie(o), e.sessionCookie(lonely))
}

func TestRejectedRematchAndAccessDenied(t *testing.T) {
	e := newEnv(t)
	a, b, anon := e.client(), e.client(), e.client()
	pathA := e.newGame(a)
	pathB := e.newGame(b)

	// Rematch on a game in progress.
	e.rematch(a, pathA)
	ev := e.wantEvent("rematch rejected")
	wantFields(t, ev, map[string]string{"game_id": strings.TrimPrefix(pathA, "/g/"), "reason": "unavailable", "role": "X"})

	// a holds a seat in A and visits B's board: 403, logged with a's tag.
	if r := e.get(a, pathB+"/board"); r.status != http.StatusForbidden {
		t.Fatalf("cross-game board = %d, want 403", r.status)
	}
	denied := e.events("access denied")
	if len(denied) != 1 {
		t.Fatalf("access denied logged %d times, want 1", len(denied))
	}
	wantFields(t, denied[0], map[string]string{
		"game_id": strings.TrimPrefix(pathB, "/g/"), "path": pathB + "/board",
		"reason": "not_in_game", "session": sessionTag(e.sessionCookie(a)), "level": "WARN",
	})

	// No session at all: same event without a session field.
	if r := e.get(anon, pathB+"/board"); r.status != http.StatusForbidden {
		t.Fatalf("anonymous board = %d, want 403", r.status)
	}
	denied = e.events("access denied")
	if len(denied) != 2 {
		t.Fatalf("access denied logged %d times, want 2", len(denied))
	}
	if _, ok := denied[1]["session"]; ok {
		t.Fatalf("anonymous access denied has a session field: %v", denied[1])
	}
	wantNoSessionLeak(t, e.logs.String(), e.sessionCookie(a), e.sessionCookie(b))
}

func TestSessionCreatedEvents(t *testing.T) {
	e := newEnv(t)
	x, o := e.client(), e.client()
	path := e.newGame(x)
	e.wantRole(o, path, "O")

	evs := e.events("session created")
	if len(evs) != 2 {
		t.Fatalf("session created logged %d times, want 2", len(evs))
	}
	wantFields(t, evs[0], map[string]string{"session": sessionTag(e.sessionCookie(x)), "game_id": strings.TrimPrefix(path, "/g/"), "role": "X"})
	wantFields(t, evs[1], map[string]string{"session": sessionTag(e.sessionCookie(o)), "role": "O"})
	if evs[0]["expires_at"] != "2026-01-01T13:00:00Z" {
		t.Fatalf("expires_at = %v, want one hour after the test clock", evs[0]["expires_at"])
	}
}

func TestStaleSessionLoggedOncePerRequest(t *testing.T) {
	e := newEnv(t)
	anon := e.client()
	e.get(anon, "/")
	if n := len(e.events("stale session")); n != 0 {
		t.Fatalf("no cookie: stale session logged %d times", n)
	}

	// Unknown cookie value.
	req, err := http.NewRequest(http.MethodGet, e.ts.URL+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: cookieName, Value: "not-a-real-session"})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	ev := e.wantEvent("stale session")
	wantFields(t, ev, map[string]string{"session": sessionTag("not-a-real-session")})

	// Expired cookie: the session is still in the jar, but past its expiry.
	x := e.client()
	path := e.newGame(x)
	xRaw := e.sessionCookie(x)
	e.clock.Advance(2 * time.Hour)
	e.get(x, "/")
	evs := e.events("stale session")
	if len(evs) != 2 {
		t.Fatalf("stale session logged %d times, want 2:\n%s", len(evs), e.logs.String())
	}
	wantFields(t, evs[1], map[string]string{"session": sessionTag(xRaw)})
	_ = path
	wantNoSessionLeak(t, e.logs.String(), xRaw, "not-a-real-session")
}

func TestWSConnectedAndDisconnected(t *testing.T) {
	e := newEnv(t)
	x, o := e.client(), e.client()
	path := e.newGame(x)
	e.wantRole(o, path, "O")
	xTag := sessionTag(e.sessionCookie(x))
	oTag := sessionTag(e.sessionCookie(o))

	xws := e.openWS(x, path)
	readMsg(t, xws)
	conn := e.openWS(o, path)
	readMsg(t, conn)

	evs := e.waitEvents("ws connected", 2)
	if len(evs) != 2 {
		t.Fatalf("ws connected logged %d times, want 2", len(evs))
	}
	wantFields(t, evs[0], map[string]string{"game_id": strings.TrimPrefix(path, "/g/"), "session": xTag, "role": "X"})
	wantFields(t, evs[1], map[string]string{"session": oTag, "role": "O"})

	_ = xws.CloseNow()
	dis := e.waitEvents("ws disconnected", 1)
	if len(dis) != 1 {
		t.Fatalf("ws disconnected logged %d times, want 1", len(dis))
	}
	wantFields(t, dis[0], map[string]string{"session": xTag, "role": "X", "reason": "client closed"})
	if _, ok := dis[0]["duration_ms"]; !ok {
		t.Fatalf("no duration_ms: %v", dis[0])
	}
	wantNoSessionLeak(t, e.logs.String(), e.sessionCookie(x), e.sessionCookie(o))
}

func TestWSServerShutdownReason(t *testing.T) {
	e := newEnv(t)
	x := e.client()
	path := e.newGame(x)
	conn := e.openWS(x, path)
	readMsg(t, conn)

	closed := make(chan struct{})
	go func() { defer close(closed); e.srv.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _, _ = conn.Read(ctx) // answers the close handshake
	<-closed

	dis := e.events("ws disconnected")
	if len(dis) != 1 {
		t.Fatalf("ws disconnected logged %d times, want 1", len(dis))
	}
	wantFields(t, dis[0], map[string]string{"reason": "server shutdown", "role": "X"})
}

func TestWSClientDropped(t *testing.T) {
	e := newEnv(t)
	x := e.client()
	path := e.newGame(x)
	gameID := strings.TrimPrefix(path, "/g/")
	xRaw := e.sessionCookie(x)

	// A connection nobody drains: fill its queue, the next broadcast drops it.
	c, _ := e.srv.hub.register(gameID, xRaw, "")
	defer e.srv.hub.unregister(gameID, c)
	for range wsSendBuffer + 1 {
		e.srv.broadcast(context.Background(), gameID)
	}
	ev := e.wantEvent("ws client dropped")
	wantFields(t, ev, map[string]string{"game_id": gameID, "session": sessionTag(xRaw), "role": "X", "level": "WARN"})
	if c.reason() != "client dropped" {
		t.Fatalf("close reason = %q", c.reason())
	}
	wantNoSessionLeak(t, e.logs.String(), xRaw)
}

func TestMoveDebugLogsBoard(t *testing.T) {
	e := newEnv(t)
	x, o := e.client(), e.client()
	path := e.newGame(x)
	e.wantRole(o, path, "O")
	e.move(x, path, "4")

	ev := e.wantEvent("move")
	wantFields(t, ev, map[string]string{
		"game_id": strings.TrimPrefix(path, "/g/"), "session": sessionTag(e.sessionCookie(x)),
		"role": "X", "board": "....X....", "status": "in_progress", "level": "DEBUG",
	})
	if ev["cell"] != float64(4) {
		t.Fatalf("cell = %v, want 4", ev["cell"])
	}
}

func TestCleanupListsGameIDs(t *testing.T) {
	e := newEnv(t)
	x := e.client()
	path := e.newGame(x)
	e.clock.Advance(2 * time.Hour)
	e.srv.cleanup(context.Background())

	ev := e.wantEvent("cleanup")
	ids, ok := ev["game_ids"].([]any)
	if !ok || len(ids) != 1 || ids[0] != strings.TrimPrefix(path, "/g/") {
		t.Fatalf("cleanup game_ids = %v", ev["game_ids"])
	}
	if ev["games"] != float64(1) {
		t.Fatalf("cleanup games = %v", ev["games"])
	}
}

// Panic recovery runs through the same chain as the server (middleware).
func TestPanicRecovery(t *testing.T) {
	e := newEnv(t)
	h := e.srv.middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/x?secret=1", nil))

	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "internal server error") {
		t.Fatalf("response = %d %q, want 500", rec.Code, rec.Body.String())
	}
	ev := e.wantEvent("panic")
	wantFields(t, ev, map[string]string{"panic": "boom", "method": "POST", "path": "/x", "level": "ERROR"})
	if s, _ := ev["stack"].(string); !strings.Contains(s, "goroutine") {
		t.Fatalf("no stack in panic line: %v", ev)
	}
	if ev["request_id"] == nil || ev["request_id"] == "" {
		t.Fatalf("panic line without request_id: %v", ev)
	}
	access := e.events("http request")
	if len(access) != 1 || access[0]["status"] != float64(500) || access[0]["level"] != "ERROR" {
		t.Fatalf("access line of the 500: %v", access)
	}
	if strings.Contains(e.logs.String(), "secret=1") {
		t.Fatal("query string logged")
	}
}

func TestPanicAfterWriteKeepsResponse(t *testing.T) {
	e := newEnv(t)
	h := e.srv.middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "partial")
		panic("late")
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/y", nil))
	if rec.Body.String() != "partial" {
		t.Fatalf("body = %q, want the bytes already written", rec.Body.String())
	}
	e.wantEvent("panic")
}

func TestPanicAbortHandlerRepanics(t *testing.T) {
	e := newEnv(t)
	h := e.srv.middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	}))
	got := func() (v any) {
		defer func() { v = recover() }()
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/z", nil))
		return nil
	}()
	if got != http.ErrAbortHandler {
		t.Fatalf("recovered %v, want http.ErrAbortHandler re-panicked", got)
	}
	if n := len(e.events("panic")); n != 0 {
		t.Fatalf("ErrAbortHandler logged as panic %d times", n)
	}
}
