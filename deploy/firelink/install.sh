#!/bin/sh
# Installs firelink, the Bonfire hub, on a Linux server, or upgrades it
# (docs/deploy.md §1, §8). As root:
#
#   curl -fsSL https://github.com/YukiagoTpf/bonfire/releases/latest/download/install.sh | sh
#
# It downloads a release, checks the files against SHA256SUMS and, with
# OpenSSL 3 or later, SHA256SUMS.sig against the project's release key.
# Then:
#   - the first time, it installs /usr/local/bin/firelink and runs
#     `firelink setup`, which asks a few questions; arguments after
#     `sh -s --` go to it;
#   - once set up (/etc/firelink/config.toml is there), it publishes the
#     release's bonfire, holder and desktop builds, replaces the program (the old one stays as
#     firelink.old) and restarts the hub.
#
# Environment:
#   BONFIRE_VERSION        a release tag to install instead of the latest
#   BONFIRE_DOWNLOAD_URL   where the release's files are, instead of GitHub
#   BONFIRE_RELEASE_PUBKEY the release key (base64 ed25519), for forks
#
# For tests only:
#   BONFIRE_INSTALL_ROOT       a directory standing in for /; the script
#                              then runs everything as the current user
#   BONFIRE_INSTALL_SYSTEMCTL  a command standing in for systemctl
#   BONFIRE_INSTALL_UNAME      "<os> <machine>" instead of uname -s, -m
#
# Everything is in functions called on the last line, so a download cut
# short runs nothing.

set -eu

REPO_URL=https://github.com/YukiagoTpf/bonfire
# The project's release key: raw ed25519, base64 (internal/dist/sign.go).
RELEASE_PUBKEY=hz0TqjXCrUNdDrvNhLVIY2pkzycbLARkskZiL6N5rxM=

say() { printf '%s\n' "$*"; }
warn() { printf 'warning: %s\n' "$*" >&2; }
die() {
	printf 'install.sh: %s\n' "$*" >&2
	exit 1
}

detect_platform() {
	# shellcheck disable=SC2046
	set -- ${BONFIRE_INSTALL_UNAME:-$(uname -s) $(uname -m)}
	case $1 in
	Linux) ;;
	*) die "firelink, the hub, runs on Linux (amd64, arm64) only, not on $1. The machines that run agents get bonfire from the hub: add them from the app (docs/deploy.md §2)." ;;
	esac
	case $2 in
	x86_64 | amd64) ARCH=amd64 ;;
	aarch64 | arm64) ARCH=arm64 ;;
	*) die "firelink is built for Linux on amd64 and arm64 only, not on $2" ;;
	esac
}

check_root() {
	ROOT=${BONFIRE_INSTALL_ROOT:-}
	SYSTEMCTL=${BONFIRE_INSTALL_SYSTEMCTL:-systemctl}
	if [ -z "$ROOT" ] && [ "$(id -u)" != 0 ]; then
		die "run as root: curl -fsSL <address>/install.sh | sudo sh"
	fi
	BIN=$ROOT/usr/local/bin
	CONFIG=$ROOT/etc/firelink/config.toml
}

# fetch <url> <file>
fetch() {
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL --retry 3 -o "$2" "$1" </dev/null
	elif command -v wget >/dev/null 2>&1; then
		wget -q -O "$2" "$1" </dev/null
	else
		die "needs curl or wget"
	fi
}

# sha256 <file>: the file's SHA-256 in lowercase hex.
sha256() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | cut -d ' ' -f 1
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | cut -d ' ' -f 1
	elif command -v openssl >/dev/null 2>&1; then
		openssl dgst -sha256 -r "$1" | cut -d ' ' -f 1
	else
		die "needs sha256sum, shasum or openssl"
	fi
}

# download fetches the release into DIST and checks every file against
# SHA256SUMS: the hub for this architecture, every bonfire, holder and
# desktop package, dist.json, the unit and the config example.
download() {
	base=${BONFIRE_DOWNLOAD_URL:-}
	if [ -z "$base" ] && [ -n "${BONFIRE_VERSION:-}" ]; then
		base=$REPO_URL/releases/download/$BONFIRE_VERSION
	elif [ -z "$base" ]; then
		base=$REPO_URL/releases/latest/download
	fi
	base=${base%/}
	# firelink reads it as its own user, so not under root's TMPDIR.
	DIST=$(mktemp -d /tmp/firelink-install.XXXXXX)
	trap 'rm -rf "$DIST"' EXIT
	trap 'exit 130' INT TERM HUP
	chmod 755 "$DIST"

	say "Downloading the release from $base"
	fetch "$base/SHA256SUMS" "$DIST/SHA256SUMS" ||
		die "could not download $base/SHA256SUMS (BONFIRE_VERSION names a release tag, e.g. dist-1234)"
	fetch "$base/SHA256SUMS.sig" "$DIST/SHA256SUMS.sig" ||
		die "could not download $base/SHA256SUMS.sig: this release is not signed"
	n=0
	while read -r sum name; do
		[ -n "$sum" ] || continue
		name=${name#\*}
		case $name in
		"" | .* | */* | *[!A-Za-z0-9._-]*) die "SHA256SUMS lists an odd file name: $name" ;;
		firelink-linux-"$ARCH" | bonfire-* | holder-* | desktop-darwin-arm64.zip | desktop-windows-amd64.exe | dist.json | firelink.service | config.example.toml) ;;
		*) continue ;;
		esac
		fetch "$base/$name" "$DIST/$name" || die "could not download $base/$name"
		want=$(printf '%s' "$sum" | tr 'A-F' 'a-f')
		[ "$(sha256 "$DIST/$name")" = "$want" ] ||
			die "$name does not match SHA256SUMS: the download is damaged or was changed"
		chmod 644 "$DIST/$name"
		n=$((n + 1))
	done <"$DIST/SHA256SUMS"
	[ -f "$DIST/firelink-linux-$ARCH" ] || die "the release has no firelink-linux-$ARCH"
	[ -f "$DIST/dist.json" ] || die "the release has no dist.json"
	chmod 755 "$DIST/firelink-linux-$ARCH"
	say "Checked $n files against SHA256SUMS."
}

# verify_signature checks SHA256SUMS.sig with OpenSSL 3 or later, the
# first with ed25519 for raw input. Without it the sha256 check stands
# alone here; firelink still checks the signature before it publishes
# the bonfire and holder builds.
verify_signature() {
	key=${BONFIRE_RELEASE_PUBKEY:-$RELEASE_PUBKEY}
	v=
	if command -v openssl >/dev/null 2>&1; then
		v=$(openssl version 2>/dev/null || true)
	fi
	case $v in
	"OpenSSL "[3-9].* | "OpenSSL "[1-9][0-9].*) ;;
	*)
		warn "no OpenSSL 3 or later here, so the downloads were checked against SHA256SUMS only, not its signature."
		warn "firelink checks the signature before it publishes the bonfire and holder builds. To check firelink itself by hand,"
		warn "download firelink-linux-$ARCH and run: gh attestation verify firelink-linux-$ARCH -R YukiagoTpf/bonfire"
		return 0
		;;
	esac
	# A raw ed25519 key as SubjectPublicKeyInfo: a fixed 12-byte prefix,
	# which is 16 base64 characters, before the key.
	printf '%s\n' "-----BEGIN PUBLIC KEY-----" "MCowBQYDK2VwAyEA$key" "-----END PUBLIC KEY-----" >"$DIST/.release-key.pem"
	openssl pkeyutl -verify -pubin -inkey "$DIST/.release-key.pem" -rawin \
		-in "$DIST/SHA256SUMS" -sigfile "$DIST/SHA256SUMS.sig" >/dev/null 2>&1 ||
		die "SHA256SUMS.sig does not match the Bonfire release key; not installing"
	rm -f "$DIST/.release-key.pem"
	say "Checked the signature of SHA256SUMS."
}

# as_firelink runs a command as the hub's user.
as_firelink() {
	if [ -n "$ROOT" ]; then
		"$@"
	elif command -v runuser >/dev/null 2>&1; then
		runuser -u firelink -- "$@"
	elif command -v sudo >/dev/null 2>&1; then
		sudo -u firelink -- "$@"
	else
		die "needs runuser or sudo to run firelink as its user"
	fi
}

# stage puts the new program beside the old one as firelink.new.
stage() {
	mkdir -p "$BIN"
	cp "$DIST/firelink-linux-$ARCH" "$BIN/firelink.new"
	chmod 755 "$BIN/firelink.new"
}

# activate replaces the program with firelink.new, keeping the old one.
activate() {
	if [ -f "$BIN/firelink" ]; then
		cp -p "$BIN/firelink" "$BIN/firelink.old"
	fi
	mv -f "$BIN/firelink.new" "$BIN/firelink"
}

first_install() {
	stage
	activate
	say "Installed $BIN/firelink. Setting up the hub (firelink setup):"
	if (exec </dev/tty) 2>/dev/null; then
		"$BIN/firelink" setup -dist "$DIST" "$@" </dev/tty ||
			die "firelink setup did not finish; run this script again when the problem is fixed"
	else
		warn "no terminal to ask on; firelink setup takes its answers from arguments (curl … | sh -s -- -y …)"
		"$BIN/firelink" setup -dist "$DIST" "$@" </dev/null ||
			die "firelink setup did not finish; run this script again when the problem is fixed"
	fi
}

upgrade() {
	say "firelink is set up here ($CONFIG); upgrading."
	if [ -f "$BIN/firelink" ] && [ "$(sha256 "$BIN/firelink")" = "$(sha256 "$DIST/firelink-linux-$ARCH")" ]; then
		say "firelink is this release already; publishing its client builds only."
		as_firelink "$BIN/firelink" release -config "$CONFIG" "$DIST" ||
			die "firelink release failed"
		return 0
	fi
	stage
	# The new program publishes the builds, checking them as it will; the
	# running hub takes them without a restart.
	as_firelink "$BIN/firelink.new" release -config "$CONFIG" "$DIST" || {
		rm -f "$BIN/firelink.new"
		die "firelink release failed; firelink was left as it was"
	}
	activate
	say "Restarting firelink (the old program stays as $BIN/firelink.old)."
	$SYSTEMCTL restart firelink || die "systemctl restart firelink failed; see journalctl -u firelink"
	unit=$ROOT/etc/systemd/system/firelink.service
	if [ -f "$unit" ] && [ -f "$DIST/firelink.service" ] && ! cmp -s "$DIST/firelink.service" "$unit"; then
		cp "$DIST/firelink.service" "$ROOT/etc/firelink/firelink.service.new"
		say "The release's systemd unit differs from $unit; it is in /etc/firelink/firelink.service.new."
		say "To take it: install -m 644 /etc/firelink/firelink.service.new $unit && systemctl daemon-reload && systemctl restart firelink"
	fi
}

main() {
	detect_platform
	check_root
	download
	verify_signature
	if [ -f "$CONFIG" ]; then
		upgrade
	else
		first_install "$@"
	fi
	say "Done: $("$BIN/firelink" version)."
}

main "$@"
