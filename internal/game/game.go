// Package game implements pure tic-tac-toe rules: board state, turns,
// move validation and win/draw detection. It performs no I/O.
package game

import (
	"errors"
	"fmt"
)

// Sentinel errors returned by Play and Restore.
var (
	// ErrGameOver is returned when a move is attempted on a finished game.
	ErrGameOver = errors.New("game is over")
	// ErrNotYourTurn is returned when a mark plays out of turn.
	ErrNotYourTurn = errors.New("not your turn")
	// ErrCellOccupied is returned when the target cell already holds a mark.
	ErrCellOccupied = errors.New("cell is occupied")
	// ErrCellOutOfRange is returned when the cell index is not in 0..8.
	ErrCellOutOfRange = errors.New("cell out of range")
	// ErrInvalidMark is returned when a mark other than X or O is used to play or as turn.
	ErrInvalidMark = errors.New("invalid mark")
	// ErrImpossiblePosition is returned by Restore for positions unreachable by legal play.
	ErrImpossiblePosition = errors.New("impossible position")
)

// Mark is the content of a cell, or a player.
type Mark uint8

// Possible marks. X always moves first.
const (
	Empty Mark = iota
	X
	O
)

// String returns "X", "O", or "" for Empty (and any unknown value).
func (m Mark) String() string {
	switch m {
	case X:
		return "X"
	case O:
		return "O"
	}
	return ""
}

// Other returns the opponent of m (X <-> O). Empty yields Empty.
func (m Mark) Other() Mark {
	switch m {
	case X:
		return O
	case O:
		return X
	}
	return Empty
}

// Board is a 3x3 grid in row-major order: cells 0..2 are the top row.
type Board [9]Mark

// String encodes the board as 9 characters using 'X', 'O' and '.' for empty.
func (b Board) String() string {
	var s [9]byte
	for i, m := range b {
		switch m {
		case X:
			s[i] = 'X'
		case O:
			s[i] = 'O'
		default:
			s[i] = '.'
		}
	}
	return string(s[:])
}

// ParseBoard decodes a board produced by Board.String.
func ParseBoard(s string) (Board, error) {
	var b Board
	if len(s) != len(b) {
		return Board{}, fmt.Errorf("parse board %q: want %d characters, got %d", s, len(b), len(s))
	}
	for i := range len(s) {
		switch s[i] {
		case 'X':
			b[i] = X
		case 'O':
			b[i] = O
		case '.':
			b[i] = Empty
		default:
			return Board{}, fmt.Errorf("parse board %q: invalid character %q at %d", s, s[i], i)
		}
	}
	return b, nil
}

// Status is the state of a game.
type Status uint8

// Possible statuses.
const (
	InProgress Status = iota
	XWon
	OWon
	Draw
)

var statusNames = [...]string{
	InProgress: "in_progress",
	XWon:       "x_won",
	OWon:       "o_won",
	Draw:       "draw",
}

// String returns "in_progress", "x_won", "o_won" or "draw".
func (s Status) String() string {
	if int(s) < len(statusNames) {
		return statusNames[s]
	}
	return fmt.Sprintf("Status(%d)", uint8(s))
}

// ParseStatus is the inverse of Status.String.
func ParseStatus(s string) (Status, error) {
	for i, name := range statusNames {
		if name == s {
			return Status(i), nil
		}
	}
	return 0, fmt.Errorf("parse status: unknown status %q", s)
}

var lines = [8][3]int{
	{0, 1, 2}, {3, 4, 5}, {6, 7, 8}, // rows
	{0, 3, 6}, {1, 4, 7}, {2, 5, 8}, // columns
	{0, 4, 8}, {2, 4, 6}, // diagonals
}

// winningLine returns the first line fully held by m.
func (b Board) winningLine(m Mark) ([3]int, bool) {
	for _, l := range lines {
		if b[l[0]] == m && b[l[1]] == m && b[l[2]] == m {
			return l, true
		}
	}
	return [3]int{}, false
}

// Game is a tic-tac-toe game. Turn is the mark expected to move next,
// derived from mark counts (X when counts are equal, O otherwise); it is
// kept consistent even after the game ends, where Status is authoritative.
type Game struct {
	Board
	Turn   Mark
	Status Status
}

// New returns an empty game with X to move.
func New() Game {
	return Game{Turn: X, Status: InProgress}
}

// Play places mark m on cell (0..8) and updates turn and status.
// On error the game is left unchanged.
func (g *Game) Play(m Mark, cell int) error {
	switch {
	case g.Status != InProgress:
		return ErrGameOver
	case m != X && m != O:
		return ErrInvalidMark
	case m != g.Turn:
		return ErrNotYourTurn
	case cell < 0 || cell >= len(g.Board):
		return ErrCellOutOfRange
	case g.Board[cell] != Empty:
		return ErrCellOccupied
	}
	g.Board[cell] = m
	g.Turn = m.Other()
	g.Status = g.status()
	return nil
}

// Winner returns the winning mark, or Empty if nobody has won.
func (g Game) Winner() Mark {
	switch g.Status {
	case XWon:
		return X
	case OWon:
		return O
	}
	return Empty
}

// WinningLine returns the cells of the winning line, if any.
func (g Game) WinningLine() (line [3]int, ok bool) {
	w := g.Winner()
	if w == Empty {
		return [3]int{}, false
	}
	return g.winningLine(w)
}

// status computes the status of a board assumed to be valid.
func (b Board) status() Status {
	if _, ok := b.winningLine(X); ok {
		return XWon
	}
	if _, ok := b.winningLine(O); ok {
		return OWon
	}
	for _, m := range b {
		if m == Empty {
			return InProgress
		}
	}
	return Draw
}

// Restore rebuilds a game from a stored board and turn, recomputing the
// status. It rejects positions that cannot arise from legal play with X
// moving first (wrapping ErrImpossiblePosition), and turns other than X or
// O (wrapping ErrInvalidMark).
func Restore(board Board, turn Mark) (Game, error) {
	if turn != X && turn != O {
		return Game{}, fmt.Errorf("restore: turn %d: %w", turn, ErrInvalidMark)
	}
	var nX, nO int
	for i, m := range board {
		switch m {
		case X:
			nX++
		case O:
			nO++
		case Empty:
		default:
			return Game{}, fmt.Errorf("restore: cell %d holds invalid mark %d: %w", i, m, ErrInvalidMark)
		}
	}
	if nX != nO && nX != nO+1 {
		return Game{}, fmt.Errorf("restore: %d X and %d O marks: %w", nX, nO, ErrImpossiblePosition)
	}
	want := X
	if nX > nO {
		want = O
	}
	if turn != want {
		return Game{}, fmt.Errorf("restore: turn %s but %s should move: %w", turn, want, ErrImpossiblePosition)
	}
	_, xWins := board.winningLine(X)
	_, oWins := board.winningLine(O)
	switch {
	case xWins && oWins:
		return Game{}, fmt.Errorf("restore: both players win: %w", ErrImpossiblePosition)
	case xWins && want != O:
		return Game{}, fmt.Errorf("restore: X wins but O has moved after: %w", ErrImpossiblePosition)
	case oWins && want != X:
		return Game{}, fmt.Errorf("restore: O wins but X has moved after: %w", ErrImpossiblePosition)
	}
	return Game{Board: board, Turn: turn, Status: board.status()}, nil
}
