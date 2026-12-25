# shellcheck shell=bash
# Machine-wide slots for headless sessions, so that several at once don't fail their frame checks. Each holds one of
# JOBS_MAX (default 2) flock'ed files for as long as run.sh lives.
take_slot() {
    local dir="${XDG_RUNTIME_DIR:-/tmp}/dpdf-headless" max=${JOBS_MAX:-2} i slot waited=
    case $max in '' | *[!0-9]* | 0) max=2 ;; esac
    mkdir -p "$dir" || return 0
    while :; do
        for ((i = 0; i < max; i++)); do
            exec {slot}>"$dir/slot.$i"
            flock -n "$slot" && return 0
            exec {slot}>&-
        done
        [ -n "$waited" ] || echo "headless: waiting for one of $max slots (JOBS_MAX=$max)" >&2
        waited=1
        sleep 0.5
    done
}
