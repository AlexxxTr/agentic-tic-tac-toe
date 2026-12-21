.PHONY: run test lint fmt docker e2e screenshots update-htmx update-htmx-ws

# Vendored browser libraries (committed in internal/server/static). Update with
# e.g. `make update-htmx VERSION=2.0.12`; VERSION defaults to the latest
# release. Checksums are verified against the npm registry; commit the result.
VERSION ?= latest

run:
	go run ./cmd/server

test:
	go test -race ./...

lint:
	go vet ./...
	test -z "$$(gofmt -l .)"

fmt:
	gofmt -w .

docker:
	docker build -t tic-tac-toe .

e2e:
	cd e2e && npm ci && npx playwright install chromium && npx playwright test

# Only the screenshots spec; PNGs land in e2e/screenshots/.
screenshots:
	cd e2e && npm ci && npx playwright install chromium && npx playwright test screenshots

update-htmx:
	scripts/vendor-js.sh htmx.org $(VERSION) dist/htmx.min.js htmx

update-htmx-ws:
	scripts/vendor-js.sh htmx-ext-ws $(VERSION) dist/ws.min.js ws
