# The start page with no, one, three and 30 recent files, at 1100 and 420 wide, light and dark: its previews, the card,
# a protected and a missing file, the keyboard, and what a real reading leaves on it.
# headless-timeout: 420

cat >"$W/tree/StartProbe.qml" <<'Q'
import QtQuick
import Quickshell.Io
import qs.Services

QtObject {
    id: root

    property var window: null
    readonly property Item content: window?.contentItem?.Window.window?.contentItem ?? null

    function all(item, wanted, found) {
        if (!item?.visible)
            return found;
        if (wanted(item))
            found.push(item);
        for (const child of item.children)
            all(child, wanted, found);
        return found;
    }
    function find(wanted) {
        return all(content, wanted, [])[0] ?? null;
    }
    function rect(item) {
        const at = item.mapToItem(null, 0, 0);
        return [at.x, at.y, item.width, item.height].map(Math.round).join(" ");
    }

    property IpcHandler handler: IpcHandler {
        target: "start"

        function width(): int {
            return root.window.width;
        }
        function refresh(): void {
            Documents.refreshRecent();
        }
        function count(): int {
            return Documents.recent.length;
        }
        // previews in view that have neither a picture nor a reason
        function pending(): int {
            return Previews.wanted.filter(w => !Previews.pictures[Previews.key(w.path, w.read)]).length;
        }
        function wanted(): int {
            return Previews.wanted.length;
        }
        // the height of the picture made of the card's file
        function pixels(path: string): int {
            return Previews.pictures[Previews.key(path, true)]?.h ?? 0;
        }
        function errors(): string {
            return Previews.wanted.map(w => Previews.pictures[Previews.key(w.path, w.read)]?.error).filter(e => e).join(" ");
        }
        function named(name: string): string {
            const item = root.find(item => item.objectName === name);
            return item ? root.rect(item) : "";
        }
        function text(text: string): string {
            const item = root.find(item => item.text === text && item.elide !== undefined);
            return item ? root.rect(item) : "";
        }
        // the entry of a file, its preview and its name
        function entry(path: string, part: string): string {
            let item = root.find(item => item.modelData?.path === path);
            if (item && part === "preview")
                item = root.all(item, child => child.gone !== undefined && child.locked !== undefined && child !== item, [])[0];
            if (item && part === "name")
                item = item.nameText;
            return item ? root.rect(item) : "";
        }
        function focused(): string {
            const item = root.window.contentItem.Window.window.activeFocusItem;
            return item?.modelData?.path ?? "";
        }
        function focus(path: string): void {
            root.find(item => item.modelData?.path === path).forceActiveFocus(Qt.TabFocusReason);
        }
        // whether all of a text that holds this is in view
        function whole(part: string): bool {
            return root.find(item => item.truncated === false && String(item.text).includes(part)) !== null;
        }
        function says(text: string): bool {
            return root.find(item => item.text === text) !== null;
        }
        function scroll(y: real): void {
            const list = root.find(item => item.objectName === "recentList");
            list.contentY = Math.min(y, list.contentHeight - list.height);
        }
        function current(): string {
            return Documents.current?.path ?? "";
        }
        function start(): void {
            Documents.showStart();
        }
        // the tabs from left to right, by the names of their files
        function tabs(): string {
            return Documents.tabs.map(tab => tab.title).join("|");
        }
    }
}
Q
sed -i '$d' "$W/tree/shell.qml"
printf '\n    StartProbe {\n        window: windowLoader.item\n    }\n}\n' >>"$W/tree/shell.qml"
start() { DPDF_LOG_LEVEL=warn dpdf qs ipc -p "$W/tree" call start "$@"; }
# waits for what it expects
expect() {
    wait_until "$1" 10 "${@:2}"
    fact "ok   $1"
}
is() { [ "$(start "${@:2}")" = "$1" ]; }
says() { is true says "$1"; }
has() { [ -n "$(start "$@")" ]; }
theme() {
    mkdir -p "$W/config/dms" "$W/state/dms"
    echo '{}' >"$W/config/dms/settings.json"
    echo "{\"isLightMode\": $1}" >"$W/state/dms/session.json"
}
size() {
    float_window
    hyprctl dispatch "hl.dsp.window.resize({x=$1,y=$2})" >/dev/null
    hyprctl dispatch 'hl.dsp.window.center({})' >/dev/null
    wait_until "the window to be $1 wide" 10 is "$1" width
    # past the motion of anything that moved
    sleep 0.5
}
drawn() { [ "$(start pending)" = 0 ]; }
rested() {
    wait_until "the previews in view" 60 drawn
    # past their fade
    sleep 0.8
}
# only the window
snap() {
    rested
    grim -g "$(hyprctl clients | awk '/^\tat:/ { split($2, at, ",") } /^\tsize:/ { split($2, size, ","); printf "%d,%d %dx%d", at[1], at[2], size[1], size[2]; exit }')" "$W/out/$1.png"
}

# 30 files in the folders of the sandbox, the data of the ones that were read, and the list of the first N
files=$W/home/Documents
cat >"$W/make.py" <<'P'
import json
import os
import sys
import time
import urllib.parse

home, state, data, locked = sys.argv[1:5]
count, lead = int(sys.argv[5]), sys.argv[6]


def pdf(sizes, color, title):
    objects, kids = [b"<< /Type /Catalog /Pages 2 0 R >>", None, b"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"], []
    for number, (w, h) in enumerate(sizes, 1):
        draw = f"{color} rg 0 {h * 0.72} {w} {h * 0.28} re f 1 g BT /F1 {w / 22} Tf {w / 14} {h * 0.84} Td ({title}) Tj ET 0.2 g BT /F1 {w / 9} Tf {w / 14} {h * 0.5} Td (Page {number}) Tj ET 0.75 g "
        draw += "".join(f"{w / 14} {h * 0.42 - i * h / 24} {w * (0.86 - (i % 3) * 0.1)} {h / 80} re f " for i in range(8))
        content = len(objects) + 2
        objects.append(f"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 {w} {h}] /Contents {content} 0 R /Resources << /Font << /F1 3 0 R >> >> >>".encode())
        kids.append(f"{len(objects)} 0 R")
        objects.append(f"<< /Length {len(draw)} >>\nstream\n{draw}\nendstream".encode())
    objects[1] = f"<< /Type /Pages /Count {len(sizes)} /Kids [{' '.join(kids)}] >>".encode()
    out, offsets = b"%PDF-1.7\n", []
    for number, content in enumerate(objects, 1):
        offsets.append(len(out))
        out += b"%d 0 obj\n%s\nendobj\n" % (number, content)
    table = b"".join(b"%010d 00000 n \n" % o for o in offsets)
    size = len(objects) + 1
    return out + b"xref\n0 %d\n0000000000 65535 f \n%strailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n" % (size, table, size, len(out))


A4, SLIDE, PLAN = (595, 842), (960, 540), (842, 595)
# name, folder, shape, pages, page read, days ago, kind
ALL = [
    ("Night-time ventilation trial, timber-frame office, final report July 2026", "Documents/Facilities", A4, 48, 12, 0, ""),
    ("Quarterly review Q4", "Documents/Meetings", SLIDE, 24, 7, 0, ""),
    ("Heat pump manual", "Downloads", A4, 64, 23, 1, ""),
    ("Tax statement 2025", "Documents/Money", A4, 3, 2, 1, "locked"),
    ("Ground floor plan, revision C", "Projects/Refit", PLAN, 3, 2, 4, ""),
    ("Parking permit application", "Downloads", A4, 2, 1, 5, "gone"),
    ("Budget 2027 draft", "Documents/Money", PLAN, 9, 4, 5, ""),
    ("A survey of passive cooling strategies for existing low-rise buildings", "Downloads", A4, 31, 18, 13, ""),
    ("Letter from the housing association", "Documents", A4, 2, 0, 13, ""),
    ("Onboarding slides", "Documents", SLIDE, 18, 18, 19, ""),
    ("Broken download", "Downloads", A4, 1, 0, 20, "broken"),
]
ALL += [(f"Minutes of meeting {i}", "Documents", SLIDE if i % 4 == 0 else A4, 4, 2 if i % 2 else 0, 21 + 9 * i, "") for i in range(len(ALL), 30)]
colors = ["0.12 0.45 0.4", "0.54 0.3 0.18", "0.3 0.25 0.55", "0.18 0.36 0.54", "0.48 0.18 0.18"]

gone = {"ok": 0, "gone": 5, "locked": 3, "wide": 4, "unread": 8}[lead]
order = [gone] + [i for i in range(30) if i != gone]
entries, positions = [], []
now = time.time()
for rank, i in enumerate(order[:count]):
    name, folder, shape, pages, page, days, kind = ALL[i]
    path = os.path.join(home, folder, name + ".pdf")
    os.makedirs(os.path.dirname(path), exist_ok=True)
    if kind == "locked":
        with open(locked, "rb") as source, open(path, "wb") as file:
            file.write(source.read())
    elif kind == "broken":
        with open(path, "wb") as file:
            file.write(b"%PDF-1.7\ncut off")
    elif kind == "gone":
        if os.path.exists(path):
            os.remove(path)
    elif not os.path.exists(path):
        with open(path, "wb") as file:
            file.write(pdf([shape] * pages, colors[i % len(colors)], name[:24]))
    # the order of the list is the one asked for: within a day the times differ by a millisecond
    stamp = time.strftime("%Y-%m-%dT%H:%M:%S", time.gmtime(now - days * 86400)) + ".%03dZ" % (999 - rank)
    if rank == 0:
        stamp = time.strftime("%Y-%m-%dT%H:%M:%S", time.gmtime(now + 1)) + ".000Z"
    address = "file://" + urllib.parse.quote(path)
    entries.append(f'<bookmark href="{address}" added="{stamp}" modified="{stamp}" visited="{stamp}"><info><metadata owner="http://freedesktop.org"><mime:mime-type type="application/pdf"/></metadata></info></bookmark>')
    if os.path.exists(path) and page and kind != "broken":
        info = os.stat(path)
        facts = {"size": info.st_size, "modified": info.st_mtime_ns, "pages": pages, "shape": shape[0] / shape[1], "locked": kind == "locked"}
        positions.append({"path": address, "page": page - 1, "y": 0, "zoom": 1, "facts": facts})
os.makedirs(os.path.join(state, "dpdf"), exist_ok=True)
with open(os.path.join(state, "dpdf", "positions.json"), "w") as file:
    json.dump({"entries": positions}, file)
os.makedirs(data, exist_ok=True)
with open(os.path.join(data, "recently-used.xbel"), "w") as file:
    file.write('<?xml version="1.0" encoding="UTF-8"?>\n<xbel version="1.0" xmlns:bookmark="http://www.freedesktop.org/standards/desktop-bookmarks" xmlns:mime="http://www.freedesktop.org/standards/shared-mime-info">\n' + "\n".join(entries) + "\n</xbel>\n")
P
list() {
    python3 -I "$W/make.py" "$W/home" "$W/state" "$W/data" "$W/pdfs/password.pdf" "$1" "${2:-ok}"
    start refresh
    wait_until "$1 recent files" 10 is "$1" count
}
lead=$files/Facilities/'Night-time ventilation trial, timber-frame office, final report July 2026.pdf'
quarterly=$files/Meetings/'Quarterly review Q4.pdf'
gone=$W/home/Downloads/'Parking permit application.pdf'
near() { awk "BEGIN { d = ($1) - ($2); exit !(d <= ${3:-1} && d >= -${3:-1}) }"; }
# the left and right edges that must line up, the card's preview against the grid's, and its text beside its preview
check_that() {
    local what=$1
    shift
    if "$@"; then fact "ok   $what"; else fail "$what"; fi
}
read_edges() {
    read -r hx hy hw hh <<<"$(start text Recent)"
    read -r cx cy cw ch <<<"$(start entry "$lead" "")"
    read -r px py pw ph <<<"$(start entry "$lead" preview)"
    read -r nx ny nw nh <<<"$(start entry "$lead" name)"
    read -r ex ey ew eh <<<"$(start text Earlier)"
    read -r tx ty tw th <<<"$(start entry "$quarterly" preview)"
    read -r bx by bw bh <<<"$(start named start-continue)"
    read -r mx my mw mh <<<"$(start named start-card-more)"
}
# the card's preview: in a wide window a fifth higher than the row's height, up to 300, else as high
card_height() {
    if [ "$(start width)" -gt 640 ]; then
        awk -v row="$1" 'BEGIN { h = row * 1.2; if (h > 300) h = 300; if (h < row) h = row; print h }'
    else
        echo "$1"
    fi
}
edges() {
    start scroll 0
    fits() { read_edges && near $hx $cx && near $ex $cx && near $tx $cx && near $((px - cx)) $((py - cy)) &&
        near $bx $nx && near $ph $(card_height $th) 1.5 && near $((cy + ch - py - ph)) $((py - cy)) && near $((ny - py)) $((py + ph - by - bh)); }
    # a layout that stays wrong is told below, line by line
    local end=$((SECONDS + 10))
    until fits 2>/dev/null || [ $SECONDS -ge $end ]; do sleep 0.05; done
    fact "     $1: heading $hx, card $cx+$cw, its preview $px $py ${pw}x$ph, Earlier $ex, first tile $tx+$tw, title $nx $ny, button $bx $by ${bw}x$bh"
    check_that "$1: heading, card, Earlier and the grid start on one edge" eval "near $hx $cx && near $ex $cx && near $tx $cx"
    check_that "$1: the card has the same padding left and top" near $((px - cx)) $((py - cy))
    check_that "$1: and below the preview" near $((cy + ch - py - ph)) $((py - cy))
    check_that "$1: the card's preview is $(card_height $th) high, for a first row of $th" near $ph $(card_height $th) 1.5
    check_that "$1: the button starts on the title's left edge" near $bx $nx
    check_that "$1: the text beside the preview is centred on it" near $((ny - py)) $((py + ph - by - bh))
    check_that "$1: the menu button keeps that padding on the right and above" eval "near $((cx + cw - mx - mw)) $((px - cx)) && near $((my - cy)) $((py - cy))"
    check "$1: how far the grid's right edge is from the card's" "$(right_gap "$((cx + cw))")" 1
}
# a page too wide for the text beside it takes half the card at most, and is lower than the row
wide_lead() {
    list 3 wide
    local plan=$W/home/Projects/Refit/'Ground floor plan, revision C.pdf'
    fits() {
        read -r cx cy cw ch <<<"$(start entry "$plan" "")"
        read -r px py pw ph <<<"$(start entry "$plan" preview)"
        read -r tx ty tw th <<<"$(start entry "$lead" preview)"
        read -r bx by bw bh <<<"$(start named start-continue)"
        [ $((pw * 2)) -le $((cw + 2)) ] && [ "$ph" -lt "$th" ] && [ $((bx + bw)) -le $((cx + cw)) ]
    }
    local end=$((SECONDS + 10))
    until fits 2>/dev/null || [ $SECONDS -ge $end ]; do sleep 0.05; done
    check_that "$1: a wide page is held to half the card (${pw}x$ph in ${cw}), the button inside it" fits
}
right_gap() {
    local path x y w h best=0
    while read -r path; do
        read -r x y w h <<<"$(start entry "$path" preview)"
        [ -n "$h" ] && [ $((x + w)) -gt $best ] && best=$((x + w))
    done < <(sed -n 's/.*href="file:\/\/\([^"]*\)".*/\1/p' "$W/data/recently-used.xbel" | sed -n 2,12p | python3 -I -c 'import sys,urllib.parse; [print(urllib.parse.unquote(l.strip())) for l in sys.stdin]')
    echo $(($1 > best ? $1 - best : best - $1))
}

theme true
stop "$APP"
start_app
wait_until "the probe" 10 is 0 count

size 1100 720
snap empty-light
expect "no files: a message" says "No recent files"
expect "the page has its own tab" says "New tab"
size 420 720
snap empty-narrow-light

size 1100 720
list 1
snap one-light
expect "one file has its card" says "Page 12 of 48"
expect "and no heading below it" is false says Earlier
read -r x y w h <<<"$(start entry "$lead" preview)"
check_that "one file: the preview is a fifth higher than a row would aim for (${h})" near "$h" 269 1.5
list 3
snap three-light
list 30
snap many-light
expect "the card says where the user was" says "Page 12 of 48"
expect "a wide card has folder and date on one line" says "~/Documents/Facilities, opened today"
expect "previews are asked for what is in view only" eval '[ "$(start wanted)" -lt 14 ]'
edges "1100 wide"
# a wider window, where the card's preview is higher than any in the grid
size 1000 720
drawn
rested
read -r x y w h <<<"$(start entry "$lead" preview)"
read -r tx ty tw th <<<"$(start entry "$quarterly" preview)"
check_that "1000 wide: the preview (${h}) is a fifth higher than the first row ($th)" near "$h" "$(card_height "$th")" 1.5
# the picture is in device pixels
sharp() { awk -v made="$(start pixels "$lead")" -v shown="$h" -v scale="${HEADLESS_SCALE:-1}" 'BEGIN { exit !(made >= shown * scale - 1) }'; }
wait_until "a picture with a pixel for each one on screen" 30 sharp
fact "ok   and its picture has a pixel for each one on screen"
size 1100 720
start scroll 400
snap many-light-scrolled
start scroll 100000
snap many-light-end
start scroll 0

# the keyboard: arrows, the menu and the tooltip of a cut name
start focus "$lead"
press() { wtype -k "$1"; }
press Down
# to the tile under the middle of the card
heat=$W/home/Downloads/'Heat pump manual.pdf'
expect "Down leads from the card into the grid" is "$heat" focused
press Right
expect "Right to the next file" is "$files/Money/Tax statement 2025.pdf" focused
press Up
expect "and Up back to the card" is "$lead" focused
start focus "$gone"
menu_open() { says "Remove from list"; }
menu_closed() { is false says "Remove from list"; }
press Menu
expect "a gone file's menu" menu_open
# past its motion
sleep 0.5
snap menu-gone
press Escape
expect "Escape closes it" menu_closed
start focus "$quarterly"
press Menu
expect "a file's menu" menu_open
sleep 0.5
snap menu
press Escape
expect "Escape closes that too" menu_closed
at() { pointer m $(hyprctl clients | awk -v x="$1" -v y="$2" -v w="$3" -v h="$4" '/^\tat:/ { split($2, at, ","); printf "%d %d", at[1] + x + w / 2, at[2] + y + h / 2; exit }'); }
at $(start entry "$quarterly" preview)
sleep 0.8
snap hover
cut="$W/home/Downloads/A survey of passive cooling strategies for existing low-rise buildings.pdf"
start scroll 250
sleep 0.4
at $(start entry "$cut" name)
sleep 1.2
snap tooltip
start scroll 0
pointer m 1 1

size 420 720
list 30
snap many-narrow-light
edges "420 wide"
expect "a narrow card shows the date whole" is true whole "pened today"
start scroll 420
snap many-narrow-light-scrolled
start scroll 0
list 3 gone
snap gone-narrow-light
list 3 locked
snap locked-narrow-light
wide_lead "420 wide"
expect "also beside a wide page" is true whole "pened today"
size 420 320
expect "and in the smallest window" is true whole "pened today"
size 420 720
snap landscape-narrow-light
list 3 unread
snap unread-narrow-light
list 1
snap one-narrow-light
size 1100 720
list 3 gone
snap gone-light
list 3 locked
snap locked-light
list 3 wide
snap landscape-light
list 3 unread
snap unread-light
list 30
start focus "$gone"
press Menu
expect "the menu to take it off" menu_open
press Down
press Return
expect "its menu takes it off the list" is 29 count

theme false
stop "$APP"
start_app
wait_until "the probe" 10 has named start-settings
size 1100 720
list 30
snap many-dark
list 3 gone
snap gone-dark
list 3 locked
snap locked-dark
list 3 wide
snap landscape-dark
list 0
snap empty-dark
size 420 720
list 30
snap many-narrow-dark
list 3 locked
snap locked-narrow-dark
list 3 wide
snap landscape-narrow-dark
list 3 gone
snap gone-narrow-dark

# left while pictures are being made: nothing is asked for any more, and the app stays usable
size 1100 720
list 30
# the list has whole milliseconds, and its newest entry is a second ahead
sleep 2
open_pdf "$W/pdfs/text.pdf"
expect "with a document open no previews are asked for" wait_until "the list to be empty" 5 is 0 wanted

# what a real reading leaves on the card
wtype -k End
# closing the tab remembers the page in view
last_page() { ask info | grep -q '"page":499[,}]'; }
expect "End shows the last page" last_page
wtype -M ctrl -k w -m ctrl
text=$W/pdfs/text.pdf
wait_until "the start page" 10 eval '[ -n "$(start entry "$text" "")" ]'
expect "the file just read has the card, at the page it was left at" says "Page 500 of 500"
sleep 0.5
snap after-reading
read -r x y w h <<<"$(start named start-continue)"
at "$x" "$y" "$w" "$h"
sleep 0.2
pointer c
expect "Continue reading opens it" wait_until "the file" 10 is "$text" current
expect "the file takes the place of the page's tab" is false says "New tab"
snap tab-only-document

# the page beside open documents
start start
expect "the page has its tab after the document's" says "New tab"
size 1870 900
snap tabs-one-1870-dark
open_pdf "$lead"
start start
snap tabs-two-1870-dark
theme true
size 1100 720
snap tabs-two-1100-light
size 420 720
snap tabs-two-420-light
theme false
size 420 720
snap tabs-two-420-dark
# dragging tabs while the page shows, which pressing one of them leaves
theme true
size 1100 720
file_a=$(basename "$text") file_b=$(basename "$lead")
# from the middle of one tab's name to another's, or so many points to the right
drag_tab() {
    local x y w h to i
    read -r x y w h <<<"$(start text "$1")"
    x=$((x + 20)) y=$((y + h / 2))
    case $2 in
    *[!0-9-]*)
        local tx ty tw th
        read -r tx ty tw th <<<"$(start text "$2")"
        to=$((tx + tw + 40))
        ;;
    *) to=$((x + $2)) ;;
    esac
    at "$x" "$y" 0 0
    pointer s 100
    pointer d
    for i in $(seq 1 12); do
        at $((x + (to - x) * i / 12)) "$y" 0 0
        pointer s 30
    done
    pointer s 200
    pointer u
    # not left on the + button, whose tooltip reads like the tab
    pointer m 5 300
    sleep 0.3
}
start start
expect "two documents and the page" eval 'is "$file_a|$file_b" tabs && says "New tab"'
drag_tab "$file_a" "$file_b"
snap drag-after
expect "a tab dragged behind the other stays there" wait_until "the order" 10 is "$file_b|$file_a" tabs
expect "and is in front" is "$text" current
expect "and the page's tab is gone" is false says "New tab"
start start
drag_tab "$file_b" 3
expect "a click that moves a little opens the tab" wait_until "the file" 10 is "$lead" current
expect "and moves nothing" is "$file_b|$file_a" tabs
start start
drag_tab "New tab" -300
sleep 0.5
expect "the page's tab stays behind the documents" eval 'is "$file_b|$file_a" tabs && says "New tab" && is "" current'
read -r x y w h <<<"$(start named start-card-more)"
at "$x" "$y" "$w" "$h"
sleep 0.8
snap more-hovered
pointer m 5 300
wtype -M ctrl -k w -m ctrl
expect "Ctrl+W leaves the page for the file used last" is false says "New tab"
finish
