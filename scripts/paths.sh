# Common options for install.sh and uninstall.sh. Only remove directories managed by this installation.
fail() { printf '%s\n' "$*" >&2; exit 2; }
absolute() {
    case $1 in
        /*) printf '%s\n' "$1" ;;
        ''|-*) fail "Expected a directory or file path" ;;
        *) printf '%s/%s\n' "$PWD" "$1" ;;
    esac
}

prefix=${HOME:?}/.local
with_claude=yes
with_codex=yes
claude=
codex=
binary=
purge=no
while [ "$#" -gt 0 ]; do
    case $1 in
        --no-claude) with_claude=no; shift; continue ;;
        --no-codex) with_codex=no; shift; continue ;;
        --purge-data)
            [ "$action" = uninstall ] || fail "Unexpected option: $1"
            purge=yes
            shift
            continue ;;
        --prefix|--claude-profile|--codex-profile|--binary)
            [ "$#" -ge 2 ] || fail "Missing value for $1"
            path=$(absolute "$2")
            case $1 in
                --prefix) prefix=$path ;;
                --claude-profile) claude=$path/plugins/taskcheck ;;
                --codex-profile) codex=$path/plugins/taskcheck ;;
                --binary)
                    [ "$action" = install ] || fail "Unexpected option: $1"
                    binary=$path ;;
            esac ;;
        *) fail "Unknown option: $1" ;;
    esac
    shift 2
done

[ -z "$claude" ] || [ "$claude" != "$codex" ] || fail "Use separate host profiles"
cli=$prefix/bin/taskcheck
[ ! -d "$cli" ] && [ ! -L "$cli" ] || fail "Unexpected binary path: $cli"
plugins=$prefix/share/taskcheck/plugins
market=taskcheck-local
plugin=taskcheck@$market
# Explicit profiles are for isolated copies. Never register them globally.
if [ -n "$claude$codex" ]; then
    [ "$with_claude" = yes ] || claude=
    [ "$with_codex" = yes ] || codex=
    with_claude=no
    with_codex=no
fi
set -- "$claude" "$codex"
for host in claude codex; do
    case $host in
        claude) [ "$with_claude" = yes ] || continue ;;
        codex) [ "$with_codex" = yes ] || continue ;;
    esac
    dir=$plugins/$host
    [ ! -L "$dir" ] || fail "Unexpected plugin directory: $dir"
    set -- "$@" "$dir/taskcheck"
done
for dest do
    [ -n "$dest" ] || continue
    if [ -e "$dest" ] || [ -L "$dest" ]; then
        [ ! -L "$dest" ] && [ -f "$dest/.taskcheck-installed" ] ||
            fail "Unmanaged plugin: $dest"
    fi
done

if [ "$with_claude" = yes ]; then
    manifest=$plugins/claude/.claude-plugin/marketplace.json
    [ ! -L "${manifest%/*}" ] && [ ! -L "$manifest" ] || fail "Unexpected marketplace path: $manifest"
    if [ -e "$manifest" ] && [ ! -f "$plugins/claude/taskcheck/.taskcheck-installed" ]; then
        fail "Unmanaged marketplace: $manifest"
    fi
fi
