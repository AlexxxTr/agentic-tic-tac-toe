# Development

## Prerequisites

- Go (version in `go.mod`).
- [Task](https://taskfile.dev) v3 (`go install github.com/go-task/task/v3/cmd/task@latest`).
- For e2e: Node 22 and npm (Playwright's Chromium is installed by the task).
- For `task docker` / deployment: Docker with the compose plugin.
- For `task update-htmx*`: Node/npm, `openssl`, `bash`.
- [golangci-lint](https://golangci-lint.run) v2 for the full lint (CI uses the
  latest release through its GitHub Action).

## Task workflow

`task` (or `task --list`) lists tasks. CI runs the same ones.

| Task | What it does |
|---|---|
| `task run` | `go run ./cmd/server` on `:8080` (override with `ADDR`; data in `data/ttt.db`). |
| `task test` | `go test -race ./...` |
| `task lint` | `go vet ./...` + fail if `gofmt -l .` lists files. |
| `task fmt` | `gofmt -w .` |
| `task docker` | `docker build -t tic-tac-toe .`; `VERSION=<v>` adds `--build-arg VERSION=<v>`. |
| `task e2e` | Playwright tests; extra args after `--`, e.g. `task e2e -- a11y`. Runs the internal `e2e:setup` first (`npm ci` + `npx playwright install chromium`, `--with-deps` when `CI` is set), skipped while `e2e/package-lock.json` is unchanged (fingerprint in `.task/`, git-ignored). |
| `task screenshots` | Only the screenshots spec; PNGs in `e2e/screenshots/` (git-ignored). |
| `task update-htmx` | Vendor htmx.org (`VERSION=latest` by default). |
| `task update-htmx-ws` | Vendor htmx-ext-ws (`VERSION=latest` by default). |

Before committing: `task fmt lint test`, golangci-lint, and `task e2e` if you
touched templates, CSS, JS or websocket behaviour.

## Testing

**Go unit/integration tests** (`go test -race ./...`):

| Location | Covers |
|---|---|
| `internal/game/game_test.go` | Rules, win/draw, `Restore`. |
| `internal/ids/ids_test.go` | ID generation/validation. |
| `internal/store/store_test.go`, `rematch_test.go` | SQLite store, migrations, versioning, rematch, expiry. |
| `internal/server/server_test.go` | Test environment (`newEnv`, cookie-jar clients, injectable clock, JSON log buffer) and session/seat/redirect flows. |
| `play_test.go`, `board_test.go` | Moves, board view/fragment, X-waits-for-O. |
| `ws_test.go` | Websocket hub, broadcast, resync. |
| `lifecycle_test.go` | Rematch swap, expiry, cleanup. |
| `security_test.go` | Headers, CSP hash vs inline script, cross-origin POST, WS cap, WS survives server timeouts. |
| `logging_test.go`, `logging_ops_test.go` | Event logs, access log, request id, no raw session leak. |
| `cmd/server/logger_test.go` | `LOG_LEVEL` / `LOG_FORMAT` parsing. |

Server tests use `httptest.Server` with cookie-jar clients that do not follow
redirects, and an injectable `Options.Now`. Test log handler level is Debug.

**End-to-end** (`e2e/`, Playwright + Chromium, one worker, serial):

- The config starts `go run ./cmd/server` itself with `ADDR=127.0.0.1:<port>` and a
  temp `DB_PATH`, waiting on `/health`. Default port 18080; set `E2E_PORT` to run
  several worktrees concurrently: `E2E_PORT=18190 task e2e`.
- Specs (`e2e/tests/`): `game.spec.ts` (play-through), `share.spec.ts`,
  `layout.spec.ts` (sticky footer, board stability, fit), `theme.spec.ts`
  (theme toggle, dark blocks identical), `a11y.spec.ts` (axe: serious, critical
  and moderate fail), `csp.spec.ts` (no CSP violations/console errors),
  `screenshots.spec.ts` (PNGs per state/theme/viewport, not gated).
- `helpers.ts` has `forEachState` (drives real games into every UI state),
  `setTheme`, `settle`, `themes`, `viewports` (desktop 1100×900, mobile 375×812).
- Specs click `#new-game` after `goto('/')`.

## Lint configuration

- `task lint`: `go vet` and `gofmt` only.
- `.golangci.yml` (v2): `default: standard` plus `misspell`, `revive`; formatters
  `gofmt` and `goimports`. Run locally with `golangci-lint run`
  (add `--max-issues-per-linter=0 --max-same-issues=0` to see everything). CI
  must be clean.

## Updating the vendored JS

htmx and its ws extension are committed in `internal/server/static/`.

```sh
task update-htmx                  # latest htmx.org
task update-htmx-ws               # latest htmx-ext-ws
task update-htmx VERSION=2.0.12   # a specific version
```

`scripts/vendor-js.sh <npm-pkg> <version|latest> <file-in-pkg> <name>` resolves
the version, `npm pack`s the tarball, verifies its sha512 against the registry's
`dist.integrity`, installs `<name>-<version>.min.js`, deletes the old file and
rewrites every reference to the old name in the repo. Then run `task test e2e`
and commit the result.

## CI

`.github/workflows/ci.yml` (push to `main`, and pull requests; `contents: read`).
Jobs:

- `test`: `task lint`, `task test`.
- `lint`: golangci-lint action.
- `e2e`: `task e2e`; uploads `screenshots` (always, 14 days) and the
  `playwright-report` (on failure, 7 days).
- `docker`: `task docker VERSION=<sha>`, then `docker compose config -q` with
  dummy `DOMAIN`/`ACME_EMAIL` to validate `compose.yaml`.

Actions are pinned by tag, not by SHA (accepted risk).

## Gotchas

- `/tmp` may be quota-limited or a small tmpfs. If `go test` fails with "disk
  quota exceeded"/"no space", use `GOTMPDIR=~/.cache/gotmp task test`.
- Taskfile YAML: commands containing `{{…}}` must be block-list items, not flow
  sequences (`[...]`).
- Never run `docker image prune` on a shared machine; and do not take down
  someone's running compose stack (it holds `:80`/`:443`).
- Kill a stray dev server by port (`fuser -k 18080/tcp`), not `pkill -f`.
- Playwright stability checks fail on hover transforms/animations on clickable
  elements: animate with `box-shadow`/opacity there.
- `#board` must not be `display:flex; flex-direction:column` (grid collapses).
- Changing the inline script in `base.html`: no template actions inside it
  (the CSP hash is of the raw source); see
  [architecture.md](architecture.md#content-security-policy).
- After a rebase-merge, local `main` is stale. `git fetch origin` and branch from
  `origin/main`.
- A local `.env` (copied from `.env.example`) is git- and docker-ignored.
- Migrations are append-only: add `internal/store/migrations/000N_name.sql`;
  never edit one that has been released.
