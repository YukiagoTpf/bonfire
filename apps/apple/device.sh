#!/bin/sh
# Installs Bonfire on your own iPhone and iPad over Wi-Fi, signed with a
# free Personal Team while a paid account is pending (docs/m2.md). Such an
# install works for 7 days; `refresh` renews it in time.
#
#   device.sh release   build git HEAD and install it
#   device.sh refresh   reinstall where the install expires within two
#                       days or is not the last release
#   device.sh agent     run `refresh` every 6 hours (a LaunchAgent)
#   device.sh unagent   remove that LaunchAgent
#
# Devices are the iPhones and iPads paired with Xcode (once, over USB)
# that are in reach. Builds happen in a worktree of their own under
# $BONFIRE_IOS_CACHE (default ~/Library/Caches/bonfire-ios), so work in
# progress never reaches the phone.
set -eu

repo=$(git -C "$(dirname "$0")" rev-parse --show-toplevel)
cache=${BONFIRE_IOS_CACHE:-$HOME/Library/Caches/bonfire-ios}
src=$cache/src
app=$cache/build/Build/Products/Release-iphoneos/Bonfire.app
profiles="$HOME/Library/Developer/Xcode/UserData/Provisioning Profiles"
label=bonfire.ios-refresh
plist=$HOME/Library/LaunchAgents/$label.plist
renew_days=3  # a fresh profile when the cached one has less left
reinstall_days=2

log() { echo "$(date '+%F %T') $*"; }
now() { date +%s; }

# epoch <ISO date>: seconds since 1970.
epoch() { date -j -u -f '%Y-%m-%dT%H:%M:%SZ' "$1" +%s; }

# profile_field <file> <key>
profile_field() { security cms -D -i "$1" 2>/dev/null | plutil -extract "$2" raw -o - - 2>/dev/null; }

setting() { sed -n "s/^ *$1 *= *//p" "$src/apps/apple/Signing.xcconfig" | tail -1; }

# devices: the UDIDs of paired iPhones and iPads in reach.
devices() {
  out=$(mktemp)
  xcrun devicectl list devices --quiet --json-output "$out" >/dev/null 2>&1 || true
  jq -r '.result.devices[]? | select(.hardwareProperties.reality == "physical"
      and .hardwareProperties.platform == "iOS"
      and .connectionProperties.pairingState == "paired"
      and .connectionProperties.tunnelState != "unavailable") | .hardwareProperties.udid' "$out" 2>/dev/null || true
  rm -f "$out"
}

# checkout <commit>: the build worktree at commit, with the signing
# settings (not committed) copied in.
checkout() {
  if [ ! -e "$src/.git" ]; then
    rm -rf "$src"
    git -C "$repo" worktree prune
    mkdir -p "$cache"
    git -C "$repo" worktree add --detach -q "$src" "$1"
  else
    git -C "$src" checkout --detach -q "$1"
  fi
  if [ ! -f "$repo/apps/apple/Signing.xcconfig" ]; then
    echo "apps/apple/Signing.xcconfig is missing: copy Signing.example.xcconfig and fill in your team" >&2
    exit 1
  fi
  cp "$repo/apps/apple/Signing.xcconfig" "$src/apps/apple/"
}

# renew: drop cached profiles for the app that run out soon, so that Xcode
# fetches a fresh one (7 days from now) for the next build.
renew() {
  id="$(setting DEVELOPMENT_TEAM).$(setting BONFIRE_BUNDLE_ID)"
  limit=$(( $(now) + renew_days * 86400 ))
  for f in "$profiles"/*.mobileprovision; do
    [ -f "$f" ] || continue
    [ "$(profile_field "$f" Entitlements.application-identifier)" = "$id" ] || continue
    exp=$(profile_field "$f" ExpirationDate) || continue
    if [ "$(epoch "$exp")" -lt "$limit" ]; then
      log "profile $(basename "$f") runs out $exp; getting a new one"
      rm -f "$f"
    fi
  done
}

# build <udid>: build the worktree for a device, registering it with the
# team if it is new. The compiler's output goes to build.log.
build() {
  renew
  if ! (cd "$src/apps/apple" && xcodegen generate --quiet && xcodebuild -quiet \
    -project Bonfire.xcodeproj -scheme Bonfire -configuration Release \
    -destination "id=$1" -derivedDataPath "$cache/build" \
    -allowProvisioningUpdates -allowProvisioningDeviceRegistration \
    CURRENT_PROJECT_VERSION="$(git -C "$src" rev-list --count HEAD)" build) >"$cache/build.log" 2>&1; then
    grep -E 'error|BUILD FAILED' "$cache/build.log" | tail -20
    return 1
  fi
}

# install <udid>: build, install and note what the device has.
install_on() {
  commit=$(git -C "$src" rev-parse --short HEAD)
  log "building $commit for $1"
  if ! build "$1"; then
    log "build for $1 failed; see $cache/build.log"
    return 1
  fi
  if ! xcrun devicectl device install app --quiet --device "$1" "$app" >/dev/null; then
    log "install on $1 failed (not in reach?)"
    return 1
  fi
  exp=$(profile_field "$app/embedded.mobileprovision" ExpirationDate)
  mkdir -p "$cache/installed"
  echo "$commit $(epoch "$exp")" >"$cache/installed/$1"
  log "installed $commit on $1, good until $exp"
}

release() {
  checkout "$(git -C "$repo" rev-parse HEAD)"
  found=
  failed=0
  for d in $(devices); do
    found=1
    install_on "$d" || failed=1
  done
  [ -n "$found" ] || log "no device in reach; \`refresh\` installs it later"
  return $failed
}

refresh() {
  if [ ! -e "$src/.git" ]; then
    log "nothing released yet"
    return 0
  fi
  commit=$(git -C "$src" rev-parse --short HEAD)
  limit=$(( $(now) + reinstall_days * 86400 ))
  failed=0
  for d in $(devices); do
    if [ -f "$cache/installed/$d" ]; then
      read -r have good_until <"$cache/installed/$d"
      [ "$have" = "$commit" ] && [ "$good_until" -gt "$limit" ] && continue
    fi
    install_on "$d" || failed=1
  done
  return $failed
}

agent() {
  mkdir -p "$cache" "$(dirname "$plist")"
  cat >"$plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>$label</string>
  <key>ProgramArguments</key>
  <array><string>/bin/sh</string><string>$repo/apps/apple/device.sh</string><string>refresh</string></array>
  <key>EnvironmentVariables</key>
  <dict><key>PATH</key><string>$PATH</string></dict>
  <key>StartInterval</key><integer>21600</integer>
  <key>RunAtLoad</key><true/>
  <key>StandardOutPath</key><string>$cache/refresh.log</string>
  <key>StandardErrorPath</key><string>$cache/refresh.log</string>
</dict>
</plist>
EOF
  launchctl bootout "gui/$(id -u)/$label" 2>/dev/null || true
  launchctl bootstrap "gui/$(id -u)" "$plist"
  echo "refreshing every 6 hours; log: $cache/refresh.log"
}

unagent() {
  launchctl bootout "gui/$(id -u)/$label" 2>/dev/null || true
  rm -f "$plist"
}

case "${1:-}" in
release | refresh | agent | unagent) "$1" ;;
*)
  sed -n '2,17s/^# \{0,1\}//p' "$0" >&2
  exit 2
  ;;
esac
