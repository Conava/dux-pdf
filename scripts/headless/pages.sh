# The page grid. After every step the window shows the order the backend has. Then frames while pages are dragged.
# headless-timeout: 400
# headless-wayland-log
cat >"$W/tree/PagesProbe.qml" <<'Q'
import QtQuick
import Quickshell.Io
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
        expect "$3 shows the drag" [ "$(pages dragged)" = "$(pages selected | wc -w)" ]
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
    expect "$1" same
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
expect "the page last seen has the keyboard" [ "$(pages current)" = "$before" ]
shot grid

click_cell 1
expect "a click selects" [ "$(pages selected)" = 1 ]
shot selected
held_click ctrl 0
expect "Ctrl adds" [ "$(pages selected)" = "0 1" ]
held_click ctrl 0
click_cell 0
held_click shift 2
expect "Shift extends" [ "$(pages selected)" = "0 1 2" ]
key a CTRL
expect "Ctrl+A selects all" [ "$(pages selected | wc -w)" = "${#p[@]}" ]
expect "deleting every page is off" [ "$(pages enabled pages-delete)" = 0 ]
sleep 0.4
shot every-page
key Escape
expect "Escape clears the selection" [ -z "$(pages selected)" ]
expect "and leaves the grid open" [ "$(pages open)" = 1 ]

n=${#p[@]}
last=$((n - 1))
drag 0 2 drag-one
order_is "a page moves to where it is dropped" "${p[1]} ${p[2]} ${p[0]} ${p[*]:3}"
held_click ctrl 0
expect "the page moved is still selected" [ "$(pages selected)" = "0 2" ]
drag 2 1 drag-two
order_is "a scattered selection moves as one" "${p[1]} ${p[0]} ${p[2]} ${p[*]:3}"
key z CTRL
order_is "undo" "${p[1]} ${p[2]} ${p[0]} ${p[*]:3}"
key z CTRL
order_is "undo again" "$start"
expect "the selection follows its pages" [ "$(pages selected)" = "0 1" ]

read -r x y < <(middle "$(pages cell 0)" "cell 0")
pointer m "$x" "$y"
pointer d
pointer m $((x + 60)) $((y + 20))
pointer m $(middle "$(pages cell "$last")" "the last cell")
sleep 0.4
expect "the others make room while dragging" [ "$(pages order)" != "$start" ]
key Escape
pointer m $(middle "$(pages cell 2)" "cell 2")
sleep 0.3
expect "moving on after Escape doesn't start the drag again" [ "$(pages dragged)" = 0 ]
pointer u
sleep 0.3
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
expect "Space adds the page under the keyboard" [ "$(pages selected)" = "0 1" ]
shot keyboard
key space
before=$(sizes)
first=${before%% *}
click pages-rotate-right
sleep 0.1
shot rotating
settled
expect "rotating turns the page" [ "$(sizes | cut -d' ' -f1)" = "${first#*x}x${first%x*}" ]
expect "and only that one" [ "$(sizes | cut -d' ' -f2-)" = "${before#* }" ]
sleep 0.5
shot rotated
click pages-rotate-left
settled
expect "rotating back" [ "$(sizes)" = "$before" ]

click_cell 1
key Delete
order_is "Delete removes the page" "${p[0]} ${p[*]:2}"
sleep 0.3
shot deleted
key z CTRL
order_is "it comes back" "$start"
expect "and is selected again" [ "$(pages selected)" = 1 ]

count_is() { [ "$(pages order | wc -w)" = "$1" ]; }
click pages-insert
sleep 0.3
shot insert-menu
click insert-blank
wait_until "a blank page" 5 count_is $((n + 1))
settled
expect "a blank page comes after the selection and is selected" [ "$(pages selected)" = 2 ]
expect "blank: the window has the backend's order" same
expect "blank: as large as the page before" [ "$(sizes | cut -d' ' -f3)" = "$(sizes | cut -d' ' -f2)" ]
echo "$W/pdfs/photo.png" >"$W/pick"
click pages-insert
click insert-image
wait_until "the image" 5 count_is $((n + 2))
settled
expect "an image comes after it" [ "$(pages selected)" = 3 ]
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
check "dragging: longest gap between frames in ms" "$longest" 33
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
check "edge: longest gap between frames in ms" "$longest" 33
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
cat >"$W/source.py" <<'P'
import os
import sys
from urllib.parse import quote
import gi
gi.require_version("Gtk", "4.0")
from gi.repository import Gdk, Gio, GLib, Gtk
def activate(app):
    window = Gtk.ApplicationWindow(application=app, title="files", default_width=200, default_height=200)
    label = Gtk.Label(label="files")
    drag = Gtk.DragSource(actions=Gdk.DragAction.COPY)
    data = "".join("file://" + quote(os.fsencode(p)) + "\r\n" for p in sys.argv[1:]).encode()
    drag.connect("prepare", lambda *_: Gdk.ContentProvider.new_for_bytes("text/uri-list", GLib.Bytes.new(data)))
    label.add_controller(drag)
    window.set_child(label)
    window.present()
app = Gtk.Application(application_id="io.test.Files", flags=Gio.ApplicationFlags.NON_UNIQUE)
app.connect("activate", activate)
app.run([])
P
source_there() { hyprctl clients | grep -q "class: io.test.Files"; }
source_gone() { ! source_there; }
# HOLD=NAME takes a picture before the drop
drop_files() {
    local x y i source
    read -r x y < <(middle "$(pages cell 2)" "cell 2")
    setpriv --pdeathsig TERM python3 -I "$W/source.py" "$@" >>"$W/out/source.log" 2>&1 &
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
soon() {
    local what=$1 i
    shift
    for i in $(seq 1 50); do
        "$@" >/dev/null 2>&1 && break
        sleep 0.1
    done
    expect "$what" "$@"
}
total() { backend | wc -w; }
total_is() { [ "$(total)" = "$1" ]; }
no_room() { [ "$(pages room)" = -1 ]; }
says() { [[ "$(pages toast)" == *"$1"* ]]; }
back() {
    for _ in $(seq 1 6); do key z CTRL; done
    sleep 0.5
    [ "$(pages open)" = 1 ] || { click slot-organize; sleep 0.8; }
    [ -z "$(pages selected)" ] || key Escape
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
soon "a name that isn't UTF-8 leaves no room open" no_room
soon "and says so" says "Couldn't open the file"
[ "$(pages room)" = -1 ] || { pages toggleGrid; sleep 0.5; pages toggleGrid; sleep 0.8; }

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
expect "the Menu key opens the page menu" [ "$(pages text "Insert blank page")" = 1 ]
shot page-menu
key Escape
sleep 0.3
key F10 SHIFT
sleep 0.4
expect "Shift+F10 too" [ "$(pages text "Insert blank page")" = 1 ]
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
kill "$PORTAL" 2>/dev/null
finish
