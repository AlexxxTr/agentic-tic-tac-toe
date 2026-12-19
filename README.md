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
