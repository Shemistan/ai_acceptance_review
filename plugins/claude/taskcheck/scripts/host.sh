#!/bin/bash
# Bash 3.2+. The only external process is the terminal's TaskCheck CLI.
exec 2>/dev/null
set -uC
umask 077
export LC_ALL=C

fail() {
    printf '{"state":"%s","exit_code":%d}\n' "$1" "$2"
    exit "$2"
}

[[ -z ${TASKCHECK_INSIDE_RUN+x} && -z ${TASKCHECK_CHILD+x} ]] || fail nested 2
home=${TASKCHECK_HOST_HOME-}
[[ $home == /* && -d $home/requests && -O $home/requests ]] || fail denied 2
cli=$home/bin/taskcheck
[[ -x $cli && -f $cli && $cli -ef $(type -P taskcheck) ]] || fail incompatible 3
# The owner validates the installed version in a trusted terminal, outside the host.
[[ -f $home/verified && ! -L $home/verified && ! $cli -nt $home/verified ]] || fail incompatible 2
[[ $(<"$home/verified") == 'v1 summary' ]] || fail denied 2

id='[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}'
ref='^[A-Za-z0-9_][A-Za-z0-9_./-]{0,254}$'
valid_ref() {
    [[ $1 =~ $ref && $1 != *..* && $1 != */ && $1 != *//* ]]
}

# Prepare returns before any CLI call. A killed shell cannot lose the receipt.
prepare() {
    local key= ch
    while (( ${#key} < 26 )); do
        IFS= read -r -n 1 ch || fail unavailable 4
        [[ $ch == [a-z0-9] ]] && key+=$ch
    done < /dev/urandom
    [[ ${#key} == 26 ]] || fail unavailable 4
    printf '%s\n' "$1" > "$home/requests/$key" || fail unavailable 4
    printf '{"request_id":"%s"}\n' "$key"
}

# Accept only the compact, flat Go v1 summary. Never forward arbitrary stdout,
# even on a successful exit. Put test labels before the verdict.
summary() {
    local raw=$1 fields item name value seen=, rest= sim= eval_flag= run= open=
    [[ $raw == '{'*'}' && $raw != *$'\n'* && $raw != *',}' && ${#raw} -le 4096 ]] || return 1
    IFS=, read -r -a fields <<< "${raw:1:${#raw}-2}"
    for item in "${fields[@]}"; do
        [[ $item =~ ^\"([a-z_]+)\":(.+)$ ]] || return 1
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
case $action in
    prepare)
        [[ $# == 2 && $2 =~ ^(review|plan|recheck)$ ]] || fail unsupported 2
        prepare "$2"
        exit 0 ;;
    review|plan|recheck)
        [[ $# -ge 3 && $2 =~ ^[a-z0-9]{26}$ ]] || fail invalid 2
        key=$2
        receipt=$home/requests/$key
        [[ -f $receipt && $(<"$receipt") == "$action" ]] || fail invalid 2
        if [[ $action == recheck ]]; then
            [[ $# == 4 && $3 =~ ^$id$ ]] && valid_ref "$4" || fail invalid 2
            set -- recheck "$3" --head "$4"
        elif [[ $action == review && $3 == --plan ]]; then
            [[ $# == 4 && $4 =~ ^$id$ ]] || fail invalid 2
            set -- review --plan "$4"
        else
            [[ $# == 5 ]] && valid_ref "${3#./}" && valid_ref "$4" && valid_ref "$5" || fail invalid 2
            set -- --task "$3" --base "$4" --head "$5"
            if [[ $action == plan ]]; then set -- plan --explain "$@"; else set -- review "$@"; fi
        fi
        # noclobber claims the action once, including concurrent deliveries.
        if ! : > "$receipt.sent"; then
            [[ -f $receipt.sent ]] || fail unavailable 4
            set -- status
        fi
        set -- "$@" --request-id "$key" ;;
    dry-run)
        [[ $# == 4 ]] && valid_ref "${2#./}" && valid_ref "$3" && valid_ref "$4" || fail invalid 2
        set -- plan --dry-run --task "$2" --base "$3" --head "$4" ;;
    status|report)
        if [[ $action == status && $# == 3 && $2 == --request-id && $3 =~ ^$id$ ]]; then
            key=$3
        else
            [[ $# == 2 && $2 =~ ^$id$ ]] || fail invalid 2
        fi ;;
    configure)
        [[ $# == 1 && -f $home/config.yaml && ! -L $home/config.yaml ]] || fail invalid 2
        set -- configure --non-interactive --config "$home/config.yaml" ;;
    *) fail unsupported 2 ;;
esac

result=$("$cli" "$@" --format host-summary </dev/null)
code=$?
if [[ -n $key && $1 != status && ( $code == 124 || -z $result && $code == 0 ) ]]; then
    result=$("$cli" status --request-id "$key" --format host-summary </dev/null)
    code=$?
fi
case $code in
    0|10|20|21|22) summary "$result" || fail incompatible 4 ;;
    2|3|4|130) fail error "$code" ;;
    *) fail unavailable 4 ;;
esac
exit "$code"
