package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/AlexxxTr/agentic-tic-tac-toe/internal/game"
	"github.com/AlexxxTr/agentic-tic-tac-toe/internal/ids"
	"github.com/AlexxxTr/agentic-tic-tac-toe/internal/store"
)

const (
	cookieName = "ttt_session"
	sessionTTL = time.Hour
)

var inProgress = game.InProgress.String()

// currentSession returns the request's valid (present, unexpired) session.
func (s *Server) currentSession(r *http.Request, now time.Time) (store.Session, bool, error) {
	c, err := r.Cookie(cookieName)
	if err != nil || c.Value == "" {
		return store.Session{}, false, nil
	}
	sess, err := s.store.GetSession(r.Context(), c.Value, now)
	if errors.Is(err, store.ErrNotFound) {
		// Unknown or expired: the cookie is stale (logged once per request).
		s.log(r.Context()).Info("stale session", "session", sessionTag(c.Value))
		return store.Session{}, false, nil
	}
	if err != nil {
		return store.Session{}, false, err
	}
	return sess, true, nil
}

// touch slides the session expiry and refreshes the cookie.
func (s *Server) touch(w http.ResponseWriter, r *http.Request, id string, now time.Time) error {
	if err := s.store.TouchSession(r.Context(), id, now.Add(sessionTTL)); err != nil {
		return err
	}
	s.setCookie(w, id)
	return nil
}

func (s *Server) setCookie(w http.ResponseWriter, id string) {
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    id,
		Path:     "/",
		MaxAge:   int(sessionTTL / time.Second),
		HttpOnly: true,
		Secure:   s.opts.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	})
}

// ongoing reports whether the game exists and is still in progress.
func (s *Server) ongoing(ctx context.Context, gameID string) (store.Game, bool, error) {
	g, err := s.store.GetGame(ctx, gameID)
	if errors.Is(err, store.ErrNotFound) {
		return store.Game{}, false, nil
	}
	if err != nil {
		return store.Game{}, false, err
	}
	return g, g.Status == inProgress, nil
}

// claim seats a fresh session in the game and sets the cookie. It returns
// the session ID (for the cookie and logs) and the seat taken. Callers log.
func (s *Server) claim(w http.ResponseWriter, r *http.Request, gameID string, now time.Time) (string, string, error) {
	sid := ids.NewSessionID()
	role, err := s.store.ClaimSeat(r.Context(), gameID, sid, now.Add(sessionTTL), now)
	if err != nil {
		return "", "", err
	}
	s.setCookie(w, sid)
	s.logSessionCreated(r.Context(), sid, gameID, role, now.Add(sessionTTL))
	return sid, role, nil
}

func (s *Server) createGame(ctx context.Context, now time.Time) (string, error) {
	g := game.New()
	for range 5 {
		id := ids.NewGameID()
		err := s.store.CreateGame(ctx, id, g.String(), g.Turn.String(), g.Status.String(), now)
		if errors.Is(err, store.ErrGameExists) {
			continue
		}
		return id, err
	}
	return "", fmt.Errorf("create game: %w", store.ErrGameExists)
}

// activeGame returns the ongoing game bound to the request's session. A
// finished or deleted game does not count. A live match slides the session.
func (s *Server) activeGame(w http.ResponseWriter, r *http.Request, now time.Time) (string, bool, error) {
	sess, ok, err := s.currentSession(r, now)
	if err != nil || !ok {
		return "", false, err
	}
	_, live, err := s.ongoing(r.Context(), sess.GameID)
	if err != nil || !live {
		return "", false, err
	}
	if err := s.touch(w, r, sess.ID, now); err != nil {
		return "", false, err
	}
	return sess.GameID, true, nil
}

// handleIndex shows the landing page, or sends a visitor with an ongoing game
// back to it.
func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	now := s.opts.Now()
	id, live, err := s.activeGame(w, r, now)
	if err != nil {
		s.internalError(w, r, "active game", err)
		return
	}
	if live {
		redirect(w, r, "/g/"+id)
		return
	}
	s.render(w, r, http.StatusOK, "landing", landingPage{Title: "Play tic-tac-toe"})
}

// handleNew starts a game with the visitor as X, unless their session already
// has an ongoing game, which they are sent to instead.
func (s *Server) handleNew(w http.ResponseWriter, r *http.Request) {
	now := s.opts.Now()
	id, live, err := s.activeGame(w, r, now)
	if err != nil {
		s.internalError(w, r, "active game", err)
		return
	}
	if live {
		redirect(w, r, "/g/"+id)
		return
	}
	id, err = s.createGame(r.Context(), now)
	if err != nil {
		s.internalError(w, r, "create game", err)
		return
	}
	sid, role, err := s.claim(w, r, id, now)
	if err != nil {
		s.internalError(w, r, "claim seat", err)
		return
	}
	s.log(r.Context()).Info("game created", "game_id", id, "session", sessionTag(sid), "role", role)
	s.logJoined(r.Context(), id, sid, role)
	redirect(w, r, "/g/"+id)
}

// landingPage is the data for the landing page.
type landingPage struct {
	Title string
}

type gamePage struct {
	Title  string
	GameID string
	Role   string
	Board  boardView
}

func (s *Server) handleGame(w http.ResponseWriter, r *http.Request) {
	now := s.opts.Now()
	id := r.PathValue("id")
	if !ids.ValidGameID(id) {
		s.log(r.Context()).Info("game not found", "game_id", id)
		redirect(w, r, "/error/not-found")
		return
	}
	g, err := s.store.GetGame(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		s.log(r.Context()).Info("game not found", "game_id", id)
		redirect(w, r, "/error/not-found")
		return
	}
	if err != nil {
		s.internalError(w, r, "get game", err)
		return
	}

	sess, ok, err := s.currentSession(r, now)
	if err != nil {
		s.internalError(w, r, "get session", err)
		return
	}
	var role string
	switch {
	case ok && sess.GameID == id:
		if err := s.touch(w, r, sess.ID, now); err != nil {
			s.internalError(w, r, "touch session", err)
			return
		}
		role = sess.Role
	default:
		if ok {
			// One session = one game: refuse while the other game is ongoing.
			// A finished (or deleted) other game no longer binds the browser.
			_, live, err := s.ongoing(r.Context(), sess.GameID)
			if err != nil {
				s.internalError(w, r, "get game", err)
				return
			}
			if live {
				s.log(r.Context()).Warn("join rejected", "game_id", id, "session", sessionTag(sess.ID),
					"reason", reasonOtherGame, "other_game_id", sess.GameID)
				redirect(w, r, "/error/other-game")
				return
			}
		}
		var sid string
		sid, role, err = s.claim(w, r, id, now)
		if errors.Is(err, store.ErrGameFull) {
			attrs := []any{"game_id", id, "reason", reasonFull}
			if ok {
				attrs = append(attrs, "session", sessionTag(sess.ID))
			}
			s.log(r.Context()).Warn("join rejected", attrs...)
			redirect(w, r, "/error/full")
			return
		}
		if err != nil {
			s.internalError(w, r, "claim seat", err)
			return
		}
		s.logJoined(r.Context(), id, sid, role)
		// Tell the opponent already on the page that someone joined.
		s.broadcast(r.Context(), id)
		// Reload so the page reflects our own seat claim.
		if g, err = s.store.GetGame(r.Context(), id); err != nil {
			s.internalError(w, r, "get game", err)
			return
		}
	}

	board, err := newBoardView(g, role, shareURL(r, id))
	if err != nil {
		s.internalError(w, r, "board view", err)
		return
	}
	s.render(w, r, http.StatusOK, "game", gamePage{
		Title:  "Game " + id,
		GameID: id,
		Role:   role,
		Board:  board,
	})
}

func shareURL(r *http.Request, id string) string {
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + r.Host + "/g/" + id
}

type errorPage struct {
	Title   string
	Icon    string
	Message string
	// CurrentGame links back to the visitor's game for the other-game error.
	CurrentGame string
}

var errorMessages = map[string]string{
	"full":       "This game already has two players.",
	"not-found":  "That game does not exist or has expired.",
	"other-game": "You are already playing another game. Finish it before joining a new one.",
}

func (s *Server) handleError(w http.ResponseWriter, r *http.Request) {
	msg, ok := errorMessages[r.PathValue("reason")]
	if !ok {
		s.render(w, r, http.StatusNotFound, "error", errorPage{Title: "Not found", Icon: "unknown", Message: "Page not found."})
		return
	}
	ep := errorPage{Title: "Oops", Icon: r.PathValue("reason"), Message: msg}
	if r.PathValue("reason") == "other-game" {
		if sess, ok, err := s.currentSession(r, s.opts.Now()); err == nil && ok {
			ep.CurrentGame = sess.GameID
		}
	}
	s.render(w, r, http.StatusOK, "error", ep)
}
