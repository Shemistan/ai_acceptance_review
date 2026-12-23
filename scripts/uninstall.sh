#!/bin/sh
set -eu
action=uninstall
. "$(dirname "$0")/paths.sh"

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
