#!/usr/bin/env bash
# Runs the real app in a nested Hyprland, invisible on the desktop and with no access to the developer's session or
# config. usage: run.sh [scenario.sh]  (default: scroll.sh; see lib.sh for its helpers)
# A scenario's first lines may carry "# headless-timeout: SECONDS" (default 300), "# headless-scale: 1.5" for when
# HEADLESS_SCALE is unset, and "# headless-wayland-log" for the app's Wayland messages in app.log.
set -u
here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../.." && pwd)
scenario=$(realpath "${1:-$here/scroll.sh}")
. "$here/slots.sh"
take_slot
# Short on purpose: Hyprland's socket path below it has to fit in 108 bytes.
W=$(mktemp -d /tmp/dpdf.XXXXXX)
trap 'rm -rf -- "$W"' EXIT
mkdir -p "$W"/{bin,home,rt,pdfs,tree,config,state,cache,data}
chmod 700 "$W/rt"
out=$(mktemp -d "${TMPDIR:-/tmp}/dpdf-headless.XXXXXX") || exit 1
ln -s "$out" "$W/out"

cd "$W/bin" || exit 1
wayland-scanner client-header "$here/vp.xml" vp.h
wayland-scanner private-code "$here/vp.xml" vp.c
gcc -O1 -o ptr "$here/ptr.c" vp.c -I. -lwayland-client || exit 1
wayland-scanner client-header "$here/vk.xml" vk.h
wayland-scanner private-code "$here/vk.xml" vk.c
gcc -O1 -o kbd "$here/kbd.c" vk.c -I. -lwayland-client -lxkbcommon || exit 1

# A copy of the UI tree whose shell.qml has the "headless" IPC target, so scenarios can look inside.
for f in "$repo"/quickshell/* "$repo"/quickshell/.[a-z]*; do
    [ -e "$f" ] && [ "$(basename "$f")" != shell.qml ] && ln -s "$f" "$W/tree/"
done
cp "$here/Headless.qml" "$W/tree/"
sed '$d' "$repo/quickshell/shell.qml" >"$W/tree/shell.qml"
printf '\n    Headless {\n        window: windowLoader.item\n    }\n}\n' >>"$W/tree/shell.qml"

(cd "$repo/core" && CGO_ENABLED=0 go run ./internal/pdftest/gen "$W/pdfs") || exit 1

# The system's bus config would start real services, the desktop portal among them.
cat >"$W/bus.conf" <<B
<busconfig>
  <type>session</type>
  <listen>unix:dir=$W/rt</listen>
  <policy context="default">
    <allow send_destination="*" eavesdrop="true"/>
    <allow eavesdrop="true"/>
    <allow own="*"/>
  </policy>
</busconfig>
B

scale=${HEADLESS_SCALE-$(sed -n 's/^# headless-scale:[[:space:]]*\([0-9.]*\).*/\1/p' "$scenario" | head -1)}
limit=$(head -n 10 "$scenario" | sed -n 's/^# headless-timeout:[[:space:]]*\([0-9][0-9]*\)[[:space:]]*$/\1/p' | head -1)

env -i LANG=C.UTF-8 USER="$USER" HOME="$W/home" PATH="$W/bin:$repo/core/bin:/usr/bin:/bin" XDG_RUNTIME_DIR="$W/rt" \
    XDG_CONFIG_HOME="$W/config" XDG_STATE_HOME="$W/state" XDG_CACHE_HOME="${HEADLESS_CACHE:-$W/cache}" XDG_DATA_HOME="$W/data" \
    XDG_DATA_DIRS="${XDG_DATA_DIRS:-/usr/share}" QT_QPA_PLATFORMTHEME=qtengine QML_DISABLE_DISK_CACHE=1 \
    DPDF_DISABLE_HOT_RELOAD=1 DPDF_LOG_LEVEL=debug HYPRLAND_NO_SD_NOTIFY=1 HYPRLAND_NO_SD_VARS=1 HYPRLAND_NO_CRASHREPORTER=1 \
    W="$W" LIB="$here/lib.sh" SCENARIO="$scenario" HEADLESS_SCALE="$scale" HEADLESS_PDF="${HEADLESS_PDF:-}" \
    timeout -k 30 "${HEADLESS_TIMEOUT:-${limit:-300}}" dbus-run-session --config-file="$W/bus.conf" -- bash "$here/session.sh"
status=$?

errors=$(grep -hE 'TypeError|ReferenceError|Cannot assign|is not a function|Cannot instantiate|Cannot specify anchors for items inside|\.qml[:[][0-9]+.*(rror|nable)|no signal of the target matches the name|panic|binding loop' "$W"/out/{app,ui}.log 2>/dev/null | sort -u)
[ -n "$errors" ] && { echo "errors in the logs:"; echo "$errors" | cut -c1-200 | head -20; status=1; }
echo "output: $out"
ls "$out"
exit "$status"
