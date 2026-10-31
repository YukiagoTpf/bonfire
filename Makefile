# Common tasks. Generated protocol code is committed, so `go build` works
# without buf; run `make proto` after editing proto/.

.PHONY: all build build-linux build-windows test lint proto ios ios-test release-android release-ios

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

# The iPhone and iPad app (apps/apple; needs Xcode and XcodeGen, docs/m2.md).
# The Xcode project is generated, so these work from a fresh clone.
IOS_SIM ?= iPhone 18 Pro
IOS_BUILD := cd apps/apple && (test -f Signing.xcconfig || cp Signing.example.xcconfig Signing.xcconfig) \
	&& xcodegen generate --quiet && xcodebuild -project Bonfire.xcodeproj -scheme Bonfire -derivedDataPath build

ios:
	$(IOS_BUILD) -sdk iphonesimulator build

ios-test:
	$(IOS_BUILD) -destination 'platform=iOS Simulator,name=$(IOS_SIM)' -only-testing:BonfireTests test

# App updates (docs/architecture.md §14.3). Both build the last commit in
# a worktree of their own: what is not committed is not released.
#
# release-android: a shrunk, signed APK published to the hub, where phones
# pick it up (docs/deploy.md §3.1).
release-android:
	apps/android/release.sh

# release-ios: until the paid developer account is through, straight onto
# the iPhones and iPads in Wi-Fi reach, with a free signature (docs/m2.md).
release-ios:
	apps/apple/device.sh release
