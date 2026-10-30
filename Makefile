# Common tasks. Generated protocol code is committed, so `go build` works
# without buf; run `make proto` after editing proto/.

.PHONY: all build test lint proto

all: lint test build

build:
	go build -o bin/ ./cmd/...

test:
	go test -race ./...

lint:
	go vet ./...
	buf lint

proto:
	buf generate
	buf lint
