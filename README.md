# agentic-tic-tac-toe

Two-player tic-tac-toe on a single Go server. No accounts: the first visitor to a
game link is X, the second is O, and a session cookie remembers your seat.

## Development

Requires Go (see `go.mod`).

```sh
make run     # start on :8080 (override with ADDR)
make test    # go test -race ./...
make lint    # go vet + gofmt check
make docker  # build container image
```

Health check: `GET /health` returns `{"status":"ok"}`.

## Storage

Games and sessions are stored in SQLite (`modernc.org/sqlite`, pure Go, no cgo)
by `internal/store`; schema migrations are embedded and applied on startup.

## Configuration

| Env var         | Default       | Meaning                                         |
|-----------------|---------------|-------------------------------------------------|
| `ADDR`          | `:8080`       | listen address                                  |
| `DB_PATH`       | `data/ttt.db` | SQLite file (image: `/data/ttt.db`, a volume)   |
| `COOKIE_SECURE` | unset         | `true` marks the session cookie `Secure` (HTTPS) |

## Routes

- `GET /` — back to your ongoing game, or start a new one as X.
- `GET /g/{id}` — game page. First visitor is X, second O; a third is sent to
  `/error/full`. A browser already playing another ongoing game is sent to
  `/error/other-game`; unknown IDs go to `/error/not-found`.
- `POST /g/{id}/move` (form field `cell` 0-8) — play a move; the server
  validates it. HTMX requests get the updated board fragment (rule errors are
  shown inline); plain form posts are redirected back to the game page.
  Callers without a session for this game get 403.
- `GET /g/{id}/board` — the board fragment for a player of this game.
- `GET /static/…` — vendored assets (htmx 2.0.11), cached long-term.
- `GET /error/{full|not-found|other-game}` — friendly error pages.
- `GET /health` — health check.

The session cookie `ttt_session` (HttpOnly, SameSite=Lax) holds a random
session ID; it expires after 1 hour of inactivity and is refreshed on each visit.
