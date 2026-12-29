# The page grid. After every step the window shows the order the backend has. Then frames while pages are dragged.
# headless-timeout: 600
# headless-wayland-log
cat >"$W/tree/PagesProbe.qml" <<'Q'
import QtQuick
import Quickshell.Io
import qs.Common
import qs.Services

QtObject {
    id: root

    property var window: null
    readonly property Item content: window?.contentItem?.Window.window?.contentItem ?? null

    function find(item, wanted) {
        if (!item || wanted(item))
            return item;
        for (const child of item.children) {
            const found = find(child, wanted);
            if (found)
                return found;
        }
        return null;
    }
    function grid() {
        return find(content, item => item.minimumCellWidth !== undefined);
    }
    function cells() {
        const found = [];
        const walk = item => {
            if (item.pageId !== undefined && item.presence !== undefined)
                found.push(item);
            else
                for (const child of item.children)
                    walk(child);
        };
        if (grid())
            walk(grid());
        return found;
    }
    function rect(item) {
        const at = item.mapToItem(null, 0, 0);
        return [at.x, at.y, item.width, item.height].map(Math.round).join(" ");
    }

    property IpcHandler handler: IpcHandler {
        target: "pages"

        function ready(): string {
            return root.content ? "1" : "0";
        }
        function open(): string {
            return root.grid() ? "1" : "0";
        }
        function mode(): string {
            return root.window.shownDocument?.mode ?? "";
        }
        function path(): string {
            return root.window.shownDocument?.path ?? "";
        }
        function dirty(): string {
            return root.window.shownDocument?.dirty ? "1" : "0";
        }
        function order(): string {
            return root.grid()?.order.join(" ") ?? "";
        }
        function seen(): string {
            const g = root.grid();
            return root.cells().filter(cell => !cell.gone).sort((a, b) => a.y - b.y || a.x - b.x).map(cell => cell.pageId).join(" ");
        }
        function selected(): string {
            return root.grid()?.selected.map(id => root.grid().slots[id]).join(" ") ?? "";
        }
        function current(): int {
            return root.grid().slots[root.grid().current] ?? -1;
        }
        function scroll(): string {
            return Math.round(root.find(root.grid(), item => item.heldHeight !== undefined).contentY);
        }
        function cell(slot: int): string {
            const cell = root.cells().find(cell => cell.slot === slot && !cell.gone);
            return cell ? root.rect(cell) : "";
        }
        function percent(): int {
            return SessionData.pageGridSize;
        }
        function here(): int {
            return root.grid().slots[root.grid().here] ?? -1;
        }
        function sheet(): string {
            return root.grid().sheetWidth + " " + root.grid().sheetHeight;
        }
        function thumb(index: int): string {
            const row = root.find(root.content, item => item.imageWidth !== undefined && item.index === index && item.visible);
            return row ? root.rect(row) : "";
        }
        function pictures(): string {
            const all = root.cells();
            const bare = all.filter(cell => root.find(cell, item => item.shownRev !== undefined)?.shownRev !== cell.rev);
            return all.length + " " + bare.length;
        }
        function moving(): string {
            const g = root.grid();
            return g.moving > 0 || root.cells().some(cell => cell.gone || cell.presence !== 1 || cell.x !== g.slotX(cell.slot) || cell.y !== g.slotY(cell.slot)) ? "1" : "0";
        }
        function place(name: string): string {
            const item = root.find(root.content, item => item.objectName === name && item.visible);
            return item ? root.rect(item) : "";
        }
        function enabled(name: string): string {
            return root.find(root.content, item => item.objectName === name)?.enabled ? "1" : "0";
        }
        function pageInView(): int {
            return root.find(root.content, item => item.objectName === "pageView").currentPage;
        }
        function run(id: string): void {
            root.window.run(id);
        }
        function view(page: int): void {
            const v = root.find(root.content, item => item.objectName === "pageView");
            v.scrollToPage(v.pages[page - 1][0], 0);
        }
        function toast(): string {
            return ToastService.active ? ToastService.message : "";
        }
        function room(): int {
            return root.grid()?.dropAt ?? -1;
        }
        function dragged(): int {
            return root.grid().dragged.length;
        }
        function focus(): string {
            const item = root.content.Window.activeFocusItem;
            return item?.contentY === undefined && root.find(item, i => i.heldHeight !== undefined) ? "pages" : item?.objectName || item?.text || String(item);
        }
        function text(wanted: string): string {
            return root.find(root.content, item => item.text === wanted && item.visible && item.opacity > 0) ? "1" : "0";
        }
        function unseen(): int {
            return root.cells().filter(cell => !cell.gone && cell.opacity < 0.9).length;
        }
        // a move the backend refuses, answered while the next drag is on
        function refusedInDrag(): void {
            const g = root.grid();
            const ids = g.order;
            g.show([ids[1], ids[0], ...ids.slice(2)], g.entries, true);
            g.commit(["gone"]);
            g.beginDrag(ids[3]);
        }
        function moveBesideRoom(): void {
            const g = root.grid();
            g.makeRoom(Qt.point(g.slotX(2) + 20, 40));
            g.dropping = true;
            g.selectOnly(g.order[0]);
            g.moveByKeys(1);
        }
        function removeAndUndo(count: int): void {
            const g = root.grid();
            g.select(g.order.slice(0, count));
            g.remove();
            g.document.undo();
        }
        function removeTwice(slot: int): void {
            const g = root.grid();
            g.selectOnly(g.order[slot]);
            g.remove();
            g.remove();
        }
        function closeOnChange(): void {
            const document = root.window.shownDocument;
            const close = () => {
                document.pagesChanged.disconnect(close);
                root.window.closeGrid();
            };
            document.pagesChanged.connect(close);
        }
        function width(): int {
            return root.window.width;
        }
        function toggleGrid(): void {
            root.window.gridOpen = !root.window.gridOpen;
        }
        // a call on the grid, its arguments as JSON after a comma each
        function call(name: string, args: string): string {
            return JSON.stringify(root.grid()[name](...JSON.parse(`[${args.slice(1)}]`))) ?? "";
        }
    }
}
Q
kill "$APP"
wait_until "the first start to end" 10 eval '! kill -0 $APP 2>/dev/null'
sed -i '$d' "$W/tree/shell.qml"
printf '\n    PagesProbe {\n        window: windowLoader.item\n    }\n}\n' >>"$W/tree/shell.qml"
start_app
pages() { DPDF_LOG_LEVEL=warn dpdf qs ipc -p "$W/tree" call pages "$@"; }
wait_until "the probe" 10 eval '[ "$(pages ready)" = 1 ]'

# A file dialog that answers with the path in $W/pick, or cancels without one.
setpriv --pdeathsig TERM python3 -I "$(dirname "$LIB")/portal.py" "$W/pick" "$W/out/dialogs.txt" 2>"$W/out/portal.log" &
PORTAL=$!
python3 -I - "$W/pdfs/photo.png" <<'P'
import sys
from PIL import Image, ImageDraw
image = Image.new("RGB", (900, 600), "#2a6f97")
ImageDraw.Draw(image).ellipse((250, 100, 650, 500), fill="#f2c14e")
image.save(sys.argv[1])
P

expect() {
    local what=$1
    shift
    if "$@"; then fact "ok   $what"; else fail "$what"; fi
}
# waits for the state, then notes it
await() {
    wait_until "$1" 10 "${@:2}"
    fact "ok   $1"
}
soon() {
    local what=$1 i
    shift
    for i in $(seq 1 50); do
        "$@" >/dev/null 2>&1 && break
        sleep 0.1
    done
    expect "$what" "$@"
}
gives() { [ "$("${@:2}")" = "$1" ]; }
theme() {
    mkdir -p "$W/config/dms" "$W/state/dms"
    echo '{}' >"$W/config/dms/settings.json"
    echo "{\"isLightMode\": $1}" >"$W/state/dms/session.json"
}
size() {
    [ -n "${floated:-}" ] || hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
    floated=1
    hyprctl dispatch "hl.dsp.window.resize({x=$1,y=$2})" >/dev/null
    hyprctl dispatch 'hl.dsp.window.center({})' >/dev/null
    wait_until "the window to be $1 wide" 5 eval '[ "$(pages width)" = '"$1"' ]'
    sleep 0.6
}
key() { hyprctl dispatch "hl.dsp.send_shortcut({mods=\"${2:-}\", key=\"$1\"})" >/dev/null; sleep 0.1; }
origin() { hyprctl clients | awk '/^\tat:/ { split($2, at, ","); print at[1], at[2]; exit }'; }
middle() {
    local x y w h ox oy
    read -r x y w h <<<"$1"
    [ -n "${h:-}" ] || { fail "nothing there: $2"; echo "0 0"; return; }
    read -r ox oy < <(origin)
    echo "$((ox + x + w / 2)) $((oy + y + h / 2))"
}
press_at() {
    pointer m $(middle "$1" "$2")
    pointer s 60
    pointer c
    sleep 0.35
}
click() { press_at "$(pages place "$1")" "$1"; }
click_cell() { press_at "$(pages cell "$1")" "cell $1"; }
# keys held while clicking: hyprctl can't hold one, so a virtual keyboard does
held_click() {
    pointer m $(middle "$(pages cell "$2")" "cell $2")
    sleep 0.1
    wtype -M "$1" -s 300 -m "$1" &
    local keys=$!
    sleep 0.12
    pointer c
    wait "$keys"
    sleep 0.2
}
still() { [ "$(pages moving)" = 0 ]; }
settled() { wait_until "the pages to rest" 5 still; }
drag() {
    local fx fy tx ty
    read -r fx fy < <(middle "$(pages cell "$1")" "cell $1")
    read -r tx ty < <(middle "$(pages cell "$2")" "cell $2")
    pointer m "$fx" "$fy"
    pointer d
    for i in $(seq 1 12); do
        pointer m $((fx + (tx - fx) * i / 12)) $((fy + (ty - fy) * i / 12))
        pointer s 16
    done
    sleep 0.6
    if [ -n "${3:-}" ]; then
        shot "$3"
        await "$3 shows the drag" eval '[ "$(pages dragged)" = "$(pages selected | wc -w)" ]'
    fi
    pointer u
    sleep 0.2
}
backend() { dpdf ipc doc.open "path=$pdf" | python3 -I -c 'import json,sys; d=json.load(sys.stdin); d=d.get("result",d); print(" ".join(p[0] for p in d["pages"]))'; }
sizes() { dpdf ipc doc.open "path=$pdf" | python3 -I -c 'import json,sys; d=json.load(sys.stdin); d=d.get("result",d); print(" ".join("%dx%d" % (p[1], p[2]) for p in d["pages"]))'; }
same() { [ "$(pages order)" = "$(backend)" ]; }
is_order() { [ "$(pages order)" = "$1" ]; }
order_is() {
    wait_until "$1" 5 is_order "$2"
    settled
    await "$1" same
    [ "$(wc -w <<<"$2")" -gt 40 ] || expect "$1: the cells lie in that order" [ "$(pages seen)" = "$2" ]
}
pdf=$W/pdfs/mixed.pdf
theme true
# the first move of a new pointer gets lost
pointer m 5 5
sleep 0.3
open_pdf "$pdf"
docId=$(dpdf ipc doc.open "path=$pdf" | grep -o '"docId": *"[^"]*"' | cut -d'"' -f4)
ask scrollTo 2
before=$(pages pageInView)
key e CTRL
wait_until "edit mode" 5 eval '[ "$(pages mode)" = edit ]'
sleep 0.4
click slot-organize
wait_until "the grid" 5 eval '[ "$(pages open)" = 1 ]'
pictures_there() { [ "$(pages pictures | cut -d' ' -f2)" = 0 ]; }
wait_until "thumbnails" 10 pictures_there
sleep 0.3
start=$(pages order)
read -r -a p <<<"$start"
fact "     pages: $start"
await "the page last seen has the keyboard" gives "$before" pages current
shot grid

click_cell 1
await "a click selects" gives 1 pages selected
shot selected
held_click ctrl 0
await "Ctrl adds" gives "0 1" pages selected
held_click ctrl 0
click_cell 0
held_click shift 2
await "Shift extends" gives "0 1 2" pages selected
key a CTRL
all_selected() { [ "$(pages selected | wc -w)" = "${#p[@]}" ]; }
await "Ctrl+A selects all" all_selected
await "deleting every page is off" gives 0 pages enabled pages-delete
sleep 0.4
shot every-page
key Escape
await "Escape clears the selection" gives "" pages selected
expect "and leaves the grid open" [ "$(pages open)" = 1 ]

n=${#p[@]}
last=$((n - 1))
drag 0 2 drag-one
order_is "a page moves to where it is dropped" "${p[1]} ${p[2]} ${p[0]} ${p[*]:3}"
held_click ctrl 0
await "the page moved is still selected" gives "0 2" pages selected
drag 2 1 drag-two
order_is "a scattered selection moves as one" "${p[1]} ${p[0]} ${p[2]} ${p[*]:3}"
key z CTRL
order_is "undo" "${p[1]} ${p[2]} ${p[0]} ${p[*]:3}"
key z CTRL
order_is "undo again" "$start"
await "the selection follows its pages" gives "0 1" pages selected

read -r x y < <(middle "$(pages cell 0)" "cell 0")
pointer m "$x" "$y"
pointer d
pointer m $((x + 60)) $((y + 20))
pointer m $(middle "$(pages cell "$last")" "the last cell")
moved() { [ "$(pages order)" != "$start" ]; }
await "the others make room while dragging" moved
key Escape
await "Escape ends the drag" gives 0 pages dragged
pointer m $(middle "$(pages cell 2)" "cell 2")
pointer u
# A click that selects has come after the move and the release, so a drag that started again would have shown.
click_cell 3
await "a click after the release selects" gives 3 pages selected
expect "moving on after Escape doesn't start the drag again" [ "$(pages dragged) $(pages order)" = "0 $start" ]
order_is "Escape while dragging puts everything back" "$start"

click_cell 0
key Right ALT
order_is "Alt+Right moves the page" "${p[1]} ${p[0]} ${p[*]:2}"
key Right ALT
key Right ALT
key Left ALT
key Left ALT
key Left ALT
order_is "quick moves end where the keys say" "$start"

key Right
key space
await "Space adds the page under the keyboard" gives "0 1" pages selected
shot keyboard
key space
await "and takes it out again" gives 0 pages selected
before=$(sizes)
first=${before%% *}
click pages-rotate-right
sleep 0.1
shot rotating
turned() { [ "$(sizes | cut -d' ' -f1)" = "${first#*x}x${first%x*}" ]; }
await "rotating turns the page" turned
settled
expect "and only that one" [ "$(sizes | cut -d' ' -f2-)" = "${before#* }" ]
sleep 0.5
shot rotated
click pages-rotate-left
await "rotating back" gives "$before" sizes
settled

click_cell 1
key Delete
order_is "Delete removes the page" "${p[0]} ${p[*]:2}"
sleep 0.3
shot deleted
key z CTRL
order_is "it comes back" "$start"
await "and is selected again" gives 1 pages selected

count_is() { [ "$(pages order | wc -w)" = "$1" ]; }
click pages-insert
sleep 0.3
shot insert-menu
click insert-blank
wait_until "a blank page" 5 count_is $((n + 1))
settled
await "a blank page comes after the selection and is selected" gives 2 pages selected
expect "blank: the window has the backend's order" same
expect "blank: as large as the page before" [ "$(sizes | cut -d' ' -f3)" = "$(sizes | cut -d' ' -f2)" ]
echo "$W/pdfs/photo.png" >"$W/pick"
click pages-insert
click insert-image
wait_until "the image" 5 count_is $((n + 2))
settled
await "an image comes after it" gives 3 pages selected
expect "image: the window has the backend's order" same
wait_until "its thumbnail" 5 pictures_there
sleep 0.3
shot image
echo "$W/pdfs/text.pdf" >"$W/pick"
click pages-insert
click insert-pdf
sleep 0.6
shot pages-dialog
key Tab
key Right
sleep 0.4
wtype "2-3, 600"
sleep 0.3
expect "a range past the end isn't taken" [ "$(pages enabled insert-accept)" = 0 ]
shot pages-wrong
key BackSpace
key BackSpace
key Return
wait_until "the pages of the PDF" 10 count_is $((n + 5))
settled
expect "pages of a PDF come after it, all selected" [ "$(pages selected)" = "4 5 6" ]
expect "PDF: the window has the backend's order" same
echo "$W/pdfs/password.pdf" >"$W/pick"
click pages-insert
click insert-pdf
sleep 0.6
wtype "nope"
key Return
sleep 0.8
shot password
wtype "reader"
key Return
more() { [ "$(pages order | wc -w)" -gt $((n + 5)) ]; }
sleep 0.8
more || { shot password-pages; key Return; }
wait_until "the pages of the protected PDF" 10 more
settled
expect "protected PDF: the window has the backend's order" same
echo "$W/pdfs/not-a-pdf.pdf" >"$W/pick"
now=$(pages order)
click pages-insert
click insert-pdf
sleep 0.8
shot refused
expect "a file that is no PDF changes nothing" [ "$(pages order)" = "$now" ]
toast_is() { [[ "$(pages toast)" == *"$1"* ]]; }
# only the header of the large one, which says 108 megapixels
magick -size 4x4 xc:red "$W/pdfs/picture.gif"
python3 -I -c 'import struct, sys, zlib
header = b"IHDR" + struct.pack(">II5B", 12000, 9000, 8, 2, 0, 0, 0)
open(sys.argv[1], "wb").write(b"\x89PNG\r\n\x1a\n" + struct.pack(">I", 13) + header + struct.pack(">I", zlib.crc32(header)))' "$W/pdfs/large.png"
echo "$W/pdfs/picture.gif" >"$W/pick"
click pages-insert
click insert-image
soon "a GIF is told which kinds can be inserted" toast_is "Only PDF, PNG, JPEG, WebP and TIFF files can be inserted"
sleep 0.3
shot insert-gif
echo "$W/pdfs/large.png" >"$W/pick"
click pages-insert
click insert-image
soon "a picture of 108 megapixels is told that it has too many pixels" toast_is "This image has too many pixels"
sleep 0.3
shot insert-large
expect "neither changes anything" [ "$(pages order)" = "$now" ]
rm "$W/pick"
click pages-insert
click insert-pdf
sleep 0.5
expect "a canceled dialog changes nothing" [ "$(pages order)" = "$now" ]

for _ in $(seq 1 30); do key z CTRL; done
order_is "everything undone" "$start"
expect "with the old sizes" [ "$(sizes)" = "$before" ]
key Return
wait_until "Enter to open the page" 3 eval '[ "$(pages open)" = 0 ]'
sleep 0.3

ask scrollTo 3
sleep 0.3
at=$(pages pageInView)
click slot-organize
wait_until "the grid" 5 eval '[ "$(pages open)" = 1 ]'
key e CTRL
wait_until "browse mode" 5 eval '[ "$(pages mode)" = browse ]'
expect "leaving edit mode closes the grid" [ "$(pages open)" = 0 ]
expect "at the same page" [ "$(pages pageInView)" = "$at" ]

pdf=$W/pdfs/text.pdf
open_pdf "$pdf"
key e CTRL
wait_until "edit mode" 5 eval '[ "$(pages mode)" = edit ]'
ask scrollTo 200
sleep 0.4
click slot-organize
wait_until "the grid" 5 eval '[ "$(pages open)" = 1 ]'
wait_until "thumbnails" 10 pictures_there
expect "only cells near the view exist" [ "$(pages pictures | cut -d' ' -f1)" -lt 150 ]
start=$(pages order)
slot=$(pages current)
expect "the grid opens at the page last seen" [ "$(pages cell "$slot" | wc -w)" = 4 ]
read -r x y < <(middle "$(pages cell "$slot")" "the current cell")
pointer m "$x" "$y"
pointer d
pointer m $((x + 20)) $((y + 20))
sleep 0.5
# a frame after rest isn't late, so counting starts in motion
(sleep 0.3; wc -l <"$W/out/app.log" >"$W/out/from.txt") &
for turn in 1 2 3 4; do
    for i in $(seq 0 60) $(seq 60 -1 0); do
        pointer m $((x - 400 + i * 14)) $((y - 200 + (i * 6) + turn * 10))
        pointer s 16
    done
done
sleep 8.5
from=$(cat "$W/out/from.txt")
read -r count longest p99 over < <(frames "$from")
fact "     dragging through 500 pages: $count frames, 99th percentile of the gaps $p99 ms, over 17 ms: $over %, load $(cut -d' ' -f1 /proc/loadavg)"
speed "dragging: longest gap between frames in ms" "$longest" 33
read -r _ oy < <(origin)
bottom=$(ask area | awk '{ print $2 + $4 }')
top=$(pages scroll)
pointer m "$x" "$(awk -v b="$bottom" -v s="${HEADLESS_SCALE:-1}" -v o="$oy" 'BEGIN { printf "%d", o + b / s - 12 }')"
sleep 0.3
from=$(wc -l <"$W/out/app.log")
sleep 2.5
expect "the edge scrolls" [ "$(pages scroll)" -gt "$((top + 1000))" ]
read -r count longest p99 over < <(frames "$from")
fact "     scrolling at the edge: $count frames, 99th percentile $p99 ms, over 17 ms: $over %"
speed "edge: longest gap between frames in ms" "$longest" 33
shot drag-far
pointer u
settled
wait_until "the move" 5 same
expect "a page dropped far away is there in the backend" [ "$(pages order)" != "$start" ]
key z CTRL
order_is "undone" "$start"
key Home
sleep 0.5
echo '{"reduceMotion": true}' >"$W/config/dms/settings.json"
sleep 0.8
pages removeAndUndo 40
sleep 1.5
expect "reduced motion: no page stays invisible after a quick undo" [ "$(pages unseen)" = 0 ]
shot reduced-undo
echo '{}' >"$W/config/dms/settings.json"
sleep 0.6

pdf=$W/pdfs/mixed.pdf
open_pdf "$pdf"
key e CTRL
wait_until "edit mode" 5 eval '[ "$(pages mode)" = edit ]'
looks() {
    wait_until "thumbnails" 10 pictures_there
    key Home
    sleep 0.4
    click_cell 1
    held_click ctrl 2
    sleep 0.4
    shot "$1-selected"
    click pages-insert
    sleep 0.4
    shot "$1-menu"
    key Escape
    sleep 0.3
    drag 1 0 "$1-drag"
    settled
    key z CTRL
    sleep 0.3
    key Escape
}
source_there() { hyprctl clients | grep -q "class: io.test.Files"; }
source_gone() { ! source_there; }
# HOLD=NAME takes a picture before the drop
drop_files() {
    local x y i source
    read -r x y < <(middle "$(pages cell 2)" "cell 2")
    setpriv --pdeathsig TERM python3 -I "$(dirname "$LIB")/source.py" "$@" >>"$W/out/source.log" 2>&1 &
    source=$!
    wait_until "the other window" 10 source_there
    hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
    hyprctl dispatch 'hl.dsp.window.resize({x=200,y=200})' >/dev/null
    hyprctl dispatch 'hl.dsp.window.move({x=20,y=20})' >/dev/null
    sleep 0.6
    pointer m 100 100
    pointer s 100
    pointer d
    for i in $(seq 1 20); do
        pointer m $((100 + (x - 100) * i / 20)) $((100 + (y - 100) * i / 20))
        pointer s 16
    done
    sleep 0.8
    if [ -n "${HOLD:-}" ]; then
        shot "$HOLD"
        expect "room opens where the files would go" [ "$(pages room)" = 2 ]
        expect "and the pages behind it move on" [ -z "$(pages cell 2)" ]
    fi
    pointer u
    sleep 0.3
    kill "$source"
    wait_until "the other window to go" 5 source_gone
    sleep 0.3
}
total() { backend | wc -w; }
total_is() { [ "$(total)" = "$1" ]; }
no_room() { [ "$(pages room)" = -1 ]; }
says() { [[ "$(pages toast)" == *"$1"* ]]; }
back() {
    for _ in $(seq 1 6); do key z CTRL; done
    sleep 0.5
    [ "$(pages open)" = 1 ] || { click slot-organize; sleep 0.8; }
    pages call select ',[]' >/dev/null
    soon "back to the start" is_order "$start"
}

size 1280 830
click slot-organize
wait_until "the grid" 5 eval '[ "$(pages open)" = 1 ]'
start=$(pages order)
read -r -a p <<<"$start"
n=${#p[@]}
links=$(dpdf ipc doc.open "path=$W/pdfs/links.pdf" | python3 -I -c 'import json,sys; d=json.load(sys.stdin); d=d.get("result",d); print(len(d["pages"]), d["docId"])')
dpdf ipc doc.close "docId=${links#* }" >/dev/null
links=${links% *}
HOLD=drop drop_files "$W/pdfs/photo.png" "$W/pdfs/links.pdf"
soon "dropped files are all there" total_is $((n + 1 + links))
settled
expect "in that place, one after the other" [ "$(pages order | cut -d' ' -f1-2) $(pages order | cut -d' ' -f$((links + 4))-)" = "$start" ]
expect "drop: the window has the backend's order" same
soon "drop: the new pages are selected" eval '[ "$(pages selected | cut -d" " -f1)" = 2 ]'
back

cp "$W/pdfs/links.pdf" "$W/pdfs/$(printf 'caf\351.pdf')"
drop_files "$W/pdfs/$(printf 'caf\351.pdf')"
soon "a file whose name isn't UTF-8 goes in" total_is $((n + links))
soon "and leaves no room open" no_room
back
drop_files "https://example.org/links.pdf"
soon "an address that is no file says so" says "Couldn't open the file"
soon "leaves no room open" no_room
shot no-file
expect "and adds no page" [ "$(total) $(pages order)" = "$n $start" ]

pages closeOnChange
drop_files "$W/pdfs/photo.png" "$W/pdfs/links.pdf" "$W/pdfs/photo.png"
expect "the grid is closed after the first file" [ "$(pages open)" = 0 ]
soon "the others are inserted all the same" total_is $((n + 2 + links))
back

drop_files "$W/pdfs/password.pdf" "$W/pdfs/photo.png"
key Escape
soon "a file whose password isn't given is left out, the next goes in" total_is $((n + 1))
back
drop_files "$W/pdfs/password.pdf"
wtype "reader"
key Return
soon "with the password it goes in" total_is $((n + 3))
soon "and the lost protection is mentioned" says "the inserted pages won't be either"
back
drop_files "$W/pdfs/locked.pdf"
soon "a restricted file goes in" total_is $((n + 3))
soon "and the lost restrictions are mentioned" says "lose the restrictions of their file"
back
drop_files "$W/pdfs/not-a-pdf.pdf" "$W/pdfs/photo.png"
soon "one bad file doesn't stop the others" total_is $((n + 1))
soon "and is named" says "not-a-pdf.pdf"
back

echo wait >"$W/pick"
click pages-insert
click insert-image
sleep 0.5
pages run nextTab
sleep 0.6
echo "$W/pdfs/photo.png" >"$W/pick"
soon "an image chosen after a tab change goes where it was asked for" total_is $((n + 1))
pages run previousTab
sleep 0.6
rm "$W/pick"
back

pages refusedInDrag
sleep 0.6
key Escape
soon "a refused move answered in the next drag is taken back" is_order "$start"
[ "$(pages order)" = "$start" ] || { pages toggleGrid; sleep 0.5; pages toggleGrid; sleep 0.8; }
pages moveBesideRoom
soon "pages can move while files are on their way" eval '[ "$(backend)" = "${p[1]} ${p[0]} ${p[*]:2}" ]'
pages toggleGrid
sleep 0.5
back
pages removeTwice 1
sleep 0.6
expect "deleting twice before the answer deletes once" total_is $((n - 1))
expect "and complains about nothing" [ "$(pages toast)" = "1 page deleted" ]
back

read -r x y < <(middle "$(pages cell 0)" "cell 0")
pointer m "$x" "$y"
pointer d
pointer m $((x + 60)) $((y + 20))
pointer m $(middle "$(pages cell 2)" "cell 2")
sleep 0.3
pointer D
pointer s 60
pointer U
sleep 0.3
expect "a right click while dragging doesn't drop" [ "$(pages dragged)" = 1 ]
pointer u
sleep 0.3
back

pages toggleGrid
sleep 0.5
click slot-organize
sleep 0.6
expect "the pages have the keyboard" [ "$(pages focus)" = pages ]
# with a selection its actions come first
pages call select ',[]' >/dev/null
sleep 0.5
key Tab
expect "Tab goes to Insert" [ "$(pages focus)" = pages-insert ]
key Tab SHIFT
expect "Shift+Tab goes back to the pages" [ "$(pages focus)" = pages ]
at=$(pages current)
key Right
expect "and the arrows work" [ "$(pages current)" = $((at + 1)) ]
shot tab-back
key Menu
sleep 0.4
expect "the Menu key opens the page menu" [ "$(pages text "Insert blank page after")" = 1 ]
shot page-menu
key Escape
sleep 0.3
key F10 SHIFT
sleep 0.4
expect "Shift+F10 too" [ "$(pages text "Insert blank page after")" = 1 ]
key Escape
sleep 0.3
back
wait_until "the grid" 5 eval '[ "$(pages open)" = 1 ]'
looks wide-light
theme false
sleep 0.6
looks wide-dark
size 480 830
looks narrow-dark
theme true
sleep 0.6
looks narrow-light

pdf=$W/home/held.pdf
cp "$W/pdfs/mixed.pdf" "$pdf"
in_file() { [ "$(pdfinfo "$pdf" | sed -n 's/^Pages: *//p')" = "$1" ]; }
asked() { [ "$(pages open)" = 1 ] && [ "$(pages text "Password required")" = 1 ]; }
shows() { [ "$(pages path)" = "$1" ]; }
come() {
    dpdf ipc ui.open "paths=[\"$1\"]" >/dev/null
    wait_until "$1 to come to the front" 10 shows "$1"
    sleep 0.6
}
go_and_return() {
    come "$W/pdfs/text.pdf"
    come "$pdf"
}
hide_question() {
    [ "$(pages mode)" = edit ] || key e CTRL
    wait_until "edit mode" 5 eval '[ "$(pages mode)" = edit ]'
    [ "$(pages open)" = 1 ] || click slot-organize
    wait_until "the grid" 5 eval '[ "$(pages open)" = 1 ]'
    sleep 0.6
    click_cell 0
    key Delete
    echo "$W/pdfs/password.pdf" >"$W/pick"
    click pages-insert
    click insert-pdf
    wait_until "the question" 5 asked
    rm "$W/pick"
    go_and_return
    expect "the question is out of sight" [ "$(pages open)" = 0 ]
}
size 1280 830
come "$pdf"
hide_question
key s CTRL
soon "saving brings the question back in the grid" asked
shot held-save
go_and_return
soon "and again when its document comes back to the front" asked
wtype "reader"
key Return
sleep 0.8
key Return
soon "the save goes on after the answer, with the new pages" in_file $((n + 2))

hide_question
key e CTRL
wait_until "browse mode" 5 eval '[ "$(pages mode)" = browse ]'
key s CTRL
soon "saving while reading asks too" asked
key Escape
soon "a canceled question leaves the file out and the save goes on" in_file $((n + 1))
expect "nothing is left to save" [ "$(pages dirty)" = 0 ]

hide_question
key w CTRL
soon "closing asks about the changes first" eval '[ -n "$(pages place save-accept)" ]'
sleep 0.5
click save-accept
soon "then the question comes back in the grid" asked
shot held-close
key Escape
soon "the document closes after the answer" eval '! shows "$pdf"'
expect "with its changes in the file" in_file "$n"
# the dialog keeps the keys while it fades out
sleep 0.6

key n CTRL
alone() { [ "$(pages mode)" = edit ] && count_is 1; }
wait_until "a new document in the grid with one page" 5 alone
sleep 0.4
click_cell 0
expect "its only page can't be deleted" [ "$(pages enabled pages-delete)" = 0 ]
shot new
# Previews: their shape and size, the page last read, copies, and the menus. On a deck of slides.
python3 -I - "$W/pdfs/slides.pdf" <<'P'
import sys
from PIL import Image, ImageDraw
pages = []
for n in range(1, 25):
    page = Image.new("RGB", (960, 540), "white")
    draw = ImageDraw.Draw(page)
    draw.rectangle((0, 0, 960, 90), fill="#2a6f97")
    draw.text((40, 24), f"Slide {n}", fill="white", font_size=40)
    for line in range(5):
        draw.text((60, 150 + 60 * line), "A point that is made on this slide", fill="#333333", font_size=28)
    pages.append(page)
pages[0].save(sys.argv[1], save_all=True, append_images=pages[1:], resolution=72)
P
theme false
size 1280 830
pdf=$W/pdfs/slides.pdf
open_pdf "$pdf"
[ "$(pages mode)" = edit ] || key e CTRL
wait_until "edit mode" 5 eval '[ "$(pages mode)" = edit ]'
pages view 9
soon "on page 9" eval '[ "$(pages pageInView)" = 8 ]'
grid_opens() {
    click slot-organize
    wait_until "the grid" 5 eval '[ "$(pages open)" = 1 ]'
    wait_until "thumbnails" 10 pictures_there
    sleep 0.6
}
grid_opens
expect "the page last read is marked, has the keyboard and is selected" [ "$(pages here) $(pages current) $(pages selected)" = "8 8 8" ]
read -r sw sh <<<"$(pages sheet)"
expect "slides have cards of their shape" [ "$((sh * 16))" -le "$((sw * 9 + 16))" ]
read -r undo_x _ <<<"$(pages place slot-undo)"
expect "undo stands at the start of the toolbar" [ "$undo_x" -lt 60 ]
shot slides
key Escape
soon "one Escape leaves an overview that wasn't used" eval '[ "$(pages open)" = 0 ]'
expect "at the same page, with nothing changed" [ "$(pages pageInView) $(pages dirty)" = "8 0" ]

grid_opens
start=$(pages order)
read -r -a p <<<"$start"
usual=$sw
key equal CTRL
larger() { [ "$(pages sheet | cut -d' ' -f1)" -gt "$usual" ]; }
soon "Ctrl++ makes the previews larger" larger
soon "and the current page stays in view" eval '[ -n "$(pages cell 8)" ]'
soon "sharp at the new size" pictures_there
shot slides-larger
key 0 CTRL
soon "Ctrl+0 is the usual size" eval '[ "$(pages percent) $(pages sheet)" = "100 $sw $sh" ]'
key minus CTRL
soon "Ctrl+- makes them smaller" eval '[ "$(pages sheet | cut -d" " -f1)" -lt "$usual" ]'
shot slides-smaller
key 0 CTRL
soon "usual again" eval '[ "$(pages percent)" = 100 ]'
sleep 0.5
read -r x y < <(middle "$(pages cell 8)" "cell 8")
pointer m "$x" "$y"
ctrl_wheel() {
    wtype -M ctrl -s 500 -m ctrl &
    local keys=$!
    sleep 0.2
    pointer w "$1"
    wait "$keys"
}
ctrl_wheel -1
soon "Ctrl+wheel makes them larger" larger
sleep 0.6
read -r cx cy cw ch <<<"$(pages cell 8)"
read -r ox oy < <(origin)
expect "the page under the pointer stays under it" [ "$((y >= oy + cy && y <= oy + cy + ch))" = 1 ]
ctrl_wheel 1
soon "and back" eval '[ "$(pages sheet)" = "$sw $sh" ]'
ctrl_wheel -1
soon "larger once more" larger
size_kept() { grep -q "\"pageGridSize\": $(pages percent)\b" "$W/state/dpdf/session.json"; }
soon "the size is remembered" size_kept
key 0 CTRL
soon "usual size" eval '[ "$(pages percent)" = 100 ]'
sleep 0.5

count_of() { [ "$(pages order | wc -w)" = "$1" ]; }
n=${#p[@]}
# a long deck has cells only near the view, so their places aren't compared
deck_is() {
    wait_until "$1" 5 is_order "$2"
    settled
    await "$1" same
}
click_cell 1
key c CTRL
click_cell 3
key v CTRL
wait_until "a pasted page" 5 count_of $((n + 1))
settled
expect "Ctrl+C and Ctrl+V put a copy after the selected page" [ "$(pages selected) $(pages current)" = "4 4" ]
expect "paste: the window has the backend's order" same
key z CTRL
deck_is "one step undoes it" "$start"
click_cell 1
key x CTRL
deck_is "Ctrl+X takes the page out" "${p[0]} ${p[*]:2}"
soon "and offers to undo" says "1 page cut"
click_cell 3
key v CTRL
deck_is "the same page comes back after the selected one" "${p[0]} ${p[*]:2:3} ${p[1]} ${p[*]:5}"
key d CTRL
wait_until "a duplicate" 5 count_of $((n + 1))
settled
expect "Ctrl+D duplicates the selection" [ "$(pages selected)" = 5 ]
key z CTRL
key z CTRL
key z CTRL
deck_is "undone" "$start"

click_cell 1
key c CTRL
cp "$W/pdfs/text.pdf" "$W/pdfs/other.pdf"
open_pdf "$W/pdfs/other.pdf"
[ "$(pages mode)" = edit ] || key e CTRL
wait_until "edit mode" 5 eval '[ "$(pages mode)" = edit ]'
[ "$(pages open)" = 1 ] || { click slot-organize; sleep 0.8; }
click_cell 1
key v CTRL
soon "Ctrl+V in another document says why nothing happens" says "Pages can only be pasted within their document"
sleep 0.3
shot paste-elsewhere
expect "and adds no page" [ "$(pages dirty)" = 0 ]
open_pdf "$pdf"
[ "$(pages open)" = 1 ] || { click slot-organize; sleep 0.8; }
key Home
sleep 0.5

press_at_right() {
    pointer m $(middle "$1" "$2")
    pointer s 60
    pointer r
    sleep 0.5
}
press_at_right "$(pages cell 2)" "cell 2"
expect "a right click opens the menu" [ -n "$(pages place page-duplicate)" ]
shot cell-menu
before=$(sizes)
click page-rotateRight
settled
soon "its Rotate right turns that page" eval '[ "$(sizes | cut -d" " -f3)" = 540x960 ]'
key z CTRL
soon "undone" eval '[ "$(sizes)" = "$before" ]'

rotate_from_more() {
    click slot-more
    sleep 0.4
    click more-rotate
    sleep 0.5
    [ -z "${2:-}" ] || shot "$2"
    click "more-$1"
}
all_turned() { ! sizes | grep -q 960x540; }
rotate_from_more rotateAllLeft rotate-menu
soon "All pages left turns them all" all_turned
sleep 0.5
shot slides-turned
key z CTRL
soon "one undo turns all back" eval '[ "$(sizes)" = "$before" ]'
pages toggleGrid
soon "the overview closes" eval '[ "$(pages open)" = 0 ]'
pages view 5
soon "on page 5" eval '[ "$(pages pageInView)" = 4 ]'
rotate_from_more rotateRight
soon "This page right turns the page being read" eval '[ "$(sizes | cut -d" " -f5)" = 540x960 ]'
expect "and no other" [ "$(sizes | tr " " "\n" | grep -c 540x960)" = 1 ]
key z CTRL
soon "undone" eval '[ "$(sizes)" = "$before" ]'

pages view 1
soon "on page 1" eval '[ "$(pages pageInView)" = 0 ]'
[ -n "$(pages thumb 1)" ] || key F9
soon "the sidebar" eval '[ -n "$(pages thumb 1)" ]'
sleep 0.6
thumb_menu() { press_at_right "$(pages thumb "$1")" "thumbnail $1"; }
thumb_menu 1
expect "a thumbnail has the menu in edit mode" [ -n "$(pages place page-duplicate)" ]
shot sidebar-menu
click page-duplicate
on_disk() { [ "$(backend | wc -w)" = "$1" ]; }
soon "Duplicate there" on_disk $((n + 1))
key z CTRL
soon "undone" on_disk "$n"
thumb_menu 1
click page-cut
soon "Cut there" on_disk $((n - 1))
thumb_menu 2
click page-paste
soon "Paste after there" on_disk "$n"
expect "it is the same page, after the one clicked" [ "$(backend | cut -d' ' -f1-4)" = "${p[0]} ${p[2]} ${p[3]} ${p[1]}" ]
thumb_menu 1
click page-delete
soon "Delete there" on_disk $((n - 1))
thumb_menu 0
click page-blank
soon "Insert blank page after there" on_disk "$n"
for _ in 1 2 3 4; do key z CTRL; done
soon "all undone" eval '[ "$(backend)" = "$start" ]'
key e CTRL
wait_until "browse mode" 5 eval '[ "$(pages mode)" = browse ]'
thumb_menu 1
expect "browsing has no page menu" [ -z "$(pages place page-duplicate)" ]
key e CTRL
wait_until "edit mode" 5 eval '[ "$(pages mode)" = edit ]'

overview_shots() {
    pdf=$2
    open_pdf "$pdf"
    [ "$(pages mode)" = edit ] || key e CTRL
    wait_until "edit mode" 5 eval '[ "$(pages mode)" = edit ]'
    pages view 3
    sleep 0.5
    grid_opens
    shot "$1"
    key Escape
    sleep 0.3
}
cp "$W/pdfs/mixed.pdf" "$W/pdfs/shapes.pdf"
cp "$W/pdfs/text.pdf" "$W/pdfs/long.pdf"
for look in wide:1280:false narrow:480:false wide:1280:true narrow:480:true; do
    IFS=: read -r name width light <<<"$look"
    theme "$light"
    size "$width" 830
    shade=$([ "$light" = true ] && echo light || echo dark)
    overview_shots "$name-$shade-slides" "$W/pdfs/slides.pdf"
    overview_shots "$name-$shade-mixed" "$W/pdfs/shapes.pdf"
    overview_shots "$name-$shade-portrait" "$W/pdfs/long.pdf"
done
kill "$PORTAL" 2>/dev/null
finish
