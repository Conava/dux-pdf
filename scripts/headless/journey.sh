# One visit from start to end: open, search, edit, save, quit and open again. Poppler reads what was saved.
# headless-timeout: 300
# headless-scale: 1.5

cat >"$W/tree/JourneyProbe.qml" <<'Q'
import QtQuick
import Quickshell
import Quickshell.Io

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
    function named(name) {
        return find(content, item => item.objectName === name && item.visible);
    }
    function middleOf(item) {
        const at = item?.mapToItem(null, item.width / 2, item.height / 2);
        return at ? Math.round(at.x) + " " + Math.round(at.y) : "";
    }

    property IpcHandler handler: IpcHandler {
        target: "journey"

        function ready(): string {
            return root.content ? "1" : "0";
        }
        function get(name: string, path: string): string {
            let value = name === "window" ? root.window : root.named(name);
            for (const part of path.split("."))
                value = value?.[part];
            return JSON.stringify(value) ?? "";
        }
        function annots(page: int): string {
            const view = root.named("pageView");
            return JSON.stringify(view.overlays[view.pages[page - 1][0]]?.annots ?? []);
        }
        function middle(name: string): string {
            const item = root.named(name);
            return item?.enabled ? root.middleOf(item) : "";
        }
        function at(page: int, x: real, y: real): string {
            const view = root.named("pageView");
            const at = view.mapToItem(null, view.mapFromPage(view.pages[page - 1][0], Qt.point(x, y)));
            return Math.round(at.x) + " " + Math.round(at.y);
        }
        function clip(): string {
            return Quickshell.clipboardText;
        }
        function grid(open: string): void {
            root.window.gridOpen = open === "1";
        }
        function cell(slot: int): string {
            const g = root.find(root.content, item => item.minimumCellWidth !== undefined);
            const cell = g ? root.find(g, item => item.pageId !== undefined && item.presence !== undefined && !item.gone && item.slot === slot) : null;
            return cell && g.moving === 0 && cell.x === g.slotX(slot) && cell.y === g.slotY(slot) ? root.middleOf(cell) : "";
        }
    }
}
Q
docs=$W/home/Documents
mkdir -p "$docs"
file=$docs/journey.pdf
cp "$W/pdfs/text.pdf" "$file"
kill "$APP"
wait_until "the first start to end" 10 eval '! kill -0 $APP 2>/dev/null'
sed -i '$d' "$W/tree/shell.qml"
printf '\n    JourneyProbe {\n        window: windowLoader.item\n    }\n}\n' >>"$W/tree/shell.qml"

probe() { DPDF_LOG_LEVEL=warn dpdf qs ipc -p "$W/tree" call journey "$@"; }
expect() {
    local what=$1
    shift
    if "$@"; then fact "ok   $what"; else fail "$what"; fi
}
is() { [ "$(probe get "$1" "$2")" = "$3" ]; }
isnt() { ! is "$@"; }
ctrl() { wtype -M ctrl -k "$1" -m ctrl; sleep 0.2; }
press() { wtype -k "$1"; sleep 0.2; }
to() { pointer m $(($1 + 1)) "$2"; pointer m "$1" "$2"; sleep 0.15; }
click() {
    local at
    wait_until "$1 to show" 5 eval '[ -n "$(probe middle '"$1"')" ]'
    sleep 0.3
    at=$(probe middle "$1")
    to $at
    pointer c
    sleep 0.2
}
pull() {
    local i
    to "$1" "$2"
    pointer d
    for i in $(seq 1 10); do pointer m $(($1 + ($3 - $1) * i / 10)) $(($2 + ($4 - $2) * i / 10)); pointer s 15; done
    sleep 0.3
    pointer u
    sleep 0.3
}
drag() {
    local a b c d
    read -r a b < <(probe at 1 "$1" "$2")
    read -r c d < <(probe at 1 "$3" "$4")
    pull "$a" "$b" "$c" "$d"
}
kinds() { probe annots 1 | python3 -I -c 'import json, sys; print(" ".join(sorted(a["kind"] for a in json.load(sys.stdin))))'; }
have() { [ "$(kinds)" = "$1" ]; }
theme() {
    mkdir -p "$W/config/dms" "$W/state/dms"
    echo '{}' >"$W/config/dms/settings.json"
    echo "{\"isLightMode\": $1}" >"$W/state/dms/session.json"
    sleep 0.8
}
open_file() {
    dpdf "$file" >/dev/null 2>&1
    wait_until "the file to show" 30 ask_is "$file" shows
    wait_until "the window's probe" 10 eval '[ "$(probe ready)" = 1 ]'
}

theme true
start_app
open_file
shot opened

ctrl f
wtype "phrase that runs over the end"
wait_until "500 matches" 30 eval '[ "$(probe get searchCount text)" = "\"1 of 500\"" ]'
fact "ok   search: 1 of 500"
sleep 0.4
shot search
press Escape

read -r x y < <(probe at 1 100 105)
to "$x" "$y"
pointer c
pointer c
wait_until "a word" 5 is pageView selection.settled true
ctrl c
sleep 0.3
expect "copy: a double click copies the word ($(probe clip))" [ "$(probe clip)" = edge ]
sleep 0.8

drag 60 124 300 124
wait_until "a selection" 5 is pageView selection.settled true
click mark-highlight
wait_until "the highlight in browse mode" 8 have highlight
fact "ok   highlight while reading"
shot browse-highlight

wtype h
sleep 0.3
from=$(ask scrollY)
read -r x y < <(probe at 1 300 250)
pull "$x" "$y" "$x" $((y - 90))
moved=$(($(ask scrollY) - from))
ratio=$(probe get pageView pixelRatio)
check "hand: pixels between pointer and page, $moved moved for 90 logical" \
    "$(awk "BEGIN { d = $moved - 90 * $ratio; print d < 0 ? -d : d }")" 2
expect "hand: nothing gets selected" is pageView selection.range null
sleep 1
wtype v
sleep 0.2
ask scrollTo 1 >/dev/null
wait_until "page 1 again" 8 ask_is 1 sharp

ctrl e
wait_until "edit mode" 8 eval '[ -n "$(probe middle tool-highlight)" ]'
sleep 0.8
click tool-highlight
drag 60 180 300 180
wait_until "the second highlight" 8 have "highlight highlight"
fact "ok   highlight in edit mode"
click tool-note
read -r x y < <(probe at 1 470 200)
to "$x" "$y"
pointer c
wait_until "the comment field" 8 is commentCard enabled true
sleep 0.4
wtype "Seen on the journey"
sleep 0.3
press Escape
wait_until "the note" 8 have "highlight highlight note"
sleep 1
expect "the note has its comment" eval 'probe annots 1 | grep -q "Seen on the journey"'
shot edited

click tool-select
probe grid 1
wait_until "the page grid" 8 eval '[ -n "$(probe cell 1)" ]'
sleep 1
to $(probe cell 1)
pointer c
sleep 0.3
press Delete
wait_until "498 cells to settle" 8 eval 'is window shownDocument.pages.length 499 && [ -n "$(probe cell 2)" ]'
fact "ok   page 2 deleted"
sleep 1
first=$(probe get window shownDocument.pages.0.0)
read -r a b < <(probe cell 0)
read -r c d < <(probe cell 2)
pull "$a" "$b" $((c + 40)) "$d"
wait_until "page 1 to move" 8 isnt window shownDocument.pages.0.0 "$first"
fact "ok   page 1 moved"
sleep 1
shot grid
probe grid 0
sleep 0.6
ctrl s
wait_until "the file to be saved" 15 is window shownDocument.dirty false
fact "ok   saved"

pages=$(pdfinfo "$file" | sed -n 's/^Pages: *//p')
expect "Poppler: 499 pages ($pages)" [ "$pages" = 499 ]
order=$(for n in 1 2 3 4 5; do pdftotext -f $n -l $n "$file" - | grep -m1 -o '^Chapter [0-9]*' | cut -d' ' -f2; done | tr '\n' ' ')
fact "     chapters on the first five pages: $order"
expect "Poppler: chapter 2 is gone and chapter 1 is no longer first" eval '! grep -qw 2 <<<"$order" && [ "${order%% *}" != 1 ] && grep -qw 1 <<<"$order"'
place=$(tr ' ' '\n' <<<"$order" | grep -nx 1 | cut -d: -f1)
pdftoppm -r 80 -f "${place:-1}" -l "${place:-1}" -png -singlefile "$file" "$W/out/poppler"
pdftoppm -r 80 -f "${place:-1}" -l "${place:-1}" -png -singlefile -hide-annotations "$file" "$W/poppler-bare"
differ=$(magick compare -metric AE "$W/out/poppler.png" "$W/poppler-bare.png" null: 2>&1 | awk '{ print int($1) }')
expect "Poppler draws the annotations ($differ pixels differ from the page without)" [ "${differ:-0}" -gt 200 ]

hyprctl dispatch 'hl.dsp.window.close()' >/dev/null
wait_until "the app to end" 20 eval '! kill -0 $APP 2>/dev/null && ! kill -0 $UI 2>/dev/null'
fact "ok   quit"
start_app
open_file
expect "reopened: 499 pages" is window shownDocument.pages.length 499
ask scrollTo "${place:-1}" >/dev/null
wait_until "the annotated page" 8 ask_is 1 sharp
annots=$(probe annots "${place:-1}")
wait_until "the annotations" 8 eval '[ "$(probe annots '"${place:-1}"')" != "[]" ]'
annots=$(probe annots "${place:-1}")
kinds=$(python3 -I -c 'import json, sys; print(" ".join(sorted(a["kind"] for a in json.loads(sys.argv[1]))))' "$annots")
expect "reopened: both highlights and the note are there ($kinds)" [ "$kinds" = "highlight highlight note" ]
expect "reopened: the comment is there" grep -q "Seen on the journey" <<<"$annots"
sleep 1
shot reopened
theme false
shot reopened-dark
finish
