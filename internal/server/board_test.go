package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/AlexxxTr/agentic-tic-tac-toe/internal/store"
)

func TestBoardViewState(t *testing.T) {
	const share = "http://example.test/g/abc123"
	tests := []struct {
		name  string
		g     store.Game
		role  string
		state string
		mark  string // opponent mark
	}{
		{"X alone at start", store.Game{Board: ".........", Turn: "X", Status: "in_progress", XSession: "x"}, "X", stateWaiting, "O"},
		{"X alone after move", store.Game{Board: "....X....", Turn: "O", Status: "in_progress", XSession: "x"}, "X", stateWaiting, "O"},
		{"O to move", store.Game{Board: "....X....", Turn: "O", Status: "in_progress", XSession: "x", OSession: "o"}, "O", stateYourTurn, "X"},
		{"X waits for O", store.Game{Board: "....X....", Turn: "O", Status: "in_progress", XSession: "x", OSession: "o"}, "X", stateTheirTurn, "O"},
		{"X won as X", store.Game{Board: "XXXOO....", Turn: "O", Status: "x_won", XSession: "x", OSession: "o"}, "X", stateWon, "O"},
		{"X won as O", store.Game{Board: "XXXOO....", Turn: "O", Status: "x_won", XSession: "x", OSession: "o"}, "O", stateLost, "X"},
		{"draw", store.Game{Board: "XOXXOOOXX", Turn: "O", Status: "draw", XSession: "x", OSession: "o"}, "X", stateDraw, "O"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, err := newBoardView(tt.g, tt.role, share)
			if err != nil {
				t.Fatal(err)
			}
			if v.State != tt.state || v.YourMark != tt.role || v.OppMark != tt.mark || v.ShareURL != share {
				t.Fatalf("view = state %q your %q opp %q share %q; want %q/%q/%q", v.State, v.YourMark, v.OppMark, v.ShareURL, tt.state, tt.role, tt.mark)
			}
			if v.Finished != (tt.g.Status != "in_progress") {
				t.Fatalf("Finished = %v for status %s", v.Finished, tt.g.Status)
			}
		})
	}
}

func TestBoardFragmentLifecycle(t *testing.T) {
	e := newEnv(t)
	x, o := e.client(), e.client()
	path := e.newGame(x)
	id := strings.TrimPrefix(path, "/g/")

	// Waiting for the opponent: the invite panel is there, once per id.
	page := e.wantRole(x, path, "X").body
	for _, want := range []string{`id="share-link"`, `id="copy-link"`, `id="copy-status"`, `id="game-id"`, `id="connection"`, e.ts.URL + path} {
		if n := strings.Count(page, want); n != 1 && want != e.ts.URL+path {
			t.Errorf("%q appears %d times, want 1", want, n)
		}
	}
	if !strings.Contains(page, `<button id="copy-link" type="button"`) {
		t.Error("copy button must keep id first so canMove ignores it")
	}
	if strings.Count(page, ">"+id+"<") != 1 {
		t.Error("game code must appear once (header chip), not again in the invite panel")
	}
	b := e.board(x, path)
	wantState(t, b, "Waiting for opponent to join", "waiting")
	if canMove(b) {
		t.Fatal("X can move before O joined")
	}
	if !strings.Contains(b, `class="share-panel"`) || !strings.Contains(b, `data-mark="X"`) {
		t.Fatalf("waiting fragment lacks share panel:\n%s", b)
	}

	// O joins: the panel is gone for both, X is told the opponent joined.
	e.wantRole(o, path, "O")
	xb, ob := e.board(x, path), e.board(o, path)
	for _, b := range []string{xb, ob} {
		if strings.Contains(b, "share-panel") || strings.Contains(b, `id="copy-link"`) {
			t.Fatalf("share panel still shown once the opponent joined:\n%s", b)
		}
	}
	wantState(t, xb, "Your turn", "your-turn")
	wantState(t, ob, "Opponent&#39;s turn", "their-turn")
	if !strings.Contains(ob, `class="game" data-state="their-turn" data-mark="O"`) || !strings.Contains(ob, `player-opp turn`) {
		t.Fatalf("O view lacks game wrapper or opponent turn highlight:\n%s", ob)
	}

	// Play to an X win: result area with rematch + new game, confetti for X only.
	players := []*http.Client{x, o}
	for i, cell := range []string{"0", "3", "1", "4"} {
		e.move(players[i%2], path, cell)
	}
	if b := e.board(x, path); strings.Contains(b, `class="result"`) || strings.Contains(b, "confetti") {
		t.Fatalf("result area shown while the game is running:\n%s", b)
	}
	xb = e.move(x, path, "2")
	ob = e.board(o, path)
	wantState(t, xb, "You won!", "won")
	wantState(t, ob, "You lost", "lost")
	for _, b := range []string{xb, ob} {
		if !strings.Contains(b, `<button id="rematch" class="btn btn-lg btn-rematch" type="submit">Rematch</button>`) ||
			!strings.Contains(b, `<button id="new-game-after" class="btn btn-secondary" type="submit">New game</button>`) {
			t.Fatalf("result area lacks rematch / new game:\n%s", b)
		}
		if canMove(b) {
			t.Fatal("a submit button other than a cell matches canMove")
		}
	}
	if !strings.Contains(xb, `class="confetti"`) || strings.Contains(ob, "confetti") {
		t.Fatal("confetti belongs to the winner only")
	}
	if strings.Contains(xb, "share-panel") {
		t.Fatal("share panel after the game started")
	}
}

func TestDrawFragmentState(t *testing.T) {
	e := newEnv(t)
	x, o := e.client(), e.client()
	path := e.newGame(x)
	e.wantRole(o, path, "O")
	players := []*http.Client{x, o}
	var b string
	for i, cell := range []string{"0", "1", "2", "4", "3", "5", "7", "6", "8"} {
		b = e.move(players[i%2], path, cell)
	}
	wantState(t, b, "Draw", "draw")
	if strings.Contains(b, "confetti") || !strings.Contains(b, `id="rematch"`) {
		t.Fatalf("draw fragment wrong:\n%s", b)
	}
}
