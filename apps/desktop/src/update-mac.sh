set -eu

pid=$1
target=$2
stage=$3
download=$4
profile=$5
previous=$stage/previous.app

case "$pid" in ''|*[!0-9]*) exit 1 ;; esac
[ "$pid" -gt 1 ] || exit 1

cleanup() {
    /bin/rm -rf "$stage" "$download"
}

open_app() {
    /usr/bin/open "$target" --args "--user-data-dir=$profile"
}

reopen_previous() {
    echo "Desktop update failed, restoring the previous app."
    if [ ! -e "$target" ] && /bin/mv "$previous" "$target"; then
        cleanup
        open_app
    else
        echo "Could not restore the previous app at $target. It remains in $previous."
    fi
    exit 1
}

waited=0
while kill -0 "$pid" 2>/dev/null; do
    if [ "$waited" -ge 60 ]; then
        echo "Desktop update timed out waiting for the app to quit."
        cleanup
        exit 1
    fi
    /bin/sleep 1
    waited=$((waited + 1))
done

if ! /bin/mv "$target" "$previous"; then
    echo "Could not move the installed app. Leaving it in place."
    cleanup
    open_app
    exit 1
fi
if [ -e "$target" ] || ! /bin/mv "$stage/Bonfire.app" "$target"; then
    reopen_previous
fi
if ! open_app; then
    /bin/mv "$target" "$stage/failed.app" || exit 1
    reopen_previous
fi
cleanup
