# shellcheck shell=bash
# Helpers for scenarios. The window fills a 2560x1440 output, or 2400x1350 pixels with HEADLESS_SCALE=1.5.
# "$W/pdfs" has the generated PDFs, "$W/out" is what a run leaves behind.
#   start_app        $APP is the backend's PID, $UI the window's
#   wait_until WHAT SECONDS CMD...  polls CMD, and fails the run with WHAT when it doesn't succeed in time
#   pointer m X Y | c | r | d | u | D | U | s MS | w NOTCHES | h NOTCHES   move, click, right click, left press and
#                    release, right press and release, pause, wheel, sideways wheel
#   check NAME VALUE LIMIT  fails the run when VALUE is higher
#   frames LINE      frame times since that line of app.log; needs "# headless-wayland-log" at the top
failed=0
fact() { echo "$1" | tee -a "$W/out/facts.txt"; }
fail() {
    fact "FAIL $1"
    failed=1
}
check() {
    if awk "BEGIN { exit !($2 <= $3) }"; then fact "ok   $1: $2 (limit $3)"; else fail "$1: $2 (limit $3)"; fi
}
finish() { return "$failed"; }

wait_until() {
    local what=$1 end=$((SECONDS + $2 + 1))
    shift 2
    until "$@" >/dev/null 2>&1; do
        [ "$SECONDS" -lt "$end" ] || { echo "FAIL timed out waiting for $what" | tee -a "$W/out/facts.txt"; exit 1; }
        sleep 0.05
    done
}

start_app() {
    local log=
    grep -q '^# headless-wayland-log' "$SCENARIO" && log=WAYLAND_DEBUG=client
    env $log setpriv --pdeathsig TERM dpdf run -c "$W/tree" >>"$W/out/app.log" 2>&1 &
    APP=$!
    wait_until "the window" 30 ask_is 1 ready
    UI=$(pgrep -P "$APP" | head -1)
}
save_ui_log() {
    local f
    for f in "$XDG_RUNTIME_DIR"/quickshell/by-id/*/log.qslog; do
        [ -e "$f" ] && DPDF_LOG_LEVEL=warn dpdf qs log "$f"
    done >"$W/out/ui.log" 2>&1
}
ask() { DPDF_LOG_LEVEL=warn dpdf qs ipc -p "$W/tree" call headless "$@"; }
ask_is() { [ "$(ask "${@:2}" | tr -d '\n')" = "$1" ]; }
open_pdf() {
    dpdf ipc ui.open "paths=[\"$1\"]" >/dev/null
    wait_until "$1 to show" 20 ask_is "$1" shows
}
shot() { grim "$W/out/$1.png"; }
frames() { python3 -I "$(dirname "$LIB")/frames.py" "$W/out/app.log" "$1"; }
cpu_ticks() { awk '{ print $14 + $15 }' "/proc/$1/stat"; }

pointer() {
    if [ ! -p "$W/ptr" ]; then
        mkfifo "$W/ptr"
        ptr <"$W/ptr" 2>"$W/out/ptr.log" &
        exec 9>"$W/ptr"
        # The app learns of the pointer with its first use, which would swallow the first click.
        echo "m 1 1" >&9
        sleep 0.3
    fi
    # ptr spreads its fixed 2560x1440 extent over the output's logical size, which HEADLESS_SCALE changes
    if [ "$1" = m ] && [ -n "${HEADLESS_SCALE:-}" ]; then
        set -- m $(awk -v s="$HEADLESS_SCALE" -v x="$2" -v y="$3" 'BEGIN { printf "%d %d", x * s * 2560 / 2400 + 0.5, y * s * 1440 / 1350 + 0.5 }')
    fi
    echo "$*" >&9
}
