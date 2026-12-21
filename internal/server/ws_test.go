package server

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// dialWS connects c (with its session cookie) to the game's websocket.
func (e *env) dialWS(c *http.Client, path string) (*websocket.Conn, *http.Response, error) {
	u, _ := url.Parse(e.ts.URL)
	hdr := http.Header{}
	for _, ck := range c.Jar.Cookies(u) {
		hdr.Add("Cookie", ck.String())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return websocket.Dial(ctx, "ws"+strings.TrimPrefix(e.ts.URL, "http")+path+"/ws", &websocket.DialOptions{HTTPHeader: hdr})
}

func (e *env) openWS(c *http.Client, path string) *websocket.Conn {
	e.t.Helper()
	conn, _, err := e.dialWS(c, path)
	if err != nil {
		e.t.Fatalf("dial %s: %v", path, err)
	}
	e.t.Cleanup(func() { _ = conn.CloseNow() })
	return conn
}

func readMsg(t *testing.T, conn *websocket.Conn) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, b, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return string(b)
}

func wantNoMsg(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if _, b, err := conn.Read(ctx); err == nil {
		t.Fatalf("unexpected message: %s", b)
	}
}

func TestWSRejectsUnauthorized(t *testing.T) {
	e := newEnv(t)
	x, other, anon := e.client(), e.client(), e.client()
	path := e.newGame(x)
	e.newGame(other) // other has a session, but for a different game

	for name, c := range map[string]*http.Client{"anonymous": anon, "other game": other} {
		conn, resp, err := e.dialWS(c, path)
		if err == nil {
			_ = conn.CloseNow()
			t.Fatalf("%s: dial succeeded, want rejection", name)
		}
		if resp == nil || resp.StatusCode != http.StatusForbidden {
			t.Fatalf("%s: response %v, want 403", name, resp)
		}
	}
}

func TestWSOpponentSeesMoveLive(t *testing.T) {
	e := newEnv(t)
	x, o := e.client(), e.client()
	path := e.newGame(x)
	e.wantRole(o, path, "O")

	xws, ows := e.openWS(x, path), e.openWS(o, path)
	for _, c := range []*websocket.Conn{xws, ows} {
		readMsg(t, c) // initial snapshot
	}

	e.move(x, path, "4")

	msg := readMsg(t, ows)
	if !strings.HasPrefix(msg, `<div id="board" hx-swap-oob="true">`) {
		t.Fatalf("not an OOB fragment:\n%s", msg)
	}
	if got := cells(t, msg); got != "....X...." {
		t.Fatalf("O sees board %q", got)
	}
	wantStatus(t, msg, "Your turn")
	if !canMove(msg) {
		t.Error("O should be able to move")
	}
	// The mover is pushed too, with their own role's status.
	xmsg := readMsg(t, xws)
	wantStatus(t, xmsg, "Opponent&#39;s turn")

	e.move(o, path, "0")
	wantStatus(t, readMsg(t, xws), "Your turn")
	readMsg(t, ows)
}

func TestWSXSeesOpponentJoin(t *testing.T) {
	e := newEnv(t)
	x, o := e.client(), e.client()
	path := e.newGame(x)
	xws := e.openWS(x, path)
	first := readMsg(t, xws)
	if !strings.Contains(first, "Waiting for opponent") {
		t.Fatalf("initial snapshot:\n%s", first)
	}

	e.wantRole(o, path, "O")

	msg := readMsg(t, xws)
	if !strings.Contains(msg, "Opponent joined") {
		t.Fatalf("X not told about join:\n%s", msg)
	}
	// The join unlocks X's board live.
	wantStatus(t, msg, "Your turn")
	if !canMove(msg) {
		t.Error("X should be able to move once O joined")
	}
}

func TestWSOtherGamesNotNotified(t *testing.T) {
	e := newEnv(t)
	x1, x2, o2 := e.client(), e.client(), e.client()
	p1, p2 := e.newGame(x1), e.newGame(x2)
	e.wantRole(o2, p2, "O")
	ws1 := e.openWS(x1, p1)
	readMsg(t, ws1)
	e.move(x2, p2, "0")
	wantNoMsg(t, ws1)
}

func TestHubDropsSlowClientWithoutBlocking(t *testing.T) {
	h := newHub()
	c, _ := h.register("g", "X", "")
	render := func(*client) ([]byte, error) { return []byte("m"), nil }
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range wsSendBuffer + 5 { // nobody drains c.send
			h.broadcast("g", render)
		}
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("broadcast blocked on a slow client")
	}
	select {
	case <-c.done:
	default:
		t.Fatal("slow client was not dropped")
	}
	h.unregister("g", c)
	h.close()
	if len(h.games) != 0 {
		t.Fatal("hub leaked games")
	}
}

func TestServerCloseDisconnectsClients(t *testing.T) {
	st := newEnv(t)
	x := st.client()
	path := st.newGame(x)
	conn := st.openWS(x, path)
	readMsg(t, conn)

	closed := make(chan struct{})
	go func() { defer close(closed); st.srv.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, _, err := conn.Read(ctx); err == nil { // also answers the close handshake
		t.Fatal("expected connection to be closed")
	}
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Server.Close hung")
	}
	if c, _, err := st.dialWS(x, path); err == nil {
		_ = c.CloseNow()
		t.Fatal("dial after Close succeeded")
	}
}
