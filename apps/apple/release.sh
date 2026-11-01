#!/bin/sh
# Builds the iPhone and iPad app at git HEAD as an Ad Hoc package (signed
# for a year with the paid developer account) and publishes it to the hub,
# where the app installs it from anywhere (docs/architecture.md §14.3).
# Devices in Wi-Fi reach of this Mac get it right away too.
#
# Only devices registered with the team can install it: connect a new one
# over USB, turn on Developer Mode, run `release.sh register`, then release
# again.
#
# The build happens in a worktree of its own under $BONFIRE_IOS_CACHE, so
# uncommitted work stays out of the release. Needs Xcode, XcodeGen,
# apps/apple/Signing.xcconfig (team and bundle id), and the command-line
# client paired with the hub as an owner.
#
#   release.sh            build, publish, install where in reach
#   release.sh publish    build and publish only: devices update from the hub
#   release.sh register   register the devices connected to this Mac
set -eu

repo=$(git -C "$(dirname "$0")" rev-parse --show-toplevel)
cache=${BONFIRE_IOS_CACHE:-$HOME/Library/Caches/bonfire-ios}
src=$cache/src

log() { echo "$(date '+%F %T') $*"; }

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

if [ ! -f "$repo/apps/apple/Signing.xcconfig" ]; then
  echo "apps/apple/Signing.xcconfig is missing: copy Signing.example.xcconfig and fill in your team" >&2
  exit 1
fi

# register: a development build for each connected device makes Xcode add
# it to the team, so that the next Ad Hoc profile includes it.
if [ "${1:-}" = register ]; then
  cd "$repo/apps/apple"
  xcodegen generate --quiet
  for d in $(devices); do
    log "registering $d"
    xcodebuild -quiet -project Bonfire.xcodeproj -scheme Bonfire -destination "id=$d" \
      -derivedDataPath "$cache/register" -allowProvisioningUpdates -allowProvisioningDeviceRegistration build
  done
  exit 0
fi

if [ ! -e "$src/.git" ]; then
  rm -rf "$src"
  git -C "$repo" worktree prune
  mkdir -p "$cache"
  git -C "$repo" worktree add --detach -q "$src" HEAD
else
  git -C "$src" checkout --detach -q "$(git -C "$repo" rev-parse HEAD)"
fi
cp "$repo/apps/apple/Signing.xcconfig" "$src/apps/apple/"

team=$(sed -n 's/^ *DEVELOPMENT_TEAM *= *//p' "$src/apps/apple/Signing.xcconfig" | tail -1)
build=$(git -C "$src" rev-list --count HEAD)
commit=$(git -C "$src" rev-parse --short HEAD)
version=$(sed -n 's/^ *MARKETING_VERSION: *"\(.*\)"/\1/p' "$src/apps/apple/project.yml")
archive=$cache/Bonfire.xcarchive
export=$cache/export

log "building $commit ($build)"
cd "$src/apps/apple"
xcodegen generate --quiet
rm -rf "$archive" "$export"
if ! xcodebuild -quiet -project Bonfire.xcodeproj -scheme Bonfire -configuration Release \
  -destination generic/platform=iOS -archivePath "$archive" -allowProvisioningUpdates \
  CURRENT_PROJECT_VERSION="$build" archive >"$cache/build.log" 2>&1; then
  grep -E 'error|ARCHIVE FAILED' "$cache/build.log" | tail -20
  exit 1
fi
cat >"$cache/export.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>method</key><string>release-testing</string>
  <key>teamID</key><string>$team</string>
  <key>signingStyle</key><string>automatic</string>
  <key>thinning</key><string>&lt;none&gt;</string>
</dict>
</plist>
EOF
if ! xcodebuild -exportArchive -archivePath "$archive" -exportPath "$export" \
  -exportOptionsPlist "$cache/export.plist" -allowProvisioningUpdates >>"$cache/build.log" 2>&1; then
  grep -E 'error|EXPORT FAILED' "$cache/build.log" | tail -20
  exit 1
fi
ipa=$(ls "$export"/*.ipa | head -1)

cd "$src"
go run ./cmd/bonfire release -version "$version" -build "$build" -commit "$commit" ios "$ipa"

[ "${1:-}" = publish ] && exit 0
for d in $(devices); do
  if xcrun devicectl device install app --quiet --device "$d" "$ipa" >/dev/null 2>&1; then
    log "installed $commit on $d"
  else
    log "not installed on $d (not in reach, or Developer Mode is off); it updates from the hub"
  fi
done
