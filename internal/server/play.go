package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/AlexxxTr/agentic-tic-tac-toe/internal/game"
	"github.com/AlexxxTr/agentic-tic-tac-toe/internal/store"
)

// boardView is what the "board" template renders for one player.
type boardView struct {
	GameID         string
	Role           string
	OpponentJoined bool
	CanMove        bool
	CanRematch     bool // finished with both seats taken and we have not asked yet
	WaitRematch    bool // we asked, the opponent has not
	OppRematch     bool // the opponent asked, we have not
	Status         string
	Finished       bool   // the game is over (won, lost or drawn)
	State          string // waiting | your-turn | their-turn | won | lost | draw
	YourMark       string // same as Role
	OppMark        string
	YouSub, OppSub string // short live subtitles of the player cards
	ShareURL       string // invite link, shown while the opponent has not joined
	ShareHost      string // ShareURL up to the path (scheme://host)
	SharePath      string // "/g/{id}"; kept visible when the link is truncated
	Error          string
	OOB            bool // render as an out-of-band swap (websocket push)
	Cells          [9]cellView
}

type cellView struct {
	Index, Row, Col int
	Mark            string
	Win             bool
}

// Board states, as rendered in data-state attributes.
const (
	stateWaiting   = "waiting" // no opponent yet: nobody can move
	stateYourTurn  = "your-turn"
	stateTheirTurn = "their-turn"
	stateWon       = "won"
	stateLost      = "lost"
	stateDraw      = "draw"
)

// newBoardView builds the board as seen by role ("X" or "O"); shareURL is the
// invite link of the game.
func newBoardView(g store.Game, role, shareURL string) (boardView, error) {
	board, err := game.ParseBoard(g.Board)
	if err != nil {
		return boardView{}, err
	}
	status, err := game.ParseStatus(g.Status)
	if err != nil {
		return boardView{}, err
	}
	opponent, mine, theirs := g.OSession, g.XRematch, g.ORematch
	if role == "O" {
		opponent, mine, theirs = g.XSession, g.ORematch, g.XRematch
	}
	v := boardView{
		GameID:         g.ID,
		Role:           role,
		YourMark:       role,
		OppMark:        markOf(role).Other().String(),
		ShareURL:       shareURL,
		ShareHost:      shareURL,
		OpponentJoined: opponent != "",
		CanMove:        status == game.InProgress && g.Turn == role && opponent != "",
	}
	if i := strings.Index(shareURL, "/g/"); i >= 0 {
		v.ShareHost, v.SharePath = shareURL[:i], shareURL[i:]
	}
	v.Finished = status != game.InProgress
	if v.Finished && v.OpponentJoined {
		v.CanRematch, v.WaitRematch, v.OppRematch = !mine, mine, theirs && !mine
	}
	gm := game.Game{Board: board, Status: status}
	var win [9]bool
	if line, ok := gm.WinningLine(); ok {
		for _, c := range line {
			win[c] = true
		}
	}
	for i, m := range board {
		v.Cells[i] = cellView{Index: i, Row: i/3 + 1, Col: i%3 + 1, Mark: m.String(), Win: win[i]}
	}
	switch w := gm.Winner(); {
	case status == game.Draw:
		v.Status, v.State = "Draw", stateDraw
	case w != game.Empty && w == markOf(role):
		v.Status, v.State = "You won!", stateWon
	case w != game.Empty:
		v.Status, v.State = "You lost", stateLost
	case v.CanMove:
		v.Status, v.State = "Your turn", stateYourTurn
	case !v.OpponentJoined:
		v.Status, v.State = "Waiting for opponent to join", stateWaiting
	default:
		v.Status, v.State = "Opponent's turn", stateTheirTurn
	}
	v.YouSub, v.OppSub = v.subtitles()
	return v, nil
}

// subtitles returns the short live texts of your and the opponent's card.
func (v boardView) subtitles() (you, opp string) {
	switch {
	case v.State == stateWon:
		return "Winner", "Lost"
	case v.State == stateLost:
		return "Lost", "Winner"
	case v.State == stateDraw:
		return "Draw", "Draw"
	case !v.OpponentJoined:
		return "Waiting", "Not joined yet"
	case v.State == stateYourTurn:
		return "Playing " + v.YourMark, "Waiting for you"
	}
	return "Waiting", "Thinking…"
}

func markOf(role string) game.Mark {
	switch role {
	case "X":
		return game.X
	case "O":
		return game.O
	}
	return game.Empty
}

// errOpponentAbsent is returned for a move made before the O seat is taken.
// The rule lives here, not in the engine: only the server knows about seats.
var errOpponentAbsent = errors.New("opponent has not joined")

// applyMove validates role's move on cell against the stored game and
// persists it, retrying once if a concurrent update won the race. It returns
// the latest known game state, also on error (game rule errors are game.Err*).
func (s *Server) applyMove(ctx context.Context, gameID, role string, cell int, now time.Time) (store.Game, error) {
	for attempt := 0; ; attempt++ {
		g, err := s.store.GetGame(ctx, gameID)
		if err != nil {
			return store.Game{}, err
		}
		if g.OSession == "" {
			return g, errOpponentAbsent
		}
		board, err := game.ParseBoard(g.Board)
		if err != nil {
			return g, err
		}
		gm, err := game.Restore(board, markOf(g.Turn))
		if err != nil {
			return g, err
		}
		if err := gm.Play(markOf(role), cell); err != nil {
			return g, err
		}
		err = s.store.UpdateGameState(ctx, gameID, gm.String(), gm.Turn.String(), gm.Status.String(), g.Version, now)
		if errors.Is(err, store.ErrVersionConflict) && attempt == 0 {
			continue
		}
		if err != nil {
			return g, err
		}
		g.Board, g.Turn, g.Status = gm.String(), gm.Turn.String(), gm.Status.String()
		g.Version++
		g.UpdatedAt = now
		return g, nil
	}
}

// moveErrors maps rule errors to the player-facing message and the stable
// reason logged for a rejected move.
var moveErrors = []struct {
	err    error
	msg    string
	reason string
}{
	{errOpponentAbsent, "Wait for your opponent to join", reasonOpponentAbsent},
	{game.ErrNotYourTurn, "Not your turn", reasonNotYourTurn},
	{game.ErrCellOccupied, "That cell is already taken", reasonCellOccupied},
	{game.ErrCellOutOfRange, "Invalid cell", reasonCellOutOfRange},
	{game.ErrGameOver, "The game is over", reasonGameOver},
	{store.ErrVersionConflict, "The game changed, please try again", reasonVersionConflict},
}

// moveErrorMessage returns a player-facing message, or "" for unexpected errors.
func moveErrorMessage(err error) string {
	for _, e := range moveErrors {
		if errors.Is(err, e.err) {
			return e.msg
		}
	}
	return ""
}

func isHX(r *http.Request) bool { return r.Header.Get("HX-Request") == "true" }

// gameSession returns the caller's session if it belongs to game id, sliding
// its expiry. Otherwise it writes a 403 (HTMX is told to go to /) and returns false.
func (s *Server) gameSession(w http.ResponseWriter, r *http.Request, id string, now time.Time) (store.Session, bool) {
	sess, ok, err := s.currentSession(r, now)
	if err != nil {
		s.internalError(w, r, "get session", err)
		return store.Session{}, false
	}
	if !ok || sess.GameID != id {
		attrs := []any{"game_id", id, "path", r.URL.Path, "reason", reasonNotInGame}
		if ok {
			attrs = append(attrs, "session", sessionTag(sess.ID))
		}
		s.log(r.Context()).Warn("access denied", attrs...)
		if isHX(r) {
			w.Header().Set("HX-Redirect", "/")
		}
		http.Error(w, "forbidden: not a player in this game", http.StatusForbidden)
		return store.Session{}, false
	}
	if err := s.touch(w, r, sess.ID, now); err != nil {
		s.internalError(w, r, "touch session", err)
		return store.Session{}, false
	}
	return sess, true
}

func (s *Server) handleMove(w http.ResponseWriter, r *http.Request) {
	now := s.opts.Now()
	id := r.PathValue("id")
	sess, ok := s.gameSession(w, r, id, now)
	if !ok {
		return
	}
	cell, err := strconv.Atoi(r.FormValue("cell"))
	badCell := err != nil
	if badCell {
		cell = -1 // reported as an invalid cell
	}
	g, err := s.applyMove(r.Context(), id, sess.Role, cell, now)
	var msg string
	if err != nil {
		if msg = moveErrorMessage(err); msg == "" {
			s.internalError(w, r, "apply move", err)
			return
		}
		reason := moveReason(err)
		if badCell && errors.Is(err, game.ErrCellOutOfRange) {
			reason = reasonInvalidCell // the form value was not a number
		}
		s.logMoveRejected(r.Context(), id, sess, cell, reason)
	}
	if err == nil {
		s.log(r.Context()).Debug("move", "game_id", id, "session", sessionTag(sess.ID), "role", sess.Role,
			"cell", cell, "board", g.Board, "status", g.Status)
		if g.Status != inProgress {
			s.logFinished(r.Context(), sess, g)
		}
		s.broadcast(r.Context(), id)
	}
	if !isHX(r) {
		redirect(w, r, "/g/"+id)
		return
	}
	s.writeBoard(w, r, g, sess.Role, msg)
}

func (s *Server) handleBoard(w http.ResponseWriter, r *http.Request) {
	now := s.opts.Now()
	id := r.PathValue("id")
	sess, ok := s.gameSession(w, r, id, now)
	if !ok {
		return
	}
	g, err := s.store.GetGame(r.Context(), id)
	if err != nil {
		s.internalError(w, r, "get game", err)
		return
	}
	s.writeBoard(w, r, g, sess.Role, "")
}

func (s *Server) writeBoard(w http.ResponseWriter, r *http.Request, g store.Game, role, msg string) {
	v, err := newBoardView(g, role, shareURL(r, g.ID))
	if err != nil {
		s.internalError(w, r, "board view", fmt.Errorf("game %s: %w", g.ID, err))
		return
	}
	v.Error = msg
	s.renderBoard(w, r, v)
}

func (s *Server) handleRematch(w http.ResponseWriter, r *http.Request) {
	now := s.opts.Now()
	id := r.PathValue("id")
	sess, ok := s.gameSession(w, r, id, now)
	if !ok {
		return
	}
	fresh := game.New()
	res, err := s.store.RequestRematch(r.Context(), id, sess.Role,
		fresh.String(), fresh.Turn.String(), fresh.Status.String(), now)
	var msg string
	switch {
	case errors.Is(err, store.ErrRematchUnavailable):
		msg = "Rematch is not available"
		s.logRematchRejected(r.Context(), id, sess, rematchReason(err))
	case errors.Is(err, store.ErrVersionConflict):
		msg = "The game changed, please try again"
		s.logRematchRejected(r.Context(), id, sess, rematchReason(err))
	case err != nil:
		s.internalError(w, r, "rematch", err)
		return
	default:
		s.logRematch(r.Context(), id, sess, res)
		s.broadcast(r.Context(), id)
	}
	if !isHX(r) {
		redirect(w, r, "/g/"+id)
		return
	}
	g, err := s.store.GetGame(r.Context(), id)
	if err != nil {
		s.internalError(w, r, "get game", err)
		return
	}
	// Our seat may just have changed: resolve it from the game, not the session.
	s.writeBoard(w, r, g, cmp.Or(roleOf(g, sess.ID), sess.Role), msg)
}
