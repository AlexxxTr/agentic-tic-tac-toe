package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/AlexxxTr/agentic-tic-tac-toe/internal/game"
	"github.com/AlexxxTr/agentic-tic-tac-toe/internal/store"
)

// sessionTag is the only form of a session ID that may be logged: the first
// 12 hex chars of SHA-256(id). The session cookie is a bearer credential;
// anyone who reads it can act as that player, so the raw value must never
// reach the logs. The same session always gives the same tag, so events
// stay traceable.
func sessionTag(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:6])
}

// logJoined records that session sid claimed seat role in gameID.
func (s *Server) logJoined(gameID, sid, role string) {
	s.logger.Info("player joined", "game_id", gameID, "session", sessionTag(sid), "role", role)
}

// logFinished records the move by mover that ended g. A draw has no winner
// session.
func (s *Server) logFinished(mover store.Session, g store.Game) {
	attrs := []any{"game_id", g.ID, "session", sessionTag(mover.ID), "role", mover.Role, "result", g.Status}
	switch g.Status {
	case game.XWon.String():
		attrs = append(attrs, "winner", "X", "winner_session", sessionTag(g.XSession))
	case game.OWon.String():
		attrs = append(attrs, "winner", "O", "winner_session", sessionTag(g.OSession))
	default:
		attrs = append(attrs, "winner", "draw")
	}
	s.logger.Info("game finished", attrs...)
}

// logRematch records a rematch request by sess. When it swapped the seats,
// the accepted event is logged with the seats as they are after the swap.
// role is the requester's seat before the request (the seats swap after).
func (s *Server) logRematch(ctx context.Context, gameID string, sess store.Session, res store.RematchResult) {
	switch {
	case res.Swapped:
		g, err := s.store.GetGame(ctx, gameID)
		if err != nil {
			s.logger.Error("rematch accepted: get game", "game_id", gameID, "err", err)
			return
		}
		s.logger.Info("rematch accepted", "game_id", gameID, "session", sessionTag(sess.ID), "role", sess.Role,
			"x_session", sessionTag(g.XSession), "o_session", sessionTag(g.OSession))
	case res.Recorded:
		s.logger.Info("rematch requested", "game_id", gameID, "session", sessionTag(sess.ID), "role", sess.Role)
	}
}
