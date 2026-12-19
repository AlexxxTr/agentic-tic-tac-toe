package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

var t0 = time.UnixMilli(1_700_000_000_000)

func openTest(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func newStore(t *testing.T) *Store {
	t.Helper()
	return openTest(t, filepath.Join(t.TempDir(), "sub", "test.db"))
}

func mustCreate(t *testing.T, s *Store, id string) {
	t.Helper()
	if err := s.CreateGame(context.Background(), id, ".........", "X", "in_progress", t0); err != nil {
		t.Fatalf("CreateGame: %v", err)
	}
}

func TestReopenIdempotentAndPersists(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	mustCreate(t, s, "abc123")
	if _, err := s.ClaimSeat(ctx, "abc123", "sess1", t0.Add(time.Hour), t0); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s = openTest(t, path)
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("schema_migrations rows = %d, want 2", n)
	}
	var mode string
	if err := s.db.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode = %q, %v; want wal", mode, err)
	}
	g, err := s.GetGame(ctx, "abc123")
	if err != nil {
		t.Fatal(err)
	}
	want := Game{ID: "abc123", Board: ".........", Turn: "X", Status: "in_progress", XSession: "sess1",
		Version: 1, CreatedAt: t0, UpdatedAt: t0}
	if !g.CreatedAt.Equal(want.CreatedAt) || !g.UpdatedAt.Equal(want.UpdatedAt) {
		t.Fatalf("times = %v/%v, want %v", g.CreatedAt, g.UpdatedAt, t0)
	}
	g.CreatedAt, g.UpdatedAt = want.CreatedAt, want.UpdatedAt
	if g != want {
		t.Fatalf("GetGame = %+v, want %+v", g, want)
	}
	if _, err := s.GetSession(ctx, "sess1", t0); err != nil {
		t.Fatalf("GetSession after reopen: %v", err)
	}
}

func TestCreateGameExistsAndNotFound(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	mustCreate(t, s, "abc123")
	if err := s.CreateGame(ctx, "abc123", ".........", "X", "in_progress", t0); !errors.Is(err, ErrGameExists) {
		t.Fatalf("duplicate CreateGame err = %v, want ErrGameExists", err)
	}
	if _, err := s.GetGame(ctx, "nope00"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetGame err = %v, want ErrNotFound", err)
	}
	if _, err := s.ClaimSeat(ctx, "nope00", "s", t0, t0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ClaimSeat err = %v, want ErrNotFound", err)
	}
}

func TestClaimSeatOrder(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	mustCreate(t, s, "abc123")
	exp := t0.Add(time.Hour)
	for i, want := range []string{"X", "O"} {
		role, err := s.ClaimSeat(ctx, "abc123", fmt.Sprintf("s%d", i), exp, t0)
		if err != nil || role != want {
			t.Fatalf("claim %d = %q, %v; want %q", i, role, err, want)
		}
	}
	if _, err := s.ClaimSeat(ctx, "abc123", "s2", exp, t0); !errors.Is(err, ErrGameFull) {
		t.Fatalf("third claim err = %v, want ErrGameFull", err)
	}
	if _, err := s.GetSession(ctx, "s2", t0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rejected session exists: %v", err)
	}
	g, _ := s.GetGame(ctx, "abc123")
	if g.XSession != "s0" || g.OSession != "s1" {
		t.Fatalf("seats = %q/%q", g.XSession, g.OSession)
	}
	sess, err := s.GetSession(ctx, "s1", t0)
	if err != nil || sess.Role != "O" || sess.GameID != "abc123" || !sess.ExpiresAt.Equal(exp) {
		t.Fatalf("GetSession = %+v, %v", sess, err)
	}
}

func TestClaimSeatConcurrent(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	mustCreate(t, s, "abc123")
	const n = 20
	var wg sync.WaitGroup
	roles := make([]string, n)
	errs := make([]error, n)
	for i := range n {
		wg.Go(func() {
			roles[i], errs[i] = s.ClaimSeat(ctx, "abc123", fmt.Sprintf("s%d", i), t0.Add(time.Hour), t0)
		})
	}
	wg.Wait()
	count := map[string]int{}
	for i := range n {
		switch {
		case errs[i] == nil:
			count[roles[i]]++
		case errors.Is(errs[i], ErrGameFull):
			count["full"]++
		default:
			t.Fatalf("claim %d: %v", i, errs[i])
		}
	}
	if count["X"] != 1 || count["O"] != 1 || count["full"] != n-2 {
		t.Fatalf("counts = %v", count)
	}
}

func TestSessionExpiryAndTouch(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	mustCreate(t, s, "abc123")
	exp := t0.Add(time.Hour)
	if _, err := s.ClaimSeat(ctx, "abc123", "s0", exp, t0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetSession(ctx, "s0", exp.Add(-time.Millisecond)); err != nil {
		t.Fatalf("before expiry: %v", err)
	}
	if _, err := s.GetSession(ctx, "s0", exp); !errors.Is(err, ErrNotFound) {
		t.Fatalf("at expiry err = %v, want ErrNotFound", err)
	}
	if err := s.TouchSession(ctx, "s0", exp.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetSession(ctx, "s0", exp); err != nil {
		t.Fatalf("after touch: %v", err)
	}
	if err := s.TouchSession(ctx, "missing", exp); !errors.Is(err, ErrNotFound) {
		t.Fatalf("touch missing err = %v, want ErrNotFound", err)
	}
}

func TestUpdateGameState(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	mustCreate(t, s, "abc123")
	t1 := t0.Add(time.Minute)
	if err := s.UpdateGameState(ctx, "abc123", "X........", "O", "in_progress", 1, t1); err != nil {
		t.Fatal(err)
	}
	g, _ := s.GetGame(ctx, "abc123")
	if g.Board != "X........" || g.Turn != "O" || g.Version != 2 || !g.UpdatedAt.Equal(t1) {
		t.Fatalf("after update: %+v", g)
	}
	if err := s.UpdateGameState(ctx, "abc123", "XO.......", "X", "in_progress", 1, t1); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("stale update err = %v, want ErrVersionConflict", err)
	}
	if err := s.UpdateGameState(ctx, "nope00", "", "", "", 1, t1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing game err = %v, want ErrNotFound", err)
	}
}

func TestDeleteGameCascadesSessions(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	mustCreate(t, s, "abc123")
	if _, err := s.ClaimSeat(ctx, "abc123", "s0", t0.Add(time.Hour), t0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM games WHERE id = ?`, "abc123"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sessions`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("sessions after delete = %d, want 0", n)
	}
}
