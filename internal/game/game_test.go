package game

import (
	"errors"
	"fmt"
	"slices"
	"testing"
)

func TestMark(t *testing.T) {
	tests := []struct {
		m     Mark
		str   string
		other Mark
	}{
		{Empty, "", Empty},
		{X, "X", O},
		{O, "O", X},
		{Mark(7), "", Empty},
	}
	for _, tt := range tests {
		if got := tt.m.String(); got != tt.str {
			t.Errorf("Mark(%d).String() = %q, want %q", tt.m, got, tt.str)
		}
		if got := tt.m.Other(); got != tt.other {
			t.Errorf("Mark(%d).Other() = %v, want %v", tt.m, got, tt.other)
		}
	}
}

func TestStatusString(t *testing.T) {
	tests := []struct {
		s    Status
		want string
	}{
		{InProgress, "in_progress"},
		{XWon, "x_won"},
		{OWon, "o_won"},
		{Draw, "draw"},
		{Status(9), "Status(9)"},
	}
	for _, tt := range tests {
		if got := tt.s.String(); got != tt.want {
			t.Errorf("Status(%d).String() = %q, want %q", tt.s, got, tt.want)
		}
	}
}

func TestParseStatus(t *testing.T) {
	for _, s := range []Status{InProgress, XWon, OWon, Draw} {
		got, err := ParseStatus(s.String())
		if err != nil || got != s {
			t.Errorf("ParseStatus(%q) = %v, %v; want %v, nil", s.String(), got, err, s)
		}
	}
	for _, in := range []string{"", "x", "IN_PROGRESS", "won", "Status(9)"} {
		if _, err := ParseStatus(in); err == nil {
			t.Errorf("ParseStatus(%q): want error", in)
		}
	}
}

func TestBoardString(t *testing.T) {
	b := Board{X, O, Empty, Empty, X, Empty, O, Empty, Mark(5)}
	if got, want := b.String(), "XO..X.O.."; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
	if got, want := (Board{}).String(), "........."; got != want {
		t.Errorf("empty String() = %q, want %q", got, want)
	}
}

func TestParseBoard(t *testing.T) {
	valid := []string{".........", "XOXOXOXOX", "X...O...X", "OOOOOOOOO"}
	for _, s := range valid {
		b, err := ParseBoard(s)
		if err != nil {
			t.Errorf("ParseBoard(%q): %v", s, err)
			continue
		}
		if b.String() != s {
			t.Errorf("round-trip %q -> %q", s, b.String())
		}
	}
	invalid := []string{"", "........", "..........", "x........", "........ ", "XO-......", "é......."}
	for _, s := range invalid {
		if b, err := ParseBoard(s); err == nil {
			t.Errorf("ParseBoard(%q) = %v, want error", s, b)
		}
	}
}

func TestNew(t *testing.T) {
	g := New()
	if g.Board != (Board{}) || g.Turn != X || g.Status != InProgress {
		t.Fatalf("New() = %+v", g)
	}
	if g.Winner() != Empty {
		t.Errorf("Winner() = %v, want Empty", g.Winner())
	}
	if _, ok := g.WinningLine(); ok {
		t.Error("WinningLine() ok on new game")
	}
}

// play applies alternating moves starting with X, failing on any error.
func play(t *testing.T, cells ...int) Game {
	t.Helper()
	g := New()
	for _, c := range cells {
		if err := g.Play(g.Turn, c); err != nil {
			t.Fatalf("Play(%v, %d) after %v: %v", g.Turn, c, g.Board, err)
		}
	}
	return g
}

func isLine(cells []int) bool {
	for _, l := range lines {
		if slices.Contains(cells, l[0]) && slices.Contains(cells, l[1]) && slices.Contains(cells, l[2]) {
			return true
		}
	}
	return false
}

// filler returns n cells outside line that do not themselves form a line.
func filler(t *testing.T, line [3]int, n int) []int {
	t.Helper()
	var free []int
	for c := range 9 {
		if !slices.Contains(line[:], c) {
			free = append(free, c)
		}
	}
	for i := range free {
		for j := i + 1; j < len(free); j++ {
			for k := j + 1; k < len(free); k++ {
				pick := []int{free[i], free[j], free[k]}
				if !isLine(pick) {
					return pick[:n]
				}
			}
		}
	}
	t.Fatalf("no filler for %v", line)
	return nil
}

func TestWinLines(t *testing.T) {
	for _, line := range lines {
		t.Run(fmt.Sprint("X", line), func(t *testing.T) {
			o := filler(t, line, 2)
			g := play(t, line[0], o[0], line[1], o[1], line[2])
			checkWin(t, g, X, XWon, line)
		})
		t.Run(fmt.Sprint("O", line), func(t *testing.T) {
			x := filler(t, line, 3)
			g := play(t, x[0], line[0], x[1], line[1], x[2], line[2])
			checkWin(t, g, O, OWon, line)
		})
	}
}

func checkWin(t *testing.T, g Game, w Mark, s Status, line [3]int) {
	t.Helper()
	if g.Status != s || g.Winner() != w {
		t.Fatalf("status=%v winner=%v, want %v %v (board %v)", g.Status, g.Winner(), s, w, g.Board)
	}
	got, ok := g.WinningLine()
	if !ok || got != line {
		t.Errorf("WinningLine() = %v, %v; want %v, true", got, ok, line)
	}
	if err := g.Play(g.Turn, filler(t, line, 3)[2]); !errors.Is(err, ErrGameOver) {
		t.Errorf("Play after win: err = %v, want ErrGameOver", err)
	}
	// Round-trip through storage form.
	b, err := ParseBoard(g.String())
	if err != nil {
		t.Fatal(err)
	}
	r, err := Restore(b, g.Turn)
	if err != nil || r != g {
		t.Errorf("Restore = %+v, %v; want %+v", r, err, g)
	}
}

func TestDraw(t *testing.T) {
	// X O X
	// X O O
	// O X X
	g := play(t, 0, 1, 2, 4, 3, 5, 7, 6, 8)
	if g.Status != Draw || g.Winner() != Empty {
		t.Fatalf("status=%v winner=%v, want draw", g.Status, g.Winner())
	}
	if _, ok := g.WinningLine(); ok {
		t.Error("WinningLine() ok on draw")
	}
	if err := g.Play(g.Turn, 0); !errors.Is(err, ErrGameOver) {
		t.Errorf("Play after draw: err = %v, want ErrGameOver", err)
	}
	r, err := Restore(g.Board, g.Turn)
	if err != nil || r != g {
		t.Errorf("Restore = %+v, %v; want %+v", r, err, g)
	}
}

func TestWinOnLastMove(t *testing.T) {
	// X wins with the 9th move, completing two lines at once.
	// X X X
	// X O O
	// X O O  (last move: 0, completes row 0 and column 0)
	g := play(t, 1, 4, 2, 5, 3, 7, 6, 8, 0)
	if g.Status != XWon {
		t.Fatalf("status = %v, want x_won", g.Status)
	}
	if _, ok := g.WinningLine(); !ok {
		t.Error("WinningLine() not ok")
	}
}

func TestPlayErrors(t *testing.T) {
	tests := []struct {
		name  string
		moves []int
		mark  Mark
		cell  int
		want  error
	}{
		{"O first", nil, O, 0, ErrNotYourTurn},
		{"X twice", []int{0}, X, 1, ErrNotYourTurn},
		{"empty mark", nil, Empty, 0, ErrInvalidMark},
		{"bogus mark", nil, Mark(3), 0, ErrInvalidMark},
		{"negative cell", nil, X, -1, ErrCellOutOfRange},
		{"cell 9", nil, X, 9, ErrCellOutOfRange},
		{"occupied by X", []int{4}, O, 4, ErrCellOccupied},
		{"occupied by O", []int{4, 0}, X, 0, ErrCellOccupied},
		{"game over", []int{0, 3, 1, 4, 2}, O, 5, ErrGameOver},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := play(t, tt.moves...)
			before := g
			if err := g.Play(tt.mark, tt.cell); !errors.Is(err, tt.want) {
				t.Fatalf("Play(%v, %d) = %v, want %v", tt.mark, tt.cell, err, tt.want)
			}
			if g != before {
				t.Errorf("game mutated on error: %+v -> %+v", before, g)
			}
		})
	}
}

func TestPlayAlternates(t *testing.T) {
	g := New()
	for i, c := range []int{4, 0, 8} {
		want := []Mark{X, O, X}[i]
		if g.Turn != want {
			t.Fatalf("move %d: Turn = %v, want %v", i, g.Turn, want)
		}
		if err := g.Play(want, c); err != nil {
			t.Fatal(err)
		}
		if g.Board[c] != want || g.Status != InProgress {
			t.Fatalf("after move %d: %+v", i, g)
		}
	}
	if g.Turn != O {
		t.Errorf("Turn = %v, want O", g.Turn)
	}
}

func TestRestore(t *testing.T) {
	tests := []struct {
		board  string
		turn   Mark
		status Status
		want   error // nil means valid
	}{
		{".........", X, InProgress, nil},
		{"X........", O, InProgress, nil},
		{"XO.......", X, InProgress, nil},
		{"XXXOO....", O, XWon, nil},
		{"OOOXX.X..", X, OWon, nil},
		{"XOXXOOOXX", O, Draw, nil},
		{"XOXOXOXOX", O, XWon, nil}, // X completes two lines on last move
		{"XXXOOXXOO", O, XWon, nil}, // full board, X wins
		{"..O.X.X.O", X, InProgress, nil},

		{".........", O, 0, ErrImpossiblePosition}, // O to move first
		{"X........", X, 0, ErrImpossiblePosition}, // X twice
		{"O........", X, 0, ErrImpossiblePosition}, // O moved first
		{"XX.......", O, 0, ErrImpossiblePosition}, // too many X
		{"XOXOXOXOO", X, 0, ErrImpossiblePosition}, // more O than X
		{"XXXOOO...", X, 0, ErrImpossiblePosition}, // both win
		{"XXXOOO.X.", O, 0, ErrImpossiblePosition}, // both win
		{"XXXOO.O..", X, 0, ErrImpossiblePosition}, // O moved after X won
		{"OOOXX.XX.", O, 0, ErrImpossiblePosition}, // X moved after O won
		{"OOOXX.X..", O, 0, ErrImpossiblePosition}, // wrong turn
		{".........", Empty, 0, ErrInvalidMark},    // bad turn
		{".........", Mark(4), 0, ErrInvalidMark},  // bad turn
	}

	for _, tt := range tests {
		t.Run(tt.board+"/"+tt.turn.String(), func(t *testing.T) {
			b, err := ParseBoard(tt.board)
			if err != nil {
				t.Fatal(err)
			}
			g, err := Restore(b, tt.turn)
			if tt.want != nil {
				if !errors.Is(err, tt.want) {
					t.Fatalf("Restore err = %v, want %v", err, tt.want)
				}
				return
			}
			if err != nil {
				t.Fatalf("Restore: %v", err)
			}
			if g.Board != b || g.Turn != tt.turn || g.Status != tt.status {
				t.Errorf("Restore = %+v, want status %v", g, tt.status)
			}
		})
	}
}

func TestRestoreInvalidCell(t *testing.T) {
	_, err := Restore(Board{Mark(3)}, X)
	if !errors.Is(err, ErrInvalidMark) {
		t.Errorf("err = %v, want ErrInvalidMark", err)
	}
}

func TestRestoreThenPlay(t *testing.T) {
	b, _ := ParseBoard("XO.......")
	g, err := Restore(b, X)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.Play(X, 4); err != nil {
		t.Fatal(err)
	}
	if err := g.Play(O, 2); err != nil {
		t.Fatal(err)
	}
	if err := g.Play(X, 8); err != nil {
		t.Fatal(err)
	}
	if g.Status != XWon {
		t.Errorf("status = %v, want x_won", g.Status)
	}
	if line, ok := g.WinningLine(); !ok || line != [3]int{0, 4, 8} {
		t.Errorf("WinningLine() = %v, %v", line, ok)
	}
}
