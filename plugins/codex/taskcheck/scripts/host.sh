#!/bin/bash
# Bash 3.2+. Resolve the installed CLI independently of the project PATH.
exec 2>/dev/null
set -uC
umask 077
export LC_ALL=C

fail() {
    printf '{"state":"%s","exit_code":%d}\n' "$1" "$2"
    exit "$2"
}

[[ -z ${TASKCHECK_INSIDE_RUN+x} && -z ${TASKCHECK_CHILD+x} ]] || fail nested 2
script=${BASH_SOURCE[0]}
if [[ -n ${TASKCHECK_HOST_HOME-} ]]; then
    # Legacy isolated host fixtures can still pin their own CLI and grant.
    home=$TASKCHECK_HOST_HOME
    cli=$home/bin/taskcheck
    [[ $cli -ef $(type -P taskcheck) ]] || fail incompatible 3
    if [[ -e $home/verified || -L $home/verified ]]; then
        [[ -f $home/verified && ! -L $home/verified && ! $cli -nt $home/verified ]] || fail incompatible 2
        [[ $(<"$home/verified") == 'v1 summary' ]] || fail denied 2
    fi
else
    home=${XDG_STATE_HOME:-}
    [[ $home == /* ]] || home=$HOME/.local/state
    home=$home/taskcheck
    cli=$HOME/.local/bin/taskcheck
    if [[ $script == */* && -f ${script%/*}/cli-path ]]; then
        cli=$(<"${script%/*}/cli-path")
    fi
fi
[[ $cli == /* && -f $cli && -x $cli && ! -L $cli ]] || fail incompatible 3
project=$(pwd -P) || fail unavailable 4
[[ $home == /* && $home != "$project" && $home != "$project/"* ]] || fail denied 2
requests=$home/requests
/bin/mkdir -p "$requests" || fail unavailable 4
requests=$(cd -P "$requests" && pwd) || fail unavailable 4
[[ -O $requests && $requests != "$project" && $requests != "$project/"* ]] || fail denied 2

id='[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}'
ref='^[A-Za-z0-9_][A-Za-z0-9_./-]{0,254}$'
valid_ref() {
    [[ $1 =~ $ref && $1 != *..* && $1 != */ && $1 != *//* ]]
}

# Save the receipt atomically before starting any billable action. A lost
# response can be recovered with status, even if the whole shell was killed.
prepare() {
    local ch
    while (( ${#key} < 26 )); do
        IFS= read -r -n 1 ch || fail unavailable 4
        [[ $ch == [a-z0-9] ]] && key+=$ch
    done < /dev/urandom
    [[ ${#key} == 26 ]] || fail unavailable 4
    printf '%s\n%s\n' "$key" "$project" > "$requests/$key" || fail unavailable 4
    /bin/mv -f "$requests/$key" "$requests/last" || fail unavailable 4
}

# Accept only the compact, flat Go v1 summary. Never forward arbitrary stdout,
# even on a successful exit. Put test labels before the verdict.
summary() {
    local raw=$1 fields item name value seen=, rest= sim= eval_flag= run= open=
    [[ $raw == '{'*'}' && $raw != *$'\n'* && $raw != *',}' && ${#raw} -le 4096 ]] || return 1
    IFS=, read -r -a fields <<< "${raw:1:${#raw}-2}"
    for item in "${fields[@]}"; do
        [[ $item =~ ^\"([a-z0-9_]+)\":(.+)$ ]] || return 1
        name=${BASH_REMATCH[1]}
        value=${BASH_REMATCH[2]}
        [[ $seen != *",$name,"* ]] || return 1
        seen+=$name,
        case $name in
            request_id|plan_id|run_id)
                [[ $value =~ ^\"$id\"$ ]] || return 1
                [[ $name != run_id ]] || run=${value:1:${#value}-2}
                [[ $name != request_id || -z $key || $value == "\"$key\"" ]] || return 1 ;;
            state) [[ $value =~ ^\"(preparing|planning|reviewing|verifying|reporting|running|in_progress|finished|failed|interrupted|cancelled|configured)\"$ ]] || return 1 ;;
            model_isolation) [[ $value =~ ^\"(owner_profile|clean_profile|api)\"$ ]] || return 1 ;;
            authority) [[ $value == '"owner_input"' ]] || return 1 ;;
            channel) [[ $value == '"host_command"' ]] || return 1 ;;
            task_sha256) [[ $value =~ ^\"[a-f0-9]{64}\"$ ]] || return 1 ;;
            review_type) [[ $value =~ ^\"(acceptance|code_review)?\"$ ]] || return 1 ;;
            execution) [[ $value =~ ^\"(none|real|replay)?\"$ ]] || return 1 ;;
            verdict) [[ $value =~ ^\"(accepted|accepted_with_notes|changes_requested|inconclusive|reviewed_only)?\"$ ]] || return 1 ;;
            freshness) [[ $value =~ ^\"(current|changed|unknown)?\"$ ]] || return 1 ;;
            simulation|evaluation|complete|stale)
                [[ $value == true || $value == false ]] || return 1
                if [[ $name == simulation ]]; then sim=$item; continue; fi
                if [[ $name == evaluation ]]; then eval_flag=$item; continue; fi ;;
            finding_count|gap_count|exit_code) [[ $value =~ ^(0|[1-9][0-9]*)$ ]] || return 1 ;;
            open) open=$value ;;
            *) return 1 ;;
        esac
        rest+=",$item"
    done
    for name in request_id state review_type simulation evaluation execution verdict complete stale freshness finding_count gap_count exit_code; do
        [[ $seen == *",$name,"* ]] || return 1
    done
    [[ -z $open || ( -n $run && $open == "\"taskcheck report $run\"" ) ]] || return 1
    printf '{%s,%s%s}\n' "$sim" "$eval_flag" "$rest"
}

key=
action=${1-}
exec 3</dev/null
case $action in
    review|plan|dry-run)
        [[ $# -ge 2 && $# -le 4 ]] || fail invalid 2
        if [[ $action == review && $2 == --plan ]]; then
            [[ $# == 3 && $3 =~ ^$id$ ]] || fail invalid 2
            set -- review --plan "$3"
        else
            task=$2
            base=${3-}
            head=${4-HEAD}
            valid_ref "$head" || fail invalid 2
            [[ -z $base ]] || valid_ref "$base" || fail invalid 2
            if [[ $task == - || $task == --text ]]; then
                # Keep the exact bytes, including the final newline. Unlink as
                # soon as the read descriptor is open. Only stdin reaches Go.
                tmp=$(/usr/bin/mktemp "$requests/task.XXXXXXXX") || fail unavailable 4
                trap '/bin/rm -f "$tmp"' EXIT
                /bin/cat >| "$tmp" || fail unavailable 4
                exec 3<"$tmp" || fail unavailable 4
                /bin/rm -f "$tmp" || fail unavailable 4
                trap - EXIT
                task=-
            else
                [[ -n $task && $task != -* && $task != /* && /$task/ != */../* && $task != *[[:cntrl:]]* ]] || fail invalid 2
            fi
            set -- --task "$task" --task-authority host --head "$head"
            if [[ -n $base ]]; then set -- "$@" --base "$base"; fi
            case $action in
                review) set -- review "$@" ;;
                plan) set -- plan --explain "$@" ;;
                dry-run) set -- plan --dry-run "$@" ;;
            esac
        fi ;;
    recheck)
        [[ $# -ge 2 && $# -le 3 && $2 =~ ^$id$ ]] && valid_ref "${3-HEAD}" || fail invalid 2
        set -- recheck "$2" --head "${3-HEAD}" ;;
    status|report)
        if [[ $action == status && $# == 1 ]]; then
            [[ -f $requests/last && ! -L $requests/last ]] || fail invalid 2
            { IFS= read -r key && IFS= read -r dir; } < "$requests/last" || fail invalid 2
            [[ $dir == "$project" && $key =~ ^[a-z0-9]{26}$ ]] || fail invalid 2
            set -- status --request-id "$key"
        elif [[ $action == status && $# == 3 && $2 == --request-id && $3 =~ ^$id$ ]]; then
            key=$3
        else
            [[ $# == 2 && $2 =~ ^$id$ ]] || fail invalid 2
        fi ;;
    setup)
        [[ $# == 2 && $2 =~ ^(claude|codex|pair|delegate)$ ]] || fail invalid 2
        set -- configure --preset "$2" --non-interactive ;;
    *) fail unsupported 2 ;;
esac

if [[ $action =~ ^(review|plan|recheck)$ ]]; then
    prepare
    set -- "$@" --request-id "$key"
fi
result=$("$cli" "$@" --format host-summary <&3)
code=$?
exec 3<&-
if [[ -n $key && $1 != status && ( $code == 124 || -z $result ) ]]; then
    result=$("$cli" status --request-id "$key" --format host-summary </dev/null)
    code=$?
fi
if [[ $action == setup && $code == 0 ]]; then
    [[ $result == '{"state":"configured","exit_code":0}' ]] || fail incompatible 4
    printf '%s\n' "$result"
elif [[ $1 =~ ^(review|plan)$ && $code == 2 && $result == *setup_required* ]]; then
    for options in '[]' '["claude"]' '["codex"]' '["claude","codex","pair","delegate"]'; do
        if [[ $result == '{"state":"setup_required","presets":'"$options"',"exit_code":2}' ]]; then
            printf '%s\n' "$result"
            exit 2
        fi
    done
    fail incompatible 4
else
    case $code in
        0|10|20|21|22) summary "$result" || fail incompatible 4 ;;
        2|3|4|130)
            if [[ $result =~ ^\{\"reason\":\"(base_required|auth_required|provider_unavailable|policy_denied|approval_required|error)\",\"exit_code\":[0-9]+\}$ ]]; then
                printf '{"state":"error","reason":"%s","exit_code":%d}\n' "${BASH_REMATCH[1]}" "$code"
                exit "$code"
            fi
            fail error "$code" ;;
        *) fail unavailable 4 ;;
    esac
fi
exit "$code"
