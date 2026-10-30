# Common tasks. Generated protocol code is committed, so `go build` works
# without buf; run `make proto` after editing proto/.

.PHONY: all build build-linux build-windows test lint proto

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X github.com/YukiagoTpf/bonfire/internal/version.Version=$(VERSION)

all: lint test build

build:
	go build -ldflags "$(LDFLAGS)" -o bin/ ./cmd/...

# Linux binaries for servers: bin/linux-amd64/, bin/linux-arm64/.
build-linux:
	GOOS=linux GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o bin/linux-amd64/ ./cmd/...
	GOOS=linux GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o bin/linux-arm64/ ./cmd/...

# Windows: bin/windows-amd64/bonfire.exe (the hub does not run there), and
# bonfire-linux beside it for `bonfire wsl install`.
build-windows:
	GOOS=windows GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o bin/windows-amd64/ ./cmd/bonfire
	GOOS=linux GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o bin/windows-amd64/bonfire-linux ./cmd/bonfire

test:
	go test -race ./...

lint:
	go vet ./...
	buf lint

proto:
	buf generate
	buf lint
