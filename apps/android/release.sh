#!/bin/sh
# Builds the Android app at git HEAD and publishes it to the hub, where
# phones pick it up (docs/deploy.md §3.1). The build happens in a worktree
# of its own under $BONFIRE_ANDROID_CACHE, so uncommitted work in this
# checkout, yours or anyone else's, stays out of the release.
#
# Needs JAVA_HOME, ANDROID_HOME, Node.js/npm, the signing key in
# ~/.gradle/gradle.properties, and the command-line client paired with the
# hub as an owner.
set -eu

repo=$(git -C "$(dirname "$0")" rev-parse --show-toplevel)
caches=$HOME/Library/Caches
[ -d "$caches" ] || caches=${XDG_CACHE_HOME:-$HOME/.cache}
cache=${BONFIRE_ANDROID_CACHE:-$caches/bonfire-android}
src=$cache/src

if [ ! -e "$src/.git" ]; then
  rm -rf "$src"
  git -C "$repo" worktree prune
  mkdir -p "$cache"
  git -C "$repo" worktree add --detach -q "$src" HEAD
else
  git -C "$src" checkout --detach -q "$(git -C "$repo" rev-parse HEAD)"
fi
# Your Firebase project (not committed): without it, no pushes.
if [ -f "$repo/apps/android/app/google-services.json" ]; then
  cp "$repo/apps/android/app/google-services.json" "$src/apps/android/app/"
else
  echo "warning: no apps/android/app/google-services.json; this build gets no pushes" >&2
fi

cd "$src/apps/android"
./gradlew -q assembleRelease
version=$(sed -n 's/^ *versionName = "\(.*\)"/\1/p' app/build.gradle.kts)
cd "$src"
go run ./cmd/bonfire release -version "$version" \
  -build "$(git rev-list --count HEAD)" -commit "$(git rev-parse --short HEAD)" \
  android apps/android/app/build/outputs/apk/release/app-release.apk
