.PHONY: run test lint fmt docker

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
