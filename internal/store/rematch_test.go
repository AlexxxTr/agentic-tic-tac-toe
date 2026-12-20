package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// seatedGame creates a game with both seats taken (sessions sX, sO), in the given status.
func seatedGame(t *testing.T, s *Store, id, status string) {
	t.Helper()
	ctx := context.Background()
	mustCreate(t, s, id)
	for _, sid := range []string{"sX-" + id, "sO-" + id} {
		if _, err := s.ClaimSeat(ctx, id, sid, t0.Add(time.Hour), t0); err != nil {
			t.Fatal(err)
		}
	}
	g, _ := s.GetGame(ctx, id)
	if err := s.UpdateGameState(ctx, id, "XXXOO....", "O", status, g.Version, t0); err != nil {
		t.Fatal(err)
	}
}

func rematch(s *Store, id, role string, now time.Time) (bool, error) {
	res, err := s.RequestRematch(context.Background(), id, role, ".........", "X", "in_progress", now)
	return res.Swapped, err
}

func TestRematchGuards(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)

	if _, err := rematch(s, "nope00", "X", t0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing game: %v", err)
	}
	// In progress.
	seatedGame(t, s, "prog01", "in_progress")
	if _, err := rematch(s, "prog01", "X", t0); !errors.Is(err, ErrRematchUnavailable) {
		t.Fatalf("in progress: %v", err)
	}
	// Finished but only one seat taken.
	mustCreate(t, s, "solo01")
	if _, err := s.ClaimSeat(ctx, "solo01", "s1", t0.Add(time.Hour), t0); err != nil {
		t.Fatal(err)
	}
	g, _ := s.GetGame(ctx, "solo01")
	if err := s.UpdateGameState(ctx, "solo01", "XXXOO....", "O", "x_won", g.Version, t0); err != nil {
		t.Fatal(err)
	}
	if _, err := rematch(s, "solo01", "X", t0); !errors.Is(err, ErrRematchUnavailable) {
		t.Fatalf("one seat: %v", err)
	}
	// Bad role.
	seatedGame(t, s, "done01", "x_won")
	if _, err := rematch(s, "done01", "Z", t0); !errors.Is(err, ErrRematchUnavailable) {
		t.Fatalf("bad role: %v", err)
	}
	if g, _ := s.GetGame(ctx, "done01"); g.XRematch || g.ORematch {
		t.Fatal("rejected requests must not set flags")
	}
}

func TestRematchFlagsThenSwap(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	seatedGame(t, s, "done01", "x_won")
	before, _ := s.GetGame(ctx, "done01")

	later := t0.Add(5 * time.Minute)
	for i := 0; i < 2; i++ { // asking twice is idempotent
		swapped, err := rematch(s, "done01", "X", later)
		if err != nil || swapped {
			t.Fatalf("first request: swapped=%v err=%v", swapped, err)
		}
	}
	g, _ := s.GetGame(ctx, "done01")
	if !g.XRematch || g.ORematch || g.Board != "XXXOO...." || g.Version != before.Version || !g.UpdatedAt.Equal(later) {
		t.Fatalf("after X request: %+v", g)
	}

	swapped, err := rematch(s, "done01", "O", later.Add(time.Minute))
	if err != nil || !swapped {
		t.Fatalf("second request: swapped=%v err=%v", swapped, err)
	}
	g, _ = s.GetGame(ctx, "done01")
	if g.XSession != "sO-done01" || g.OSession != "sX-done01" {
		t.Fatalf("seats not swapped: %+v", g)
	}
	if g.Board != "........." || g.Turn != "X" || g.Status != "in_progress" || g.XRematch || g.ORematch || g.Version != before.Version+1 {
		t.Fatalf("game not reset: %+v", g)
	}
	for sid, want := range map[string]string{"sX-done01": "O", "sO-done01": "X"} {
		ss, err := s.GetSession(ctx, sid, t0)
		if err != nil || ss.Role != want {
			t.Fatalf("session %s: %+v %v, want role %s", sid, ss, err, want)
		}
	}
	// The new game is in progress: no further rematch.
	if _, err := rematch(s, "done01", "X", later); !errors.Is(err, ErrRematchUnavailable) {
		t.Fatalf("after swap: %v", err)
	}
}

func TestDeleteExpired(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	idle := time.Hour

	seatedGame(t, s, "old001", "x_won") // sessions valid until t0+1h
	seatedGame(t, s, "fresh1", "x_won") // updated recently
	seatedGame(t, s, "alive1", "in_progress")

	g, _ := s.GetGame(ctx, "fresh1")
	if err := s.UpdateGameState(ctx, "fresh1", g.Board, g.Turn, g.Status, g.Version, t0.Add(100*time.Minute)); err != nil {
		t.Fatal(err)
	}
	// alive1 is old, but one player's session slides on.
	if err := s.TouchSession(ctx, "sX-alive1", t0.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}

	// Nothing is idle yet.
	if ids, n, err := s.DeleteExpired(ctx, t0.Add(30*time.Minute), idle); err != nil || len(ids) != 0 || n != 0 {
		t.Fatalf("early: %v %d %v", ids, n, err)
	}

	now := t0.Add(2 * time.Hour)
	ids, n, err := s.DeleteExpired(ctx, now, idle)
	if err != nil {
		t.Fatal(err)
	}
	// old001: 2 expired sessions, deleted. fresh1: sessions expired but game updated 20m ago.
	// alive1: sO expired, sX valid -> game kept.
	if len(ids) != 1 || ids[0] != "old001" || n != 5 {
		t.Fatalf("deleted games=%v sessions=%d, want [old001] 5", ids, n)
	}
	if _, err := s.GetGame(ctx, "old001"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old001 still there: %v", err)
	}
	for _, sid := range []string{"sX-old001", "sO-old001", "sO-fresh1"} {
		if _, err := s.GetSession(ctx, sid, t0); !errors.Is(err, ErrNotFound) {
			t.Fatalf("session %s survived: %v", sid, err)
		}
	}
	for _, id := range []string{"fresh1", "alive1"} {
		if _, err := s.GetGame(ctx, id); err != nil {
			t.Fatalf("%s deleted: %v", id, err)
		}
	}
	if _, err := s.GetSession(ctx, "sX-alive1", now); err != nil {
		t.Fatalf("valid session deleted: %v", err)
	}

	// Later still, everything goes (sessions cascade with the games).
	ids, _, err = s.DeleteExpired(ctx, t0.Add(10*time.Hour), idle)
	if err != nil || len(ids) != 2 {
		t.Fatalf("final: %v %v", ids, err)
	}
	var left int
	if err := s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM games) + (SELECT COUNT(*) FROM sessions)`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("rows left = %d, %v", left, err)
	}
}
