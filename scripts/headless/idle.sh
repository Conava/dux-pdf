# What a large document costs when nothing happens, and that memory and tile files are given back.
# headless-timeout: 240
# headless-scale: 1.5

big=$W/pdfs/big.pdf
python3 -I - "$big" <<'P'
import os, sys

# 200 pages with a picture of noise each, about 56 MB that don't compress.
pages, w, h = 200, 500, 560
objects = [b"<</Type/Catalog/Pages 2 0 R>>", b"", b"<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>"]
kids = []
for n in range(1, pages + 1):
    def stream(dictionary, data):
        objects.append(b"<<%s/Length %d>>\nstream\n%s\nendstream" % (dictionary, len(data), data))
        return len(objects)
    image = stream(b"/Type/XObject/Subtype/Image/Width %d/Height %d/ColorSpace/DeviceGray/BitsPerComponent 8" % (w, h),
                   os.urandom(w * h))
    lines = b"".join(b"BT /F 11 Tf 56 %d Td (Line %d of page %d, plain words that fill it) Tj ET\n" % (780 - 14 * i, i, n)
                     for i in range(12))
    content = stream(b"", lines + b"q 450 0 0 504 70 60 cm /I Do Q")
    objects.append(b"<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]/Contents %d 0 R"
                   b"/Resources<</Font<</F 3 0 R>>/XObject<</I %d 0 R>>>>>>" % (content, image))
    kids.append(b"%d 0 R" % len(objects))
objects[1] = b"<</Type/Pages/Kids[%s]/Count %d>>" % (b" ".join(kids), pages)
out, at = bytearray(b"%PDF-1.7\n"), []
for i, body in enumerate(objects, 1):
    at.append(len(out))
    out += b"%d 0 obj\n%s\nendobj\n" % (i, body)
xref = len(out)
out += b"xref\n0 %d\n0000000000 65535 f \n" % (len(objects) + 1)
out += b"".join(b"%010d 00000 n \n" % o for o in at)
out += b"trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n" % (len(objects) + 1, xref)
open(sys.argv[1], "wb").write(out)
P

cat >"$W/tree/IdleProbe.qml" <<'Q'
import QtQuick
import Quickshell.Io

QtObject {
    id: root

    property var window: null

    property IpcHandler handler: IpcHandler {
        target: "idle"

        function ready(): string {
            return root.window ? "1" : "0";
        }
        // Hyprland has no minimized windows, so an unmapped window stands in: the app treats both alike.
        function hide(on: string): void {
            root.window.visible = on !== "1";
        }
        function suspended(): string {
            return root.window.suspended ? "1" : "0";
        }
    }
}
Q
# The first start compiles the engine, which takes memory a later start doesn't.
wait_until "the engine to be compiled" 60 eval '[ -n "$(find "$W/cache" -type f 2>/dev/null)" ]'
sleep 5
kill "$APP"
wait_until "the first start to end" 10 eval '! kill -0 $APP 2>/dev/null'
sed -i '$d' "$W/tree/shell.qml"
printf '\n    IdleProbe {\n        window: windowLoader.item\n    }\n}\n' >>"$W/tree/shell.qml"
start_app
probe() { DPDF_LOG_LEVEL=warn dpdf qs ipc -p "$W/tree" call idle "$@"; }
wait_until "the probe" 10 eval '[ "$(probe ready)" = 1 ]'

pss() { awk '/^Pss:/ { printf "%d", $2 / 1024 }' "/proc/$1/smaps_rollup"; }
workers() { grep -o 'engine: [0-9]* workers' "$W/out/app.log" | tail -1 | awk '{ print $2 }'; }
tiles() { find "$XDG_RUNTIME_DIR"/dpdf-tiles-* -type f 2>/dev/null | sort; }
# in percent of one core
cpu() {
    local before hz
    hz=$(getconf CLK_TCK)
    before=$(cpu_ticks "$1")
    sleep "$2"
    awk "BEGIN { printf \"%.2f\", ($(cpu_ticks "$1") - $before) * 100 / $hz / $2 }"
}

sleep 3
start=$(pss "$APP")
fact "     memory of the Go process before opening: $start MB, of the window: $(pss "$UI") MB"
open_pdf "$big"
ask scroll 1500 4 >/dev/null
sleep 5
shot scrolled
fact "     after scrolling: $(pss "$APP") MB, $(workers) workers"
sleep 20
fact "     load: $(cut -d' ' -f1-3 /proc/loadavg)"
check "resting: workers" "$(workers)" 0
check "resting: CPU of the Go process in percent" "$(cpu "$APP" 10)" 0.5
check "resting: CPU of the window in percent" "$(cpu "$UI" 10)" 0.5
check "resting: memory of the Go process in MB" "$(pss "$APP")" 250

probe hide 1
sleep 1
if [ "$(probe suspended)" = 1 ]; then
    before=$(tiles)
    ask scrollTo 120
    sleep 3
    new=$(comm -13 <(echo "$before") <(tiles) | grep -c .)
    check "hidden: new tile files after scrolling to another page" "$new" 0
    check "hidden: workers" "$(workers)" 0
    probe hide 0
    sleep 4
    # what was scrolled to is drawn once the window is back, or the check above says nothing
    [ -n "$(comm -13 <(echo "$before") <(tiles))" ] && fact "ok   shown again: new tile files appear" ||
        fail "shown again: no new tile files, so the check for the hidden window proves nothing"
else
    fail "hidden: the window does not report it, so not tested"
fi

shot before-close
hyprctl dispatch 'hl.dsp.send_shortcut({mods="CTRL", key="W"})' >/dev/null
wait_until "the tab to close" 10 eval '[ -z "$(ask shows)" ]'
sleep 8
shot closed
fact "     after closing: $(pss "$APP") MB"
check "closed: memory above the start value in MB" "$(($(pss "$APP") - start))" 60

open_pdf "$big"
sleep 2
old=$(ls -d "$XDG_RUNTIME_DIR"/dpdf-tiles-* | head -1)
[ -n "$(find "$old" -type f)" ] || fail "kill: there were no tile files to leave behind"
window=$UI
kill -9 "$APP"
sleep 3
kill -0 "$APP" 2>/dev/null && fail "kill: the app is still there"
if kill -0 "$window" 2>/dev/null; then
    fact "note kill: the window process outlives the app"
    stop "$window"
fi
[ -d "$old" ] && fact "ok   kill: the tile folder is left behind" || fail "kill: the folder went away, nothing to clean"
start_app
sleep 2
[ -e "$old" ] && fail "next start: the old tile folder is still there" || fact "ok   next start: the old tile folder is gone"
finish
