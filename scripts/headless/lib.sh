# shellcheck shell=bash
# Helpers for scenarios. The window fills a 2560x1440 output, or 2400x1350 pixels with HEADLESS_SCALE=1.5.
# "$W/pdfs" has the generated PDFs, "$W/out" is what a run leaves behind.
#   start_app        $APP is the backend's PID, $UI the window's
#   wait_until WHAT SECONDS CMD...  polls CMD, and fails the run with WHAT when it doesn't succeed in time
#   pointer m X Y | c | r | d | u | D | U | s MS | w NOTCHES | h NOTCHES   move, click, right click, left press and
#                    release, right press and release, pause, wheel, sideways wheel
#   wtype ...        keys and text, with the arguments of wtype
#   check NAME VALUE LIMIT  fails the run when VALUE is higher
#   frames LINE      frame times since that line of app.log; needs "# headless-wayland-log" at the top
#   launch_app [ARGS...]  as a user starts it, in the background. It sets $APP and $UI too, each a list with several windows
#   crash_app        SIGKILL for all of it at once
#   backend COMMAND...    see backend.py. It talks to the window in $AT, or the only one
failed=0
fact() { echo "$1" | tee -a "$W/out/facts.txt"; }
fail() {
    fact "FAIL $1"
    failed=1
}
check() {
    if awk "BEGIN { exit !($2 <= $3) }"; then fact "ok   $1: $2 (limit $3)"; else fail "$1: $2 (limit $3)"; fi
}
# How fast something was depends on the machine, so it only counts with HEADLESS_SPEED=1, on one with nothing else to do.
speed() {
    if [ -n "${HEADLESS_SPEED:-}" ]; then check "$@"; else fact "     $1: $2 (goal $3)"; fi
}
finish() { return "$failed"; }

# Only what never happens takes a minute. The number of seconds is what it takes at most when nothing else runs.
wait_until() {
    local what=$1 end=$((SECONDS + ($2 > 60 ? $2 : 60)))
    shift 2
    until "$@" >/dev/null 2>&1; do
        [ "$SECONDS" -lt "$end" ] || { echo "FAIL timed out waiting for $what" | tee -a "$W/out/facts.txt"; exit 1; }
        sleep 0.05
    done
}

start_app() {
    # The window of an app that was stopped is listed for a moment longer, and would be taken for the new one.
    if [ -n "${UI:-}" ] && ! kill -0 $APP 2>/dev/null; then
        wait_until "the old window to go" 10 eval '! hyprctl clients | grep -qx "[[:space:]]*pid: $UI"'
    fi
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

# wtype's arguments, typed by one keyboard that stays (kbd.c says why). It returns once the compositor has the keys.
start_keyboard() {
    mkfifo "$W/kbd-in" "$W/kbd-done"
    kbd <"$W/kbd-in" >"$W/kbd-done" 2>"$W/out/kbd.log" &
    exec 7>"$W/kbd-in" 8<"$W/kbd-done"
}
wtype() {
    printf '%s\0' "$#" "$@" >&7
    IFS= read -r -n1 _ <&8 || { fail "the keyboard stopped: $(cat "$W/out/kbd.log")"; exit 1; }
}

# Right after a start the app's window may not be listed yet, while the one of the app before still is, so only the
# running app's counts. Asking for a floating window to float tiles it again.
floats() {
    hyprctl clients | awk -v pid="$UI" '/^Window / { f = 0 } /^\tfloating:/ { f = $2 } /^\tpid:/ && $2 == pid && f { found = 1 } END { exit !found }'
}
float_window() {
    wait_until "the window to float" 10 eval 'floats || { hyprctl dispatch "hl.dsp.window.float({action=\"set\"})" >/dev/null; floats; }'
}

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

# the windows that run, and their backends: a killed one leaves its files in the runtime folder
app_windows() {
    local f
    for f in $(ls -tr "$XDG_RUNTIME_DIR"/dpdf-*.pid 2>/dev/null); do kill -0 "$(cat "$f")" 2>/dev/null && cat "$f" && echo; done | grep .
}
app_backends() {
    local ui
    for ui in ${1:-$(app_windows)}; do grep -lx "$ui" "$XDG_RUNTIME_DIR"/dpdf-*.pid; done | sed 's/.*dpdf-\([0-9]*\)\.pid/\1/'
}
app_ready() { [ -n "$(app_windows)" ] && [ "$(DPDF_LOG_LEVEL=warn dpdf qs ipc --pid "$(app_windows | tail -1)" call headless ready 2>/dev/null)" = 1 ]; }
note_app() { UI=$(app_windows | tr '\n' ' ') APP=$(app_backends | tr '\n' ' '); }
launch_app() {
    DPDF_SHELL_DIR=$W/tree dpdf "$@" >>"$W/out/launch.log" 2>&1
    wait_until "the window" 30 app_ready
    note_app
}
all_gone() {
    local p
    for p in "$@"; do kill -0 "$p" 2>/dev/null && return 1; done
    return 0
}
crash_app() {
    note_app
    # word splitting is wanted, both are lists
    kill -9 $APP $UI
    wait_until "the killed processes to be gone" 5 all_gone $APP $UI
    APP='' UI=''
}
backend() { python3 -I "$(dirname "$LIB")/backend.py" "$XDG_RUNTIME_DIR/dpdf-$(app_backends "${AT:-$(app_windows | tail -1)}").sock" "$@"; }
