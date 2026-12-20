package server

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// events returns the JSON log lines with the given message, in order.
func (e *env) events(msg string) []map[string]any {
	e.t.Helper()
	var out []map[string]any
	sc := bufio.NewScanner(strings.NewReader(e.logs.String()))
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			e.t.Fatalf("bad log line %q: %v", sc.Text(), err)
		}
		if m["msg"] == msg {
			out = append(out, m)
		}
	}
	if err := sc.Err(); err != nil {
		e.t.Fatal(err)
	}
	return out
}

// sessionCookie returns the raw session ID held by client c for this server.
func (e *env) sessionCookie(c *http.Client) string {
	e.t.Helper()
	u, err := url.Parse(e.ts.URL)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, ck := range c.Jar.Cookies(u) {
		if ck.Name == cookieName {
			return ck.Value
		}
	}
	e.t.Fatal("no session cookie")
	return ""
}

// wantEvent asserts exactly one event msg exists and returns it.
func (e *env) wantEvent(msg string) map[string]any {
	e.t.Helper()
	evs := e.events(msg)
	if len(evs) != 1 {
		e.t.Fatalf("%q logged %d times, want 1:\n%s", msg, len(evs), e.logs.String())
	}
	return evs[0]
}

func wantFields(t *testing.T, ev map[string]any, want map[string]string) {
	t.Helper()
	for k, v := range want {
		if got, ok := ev[k]; !ok || got != v {
			t.Fatalf("%v: %s = %v (present=%v), want %q", ev["msg"], k, got, ok, v)
		}
	}
}

func TestLoggingFullFlow(t *testing.T) {
	e := newEnv(t)
	x, o := e.client(), e.client()
	path := e.newGame(x)
	gameID := strings.TrimPrefix(path, "/g/")
	xRaw := e.sessionCookie(x)
	xTag := sessionTag(xRaw)

	e.wantRole(o, path, "O")
	oRaw := e.sessionCookie(o)
	oTag := sessionTag(oRaw)
	// A returning player holds the seat already: no join event.
	e.wantRole(x, path, "X")

	e.move(x, path, "0")
	e.move(o, path, "3")
	e.move(x, path, "1")
	e.move(o, path, "4")
	// A rejected move must not log anything.
	e.move(x, path, "0")
	e.move(x, path, "2")

	created := e.wantEvent("game created")
	wantFields(t, created, map[string]string{"game_id": gameID, "session": xTag, "role": "X"})

	joins := e.events("player joined")
	if len(joins) != 2 {
		t.Fatalf("player joined logged %d times, want 2:\n%s", len(joins), e.logs.String())
	}
	wantFields(t, joins[0], map[string]string{"game_id": gameID, "session": xTag, "role": "X"})
	wantFields(t, joins[1], map[string]string{"game_id": gameID, "session": oTag, "role": "O"})

	fin := e.wantEvent("game finished")
	wantFields(t, fin, map[string]string{
		"game_id": gameID, "session": xTag, "role": "X",
		"result": "x_won", "winner": "X", "winner_session": xTag,
	})

	// Rematch: X asks (twice, the second is a no-op), then O accepts.
	e.rematch(x, path)
	e.rematch(x, path)
	req := e.wantEvent("rematch requested")
	wantFields(t, req, map[string]string{"game_id": gameID, "session": xTag, "role": "X"})

	e.rematch(o, path)
	acc := e.wantEvent("rematch accepted")
	wantFields(t, acc, map[string]string{
		"game_id": gameID, "session": oTag, "role": "O",
		"x_session": oTag, "o_session": xTag, // seats swapped
	})

	logs := e.logs.String()
	for _, raw := range []string{xRaw, oRaw} {
		if strings.Contains(logs, raw) {
			t.Fatalf("raw session id leaked into logs:\n%s", logs)
		}
	}
}

func TestLoggingDraw(t *testing.T) {
	e := newEnv(t)
	x, o := e.client(), e.client()
	path := e.newGame(x)
	gameID := strings.TrimPrefix(path, "/g/")
	e.wantRole(o, path, "O")

	for _, m := range []struct {
		c    *http.Client
		cell string
	}{{x, "0"}, {o, "1"}, {x, "2"}, {o, "4"}, {x, "3"}, {o, "5"}, {x, "7"}, {o, "6"}, {x, "8"}} {
		e.move(m.c, path, m.cell)
	}

	fin := e.wantEvent("game finished")
	wantFields(t, fin, map[string]string{
		"game_id": gameID, "session": sessionTag(e.sessionCookie(x)), "role": "X",
		"result": "draw", "winner": "draw",
	})
	if _, ok := fin["winner_session"]; ok {
		t.Fatalf("draw must not carry winner_session: %v", fin)
	}
	if n := len(e.events("rematch requested")) + len(e.events("rematch accepted")); n != 0 {
		t.Fatalf("no rematch events expected, got %d", n)
	}
}
