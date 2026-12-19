package ids

import (
	"encoding/base64"
	"testing"
)

func TestNewGameID(t *testing.T) {
	seen := make(map[string]bool)
	for i := 0; i < 1000; i++ {
		id := NewGameID()
		if !ValidGameID(id) {
			t.Fatalf("NewGameID() = %q, not valid", id)
		}
		seen[id] = true
	}
	if len(seen) < 990 {
		t.Fatalf("too many collisions: %d unique of 1000", len(seen))
	}
}

func TestValidGameID(t *testing.T) {
	tests := map[string]bool{
		"k3f9xq":  true,
		"000000":  true,
		"zzzzzz":  true,
		"":        false,
		"k3f9x":   false,
		"k3f9xqq": false,
		"K3F9XQ":  false,
		"k3f-xq":  false,
		"k3f9x\n": false,
		"ké9xq":   false,
	}
	for in, want := range tests {
		if got := ValidGameID(in); got != want {
			t.Errorf("ValidGameID(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestNewSessionID(t *testing.T) {
	a, b := NewSessionID(), NewSessionID()
	if a == b {
		t.Fatal("two session IDs are equal")
	}
	raw, err := base64.RawURLEncoding.DecodeString(a)
	if err != nil {
		t.Fatalf("decode %q: %v", a, err)
	}
	if len(raw) != 32 {
		t.Fatalf("decoded length = %d, want 32", len(raw))
	}
	if len(a) != 43 {
		t.Fatalf("len = %d, want 43", len(a))
	}
}
