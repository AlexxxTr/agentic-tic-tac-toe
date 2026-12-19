// Package ids generates game and session identifiers.
package ids

import (
	"crypto/rand"
	"encoding/base64"
)

const (
	gameIDAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	gameIDLen      = 6
)

// NewGameID returns a short, shareable game ID: 6 chars from [a-z0-9].
func NewGameID() string {
	// Rejection sampling keeps the distribution uniform:
	// 252 is the largest multiple of 36 that fits in a byte.
	const limit = 256 - 256%len(gameIDAlphabet)
	out := make([]byte, 0, gameIDLen)
	buf := make([]byte, 16)
	for len(out) < gameIDLen {
		rand.Read(buf) // never returns an error (crypto/rand, Go 1.24+)
		for _, b := range buf {
			if int(b) >= limit {
				continue
			}
			out = append(out, gameIDAlphabet[int(b)%len(gameIDAlphabet)])
			if len(out) == gameIDLen {
				break
			}
		}
	}
	return string(out)
}

// ValidGameID reports whether s has the shape of a game ID.
func ValidGameID(s string) bool {
	if len(s) != gameIDLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

// NewSessionID returns 32 random bytes encoded as unpadded base64url.
func NewSessionID() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
