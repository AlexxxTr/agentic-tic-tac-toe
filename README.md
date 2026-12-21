# agentic-tic-tac-toe

Two-player tic-tac-toe on a single Go server. No accounts: the first visitor to a
game link is X, the second is O, and a session cookie remembers your seat.

## Development

Requires Go (see `go.mod`) and [Task](https://taskfile.dev) v3
(`go install github.com/go-task/task/v3/cmd/task@latest`, or see its install
docs). CI runs the same tasks.

```sh
task         # list all tasks
task run     # start on :8080 (override with ADDR)
task test    # go test -race ./...
task lint    # go vet + gofmt check
task fmt     # gofmt -w .
task docker  # build container image
task e2e     # Playwright browser tests (needs Node 22; see below)
```

Health check: `GET /health` returns `{"status":"ok"}`.

### Updating htmx

htmx and its websocket extension are committed in `internal/server/static/`
(as `htmx-<version>.min.js` and `ws-<version>.min.js`) and embedded in the
binary, so builds need no network and the CSP stays `script-src 'self'`.
To update them (needs Node/npm and openssl):

```sh
task update-htmx                    # latest htmx.org release
task update-htmx-ws                 # latest htmx-ext-ws release
task update-htmx VERSION=2.0.12     # or a specific version
```

The script (`scripts/vendor-js.sh`) downloads the npm tarball, checks its
sha512 against the integrity value in the npm registry, installs the minified
file, deletes the old version and updates references to the old file name.
Run the tests (`task test e2e`) and commit the result.

## End-to-end tests

Playwright tests live in `e2e/` and start the server themselves
(`go run ./cmd/server` on port 18080 with a temporary database):

```sh
task e2e            # all specs
task e2e -- a11y    # extra arguments go to `playwright test`
```

`task e2e` runs `npm ci` and `npx playwright install chromium` first, and skips
that step while `e2e/package-lock.json` is unchanged.

The suite also contains visual QA specs:

- `a11y.spec.ts` runs axe-core (`@axe-core/playwright`) on the landing page, every
  game state and the error page, in light and dark; it fails on serious/critical violations.
- `screenshots.spec.ts` writes full-page PNGs (`<state>-<theme>-<viewport>.png`, desktop
  1100x900 and mobile 375x812) to `e2e/screenshots/`. Run just that with `task screenshots`.
  CI uploads the folder as the `screenshots` artifact (kept 14 days) on every run.

## Deployment

> **The app MUST ALWAYS run behind the Traefik setup in `compose.yaml`.** The
> server itself does no TLS, no rate limiting and no request-body limiting, and
> trusts the proxy for all three. Never publish the app container's port
> (`8080`) directly; `compose.yaml` deliberately has no `ports:` for it.

```sh
cp .env.example .env     # set DOMAIN (DNS -> this host) and ACME_EMAIL
docker compose up -d     # builds the app, starts Traefik on :80/:443
```

Traefik (pinned `v3.6.2`, config in `deploy/traefik/`, file provider only: no
docker socket, no dashboard/API) provides:

- TLS with Let's Encrypt (TLS-ALPN challenge, certs in the `acme` volume), min TLS 1.2;
  `:80` redirects to HTTPS; `Strict-Transport-Security: max-age=31536000`.
- Per client IP rate limit: 20 req/s average, burst 100 (all routes except
  `/static/`), and `POST /new` additionally 1 per 10 s after a burst of 20 (429).
- Request bodies on `POST` routes capped at 4 KiB (413). Websocket routes are
  not buffered.
- At most 50 concurrent requests per client IP (open websockets count).
- Read timeout 15 s, write timeout 30 s, idle 60 s (not applied to upgraded websockets).
- `X-Forwarded-*` from clients is not trusted (Traefik overwrites it), so
  the limits key on the real peer address. If you put another proxy/CDN in
  front, add its addresses as `trustedIPs` in `deploy/traefik/traefik.yml`.
- `DOMAIN` is templated into the router rules of `deploy/traefik/dynamic.yml`
  with Traefik's Go templating (`{{ env "DOMAIN" }}`); other `Host`s get 404.

Local trial: `DOMAIN=localhost ACME_EMAIL=you@example.com docker compose up -d`,
then `curl -k https://localhost/` (or accept the warning in a browser). Let's
Encrypt cannot issue for `localhost`, so Traefik logs an ACME error and serves
its self-signed default certificate. Needs free ports 80 and 443.

## Storage

Games and sessions are stored in SQLite (`modernc.org/sqlite`, pure Go, no cgo)
by `internal/store`; schema migrations are embedded and applied on startup.

## Configuration

| Env var         | Default       | Meaning                                         |
|-----------------|---------------|-------------------------------------------------|
| `ADDR`          | `:8080`       | listen address                                  |
| `DB_PATH`       | `data/ttt.db` | SQLite file (image: `/data/ttt.db`, a volume)   |
| `COOKIE_SECURE` | unset         | `true` marks the session cookie `Secure` (HTTPS) |
| `LOG_LEVEL`     | `info`        | `debug`, `info`, `warn` or `error` (any case); invalid value = startup error |
| `LOG_FORMAT`    | `text`        | `text` or `json` (one JSON object per line); invalid value = startup error |

Build-time: `docker build --build-arg VERSION=<value> .` sets the version
logged at startup (CI passes the commit SHA). Without it the version comes from
the Go build info (VCS revision, `-dirty` if modified), else `dev`.

### Logging

Every line is a slog record. Keys are snake_case. Event lines:

- `starting` / `listening` / `shutting down` / `stopped`: startup config (addr, db, cookie_secure, cleanup_interval, idle_timeout, log_level, log_format, version, go_version).
- `http request` (one per request): method, path (never the query string), status, bytes, duration_ms, request_id. 5xx = ERROR, `/static/` = DEBUG, others INFO. The `X-Request-ID` response header carries the same id as the log lines of that request.
- `panic` (ERROR, with request_id, method, path, panic value and stack); the client gets a plain 500.
- `game created`, `player joined`, `game finished`, `rematch requested`, `rematch accepted`, `session created`.
- `join rejected` (WARN, reason `full` | `other_game`), `game not found` (INFO), `move rejected` (WARN, reason `not_your_turn` | `cell_occupied` | `cell_out_of_range` | `invalid_cell` | `game_over` | `opponent_absent` | `version_conflict`), `rematch rejected` (WARN, reason `unavailable` | `version_conflict`), `access denied` (WARN, reason `not_in_game`, path).
- `stale session` (INFO): a request carried a `ttt_session` cookie that is unknown or expired.
- `ws connected` / `ws disconnected` (duration_ms, reason: `client closed` | `server shutdown` | `game deleted` | `client dropped` | `error: ...`) / `ws client dropped` (WARN, a slow client was cut off).
- `cross-origin request rejected` (WARN), `ws rejected` (WARN, reason `too_many_connections`).
- `move` (DEBUG only; `LOG_LEVEL=debug`): game_id, session, role, cell, board, status.
- `cleanup`: games, sessions, game_ids.

Session rule: the session cookie is a bearer credential and is never logged.
Every session-valued key holds `sha256(session)[:12 hex]` (a tag). Cookies,
query strings and form bodies are never logged (except the move cell).

## Security

- Every response carries a strict `Content-Security-Policy` (scripts only from
  `'self'` plus the SHA-256 of the one inline theme script in `base.html`,
  computed from the template at startup), `X-Frame-Options: DENY`,
  `X-Content-Type-Options: nosniff`, `Referrer-Policy: same-origin` and a
  minimal `Permissions-Policy`. (`Strict-Transport-Security` is set by Traefik.)
- CSRF: cross-origin unsafe requests (by `Origin` / `Sec-Fetch-Site`, Go's
  `http.CrossOriginProtection`) get 403, on top of the `SameSite=Lax` cookie.
- At most 8 websocket connections per session per game (429 beyond that).
  TLS, HSTS, rate limits and request body limits are the proxy's job (see
  Deployment); the app does none of them.
- `http.Server` timeouts: read 10 s, write 15 s, idle 60 s, header read 5 s,
  16 KiB headers. Websockets clear the read/write deadlines.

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
- `GET /static/…` — vendored htmx + ws extension, `app.css`, `app.js`;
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
