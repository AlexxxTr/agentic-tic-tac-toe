# Decision log

ADR-style, newest decisions appended at the end. **Add an entry here whenever
you make a significant decision** (new dependency, protocol, security trade-off,
workflow change); do not rewrite old entries, supersede them with a new one.

Format: number, title, Context / Decision / Consequences.

## 1. No accounts; cookie sessions

- **Context**: The game is "two players, one link". A login would be friction
  and add credential storage.
- **Decision**: No login or accounts. The first visit to a game claims a seat and
  the server sets a random session cookie (`ttt_session`, HttpOnly, SameSite=Lax,
  1 h sliding). Session → game + role is stored server-side. One session = one
  ongoing game.
- **Consequences**: Clearing cookies loses the seat; anyone with the link can
  take a free seat (accepted, it is the sharing model). Session IDs are bearer
  credentials and must never be logged (#9).

## 2. Server-authoritative moves

- **Context**: "No authorities" means no accounts, not trusting clients.
- **Decision**: The client sends only a cell index. The server derives the role
  from the session, validates with `internal/game`, and persists with an
  optimistic version check. UI state (disabled buttons) is a convenience only.
- **Consequences**: Every rule lives on the server and is unit-testable;
  rule errors are returned as inline messages, not HTTP errors.

## 3. SQLite through `modernc.org/sqlite` (no cgo)

- **Context**: Need durable state for a single process; want a static,
  cross-compilable binary and a distroless image.
- **Decision**: SQLite (WAL, `busy_timeout`, foreign keys, one connection) via the
  pure-Go modernc driver, with embedded SQL migrations.
- **Consequences**: `CGO_ENABLED=0` builds; one app instance only (in-memory
  websocket hub, single writer). The DB lives on a volume (`/data`).

## 4. HTMX + the websocket extension; server-rendered HTML

- **Context**: Live two-player updates without an SPA or a frontend build step.
- **Decision**: `html/template` pages; HTMX for form posts, the htmx ws
  extension for server push of out-of-band board fragments. Vanilla CSS and a
  small `app.js`; no bundler.
- **Consequences**: The server renders each player's own view (status wording per
  seat). Moves stay plain HTTP POSTs; the websocket is receive-only for clients,
  and the full state is resent on every (re)connect.

## 5. Vendored htmx committed to the repo

- **Context**: A CDN would need a looser CSP and a runtime network dependency.
- **Decision**: Commit `htmx-<ver>.min.js` and `ws-<ver>.min.js` under
  `internal/server/static/`, embedded in the binary. `scripts/vendor-js.sh`
  (via `task update-htmx` / `update-htmx-ws`) downloads from npm, verifies the
  sha512 against the registry integrity value and renames file and references.
- **Consequences**: Offline builds, CSP `script-src 'self'`. Updates are an
  explicit, reviewable commit.

## 6. Always deployed behind Traefik (app vs proxy split)

- **Context**: Security review (phase 14) found missing TLS/headers, unbounded
  `POST /new`, slowloris, unlimited websockets. User decision: use Traefik via
  docker-compose, always.
- **Decision**: Production runs only through `compose.yaml`; the app container
  publishes no ports. Split:
  - **Traefik owns**: TLS (Let's Encrypt, min TLS 1.2), `:80`→`:443`, HSTS,
    per-IP rate limits (general; stricter for `POST /new`), 4 KiB body cap on
    POST routers (not the websocket route), per-IP in-flight cap on every
    router incl. `/static/` (counts open websockets), request timeouts, untrusted `X-Forwarded-*`.
  - **App keeps**: CSP and static security headers (no HSTS), cross-origin (CSRF)
    check, 8 websockets per session per game, Go `http.Server` timeouts as
    backstop, `X-Forwarded-Proto` for the share URL.
  - **App dropped**: in-app rate limiter (`RATE_LIMIT`), body limiter, app HSTS.
  Traefik uses the file provider only (no docker socket, no dashboard), image
  pinned.
- **Consequences**: Never expose the app directly; the app must not grow its own
  TLS/rate-limit code. Traefik middlewares are per router, so general rate-limit
  buckets are per router group (static/new-game/post/app); accepted. Accepted
  risks: 6-char game IDs are enumerable (rate limit mitigates), `GET /g/{id}`
  claims a seat from any origin (that is the share-link design).

## 7. X waits for O

- **Context**: X could otherwise move before an opponent exists, leaving a
  confusing half-played game.
- **Decision**: `applyMove` rejects moves while the O seat is empty
  (`opponent_absent`, "Wait for your opponent to join"). The rule is in the
  server, not in `internal/game`, which stays seat-agnostic. The UI shows a
  waiting state and disables the buttons.
- **Consequences**: Rematch is unaffected (both seats stay filled).

## 8. Rematch swaps the seats

- **Context**: X moves first; a rematch should be fair.
- **Decision**: Both players must ask. The same game ID restarts, the seats (and
  session roles) swap in one transaction, so the previous O moves first.
- **Consequences**: Hub clients are keyed by session and the seat is resolved at
  send time, never cached per connection.

## 9. Structured logging with hashed session tags

- **Context**: Need traceability of game events without leaking credentials into
  logs.
- **Decision**: `slog`, snake_case keys, `LOG_LEVEL` / `LOG_FORMAT` env. One
  access-log line per request with `request_id` (also `X-Request-ID`). Lifecycle
  and rejection events are logged once after the change is persisted. Session
  values are always `sessionTag` = first 12 hex of sha256(session ID), never the
  raw ID; no query strings or cookies in logs.
- **Consequences**: Tests assert no raw session leak (`wantNoSessionLeak`). New
  log lines must use `s.log(ctx)` and `sessionTag`.

## 10. Taskfile; same commands locally and in CI

- **Context**: A Makefile and separate CI commands drift apart.
- **Decision**: `Taskfile.yml` (go-task v3) is the only task runner; CI installs
  Task (`arduino/setup-task`) and runs `task lint`, `task test`, `task e2e`,
  `task docker`. `golangci-lint` stays on its own GitHub Action. Makefile removed.
- **Consequences**: Change a command once, in the Taskfile. Templated task
  commands must be block-list items in YAML, not flow sequences.

## 11. Content Security Policy with a computed inline-script hash

- **Context**: The theme must be applied before first paint to avoid a flash, which
  needs an inline script, but CSP should block inline scripts in general.
- **Decision**: Strict CSP; the one inline `<script>` in `base.html` is allowed by
  sha256, computed at startup from the template source. Everything else lives in
  `static/app.js`. CSRF is handled by `http.CrossOriginProtection`.
- **Consequences**: New inline scripts need a hash or must move to `app.js`;
  `style-src` keeps `'unsafe-inline'` for the landing mini-board's `style="--i:N"`.

## 12. UI: playful style, light/dark/system theme, no emoji

- **Context**: User wants a lively look with distinct vivid X and O colours.
- **Decision**: Playful palette and animation; theme toggle System/Light/Dark
  that switches everything including the board; plain CSS with design tokens in
  `app.css`; inline SVG instead of emoji; animations respect
  `prefers-reduced-motion`. The two dark token blocks must stay identical.
- **Consequences**: Visual changes must keep both themes consistent
  (`theme.spec.ts`).

## 13. Layout stability rules (board never jumps, sticky footer)

- **Context**: Live swaps changing content height moved the board under the
  player's cursor; footers floated mid-page.
- **Decision**: Fixed-height content above the board, variable content below;
  sticky footer; waiting/won/rematch states fit the viewport. Enforced by
  `layout.spec.ts` at desktop and mobile sizes. Details in
  [architecture.md](architecture.md#layout-rules-ui-invariants).
- **Consequences**: Layout changes need e2e updates and a pass at both viewports.

## 14. End-to-end tests with Playwright; accessibility gates; screenshots as artifacts

- **Context**: Live websocket UI, theming and layout cannot be covered by unit
  tests alone.
- **Decision**: Playwright (Chromium) in `e2e/`, driving real two-player games
  against a server it starts itself. axe-core fails on serious, critical and
  moderate violations. Screenshots are CI artifacts and attached to UI PRs, not
  pixel-diff gated.
- **Consequences**: Runs serially (one worker, shared server). CI uploads
  `screenshots` and, on failure, the Playwright report.

## 15. Cleanup by idleness; no env override

- **Context**: Abandoned games must not pile up.
- **Decision**: A job every minute removes expired sessions and games idle
  for over 1 h that have no valid session. Sessions slide on activity, so an
  active game lives on.
- **Consequences**: Interval and idle timeout are constants
  (`server.DefaultCleanupInterval`, `DefaultIdleTimeout`); only logged at startup.
  Making them configurable is an open option.

## 16. Workflow: one commit per phase, stacked PRs, git worktrees

- **Context**: The project was built in phases by parent/child agents.
- **Decision**: Each phase is one PR with one commit, developed in a git worktree
  under `branches/phase-N-<slug>`. Independent work branches from `origin/main`;
  dependent work stacks on the previous phase branch (base = that branch). Fixes
  go into the unmerged phase commit; after merge, a new PR. PRs are
  rebase-merged, so fetch and branch from `origin/main`, not a local `main`.
- **Consequences**: History is a linear series of phase commits.
