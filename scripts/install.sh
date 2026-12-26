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
    printf '%s\n' "$cli" > "$stage/taskcheck/scripts/cli-path"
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
if [ "$with_claude" = yes ]; then
    install_plugin claude "$plugins/claude/taskcheck"
    mkdir -p "$plugins/claude/.claude-plugin"
    cat > "$plugins/claude/.claude-plugin/marketplace.json" <<'JSON'
{
  "name": "taskcheck-local",
  "owner": {"name": "TaskCheck"},
  "plugins": [{"name": "taskcheck", "source": "./taskcheck"}]
}
JSON
    if command -v claude >/dev/null 2>&1; then
        if [ ! -f "$plugins/claude/.market" ]; then
            claude plugin marketplace add "$plugins/claude" --scope user
            : > "$plugins/claude/.market"
        fi
        if [ -f "$plugins/claude/.registered" ]; then
            claude plugin marketplace update "$market"
            claude plugin update "$plugin" --scope user
        else
            claude plugin install "$plugin" --scope user
            : > "$plugins/claude/.registered"
        fi
    fi
fi
if [ "$with_codex" = yes ]; then
    install_plugin codex "$plugins/codex/taskcheck"
    if command -v codex >/dev/null 2>&1; then
        if [ ! -f "$plugins/codex/.market" ]; then
            codex plugin marketplace add "$plugins/codex/taskcheck"
            : > "$plugins/codex/.market"
        fi
        # Codex caches local plugins and has no plugin update command.
        if [ -f "$plugins/codex/.registered" ]; then
            codex plugin remove "$plugin"
            rm "$plugins/codex/.registered"
        fi
        codex plugin add "$plugin"
        : > "$plugins/codex/.registered"
    fi
fi
printf 'Installed %s\n' "$cli"
