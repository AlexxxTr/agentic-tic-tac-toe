package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"time"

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

// loggerKey is the context key of the request-scoped logger.
type loggerKey struct{}

// log returns the request-scoped logger (it carries request_id) when ctx
// belongs to an HTTP request, else the server logger.
func (s *Server) log(ctx context.Context) *slog.Logger {
	if l, ok := ctx.Value(loggerKey{}).(*slog.Logger); ok {
		return l
	}
	return s.logger
}

// Stable reason strings for rejected actions (log key "reason").
const (
	reasonFull            = "full"
	reasonOtherGame       = "other_game"
	reasonNotYourTurn     = "not_your_turn"
	reasonCellOccupied    = "cell_occupied"
	reasonCellOutOfRange  = "cell_out_of_range"
	reasonInvalidCell     = "invalid_cell"
	reasonGameOver        = "game_over"
	reasonOpponentAbsent  = "opponent_absent"
	reasonVersionConflict = "version_conflict"
	reasonUnavailable     = "unavailable"
	reasonNotInGame       = "not_in_game"
)

// logSessionCreated records that claim created session sid in gameID.
func (s *Server) logSessionCreated(ctx context.Context, sid, gameID, role string, expires time.Time) {
	s.log(ctx).Info("session created", "session", sessionTag(sid), "game_id", gameID, "role", role,
		"expires_at", expires.UTC().Format(time.RFC3339))
}

// logJoined records that session sid claimed seat role in gameID.
func (s *Server) logJoined(ctx context.Context, gameID, sid, role string) {
	s.log(ctx).Info("player joined", "game_id", gameID, "session", sessionTag(sid), "role", role)
}

// logFinished records the move by mover that ended g. A draw has no winner
// session.
func (s *Server) logFinished(ctx context.Context, mover store.Session, g store.Game) {
	attrs := []any{"game_id", g.ID, "session", sessionTag(mover.ID), "role", mover.Role, "result", g.Status}
	switch g.Status {
	case game.XWon.String():
		attrs = append(attrs, "winner", "X", "winner_session", sessionTag(g.XSession))
	case game.OWon.String():
		attrs = append(attrs, "winner", "O", "winner_session", sessionTag(g.OSession))
	default:
		attrs = append(attrs, "winner", "draw")
	}
	s.log(ctx).Info("game finished", attrs...)
}

// logRematch records a rematch request by sess. When it swapped the seats,
// the accepted event is logged with the seats as they are after the swap.
// role is the requester's seat before the request (the seats swap after).
func (s *Server) logRematch(ctx context.Context, gameID string, sess store.Session, res store.RematchResult) {
	switch {
	case res.Swapped:
		g, err := s.store.GetGame(ctx, gameID)
		if err != nil {
			s.log(ctx).Error("rematch accepted: get game", "game_id", gameID, "err", err)
			return
		}
		s.log(ctx).Info("rematch accepted", "game_id", gameID, "session", sessionTag(sess.ID), "role", sess.Role,
			"x_session", sessionTag(g.XSession), "o_session", sessionTag(g.OSession))
	case res.Recorded:
		s.log(ctx).Info("rematch requested", "game_id", gameID, "session", sessionTag(sess.ID), "role", sess.Role)
	}
}

// logRematchRejected records a rematch request that was refused.
func (s *Server) logRematchRejected(ctx context.Context, gameID string, sess store.Session, reason string) {
	s.log(ctx).Warn("rematch rejected", "game_id", gameID, "session", sessionTag(sess.ID), "role", sess.Role, "reason", reason)
}

// logMoveRejected records a move that was refused. A negative cell (the form
// value was not a number) is left out of the log.
func (s *Server) logMoveRejected(ctx context.Context, gameID string, sess store.Session, cell int, reason string) {
	attrs := []any{"game_id", gameID, "session", sessionTag(sess.ID), "role", sess.Role, "reason", reason}
	if cell >= 0 {
		attrs = append(attrs, "cell", cell)
	}
	s.log(ctx).Warn("move rejected", attrs...)
}

// moveReason maps a move error to its stable reason string ("" if unknown).
func moveReason(err error) string {
	for _, e := range moveErrors {
		if errors.Is(err, e.err) {
			return e.reason
		}
	}
	return ""
}

// rematchReason maps a RequestRematch error to its stable reason string.
func rematchReason(err error) string {
	if errors.Is(err, store.ErrRematchUnavailable) {
		return reasonUnavailable
	}
	return reasonVersionConflict
}
