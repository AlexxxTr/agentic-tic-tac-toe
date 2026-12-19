.PHONY: run test lint fmt docker e2e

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
