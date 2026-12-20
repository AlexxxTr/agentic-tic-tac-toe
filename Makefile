.PHONY: run test lint fmt docker e2e screenshots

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
