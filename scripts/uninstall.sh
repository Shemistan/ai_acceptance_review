#!/bin/sh
set -eu
action=uninstall
. "$(dirname "$0")/paths.sh"

remove_plugin() {
    dir=$plugins/$1
    if [ -f "$dir/.market" ]; then
        command -v "$1" >/dev/null 2>&1 || fail "Cannot unregister $1: CLI missing"
        if [ -f "$dir/.registered" ]; then
            case $1 in
                claude) claude plugin uninstall "$plugin" --scope user --keep-data ;;
                codex) codex plugin remove "$plugin" ;;
            esac
            rm "$dir/.registered"
        fi
        case $1 in
            claude) claude plugin marketplace remove "$market" --scope user ;;
            codex) codex plugin marketplace remove "$market" ;;
        esac
        rm "$dir/.market"
    fi
    if [ -f "$dir/taskcheck/.taskcheck-installed" ]; then
        rm -rf "$dir/taskcheck"
        if [ "$1" = claude ]; then
            rm -f "$dir/.claude-plugin/marketplace.json"
            rmdir "$dir/.claude-plugin" 2>/dev/null || :
        fi
        rmdir "$dir" 2>/dev/null || :
    fi
}
if [ "$with_claude" = yes ]; then remove_plugin claude; fi
if [ "$with_codex" = yes ]; then remove_plugin codex; fi
rmdir "$plugins" 2>/dev/null || :
rm -f "$cli"
for dest in "$claude" "$codex"; do
    if [ -n "$dest" ]; then rm -rf "$dest"; fi
done
if [ "$purge" = yes ]; then
    # Match store.Dir, independently of the installation prefix.
    case ${XDG_STATE_HOME:-} in
        /*) state=$XDG_STATE_HOME ;;
        *) state=$HOME/.local/state ;;
    esac
    rm -rf "$state/taskcheck"
fi
