// Package store persists games and sessions in SQLite.
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// Sentinel errors returned by Store methods.
var (
	// ErrNotFound means the requested game or session does not exist.
	ErrNotFound = errors.New("store: not found")
	// ErrGameExists means a game with the same ID already exists.
	ErrGameExists = errors.New("store: game already exists")
	// ErrGameFull means both seats of the game are already taken.
	ErrGameFull = errors.New("store: game is full")
	// ErrVersionConflict means an optimistic-concurrency check failed.
	ErrVersionConflict = errors.New("store: version conflict")
	// ErrRematchUnavailable means the game is still in progress, a seat is
	// empty, or the role is not X/O.
	ErrRematchUnavailable = errors.New("store: rematch unavailable")
)

// statusInProgress is the only Status value the store interprets: a rematch
// may be requested once the game is no longer in progress.
const statusInProgress = "in_progress"

// Game is a persisted game row. Board, Turn and Status are opaque strings
// owned by the caller. XSession/OSession are empty when the seat is free.
type Game struct {
	ID       string
	Board    string
	Turn     string
	Status   string
	XSession string
	OSession string
	Version  int64
	// XRematch/ORematch are set once that seat asked for a rematch.
	XRematch  bool
	ORematch  bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Session ties a browser session to a seat ("X" or "O") in one game.
type Session struct {
	ID        string
	GameID    string
	Role      string
	ExpiresAt time.Time
	CreatedAt time.Time
}

//go:embed migrations/*.sql
var migrationFS embed.FS

// Store persists games and sessions in SQLite.
type Store struct {
	db *sql.DB
}

// Open opens (creating if needed) the database at path and applies migrations.
func Open(ctx context.Context, path string) (*Store, error) {
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("store: create dir: %w", err)
		}
	}
	q := url.Values{}
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(1)")
	db, err := sql.Open("sqlite", "file:"+path+"?"+q.Encode())
	if err != nil {
		return nil, fmt.Errorf("store: open: %w", err)
	}
	// SQLite allows a single writer; one connection serializes all access
	// and avoids SQLITE_BUSY between our own transactions.
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the underlying database handle.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version    INTEGER PRIMARY KEY,
		applied_at INTEGER NOT NULL
	)`); err != nil {
		return fmt.Errorf("store: create schema_migrations: %w", err)
	}
	names, err := fs.Glob(migrationFS, "migrations/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(names)
	for _, name := range names {
		base := filepath.Base(name)
		v, err := strconv.Atoi(strings.SplitN(base, "_", 2)[0])
		if err != nil {
			return fmt.Errorf("store: bad migration name %q", base)
		}
		body, err := migrationFS.ReadFile(name)
		if err != nil {
			return err
		}
		if err := s.applyMigration(ctx, v, string(body)); err != nil {
			return fmt.Errorf("store: migration %s: %w", base, err)
		}
	}
	return nil
}

func (s *Store) applyMigration(ctx context.Context, version int, body string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = ?`, version).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, body); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`,
		version, time.Now().UnixMilli()); err != nil {
		return err
	}
	return tx.Commit()
}

// CreateGame inserts a new game with free seats. It returns ErrGameExists if
// the ID is taken; retrying with a fresh ID is the caller's job.
func (s *Store) CreateGame(ctx context.Context, id, board, turn, status string, now time.Time) error {
	res, err := s.db.ExecContext(ctx, `INSERT INTO games (id, board, turn, status, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (id) DO NOTHING`,
		id, board, turn, status, now.UnixMilli(), now.UnixMilli())
	if err != nil {
		return fmt.Errorf("store: create game: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrGameExists
	}
	return nil
}

// GetGame returns the game with the given ID or ErrNotFound.
func (s *Store) GetGame(ctx context.Context, id string) (Game, error) {
	var g Game
	var xs, osess sql.NullString
	var created, updated int64
	var xr, or int
	err := s.db.QueryRowContext(ctx, `SELECT id, board, turn, status, x_session, o_session, version, x_rematch, o_rematch, created_at, updated_at
		FROM games WHERE id = ?`, id).
		Scan(&g.ID, &g.Board, &g.Turn, &g.Status, &xs, &osess, &g.Version, &xr, &or, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Game{}, ErrNotFound
	}
	if err != nil {
		return Game{}, fmt.Errorf("store: get game: %w", err)
	}
	g.XSession, g.OSession = xs.String, osess.String
	g.XRematch, g.ORematch = xr != 0, or != 0
	g.CreatedAt, g.UpdatedAt = time.UnixMilli(created), time.UnixMilli(updated)
	return g, nil
}

// ClaimSeat atomically assigns the session to seat X if free, else O, else
// returns ErrGameFull. The session row is created in the same transaction.
func (s *Store) ClaimSeat(ctx context.Context, gameID, sessionID string, expiresAt, now time.Time) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("store: claim seat: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var xs, osess sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT x_session, o_session FROM games WHERE id = ?`, gameID).Scan(&xs, &osess)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("store: claim seat: %w", err)
	}
	var role, col string
	switch {
	case !xs.Valid:
		role, col = "X", "x_session"
	case !osess.Valid:
		role, col = "O", "o_session"
	default:
		return "", ErrGameFull
	}
	if _, err := tx.ExecContext(ctx, `UPDATE games SET `+col+` = ?, updated_at = ? WHERE id = ?`,
		sessionID, now.UnixMilli(), gameID); err != nil {
		return "", fmt.Errorf("store: claim seat: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO sessions (id, game_id, role, expires_at, created_at) VALUES (?, ?, ?, ?, ?)`,
		sessionID, gameID, role, expiresAt.UnixMilli(), now.UnixMilli()); err != nil {
		return "", fmt.Errorf("store: claim seat: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("store: claim seat: %w", err)
	}
	return role, nil
}

// GetSession returns the session or ErrNotFound if missing or expired at now.
func (s *Store) GetSession(ctx context.Context, id string, now time.Time) (Session, error) {
	var ss Session
	var expires, created int64
	err := s.db.QueryRowContext(ctx, `SELECT id, game_id, role, expires_at, created_at
		FROM sessions WHERE id = ? AND expires_at > ?`, id, now.UnixMilli()).
		Scan(&ss.ID, &ss.GameID, &ss.Role, &expires, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, fmt.Errorf("store: get session: %w", err)
	}
	ss.ExpiresAt, ss.CreatedAt = time.UnixMilli(expires), time.UnixMilli(created)
	return ss, nil
}

// TouchSession extends the session's expiry. Returns ErrNotFound if missing.
func (s *Store) TouchSession(ctx context.Context, id string, expiresAt time.Time) error {
	res, err := s.db.ExecContext(ctx, `UPDATE sessions SET expires_at = ? WHERE id = ?`, expiresAt.UnixMilli(), id)
	if err != nil {
		return fmt.Errorf("store: touch session: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateGameState writes new state if the stored version equals
// expectedVersion, then increments the version. Returns ErrVersionConflict
// on mismatch and ErrNotFound if the game does not exist.
func (s *Store) UpdateGameState(ctx context.Context, id, board, turn, status string, expectedVersion int64, now time.Time) error {
	res, err := s.db.ExecContext(ctx, `UPDATE games SET board = ?, turn = ?, status = ?, version = version + 1, updated_at = ?
		WHERE id = ? AND version = ?`, board, turn, status, now.UnixMilli(), id, expectedVersion)
	if err != nil {
		return fmt.Errorf("store: update game: %w", err)
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	if _, err := s.GetGame(ctx, id); err != nil {
		return err
	}
	return ErrVersionConflict
}

// RematchResult tells what a RequestRematch call changed.
type RematchResult struct {
	// Recorded is true when this call stored a new request. It is false when
	// the role had already asked (a no-op).
	Recorded bool
	// Swapped is true when both seats had asked: the seats were swapped and
	// the game was reset to the fresh state.
	Swapped bool
}

// RequestRematch records that role wants a rematch. It is only allowed when
// the game is not in progress and both seats are taken (else
// ErrRematchUnavailable). Asking twice is a no-op. When both seats have
// asked, the same transaction swaps the seats (and the sessions' roles),
// resets the game to the given fresh state, clears the flags and bumps the
// version.
func (s *Store) RequestRematch(ctx context.Context, gameID, role, board, turn, status string, now time.Time) (RematchResult, error) {
	var res RematchResult
	if role != "X" && role != "O" {
		return res, ErrRematchUnavailable
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return res, fmt.Errorf("store: rematch: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var st string
	var xs, osess sql.NullString
	var xr, or int
	var version int64
	err = tx.QueryRowContext(ctx, `SELECT status, x_session, o_session, x_rematch, o_rematch, version
		FROM games WHERE id = ?`, gameID).Scan(&st, &xs, &osess, &xr, &or, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return res, ErrNotFound
	}
	if err != nil {
		return res, fmt.Errorf("store: rematch: %w", err)
	}
	if st == statusInProgress || !xs.Valid || !osess.Valid {
		return res, ErrRematchUnavailable
	}
	if role == "X" && xr == 0 {
		xr, res.Recorded = 1, true
	} else if role == "O" && or == 0 {
		or, res.Recorded = 1, true
	}

	var sqlRes sql.Result
	if xr == 1 && or == 1 {
		res.Swapped = true
		sqlRes, err = tx.ExecContext(ctx, `UPDATE games SET x_session = o_session, o_session = x_session,
			board = ?, turn = ?, status = ?, x_rematch = 0, o_rematch = 0, version = version + 1, updated_at = ?
			WHERE id = ? AND version = ?`, board, turn, status, now.UnixMilli(), gameID, version)
	} else {
		sqlRes, err = tx.ExecContext(ctx, `UPDATE games SET x_rematch = ?, o_rematch = ?, updated_at = ?
			WHERE id = ? AND version = ?`, xr, or, now.UnixMilli(), gameID, version)
	}
	if err != nil {
		return res, fmt.Errorf("store: rematch: %w", err)
	}
	if n, _ := sqlRes.RowsAffected(); n == 0 {
		return res, ErrVersionConflict
	}
	if res.Swapped {
		if _, err := tx.ExecContext(ctx, `UPDATE sessions SET role = CASE role WHEN 'X' THEN 'O' ELSE 'X' END
			WHERE game_id = ? AND id IN (?, ?)`, gameID, xs.String, osess.String); err != nil {
			return res, fmt.Errorf("store: rematch: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("store: rematch: %w", err)
	}
	return res, nil
}

// DeleteExpired removes sessions that expired at now, then games not updated
// for idle that no longer have any session (a game with a session that is
// still valid is never deleted: sessions slide on every player request, so a
// game lives until idle after the last update OR the last player activity).
// It returns the deleted game IDs and the number of expired sessions removed.
func (s *Store) DeleteExpired(ctx context.Context, now time.Time, idle time.Duration) (gameIDs []string, sessions int, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("store: delete expired: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, now.UnixMilli())
	if err != nil {
		return nil, 0, fmt.Errorf("store: delete expired sessions: %w", err)
	}
	n, _ := res.RowsAffected()

	rows, err := tx.QueryContext(ctx, `DELETE FROM games WHERE updated_at < ?
		AND NOT EXISTS (SELECT 1 FROM sessions WHERE sessions.game_id = games.id) RETURNING id`,
		now.Add(-idle).UnixMilli())
	if err != nil {
		return nil, 0, fmt.Errorf("store: delete idle games: %w", err)
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, 0, fmt.Errorf("store: delete idle games: %w", err)
		}
		gameIDs = append(gameIDs, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, 0, fmt.Errorf("store: delete idle games: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, 0, fmt.Errorf("store: delete idle games: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, 0, fmt.Errorf("store: delete expired: %w", err)
	}
	return gameIDs, int(n), nil
}
