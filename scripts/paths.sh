# Common options for install.sh and uninstall.sh. No implicit host profiles.
fail() { printf '%s\n' "$*" >&2; exit 2; }
absolute() {
    case $1 in
        /*) printf '%s\n' "$1" ;;
        ''|-*) fail "Expected a directory or file path" ;;
        *) printf '%s/%s\n' "$PWD" "$1" ;;
    esac
}

prefix=${HOME:?}/.local
claude=
codex=
binary=
purge=no
while [ "$#" -gt 0 ]; do
    case $1 in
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
for dest in "$claude" "$codex"; do
    [ -n "$dest" ] || continue
    if [ -e "$dest" ] || [ -L "$dest" ]; then
        [ ! -L "$dest" ] && [ -f "$dest/.taskcheck-installed" ] ||
            fail "Unmanaged plugin: $dest"
    fi
done
