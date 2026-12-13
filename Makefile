# Common tasks. Generated protocol code is committed, so `go build` works
# without buf; run `make proto` after editing proto/.

.PHONY: all build build-linux build-windows dist test e2e lint proto ios ios-test release-android release-ios web-deps web-lint web-check web-scan
.PHONY: desktop desktop-deps desktop-check desktop-daemon-mac desktop-daemon-win desktop-package-mac desktop-package-win desktop-smoke-mac
.PHONY: android-smoke desktop-update-smoke-mac ios-ui-test copy-check parity-check

VERSION ?= $(shell git describe --always --dirty 2>/dev/null || echo dev)
BUILD ?= $(shell git rev-list --count HEAD 2>/dev/null)
LDFLAGS := -X github.com/YukiagoTpf/bonfire/internal/version.Version=$(VERSION) -X github.com/YukiagoTpf/bonfire/internal/version.Build=$(BUILD)
# Release keys the programs trust (docs/deploy.md §8): base64 ed25519
# public keys, comma-separated. Empty keeps the project's key; a fork sets
# its own.
RELEASE_PUBKEYS ?=
ifneq ($(RELEASE_PUBKEYS),)
LDFLAGS += -X github.com/YukiagoTpf/bonfire/internal/dist.releaseKeys=$(RELEASE_PUBKEYS)
endif
# Where firelink looks for newer releases of itself (docs/deploy.md §1.4);
# a fork builds in its own, e.g. UPDATE_URL=https://github.com/<you>/bonfire/releases/latest/download.
ifneq ($(UPDATE_URL),)
LDFLAGS += -X github.com/YukiagoTpf/bonfire/internal/hubupdate.DefaultURL=$(UPDATE_URL)
endif

all: lint test build

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/ ./cmd/...

# Linux binaries for servers: bin/linux-amd64/, bin/linux-arm64/.
build-linux:
	GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/linux-amd64/ ./cmd/...
	GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/linux-arm64/ ./cmd/...

# Windows: bonfire.exe and bonfire-holder.exe (the hub does not run there),
# plus Linux bonfire and holder builds for `bonfire wsl install`.
build-windows:
	GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/windows-amd64/ ./cmd/bonfire
	GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/windows-amd64/ ./cmd/bonfire-holder
	GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/windows-amd64/bonfire-linux ./cmd/bonfire
	GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/windows-amd64/holder-linux ./cmd/bonfire-holder

# Everything a new network needs, in dist/<version>/ with SHA256SUMS: the
# hub for Linux, bonfire and holder for every system (docs/deploy.md §6).
# WITH_DESKTOP=1 adds both desktop packages; the macOS one is signed and
# notarized when the Mac has the identity (see desktop-package-mac). Signed
# with the key at BONFIRE_SIGNING_KEY when it is there (docs/deploy.md §8).
DIST := dist/$(VERSION)
BONFIRE_SIGNING_KEY ?= $(HOME)/.config/bonfire/secrets/release-signing-ed25519.pem
DESKTOP_ARCHIVES := desktop-darwin-arm64.zip desktop-windows-amd64.exe
dist:
	node scripts/check-parity.mjs --dist
	mkdir -p $(DIST)
	rm -f $(DIST)/SHA256SUMS.sig
	rm -f $(DIST)/bonfire-holder-* $(DIST)/holder-*
	rm -f $(addprefix $(DIST)/,$(DESKTOP_ARCHIVES))
	GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST)/firelink-linux-amd64 ./cmd/firelink
	GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST)/firelink-linux-arm64 ./cmd/firelink
	GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST)/bonfire-darwin-arm64 ./cmd/bonfire
	GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST)/bonfire-darwin-amd64 ./cmd/bonfire
	GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST)/bonfire-linux-amd64 ./cmd/bonfire
	GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST)/bonfire-linux-arm64 ./cmd/bonfire
	GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST)/bonfire-windows-amd64.exe ./cmd/bonfire
	GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST)/holder-darwin-arm64 ./cmd/bonfire-holder
	GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST)/holder-darwin-amd64 ./cmd/bonfire-holder
	GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST)/holder-linux-amd64 ./cmd/bonfire-holder
	GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST)/holder-linux-arm64 ./cmd/bonfire-holder
	GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST)/holder-windows-amd64.exe ./cmd/bonfire-holder
	cp deploy/firelink/firelink.service deploy/firelink/config.example.toml $(DIST)/
ifeq ($(WITH_DESKTOP),1)
	$(MAKE) desktop-package-mac BUILD="$(BUILD)" VERSION="$(VERSION)"
	$(MAKE) desktop-package-win BUILD="$(BUILD)" VERSION="$(VERSION)"
	cp "$(DESKTOP)/release/Bonfire-Desktop-$(DESKTOP_VERSION)-mac-arm64.zip" $(DIST)/desktop-darwin-arm64.zip
	cp "$(DESKTOP)/release/Bonfire-Desktop-$(DESKTOP_VERSION)-win-x64.exe" $(DIST)/desktop-windows-amd64.exe
	printf '{"version": "%s", "build": %s, "commit": "%s", "desktop_version": "%s"}\n' "$(VERSION)" "$(BUILD)" "$$(git rev-parse --short HEAD)" "$(DESKTOP_VERSION)" > $(DIST)/dist.json
else
	printf '{"version": "%s", "build": %s, "commit": "%s"}\n' "$(VERSION)" "$(BUILD)" "$$(git rev-parse --short HEAD)" > $(DIST)/dist.json
endif
	cd $(DIST) && shasum -a 256 firelink-* bonfire-* holder-* firelink.service config.example.toml dist.json $(if $(filter 1,$(WITH_DESKTOP)),$(DESKTOP_ARCHIVES)) > SHA256SUMS
	@if [ -f "$(BONFIRE_SIGNING_KEY)" ]; then \
		go run -ldflags "$(LDFLAGS)" ./tools/releasekey sign "$(BONFIRE_SIGNING_KEY)" $(DIST); \
	else \
		echo "warning: no signing key at $(BONFIRE_SIGNING_KEY); $(DIST) is not signed, and hubs and daemons refuse it (docs/deploy.md §8)" >&2; \
	fi

test:
	go test -race -timeout 30m $(if $(TEST_COUNT),-count=$(TEST_COUNT)) ./...

e2e:
	go test -race -timeout 2m -count=$(or $(TEST_COUNT),1) -run '^TestCoreE2E' ./internal/daemon

lint: web-lint
	go vet ./...
	buf lint

# The web client (apps/web, docs/web-ui.md); needs Node 24 or later.
# web-deps installs node_modules when the lock file is newer.
WEB := apps/web
web-deps:
	@cd $(WEB) && if [ ! -f node_modules/.package-lock.json ] || [ package-lock.json -nt node_modules/.package-lock.json ]; then \
		npm ci --no-audit --no-fund; \
	fi

web-lint: web-deps
	cd $(WEB) && npm run lint

copy-check: web-deps
	node --test scripts/copy.test.mjs
	node scripts/check-copy.mjs

parity-check: web-deps
	node --test scripts/parity.test.mjs
	node scripts/check-parity.mjs

# Type check, lint, unit tests (with the lint rules' reverse tests), the
# production and preview builds, and the check that the production build
# has no gallery or fixtures.
web-check: copy-check parity-check
	cd $(WEB) && npm run check

# The gallery scan in a headless browser (docs/web-ui.md section 7): every
# state at three widths, light and dark, on its own port. Screenshot
# baselines (not in git) are compared where they exist; UPDATE_BASELINES=1
# rewrites them.
web-scan: web-deps
	cd $(WEB) && npx playwright install chromium && npm run scan

# The desktop packages use the same renderer and independent package locks.
DESKTOP := apps/desktop
DESKTOP_VERSION = $(shell node -p "require('./$(DESKTOP)/package.json').version")
DESKTOP_DAEMON_MAC_DIR ?= $(DESKTOP)/resources/daemon-mac

desktop: web-deps
	cd $(WEB) && BONFIRE_VERSION=$(DESKTOP_VERSION) npm run build:desktop
	cd $(DESKTOP) && npm run prepare:ui

desktop-deps:
	@cd $(DESKTOP) && if [ ! -f node_modules/.package-lock.json ] || [ package-lock.json -nt node_modules/.package-lock.json ]; then \
		npm ci --no-audit --no-fund; \
	fi

desktop-check: desktop desktop-deps
	cd $(DESKTOP) && npm test

desktop-daemon-mac:
	mkdir -p "$(DESKTOP_DAEMON_MAC_DIR)"
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o "$(DESKTOP_DAEMON_MAC_DIR)/bonfire" ./cmd/bonfire
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o "$(DESKTOP_DAEMON_MAC_DIR)/bonfire-holder" ./cmd/bonfire-holder

desktop-daemon-win:
	mkdir -p $(DESKTOP)/resources/daemon-win
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DESKTOP)/resources/daemon-win/bonfire.exe ./cmd/bonfire
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DESKTOP)/resources/daemon-win/bonfire-holder.exe ./cmd/bonfire-holder
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DESKTOP)/resources/daemon-win/bonfire-linux ./cmd/bonfire
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DESKTOP)/resources/daemon-win/holder-linux ./cmd/bonfire-holder

# Signs with the first Developer ID Application identity in the login
# keychain (BONFIRE_MAC_SIGN_IDENTITY overrides), notarizes with the
# notarytool keychain profile BONFIRE_MAC_NOTARY_PROFILE (default
# bonfire-notary), staples, then checks the zip with codesign, stapler and
# spctl. BONFIRE_MAC_NOTARIZE=0 signs only. Without an identity it builds an
# ad-hoc test package and warns (docs/desktop.md section 6).
desktop-package-mac: desktop desktop-deps desktop-daemon-mac
	keys="$$(go run -ldflags "$(LDFLAGS)" ./tools/releasekey public-keys)" && cd $(DESKTOP) && \
		BONFIRE_DESKTOP_BUILD="$(BUILD)" BONFIRE_DESKTOP_RELEASE_KEYS="$$keys" ELECTRON_BUILDER_CACHE="$$PWD/.cache/builder-mac" npm run package:mac

desktop-package-win: desktop desktop-deps desktop-daemon-win
	keys="$$(go run -ldflags "$(LDFLAGS)" ./tools/releasekey public-keys)" && cd $(DESKTOP) && \
		BONFIRE_DESKTOP_BUILD="$(BUILD)" BONFIRE_DESKTOP_RELEASE_KEYS="$$keys" ELECTRON_BUILDER_CACHE="$$PWD/.cache/builder-win-mac" npm run package:win

# Run after packaging. The smoke test uses its own profile and Firelink stores.
desktop-smoke-mac: web-deps
	go build -o $(DESKTOP)/.cache/test/firelink ./cmd/firelink
	cd $(DESKTOP) && node scripts/smoke-mac.cjs

desktop-update-smoke-mac: desktop desktop-deps
	cd $(DESKTOP) && node scripts/smoke-update-mac.cjs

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

ios-test: parity-check
	python3 apps/apple/scripts/check-typography.py
	node scripts/check-copy.mjs --ios
	$(IOS_BUILD) -destination 'platform=iOS Simulator,name=$(IOS_SIM)' -only-testing:BonfireTests test

ios-ui-test:
	$(IOS_BUILD) -configuration Debug -destination 'platform=iOS Simulator,name=$(IOS_SIM)' \
		-parallel-testing-enabled NO -only-testing:BonfireUITests/DemoFlowTests test

android-smoke:
	python3 apps/android/scripts/smoke.py

# App updates (docs/architecture.md §14.3). Both build the last commit in
# a worktree of their own: what is not committed is not released.
#
# release-android: a shrunk, signed APK published to the hub, where phones
# pick it up (docs/deploy.md §3.1).
release-android:
	apps/android/release.sh

# release-ios: an Ad Hoc package published to the hub, where iPhones and
# iPads pick it up; devices in Wi-Fi reach get it right away (docs/m2.md).
release-ios:
	apps/apple/release.sh
