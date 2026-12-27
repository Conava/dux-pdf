# The inside of run.sh, on its private session bus.
# Everything is stopped by its PID: the app first, then Hyprland, then the compositor it is nested in. A nested Hyprland
# whose host vanishes can spin at full CPU and ignore SIGTERM, so SIGKILL follows. The compositors die with this shell
# (pdeathsig), and have their own session so that run.sh's timeout doesn't hit them out of order.
stop() {
    local p
    for p in "$@"; do
        kill "$p" 2>/dev/null || continue
        for _ in $(seq 1 50); do
            kill -0 "$p" 2>/dev/null || break
            sleep 0.1
        done
        kill -0 "$p" 2>/dev/null && kill -9 "$p" 2>/dev/null
    done
}
cleanup() {
    trap '' EXIT TERM INT HUP
    declare -F save_ui_log >/dev/null && save_ui_log
    stop ${APP:-} ${H:-} ${K:-}
}
trap cleanup EXIT
trap 'exit 124' TERM
trap 'exit 130' INT HUP
. "$LIB"

setpriv --pdeathsig KILL setsid kwin_wayland --virtual --width 2600 --height 1500 --socket wayland-kv --no-lockscreen >"$W/out/kwin.log" 2>&1 &
K=$!
wait_until "the kwin socket" 20 test -S "$XDG_RUNTIME_DIR/wayland-kv"
# HEADLESS_SCALE sets a fractional scale; Hyprland only takes one that divides the mode into whole logical pixels
mode=2560x1440
[ -n "${HEADLESS_SCALE:-}" ] && mode=2400x1350
cat >"$W/hypr.lua" <<C
hl.monitor({ output = "WAYLAND-1", mode = "$mode@60", position = "0x0", scale = ${HEADLESS_SCALE:-1} })
hl.config({ animations = { enabled = false }, misc = { disable_hyprland_logo = true, disable_splash_rendering = true } })
-- The window fills the screen, so a screenshot shows its pixels as they are
hl.config({ general = { gaps_in = 0, gaps_out = 0, border_size = 0 }, decoration = { rounding = 0 } })
C
WAYLAND_DISPLAY=wayland-kv setpriv --pdeathsig KILL setsid Hyprland -c "$W/hypr.lua" >"$W/out/hyprland.log" 2>&1 &
H=$!
hypr_ready() {
    export HYPRLAND_INSTANCE_SIGNATURE=$(ls -t "$XDG_RUNTIME_DIR/hypr" 2>/dev/null | head -1)
    export WAYLAND_DISPLAY=$(ls -t "$XDG_RUNTIME_DIR" | grep -E '^wayland-[0-9]+$' | head -1)
    [ -n "$HYPRLAND_INSTANCE_SIGNATURE" ] && [ -n "$WAYLAND_DISPLAY" ] && hyprctl monitors | grep -q WAYLAND-1
}
wait_until "Hyprland to answer hyprctl" 30 hypr_ready
hyprctl dismissnotify >/dev/null

start_keyboard
start_app
. "$SCENARIO"
status=$?
exit $status
