#!/usr/bin/env bash
# Every scenario, as many at a time as the machine-wide slots allow, then a table. usage: sweep.sh [SCALE...]
# Without a scale each scenario runs at the one in its "# headless-scale:" line. ONLY="a b" picks scenarios.
# Frame times measured next to other sessions are only a hint: run a scenario alone before believing a miss.
set -u
here=$(cd "$(dirname "$0")" && pwd)
logs=$(mktemp -d "${TMPDIR:-/tmp}/dpdf-sweep.XXXXXX") || exit 1
runs=() pids=()
trap 'kill "${pids[@]}" 2>/dev/null; exit 130' INT TERM

[ $# -gt 0 ] || set -- ""
for scenario in "$here"/*.sh; do
    name=${scenario##*/}
    case $name in run.sh | session.sh | lib.sh | forms-lib.sh | slots.sh | sweep.sh) continue ;; esac
    [ -z "${ONLY:-}" ] || grep -qw -- "${name%.sh}" <<<"$ONLY" || continue
    for wanted in "$@"; do
        scale=${wanted:-$(sed -n 's/^# headless-scale:[[:space:]]*\([0-9.]*\).*/\1/p' "$scenario" | head -1)}
        run=${name%.sh}@${scale:-1}
        (
            start=$SECONDS
            HEADLESS_SCALE=$scale "$here/run.sh" "$scenario" >"$logs/$run.log" 2>&1
            status=$?
            echo "$status $((SECONDS - start))" >"$logs/$run.status"
        ) &
        runs+=("$run")
        pids+=($!)
    done
done
[ ${#runs[@]} -gt 0 ] || { echo "no scenario matches"; exit 1; }
wait

failed=0
printf '\n%-18s %-6s %8s  %s\n' scenario result seconds output
for run in "${runs[@]}"; do
    read -r status seconds <"$logs/$run.status"
    result=ok
    [ "$status" = 0 ] || { result=FAIL failed=1; }
    printf '%-18s %-6s %8s  %s\n' "$run" "$result" "$seconds" "$(sed -n 's/^output: //p' "$logs/$run.log")"
    [ "$status" = 0 ] || grep -E '^FAIL|^errors in the logs' -A2 "$logs/$run.log" | grep -v '^ok ' | head -6 | sed 's/^/    /'
done
echo "seconds include the wait for a slot; full logs in $logs"
exit "$failed"
