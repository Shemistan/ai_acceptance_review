#!/bin/sh
set -eu
umask 077
root=$(CDPATH='' cd "$(dirname "$0")/.." && pwd)
action=install
. "$root/scripts/paths.sh"

if [ -z "$binary" ]; then
    make -C "$root" build
    binary=$root/tmp/taskcheck
fi
[ -f "$binary" ] || fail "Missing binary: $binary"
mkdir -p "$prefix/bin"
stage=$(mktemp -d "$prefix/bin/.taskcheck.XXXXXX")
trap 'rm -rf "$stage"' 0
cp "$binary" "$stage/taskcheck"
chmod 755 "$stage/taskcheck"
mv -f "$stage/taskcheck" "$cli"
rmdir "$stage"
trap - 0

install_plugin() {
    [ -n "$2" ] || return 0
    parent=${2%/*}
    mkdir -p "$parent"
    stage=$(mktemp -d "$parent/.taskcheck.XXXXXX")
    trap 'rm -rf "$stage"' 0
    cp -R "$root/plugins/$1/taskcheck" "$stage/taskcheck"
    chmod 755 "$stage/taskcheck/scripts/host.sh"
    : > "$stage/taskcheck/.taskcheck-installed"
    if [ -d "$2" ]; then mv "$2" "$stage/previous"; fi
    if ! mv "$stage/taskcheck" "$2"; then
        if [ -d "$stage/previous" ]; then mv "$stage/previous" "$2"; fi
        exit 1
    fi
    rm -rf "$stage"
    trap - 0
}
install_plugin claude "$claude"
install_plugin codex "$codex"
printf 'Installed %s\n' "$cli"
