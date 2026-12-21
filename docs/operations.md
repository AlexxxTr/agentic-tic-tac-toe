# Operations

> **The app must ALWAYS run behind the Traefik setup in `compose.yaml`.** The
> server does no TLS, no rate limiting and no request-body limiting. Never
> publish the app's port 8080; `compose.yaml` deliberately has no `ports:` for it.

## Configuration

Environment variables read by `cmd/server/main.go` and `logger.go`:

| Variable | Default | Meaning |
|---|---|---|
| `ADDR` | `:8080` | Listen address (image sets `:8080`). |
| `DB_PATH` | `data/ttt.db` | SQLite file; parent dir is created. Image sets `/data/ttt.db`. |
| `COOKIE_SECURE` | unset | Exactly `true` marks the session cookie `Secure`. Set in compose. |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` (any case). Invalid → exit 1. |
| `LOG_FORMAT` | `text` | `text` or `json`. Invalid → exit 1. Compose sets `json`. |

Build-time: `ARG VERSION` (Dockerfile, default `dev`) is stamped with
`-ldflags -X main.version`; logged at startup. Without it the version is the VCS
revision from Go build info (`-dirty` if modified), else `dev`.

Compose / Traefik variables (`.env`, template in `.env.example`):

| Variable | Meaning |
|---|---|
| `DOMAIN` | Public host name (DNS must point at the host). Required. Templated into the Traefik router rules; other hosts get 404. |
| `ACME_EMAIL` | Let's Encrypt contact. Required. Passed to Traefik as `TRAEFIK_CERTIFICATESRESOLVERS_LE_ACME_EMAIL`. |

The cleanup interval (1 min) and idle timeout (1 h) are not configurable
(constants in `internal/server/server.go`); the values are logged at startup.

## Deployment

```sh
cp .env.example .env      # set DOMAIN and ACME_EMAIL
docker compose up -d      # builds the app, starts Traefik on :80/:443
```

- **Traefik** (`traefik:v3.6.2`, pinned; config in `deploy/traefik/traefik.yml`
  static + `dynamic.yml` file provider; no docker socket, no dashboard/API).
- **TLS**: Let's Encrypt with the TLS-ALPN challenge, certificates in the `acme`
  volume (`/acme/acme.json`); min TLS 1.2; `:80` permanently redirects to HTTPS.
  Needs ports 80 and 443 free and DNS pointing at the host.
- **App container**: no published ports, `read_only: true`,
  `no-new-privileges`, runs as `nonroot` (distroless), `COOKIE_SECURE=true`,
  `LOG_FORMAT=json`, data on the `data` volume.
- **Local trial**: `DOMAIN=localhost ACME_EMAIL=you@example.com docker compose up -d`,
  then `curl -k https://localhost/`. Let's Encrypt cannot issue for `localhost`,
  so Traefik logs an ACME error and serves its self-signed default certificate.
- Validate the file without starting anything:
  `DOMAIN=example.com ACME_EMAIL=a@b.c docker compose config -q`.

### Who does what

| Concern | Traefik | App |
|---|---|---|
| TLS, `:80`→`:443` | yes | no |
| HSTS (`max-age=31536000`) | yes | no (a test asserts the app sends none) |
| CSP, `X-Frame-Options`, `nosniff`, `Referrer-Policy`, `Permissions-Policy` | no | yes |
| CSRF (cross-origin unsafe requests → 403) | no | yes |
| Rate limit per client IP | 20 req/s, burst 100, all routers except `/static/`; `POST /new` additionally 1 per 10 s after a burst of 20 (429) | no |
| Request body cap | 4 KiB on POST routers (413); websocket route is not buffered | Go `ParseForm` default only |
| Concurrent requests | 50 in flight per client IP on every router, `/static/` included (open websockets count) | 8 websockets per session per game (429) |
| Timeouts | read 15 s, write 30 s, idle 60 s (upgraded websockets exempt) | `http.Server`: header 5 s, read 10 s, write 15 s, idle 60 s; websockets lift deadlines |
| `X-Forwarded-*` | not trusted from clients (Traefik overwrites) | uses `X-Forwarded-Proto` for the share URL |

Notes: Traefik middlewares are instantiated per router, so the general rate
bucket is per router group (`static`, `new-game`, `post`, `app`). If you put
another proxy or CDN in front, add its addresses as `trustedIPs` in
`traefik.yml`, otherwise client IPs are wrong.

## Data and SQLite

- File `/data/ttt.db` (WAL: also `-wal`/`-shm` files) on the `data` volume.
  Back it up by stopping the app or using SQLite's online backup; copying the
  `.db` alone while running can miss WAL contents.
- Schema migrations are embedded and applied at startup
  (`schema_migrations` table).
- Data is ephemeral by design: idle games are deleted after an hour
  (see [architecture.md](architecture.md#lifecycle-and-cleanup)). Run exactly one
  app instance (in-memory websocket hub, single-writer DB).

## Health

`GET /health` → `200 {"status":"ok"}`. It does not touch the database. The
distroless image has no shell or curl, so the compose file defines no
container healthcheck; Traefik routes to the app regardless.

## Logging reference

`slog`; text or JSON lines. Keys are snake_case. Session values are always a
hashed tag (`sha256(session)[:12 hex]`), never the raw ID; cookies, query
strings and form bodies are never logged (except the move `cell`).

| Event (message) | Level | Keys / notes |
|---|---|---|
| `starting` | INFO | addr, db, cookie_secure, cleanup_interval, idle_timeout, log_level, log_format, version, go_version |
| `listening` / `shutting down` / `stopped` | INFO | `listening`: addr, db |
| `server stopped` | ERROR | err (fatal exit) |
| `http request` | INFO (5xx ERROR, `/static/` DEBUG) | method, path (no query), status, bytes, duration_ms, request_id. `X-Request-ID` response header = same id. Websocket upgrade logs 101. |
| `panic` | ERROR | method, path, panic, stack; client gets a plain 500 |
| `game created` | INFO | game_id, session, role |
| `session created` | INFO | session, game_id, role, expires_at (RFC 3339 UTC) |
| `player joined` | INFO | game_id, session, role (every real seat claim) |
| `game finished` | INFO | game_id, session, role, result, winner (`X`/`O`/`draw`), winner_session (not on draw) |
| `rematch requested` | INFO | game_id, session, role (first request only) |
| `rematch accepted` | INFO | game_id, session, role, x_session, o_session (after the swap) |
| `move` | DEBUG | game_id, session, role, cell, board, status |
| `move rejected` | WARN | game_id, session, role, reason, cell (omitted if not a number). Reasons: `not_your_turn`, `cell_occupied`, `cell_out_of_range`, `invalid_cell`, `game_over`, `opponent_absent`, `version_conflict` |
| `rematch rejected` | WARN | reason `unavailable` \| `version_conflict` |
| `join rejected` | WARN | game_id, reason `full` \| `other_game`, other_game_id, session (if the visitor has one) |
| `game not found` | INFO | game_id |
| `stale session` | INFO | session; a `ttt_session` cookie that is unknown or expired |
| `access denied` | WARN | game_id, path, reason `not_in_game`, session (if any) |
| `cross-origin request rejected` | WARN | method, path, origin, sec_fetch_site |
| `ws connected` | INFO | game_id, session, role |
| `ws disconnected` | INFO | game_id, session, role, duration_ms, reason (`client closed`, `server shutdown`, `game deleted`, `client dropped`, `error: …`) |
| `ws client dropped` | WARN | game_id, session, role (slow client cut off) |
| `ws rejected` | WARN | game_id, session, reason `too_many_connections`, limit |
| `cleanup` | INFO / ERROR | games, sessions, game_ids (only when something was deleted); ERROR with err on failure |
| internal errors | ERROR | e.g. `get game`, `claim seat`, `render`, `broadcast: …`, each with err |

Quick filter (JSON): `docker compose logs app | jq 'select(.msg=="move rejected")'`;
trace one request by its `request_id`.

## Security notes

- CSP with a hash for the single inline script, plus the other headers above;
  see [architecture.md](architecture.md#content-security-policy).
- Session cookie: HttpOnly, SameSite=Lax, `Secure` in production, 1 h sliding.
- Game IDs are 6 chars of `[a-z0-9]` and are enumerable (accepted; rate limits
  mitigate). `GET /g/{id}` claims a free seat for any visitor with the link
  (the sharing model).
- Findings from the security review that are accepted: GitHub Actions are not
  SHA-pinned; Traefik rate buckets are per router; the share URL uses the
  request `Host` (HTML-escaped, shown only to the requester).
- Container: distroless nonroot image, read-only root filesystem,
  `no-new-privileges`, no docker socket mounted into Traefik.
- `.env` is ignored by git and docker builds; never commit it.
