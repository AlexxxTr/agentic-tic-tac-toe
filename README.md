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
The server will read the database path from `DB_PATH` (default `data/ttt.db`)
once the store is wired in.
