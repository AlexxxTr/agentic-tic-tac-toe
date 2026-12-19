package server

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func (e *env) rematch(c *http.Client, path string) hxResult {
	e.t.Helper()
	return e.do(c, http.MethodPost, path+"/rematch", "", true)
}

func (e *env) game(path string) (g struct{ X, O string }) {
	e.t.Helper()
	gm, err := e.store.GetGame(context.Background(), strings.TrimPrefix(path, "/g/"))
	if err != nil {
		e.t.Fatal(err)
	}
	g.X, g.O = gm.XSession, gm.OSession
	return g
}

// finishedPair returns a game with both seats taken and the game finished (X won).
func (e *env) finishedPair() (x, o *http.Client, path string) {
	x, o = e.client(), e.client()
	path = e.newGame(x)
	e.wantRole(o, path, "O")
	e.finish(path)
	return
}

func TestRematchFlowSwapsRoles(t *testing.T) {
	e := newEnv(t)
	x, o, path := e.finishedPair()

	// Both see the button once finished.
	for _, c := range []*http.Client{x, o} {
		b := e.board(c, path)
		if !strings.Contains(b, `id="rematch"`) || strings.Contains(b, "rematch-status") {
			t.Fatalf("expected plain rematch button:\n%s", b)
		}
	}

	r := e.rematch(x, path)
	if r.status != http.StatusOK || !strings.Contains(r.body, "Waiting for opponent to accept rematch") || strings.Contains(r.body, `id="rematch"`) {
		t.Fatalf("X after request = %d:\n%s", r.status, r.body)
	}
	if again := e.rematch(x, path); !strings.Contains(again.body, "Waiting for opponent to accept rematch") {
		t.Fatal("repeating the request must be harmless")
	}
	ob := e.board(o, path)
	if !strings.Contains(ob, "Opponent wants a rematch") || !strings.Contains(ob, `id="rematch"`) || !strings.Contains(ob, "Accept rematch") || cells(t, ob) != "XXXOO...." {
		t.Fatalf("O sees:\n%s", ob)
	}
	e.wantRole(x, path, "X") // nothing swapped yet

	r = e.rematch(o, path)
	if r.status != http.StatusOK || cells(t, r.body) != "........." || !strings.Contains(r.body, "You are X") {
		t.Fatalf("O after accepting (now X):\n%s", r.body)
	}
	wantStatus(t, r.body, "Your turn")
	e.wantRole(o, path, "X")
	e.wantRole(x, path, "O")
	xb := e.board(x, path)
	wantStatus(t, xb, "Opponent&#39;s turn")
	if canMove(xb) || strings.Contains(xb, `id="rematch"`) {
		t.Fatalf("old X (now O) must wait:\n%s", xb)
	}
	// Same game, still in progress: / goes back there; the new X moves first.
	e.wantRedirect(e.get(x, "/"), path)
	e.wantRedirect(e.get(o, "/"), path)
	e.move(o, path, "4")
	e.move(x, path, "0")
}

func TestRematchRejected(t *testing.T) {
	e := newEnv(t)
	x, o := e.client(), e.client()
	path := e.newGame(x)

	// Only one player: not offered, not allowed.
	e.finish(path)
	if b := e.board(x, path); strings.Contains(b, `id="rematch"`) {
		t.Fatal("rematch offered without an opponent")
	}
	if r := e.rematch(x, path); !strings.Contains(r.body, "Rematch is not available") {
		t.Fatalf("lonely rematch:\n%s", r.body)
	}

	// In progress.
	x2, o2 := e.client(), e.client()
	p2 := e.newGame(x2)
	e.wantRole(o2, p2, "O")
	if b := e.board(x2, p2); strings.Contains(b, `id="rematch"`) {
		t.Fatal("rematch offered mid-game")
	}
	if r := e.rematch(x2, p2); !strings.Contains(r.body, "Rematch is not available") {
		t.Fatalf("mid-game rematch:\n%s", r.body)
	}

	// Outsiders and anonymous callers get 403; non-HX goes back to the game.
	if r := e.rematch(o, path); r.status != http.StatusForbidden || r.hxRedirect != "/" {
		t.Fatalf("outsider = %d %q", r.status, r.hxRedirect)
	}
	if r := e.do(x2, http.MethodPost, p2+"/rematch", "", false); r.status != http.StatusSeeOther || r.location != p2 {
		t.Fatalf("non-HX = %d %q", r.status, r.location)
	}
}

func TestWSRematchLive(t *testing.T) {
	e := newEnv(t)
	x, o, path := e.finishedPair()
	xws, ows := e.openWS(x, path), e.openWS(o, path)
	for _, c := range []*websocket.Conn{xws, ows} {
		readMsg(t, c) // snapshot
	}

	e.rematch(x, path)
	if m := readMsg(t, ows); !strings.Contains(m, "Opponent wants a rematch") || !strings.Contains(m, `id="rematch"`) {
		t.Fatalf("O not told:\n%s", m)
	}
	if m := readMsg(t, xws); !strings.Contains(m, "Waiting for opponent to accept rematch") {
		t.Fatalf("X ack:\n%s", m)
	}

	e.rematch(o, path)
	// The same connections now see the swapped seats.
	om := readMsg(t, ows)
	if !strings.Contains(om, "You are X") || cells(t, om) != "........." || !canMove(om) {
		t.Fatalf("old O (new X):\n%s", om)
	}
	xm := readMsg(t, xws)
	if !strings.Contains(xm, "You are O") || canMove(xm) {
		t.Fatalf("old X (new O):\n%s", xm)
	}
	wantStatus(t, xm, "Opponent&#39;s turn")

	// And moves keep flowing to the right side afterwards.
	e.move(o, path, "4")
	wantStatus(t, readMsg(t, xws), "Your turn")
}

func TestCleanupDeletesIdleGames(t *testing.T) {
	e := newEnv(t)
	x, o := e.client(), e.client()
	path := e.newGame(x)
	e.wantRole(o, path, "O")
	xws := e.openWS(x, path)
	readMsg(t, xws)

	e.clock.Advance(59 * time.Minute)
	e.srv.cleanup(context.Background())
	e.wantRole(x, path, "X") // untouched; also slides X's session

	e.clock.Advance(30 * time.Minute) // 89m: game idle 89m but X active 30m ago
	e.srv.cleanup(context.Background())
	e.wantRole(x, path, "X") // kept alive by X's session
	if _, err := e.store.GetSession(context.Background(), e.game(path).O, e.clock.Now()); err == nil {
		t.Fatal("O's session should have expired")
	}

	e.clock.Advance(61 * time.Minute) // nobody around any more
	e.srv.cleanup(context.Background())

	e.wantRedirect(e.get(x, path), "/error/not-found")
	e.wantRedirect(e.get(o, path), "/error/not-found")
	if _, _, err := e.dialWS(x, path); err == nil {
		t.Fatal("ws to a deleted game must be refused")
	}
	// The old websocket was closed.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, _, err := xws.Read(ctx); err == nil {
		t.Fatal("ws of deleted game still open")
	}
	// / starts a fresh game for the same browser.
	next := e.newGame(x)
	if next == path {
		t.Fatal("expected a new game id")
	}
	e.wantRole(x, next, "X")
}

func TestCleanupLoopRuns(t *testing.T) {
	e := newEnvOpts(t, Options{CleanupInterval: 10 * time.Millisecond})
	x := e.client()
	path := e.newGame(x)
	e.clock.Advance(3 * time.Hour)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := e.store.GetGame(context.Background(), strings.TrimPrefix(path, "/g/")); err != nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("background cleanup never deleted the idle game")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
