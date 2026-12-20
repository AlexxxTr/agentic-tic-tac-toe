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
make e2e     # Playwright browser tests (needs Node 22; see below)
```

Health check: `GET /health` returns `{"status":"ok"}`.

## End-to-end tests

Playwright tests live in `e2e/` and start the server themselves
(`go run ./cmd/server` on port 18080 with a temporary database):

```sh
make e2e   # or: cd e2e && npm ci && npx playwright install chromium && npx playwright test
```

The suite also contains visual QA specs:

- `a11y.spec.ts` runs axe-core (`@axe-core/playwright`) on the landing page, every
  game state and the error page, in light and dark; it fails on serious/critical violations.
- `screenshots.spec.ts` writes full-page PNGs (`<state>-<theme>-<viewport>.png`, desktop
  1100x900 and mobile 375x812) to `e2e/screenshots/`. Run just that with `make screenshots`.
  CI uploads the folder as the `screenshots` artifact (kept 14 days) on every run.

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

- `GET /` — back to your ongoing game (303), otherwise the landing page with a
  "New game" button.
- `POST /new` — start a new game as X and redirect to it. If your session already
  has an ongoing game, redirect to that game instead (never a second one).
- `GET /g/{id}` — game page. First visitor is X, second O; a third is sent to
  `/error/full`. A browser already playing another ongoing game is sent to
  `/error/other-game`; unknown IDs go to `/error/not-found`.
- `POST /g/{id}/move` (form field `cell` 0-8) — play a move; the server
  validates it. X cannot move until O has joined ("Wait for your opponent to
  join"). HTMX requests get the updated board fragment (rule errors are
  shown inline); plain form posts are redirected back to the game page.
  Callers without a session for this game get 403.
- `GET /g/{id}/board` — the board fragment for a player of this game.
- `GET /g/{id}/ws` — WebSocket for players of this game (others get 403). The
  server pushes the board (as an htmx out-of-band swap, with the status worded
  for each player) after every move and when the opponent joins, so both pages
  update live without reloading. Moves still go through `POST /g/{id}/move`.
  The state is sent again on every (re)connect.
- `POST /g/{id}/rematch` — ask for a rematch (only offered once the game is
  finished and both seats are taken). When both players have asked, the same
  game ID restarts with the seats swapped (the previous O becomes X and moves
  first); both pages update live over the WebSocket.
- `GET /static/…` — vendored htmx 2.0.11 + ws extension 2.0.4, `app.css`, `app.js`;
  cached for a year. Templates reference them via `{{asset}}`, which adds a
  content hash (`?v=…`) so updates are picked up immediately.
- `GET /error/{full|not-found|other-game}` — friendly error pages.
- `GET /health` — health check.

Theme: light/dark/system. The header button cycles System → Light → Dark and
stores the choice in `localStorage` under `ttt-theme`; by default the OS
preference applies.

The session cookie `ttt_session` (HttpOnly, SameSite=Lax) holds a random
session ID; it expires after 1 hour of inactivity and is refreshed on each visit.

Cleanup: every minute a background job deletes expired sessions and games that
were last updated over 1 hour ago and have no valid session left (a game with a
player active in the last hour is kept). Their WebSockets are closed and the
game URL then redirects to `/error/not-found`.
