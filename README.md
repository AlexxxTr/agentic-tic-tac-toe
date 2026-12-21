# agentic-tic-tac-toe

Two-player tic-tac-toe on a single Go server. No accounts: the first visitor to a
game link is X, the second is O, and a session cookie remembers your seat. Moves
are validated by the server and both boards update live over a WebSocket (HTMX).
X cannot move until O has joined; after a game, both players can agree to a
rematch and swap seats.

## Quickstart

Requires Go (see `go.mod`) and [Task](https://taskfile.dev) v3
(`go install github.com/go-task/task/v3/cmd/task@latest`). CI runs the same tasks.

```sh
task         # list all tasks
task run     # start on http://localhost:8080 (override with ADDR)
task test    # go test -race ./...
task lint    # go vet + gofmt check
task fmt     # gofmt -w .
task docker  # build container image
task e2e     # Playwright browser tests (needs Node 22)
```

Health check: `GET /health` returns `{"status":"ok"}`.

## Deployment

> **The app MUST ALWAYS run behind the Traefik setup in `compose.yaml`.** The
> server itself does no TLS, no rate limiting and no request-body limiting. Never
> publish the app container's port (`8080`) directly.

```sh
cp .env.example .env     # set DOMAIN (DNS -> this host) and ACME_EMAIL
docker compose up -d     # builds the app, starts Traefik on :80/:443
```

Details (what Traefik vs the app enforce, local trial, volumes): [docs/operations.md](docs/operations.md).

## Configuration

Environment variables: `ADDR` (`:8080`), `DB_PATH` (`data/ttt.db`),
`COOKIE_SECURE` (`true` for HTTPS), `LOG_LEVEL` (`info`), `LOG_FORMAT` (`text`).
Full reference and the logging event list: [docs/operations.md](docs/operations.md).

## Documentation

- [docs/architecture.md](docs/architecture.md): components, request flow, routes, store, sessions, websocket hub, CSP, layout rules.
- [docs/decisions.md](docs/decisions.md): decision log (why things are the way they are).
- [docs/development.md](docs/development.md): tasks, tests, e2e, lint, CI, updating the vendored htmx, gotchas.
- [docs/operations.md](docs/operations.md): configuration, deployment, Traefik split, data, logging reference, security notes.
- [AGENTS.md](AGENTS.md): guide and rules for coding agents working in this repo.
