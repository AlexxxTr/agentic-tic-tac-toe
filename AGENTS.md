# AGENTS.md

Guide for coding agents. Keep changes small, tested, and consistent with the docs.

## What this is

Two-player tic-tac-toe in one Go process (`net/http`, `html/template`, HTMX +
websocket, SQLite via `modernc.org/sqlite`, no cgo). No accounts: a session
cookie holds your seat. The server is authoritative for every move. Deployed
only behind Traefik via `compose.yaml`.

## Where to look

| Need | Where |
|---|---|
| Quickstart, deployment summary | [README.md](README.md) |
| Components, routes, request flow, store, websocket, CSP, layout rules | [docs/architecture.md](docs/architecture.md) |
| Why a thing is the way it is (read before changing a design) | [docs/decisions.md](docs/decisions.md) |
| Tasks, tests, e2e, lint, CI, vendored JS, gotchas | [docs/development.md](docs/development.md) |
| Env vars, deployment, Traefik split, logging events, security | [docs/operations.md](docs/operations.md) |
| All commands | `Taskfile.yml`; run `task --list` |

## Repo map

```
cmd/server/            main, env config, logger (logger.go)
internal/game/         pure rules (no I/O, no seats)
internal/store/        SQLite store + embedded migrations/ (append-only)
internal/ids/          game/session ID generation
internal/server/       handlers, middleware, security (CSP), hub (websocket), logging,
  templates/           html/template pages (base, landing, game, board, error)
  static/              app.css, app.js, vendored htmx + ws extension (embedded)
e2e/                   Playwright specs (separate Node project)
deploy/traefik/        Traefik static + dynamic config
scripts/vendor-js.sh   vendors npm JS into internal/server/static
compose.yaml  Dockerfile  Taskfile.yml  .golangci.yml  .github/workflows/ci.yml
```

Go tests sit next to the code (`*_test.go`); server tests share the helpers in
`internal/server/server_test.go`. Browser tests: `e2e/tests/*.spec.ts`, run with
`task e2e` (`E2E_PORT=<port>` to run concurrently with another checkout).

## Rules

- **Quality gate**: `gofmt`, `go vet`, and `golangci-lint run` must pass, and so
  must `task test` (race detector). `task lint` = vet + gofmt; run golangci-lint
  separately. If `go test` hits "no space"/quota errors in `/tmp`, set
  `GOTMPDIR=~/.cache/gotmp`.
- **Tests are required** for every behaviour change (Go tests; e2e when UI,
  layout or websocket behaviour changes). Fix the test or the code, never
  delete a failing test to get green.
- **Use Task** for every command (`task lint`, `task test`, …); CI runs the same
  tasks. Change a command in `Taskfile.yml`, not in CI. In Taskfile YAML,
  commands with `{{…}}` are block-list items, not flow sequences.
- **CSP inline-script hash**: the only inline `<script>` is in
  `internal/server/templates/base.html`; its sha256 goes into the CSP
  automatically (`security.go`). It must not contain template actions. A *new*
  inline script is blocked unless its hash is added; prefer putting code in
  `static/app.js`. No inline event handlers, no `eval`.
  `TestCSPHashMatchesInlineScripts` and `e2e/tests/csp.spec.ts` guard this.
- **Board stability and layout** (see architecture.md "Layout rules"): content
  above the board has fixed height in every state; variable content goes below
  it (`#move-error`, `.share-panel`, `.result`). Never add or remove content
  above `.board-wrap`. Keep the sticky footer, and keep the waiting / won /
  rematch pages non-scrolling at 1100×900 and 375×812. `#board` must not be a
  flex column. No hover transforms on clickable elements. Keep the two dark
  theme token blocks in `app.css` identical. No emoji glyphs (inline SVG).
- **Never log raw session IDs.** Log `sessionTag(id)` for every session-valued
  key, through `s.log(ctx)`. Never log cookies, query strings or form bodies.
  Keys are snake_case. Add a leak assertion (`wantNoSessionLeak`) for new events.
- **After any persisted state change call `s.broadcast(ctx, gameID)`.** Resolve
  a client's seat at send time (`roleOf`), never cache it per connection:
  rematch swaps seats.
- **Server-side rules stay server-side**: seat/turn/waiting rules belong in
  `internal/server`; `internal/game` stays pure and seat-agnostic. The UI's
  disabled buttons are only a convenience.
- **Deploy rule**: the app is always deployed behind Traefik (`compose.yaml`).
  Never publish the app port; do not add in-app TLS, HSTS, rate limiting or
  body limits (Traefik owns them, see operations.md).
- **Store**: schema changes are new numbered files in
  `internal/store/migrations/`; never edit an existing one. `internal/store`
  does not import `internal/game`.
- **Vendored JS** is committed; update only with `task update-htmx` /
  `task update-htmx-ws` (checksum verified), never by hand-editing or a CDN.
- **Keep docs current**: update the relevant `docs/*.md` with the change, and
  **append an entry to `docs/decisions.md` for any significant decision** (new
  dependency, protocol/security trade-off, workflow change). New env vars, routes
  and log events go in `docs/operations.md` / `docs/architecture.md`.
- **Workflow**: one commit per phase/PR, branch from a fresh `origin/main`
  (PRs are rebase-merged, so local `main` goes stale). Do not run
  `docker image prune`, and do not stop a running compose stack you did not start.
