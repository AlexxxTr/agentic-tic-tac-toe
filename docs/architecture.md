# Architecture

Two-player tic-tac-toe on one Go process. No accounts: a session cookie
remembers your seat. State lives in SQLite; pages are server-rendered HTML
(`html/template`) updated live with HTMX and a WebSocket. Module
`github.com/AlexxxTr/agentic-tic-tac-toe`, Go 1.27, no frontend build step.

Why things are the way they are: [decisions.md](decisions.md). How to build and
test: [development.md](development.md). Config and deployment:
[operations.md](operations.md).

## Components

```mermaid
flowchart LR
    B[Browser<br/>htmx + ws ext] -->|HTTPS| T[Traefik<br/>TLS, HSTS, rate/body limits]
    T -->|HTTP :8080, internal network| A
    subgraph A[app container: cmd/server]
        M[middleware chain] --> H[handlers + templates]
        H --> G[internal/game<br/>rules]
        H --> S[internal/store<br/>SQLite]
        H <--> W[hub<br/>in-memory websockets]
    end
    S --- V[(data volume<br/>/data/ttt.db)]
```

## Packages

| Path | Responsibility |
|---|---|
| `cmd/server` | `main`: env config, logger (`logger.go`), `http.Server` with timeouts, graceful shutdown. |
| `internal/game` | Pure rules, no I/O: `Mark`, `Board`, `Status`, `Game.Play`, `WinningLine`, `Restore`. Knows nothing about seats or sessions. |
| `internal/store` | SQLite persistence (games, sessions), embedded migrations, optimistic versioning. Does not import `internal/game`; board/turn/status are plain strings. |
| `internal/ids` | `NewGameID` (6 chars `[a-z0-9]`), `ValidGameID`, `NewSessionID` (32 random bytes, base64url). |
| `internal/server` | Routes, middleware, handlers, templates, static files, websocket hub, cleanup job, logging helpers. |
| `e2e/` | Playwright browser tests (separate Node project). |
| `deploy/traefik/` | Traefik static + dynamic config. |

Files in `internal/server`: `server.go` (New, routes, templates, `asset`),
`middleware.go` (access log, panic recovery), `security.go` (CSP, headers,
CSRF), `handlers.go` (landing, new, game page, errors, sessions),
`play.go` (moves, board view, rematch), `hub.go` (websocket hub, broadcast,
cleanup), `logging.go` (session tag, event helpers).

## Request flow

`Server.ServeHTTP` runs `accessLog → securityHeaders → recoverPanic →
crossOrigin → ServeMux` (outermost first; `middleware.go`).

1. **accessLog** – assigns `request_id` (8 random bytes hex), sets the
   `X-Request-ID` header, puts a request-scoped logger in the context, logs one
   `http request` line after the handler returns. It is outermost so 403s and
   500s are logged too. Hijacked websockets are logged as 101.
2. **securityHeaders** – CSP, `X-Frame-Options: DENY`, `X-Content-Type-Options:
   nosniff`, `Referrer-Policy: same-origin`, `Permissions-Policy`. No HSTS (Traefik).
3. **recoverPanic** – a panic becomes a logged `panic` (with stack) and a plain
   500; `http.ErrAbortHandler` is re-panicked.
4. **crossOrigin** – `http.CrossOriginProtection`: unsafe methods whose
   `Origin`/`Sec-Fetch-Site` say cross-origin get 403 (`cross-origin request
   rejected`). Requests with neither header pass.

Handlers take the session from the `ttt_session` cookie. `gameSession` is the
guard for `move`, `board`, `rematch` and `ws`: the session must belong to *this*
game, else 403 (plus `HX-Redirect: /` for HTMX requests). It also slides the
session expiry.

## Routes

| Route | Behaviour |
|---|---|
| `GET /health` | `{"status":"ok"}` (no DB access). |
| `GET /` | 303 to the visitor's ongoing game, else the landing page. |
| `POST /new` | Same ongoing-game check, else create a game, claim X, 303 `/g/{id}`. `GET /new` is 405. |
| `GET /g/{id}` | Game page. Existing seat → show it. Else claim the next free seat (X, then O). Full → `/error/full`; session in another *ongoing* game → `/error/other-game`; unknown/invalid id → `/error/not-found`. |
| `GET /g/{id}/board` | Board fragment for the caller's seat. |
| `POST /g/{id}/move` | Form field `cell` (0–8). HTMX → board fragment (rule errors inline, status 200); plain form → 303 `/g/{id}`. |
| `POST /g/{id}/rematch` | Ask for a rematch; same response rules as move. |
| `GET /g/{id}/ws` | Websocket (after the `gameSession` check). |
| `GET /static/…` | Embedded static files, `Cache-Control: public, max-age=31536000, immutable`. |
| `GET /error/{reason}` | `full`, `not-found`, `other-game`; other values render a 404 page. |

All redirects are 303.

## Game engine

`internal/game` is a value type `Game{Board [9]Mark; Turn; Status}`. `Play`
validates mark, range, occupancy, turn and game-over, and updates status
(`in_progress`, `x_won`, `o_won`, `draw`). `Restore(board, turn)` rebuilds a
game from stored data and rejects unreachable positions
(`ErrImpossiblePosition`). `Turn` is derived from mark counts and stays set
after game over, so check `Status`.

## Store

`modernc.org/sqlite` (pure Go, no cgo) through `database/sql`.

- `Open` creates the parent directory, sets WAL, `busy_timeout(5000)`,
  `foreign_keys(1)`, and `MaxOpenConns(1)` (one connection serialises all
  access, so no `SQLITE_BUSY` between our own transactions).
- **Migrations**: `internal/store/migrations/NNNN_name.sql`, embedded, applied
  in name order at startup, each in a transaction and recorded in
  `schema_migrations`. To change the schema add a new numbered file; never edit
  an applied one.
- **Schema**: `games(id, board, turn, status, x_session, o_session, version,
  created_at, updated_at, x_rematch, o_rematch)` and `sessions(id, game_id →
  games ON DELETE CASCADE, role X|O, expires_at, created_at)`. Times are Unix
  milliseconds, passed in by the caller (`now`), which keeps tests deterministic.
  Board is a 9-char string (`X`, `O`, `.`).
- **Optimistic concurrency**: `games.version` starts at 1; `UpdateGameState`
  requires the expected version (`ErrVersionConflict`). `applyMove` retries once.
- `ClaimSeat` hands out X, then O, then `ErrGameFull`, and creates the session
  row (it bumps `updated_at`, not `version`).
- `RequestRematch` and `DeleteExpired` are single transactions.

## Sessions and seats

- No accounts. On first seat claim the server creates a random session ID and
  sets cookie `ttt_session`: `HttpOnly`, `SameSite=Lax`, `Path=/`,
  `MaxAge=3600`, `Secure` when `COOKIE_SECURE=true`. The ID is the only
  credential; it is never logged (see Logging).
- **Sliding 1 h expiry**: every player request re-sets the cookie and extends
  `sessions.expires_at`.
- **One session = one game**: a session in an *ongoing* game that opens another
  game gets `/error/other-game`. A finished or deleted game no longer binds the
  browser (the session is treated as absent and may claim a new seat).
- **Seats**: first visitor X, second O, third rejected. The same cookie keeps
  its seat across visits.
- **X waits for O** (server rule, `applyMove` in `play.go`): while
  `o_session` is empty a move is rejected with `opponent_absent` ("Wait for your
  opponent to join") before touching the engine or the DB. The UI disables the
  buttons too, but the server is the authority. The engine does not know seats.

## Moves (server-authoritative)

Clients send only a cell index; the server loads the game, rebuilds it with
`game.Restore`, plays the move for the caller's *server-side* role, persists it
with the version check, then calls `broadcast`. Rule violations are not errors
for the client: they come back as an inline message
(`Not your turn`, `That cell is already taken`, …, table `moveErrors`).

## Websocket hub

`hub.go`, in memory, single process.

- The page wraps the board in `<div id="live" hx-ext="ws"
  ws-connect="/g/{id}/ws">`. The server pushes the board as an htmx
  out-of-band fragment (`<div id="board" hx-swap-oob="true">`). The client only
  receives; moves go through `POST /g/{id}/move`.
- On connect the server immediately sends the current state (resync after
  reconnects). Writer loop + ping every 25 s, write timeout 5 s.
- **After any persisted state change call `s.broadcast(ctx, gameID)`.** It
  re-reads the game and renders, per connection, the board for that connection's
  seat. Hub clients store the *session ID*; the seat is resolved at send time
  with `roleOf`, because rematch swaps seats. Renders are cached per
  `{role, share URL}`.
- Broadcast never blocks: each client has a send queue of 8; a full queue
  closes that client (`ws client dropped`) and it reconnects and resyncs.
- Cap: at most 8 connections per session per game (`maxWSPerSession`), beyond
  that 429 before the upgrade (`ws rejected`).
- `handleWS` clears the read/write deadlines of the `http.Server` for the
  connection (`TestWSSurvivesServerTimeouts` guards this).
- `Server.Close()` stops the cleanup job and closes the hub (idempotent).

## Rematch

Offered once the game is finished and both seats are taken. Each player asks
once (`x_rematch` / `o_rematch`). When both have asked, one transaction swaps
`x_session`/`o_session` and the sessions' roles, resets board/turn/status,
clears the flags and bumps `version`. The **game ID stays the same**; the
previous O now plays X and moves first. Both pages update over the websocket.

## Lifecycle and cleanup

A background goroutine runs every `DefaultCleanupInterval` (1 min):
`DeleteExpired` removes expired sessions, then games with
`updated_at < now − IdleTimeout` (`DefaultIdleTimeout` = 1 h) that have **no
remaining session**. A game with a valid session is kept. Websockets of deleted
games are closed (`game deleted`) and the URL then shows `/error/not-found`.
Both values are constants; there is no env override.

## Templates and static files

- `internal/server/templates/*.html` (`base`, `landing`, `game`, `board`,
  `error`) and `internal/server/static/*` are embedded with `go:embed`.
- Template func `asset "name"` returns `/static/name?v=<8 hex of sha256 of the
  content>` (computed at init), so files can be cached for a year yet update
  instantly.
- **Vendored htmx and its ws extension** are committed as
  `static/htmx-<ver>.min.js` and `static/ws-<ver>.min.js` (no CDN, no network at
  build time; keeps CSP `script-src 'self'`). Update with `task update-htmx` /
  `task update-htmx-ws` (see [development.md](development.md)).
- `static/app.css` holds all CSS (design tokens, light/dark); `static/app.js`
  the theme toggle and game-screen niceties (placed-mark animation, confetti
  once per tab per game, "Reconnecting…" indicator on `htmx:wsClose`/`wsError`).
- **Theme**: `data-theme="light|dark|system"` on `<html>`; choice stored in
  `localStorage["ttt-theme"]`; unset means system. A tiny inline script in
  `base.html` applies it before first paint. The header button `#theme-toggle`
  cycles System → Light → Dark. The dark token set exists twice in `app.css`
  (`@media (prefers-color-scheme: dark) :root:not([data-theme=light])` and
  `:root[data-theme=dark]`); **the two blocks must stay identical**
  (`e2e/tests/theme.spec.ts` guards it).
- No emoji glyphs; icons are inline SVG.

## Content Security Policy

Set by `securityHeaders`:

```
default-src 'self'; script-src 'self' 'sha256-<hash>'; style-src 'self' 'unsafe-inline';
img-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'none';
form-action 'self'; frame-ancestors 'none'
```

- The single inline `<script>` in `templates/base.html` (theme pre-paint) is
  allowed by hash. `security.go` computes the hash **at init from the template
  source** (regexp for `<script>…</script>` without attributes) and panics if the
  script is missing. So editing that script updates the hash automatically, but:
  it must contain **no template actions** (the hash is of the raw source), and
  any *new* inline `<script>` is blocked unless you also add its hash (or,
  preferably, move it into `static/app.js`).
  `TestCSPHashMatchesInlineScripts` checks the rendered page.
- No inline event handlers, no `eval`.
- `style-src 'unsafe-inline'` exists because `landing.html` uses inline
  `style="--i:N"` for the mini-board animation order.
- `e2e/tests/csp.spec.ts` fails on CSP violations / console errors.

## CSRF

Cookie is `SameSite=Lax`; on top, `http.CrossOriginProtection` (see Request
flow) rejects cross-origin unsafe requests. Behind Traefik the `Host` header is
passed through, so the same-origin check works.

## Timeouts

`cmd/server` `http.Server`: ReadHeader 5 s, Read 10 s, Write 15 s, Idle 60 s,
MaxHeaderBytes 16 KiB; shutdown grace 10 s. These are a backstop; Traefik
enforces its own (read 15 s / write 30 s / idle 60 s, see
[operations.md](operations.md)). Websockets lift the deadlines per connection.

## Layout rules (UI invariants)

Enforced by `e2e/tests/layout.spec.ts` at 1100×900 and 375×812.

- **Sticky footer**: `body` is a flex column with `min-height: 100vh/100dvh`;
  `.site-footer { margin-top: auto }`. Short page → footer at the viewport
  bottom; long page → footer follows content. The `.card` is not stretched.
- **Board stability**: the board grid's x/y must not change across live swaps
  (waiting → turns → won/lost/draw → rematch offered/accepted) nor when
  "Reconnecting…" shows (≤ 0.5 px). Everything *above* the board is fixed height
  in every state (players row, 2.5 rem status pill, `.game-bar`). Anything
  variable goes *below*: `#move-error`, `.share-panel` (while waiting), `.result`
  (rematch). Never add/remove content above `.board-wrap`; the `#connection`
  pill in `.game-bar` must not change the bar height.
- **Fit**: waiting, won and rematch-offered pages must not scroll at either
  viewport. Mind the spacing budget (header/card/footer padding); adding space
  can push these over.
- `#board` must not be a flex column (percent-width grid collapsed in Chromium).
- Avoid hover transforms/animations on clickable cells and buttons: they break
  Playwright stability checks (rematch CTA pulses via `box-shadow` only).

Element ids tests rely on: `#board [data-cell=N]`, `#status`, `#opponent`,
`#role`, `#rematch`, `#rematch-status`, `#new-game`, `#new-game-after`,
`#share-link`, `#copy-link`, `#game-id`, `#connection`, `#theme-toggle`.
`play_test.go`'s `canMove` matches `<button type="submit"`, so keep other
buttons' attributes ordered with `id` first.

## Logging

`log/slog`, constructed in `cmd/server/logger.go` (`LOG_LEVEL`, `LOG_FORMAT`).
Keys are snake_case. Request-path code logs through `s.log(ctx)`, which carries
`request_id`. Events are logged once, after the state change is persisted. The
full event list is in [operations.md](operations.md).

**Session IDs are bearer credentials and are never logged.** Every
session-valued key holds `sessionTag(id)`: the first 12 hex chars of
`sha256(id)`. The same session always yields the same tag, so events stay
traceable. Cookies, query strings and form bodies are not logged either (except
the move `cell`).
