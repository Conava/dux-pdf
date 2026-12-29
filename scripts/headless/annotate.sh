# Marking and editing. After every step the window shows what the backend has.
# headless-timeout: 900
# headless-wayland-log

cat >"$W/tree/AnnotateProbe.qml" <<'Q'
import QtQuick
import Quickshell.Io
import qs.Modules.Edit

QtObject {
    id: root

    property var window: null
    readonly property Item content: window?.contentItem?.Window.window?.contentItem ?? null
    // draws every frame, so a gap means a late one and not that nothing changed
    property FrameAnimation drawing: FrameAnimation {
        running: false
        onTriggered: root.content.Window.window.update()
    }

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

    property IpcHandler handler: IpcHandler {
        target: "annotate"

        function ready(): string {
            return root.content ? "1" : "0";
        }
        function get(name: string, path: string): string {
            let value = name === "window" ? root.window : name === "edit" ? EditState : root.named(name);
            for (const part of path.split("."))
                value = value?.[part];
            return JSON.stringify(value) ?? "";
        }
        function annots(page: int): string {
            const view = root.named("pageView");
            return JSON.stringify(view.overlays[view.pages[page - 1][0]]?.annots ?? null);
        }
        function calm(): string {
            return EditState.sending === 0 && EditState.drafts.length === 0 && !EditState.drawing && !EditState.growing && !EditState.held ? "1" : "0";
        }
        // Takes the next change back before the open card has read what it did.
        function undoAtOnce(): void {
            const document = root.window.shownDocument;
            const card = root.named("commentCard").parent;
            const once = () => {
                document.annotationsChanged.disconnect(once);
                card.asked++;
            };
            document.annotationsChanged.connect(once);
            document.undo();
        }
        // shown in full, so nothing is fading in
        function solid(name: string): string {
            let item = root.named(name);
            let opacity = item ? 1 : 0;
            for (; item; item = item.parent)
                opacity *= item.opacity;
            return opacity === 1 ? "1" : "0";
        }
        function cursor(): string {
            return root.find(root.content, item => item.objectName === "editPointer" && item.containsMouse)?.cursorShape ?? "";
        }
        function draw(on: string): void {
            root.drawing.running = on === "1";
        }
        function middle(name: string): string {
            const item = root.named(name);
            if (!item || !item.enabled)
                return "";
            const at = item.mapToItem(null, item.width / 2, item.height / 2);
            return Math.round(at.x) + " " + Math.round(at.y);
        }
        function middleOfText(text: string): string {
            const item = root.find(root.content, item => item.text === text && item.visible && item.width > 0);
            const at = item?.mapToItem(null, item.width / 2, item.height / 2);
            return at ? Math.round(at.x) + " " + Math.round(at.y) : "";
        }
        function at(page: int, x: real, y: real): string {
            const view = root.named("pageView");
            const at = view.mapToItem(null, view.mapFromPage(view.pages[page - 1][0], Qt.point(x, y)));
            return Math.round(at.x) + " " + Math.round(at.y);
        }
    }
}
Q
kill "$APP"
wait_until "the first start to end" 10 eval '! kill -0 $APP 2>/dev/null'
sed -i '$d' "$W/tree/shell.qml"
printf '\n    AnnotateProbe {\n        window: windowLoader.item\n    }\n}\n' >>"$W/tree/shell.qml"
# the points clicked and dragged lie where they do at fit width
mkdir -p "$W/config/dpdf"
echo '{"fit":"width"}' >"$W/config/dpdf/config.json"
start_app
probe() { DPDF_LOG_LEVEL=warn dpdf qs ipc -p "$W/tree" call annotate "$@"; }
wait_until "the probe" 10 eval '[ "$(probe ready)" = 1 ]'

expect() {
    local what=$1
    shift
    if "$@"; then fact "ok   $what"; else fail "$what"; fi
}
is() { [ "$(probe get "$1" "$2")" = "$3" ]; }
isnt() { ! is "$@"; }
soon() { local what=$1; shift; for _ in $(seq 1 60); do "$@" && break; sleep 0.05; done; expect "$what" "$@"; }
theme() {
    mkdir -p "$W/config/dms" "$W/state/dms"
    echo '{}' >"$W/config/dms/settings.json"
    echo "{\"isLightMode\": $1}" >"$W/state/dms/session.json"
    sleep 0.8
}
size() {
    float_window
    hyprctl dispatch "hl.dsp.window.resize({x=$1,y=$2})" >/dev/null
    hyprctl dispatch 'hl.dsp.window.move({x=0,y=0})' >/dev/null
    wait_until "the window to be $1 wide" 5 is window width "$1"
    sleep 0.6
}
ctrl() { wtype -M ctrl -k "$1" -m ctrl; sleep 0.15; }
press() { wtype -k "$1"; sleep 0.15; }
to() { pointer m $(($1 + 1)) "$2"; pointer m "$1" "$2"; sleep 0.1; }
click() {
    local at
    at=$(probe middle "$1")
    [ -n "$at" ] || { fail "nothing to click: $1"; return; }
    to $at
    pointer c
    sleep 0.15
}
tap() { to $(probe at 1 "$1" "$2"); pointer c; sleep 0.15; }
drag() {
    local a b c d
    read -r a b < <(probe at 1 "$1" "$2")
    read -r c d < <(probe at 1 "$3" "$4")
    pull "$a" "$b" "$c" "$d"
}
pull() {
    local i
    to "$1" "$2"
    pointer d
    for i in $(seq 1 10); do pointer m $(($1 + ($3 - $1) * i / 10)) $(($2 + ($4 - $2) * i / 10)); pointer s 12; done
    sleep 0.25
    pointer u
    sleep 0.1
}
calm() { [ "$(probe calm)" = 1 ]; }
doc() { probe get window shownDocument.docId | tr -d '"'; }
page_info() { dpdf ipc page.info "docId=$(doc)" page="$(probe get window shownDocument.pages.0.0 | tr -d '"')"; }
looks() {
    python3 -I -c 'import json, sys
data = json.load(sys.stdin)
if isinstance(data, dict): data = data["annots"]
def r(v): return [r(x) for x in v] if isinstance(v, list) else round(v, 2) if isinstance(v, (int, float)) else v
print(json.dumps([{k: r(a.get(k)) for k in ("id", "kind", "rect", "strokes", "quads", "color", "width", "text", "fill", "border", "borderColor", "radius", "padding")} for a in data], ensure_ascii=False))'
}
agree() { [ "$(probe annots 1 | looks)" = "$(page_info | looks)" ]; }
# of N FIELD: a field of annotation N on the page, counted from the end when N is negative. of count: how many there are
of() {
    page_info | python3 -I -c 'import json, sys
a = json.load(sys.stdin)["annots"]
print(len(a) if sys.argv[1] == "count" else json.dumps(a[int(sys.argv[1])].get(sys.argv[2]), ensure_ascii=False))' "$@"
}
step() {
    wait_until "$1 to be done" 5 calm
    soon "$1: the window shows what the document has" agree
}
# differ A B CROP: how much two screenshots differ in that part, in %
differ() {
    local shot
    for shot in "$1" "$2"; do magick "$W/out/$shot.png" -crop "$3" +repage "$W/$shot-part.png"; done
    magick compare -metric RMSE "$W/$1-part.png" "$W/$2-part.png" null: 2>&1 | sed 's/.*(\(.*\))/\1/' | awk '{ print $1 * 100 }'
}
count() { [ "$(of count)" = "$1" ]; }
equals() { [ "$(of "$1" "$2")" = "$3" ]; }
rev() { probe get window shownDocument.rev; }
text=$W/pdfs/text.pdf
theme true
open_pdf "$text"
size 1100 760
wait_until "a sharp page" 5 ask_is 1 sharp

start=$(rev)
drag 300 130 420 260
press Escape
tap 300 300
press Delete
expect "nothing on a page changes while reading" [ "$(rev)" = "$start" ]
expect "no tools while reading" [ -z "$(probe middle editTools)" ]
drag 100 124 300 142
wait_until "a selection" 3 is pageView selection.settled true
sleep 0.4
shot browse-selection
expect "only Highlight next to Copy" eval '[ -n "$(probe middle mark-highlight)" ] && [ -z "$(probe middle mark-underline)" ] && [ -z "$(probe middle commentSelection)" ]'
click mark-highlight
sleep 0.1
shot browse-wipe
step "a highlight while reading"
expect "it is one highlight in the usual color" eval 'count 1 && equals 0 kind "\"highlight\"" && equals 0 color "\"#ffd54a\""'
expect "the selection is gone" is pageView selection.range null
sleep 0.4
shot browse-highlighted
ctrl z
soon "Undo takes it back" count 0

ctrl e
wait_until "the tools" 5 eval '[ -n "$(probe middle editTools)" ]'
sleep 0.5
shot edit
click tool-highlight
click toolColor
sleep 0.4
shot colors
expect "no black for a highlighter" [ -z "$(probe middle 'color-#000000')" ]
click 'color-#7bd88f'
sleep 0.4
drag 100 124 300 142
step "a highlight"
click tool-underline
drag 100 160 300 160
step "an underline"
click tool-strikeout
drag 100 180 300 180
step "a strikeout"
expect "three markups" eval 'count 3 && equals 0 color "\"#7bd88f\"" && equals 1 kind "\"underline\"" && equals 2 kind "\"strikeout\""'
click tool-note
tap 450 200
wait_until "the note's comment field" 5 is commentCard enabled true
sleep 0.3
wtype "Read this again"
sleep 0.2
shot note
press Escape
step "a note"
expect "the note has its comment" equals 3 text '"Read this again"'
expect "the tool stays" is edit tool '"note"'
click tool-draw
click toolWidth
sleep 0.4
shot widths
press Escape
drag 330 230 480 260
drag 480 230 330 260
at=$(probe at 1 320 220) && read -r x y < <(probe at 1 490 270) && set -- $at
r=${HEADLESS_SCALE:-1}
crop=$(awk "BEGIN { printf \"%dx%d+%d+%d\", ($x - $1) * $r, ($y - $2) * $r, $1 * $r, $2 * $r }")
shot drawn
step "a drawing"
sleep 0.2
shot drawn-saved
expect "two quick strokes are one drawing" eval 'count 5 && equals 4 kind "\"ink\"" && [ "$(of 4 strokes | grep -o "\[\|\]" | wc -l)" = 6 ]'
differ=$(differ drawn drawn-saved "$crop")
check "drawn and saved lines differ, in %" "$differ" 4
click tool-textbox
tap 120 300
wait_until "the text box" 3 eval '[ -n "$(probe middle textBoxEditor)" ]'
expect "text is black at first" is edit typedLook.color '"#000000"'
wtype "Checked 中文 "
click boxText
sleep 0.4
shot colors-text
click 'color-#ff7eb6'
sleep 0.4
wtype "مرحبا against the log"
sleep 0.5
expect "no card while typing" is commentCard enabled ""
shot typing
tap 400 380
step "a text box"
sleep 0.2
shot textbox
expect "it has its text" equals 5 text '"Checked 中文 مرحبا against the log"'
expect "in the color picked while typing" equals 5 color '"#ff7eb6"'
expect "a click outside only ends the typing" count 6

click tool-select
pointer m 5 5
before=$(of 3 rect)
drag 450 200 480 220
step "a moved note"
expect "it moved by 30 and 20 points: $before to $(of 3 rect)" python3 -I -c 'import json, sys; a, b = map(json.loads, sys.argv[1:]); sys.exit(abs(b[0] - a[0] - 30) > 1.5 or abs(b[1] - a[1] - 20) > 1.5)' "$before" "$(of 3 rect)"
expect "no card after moving" is commentCard enabled ""
before=$(of 3 rect)
press Right
press Right
press Down
step "a note moved by keys"
expect "by 2 and 1 points" python3 -I -c 'import json, sys; a, b = map(json.loads, sys.argv[1:]); sys.exit(abs(b[0] - a[0] - 2) > .01 or abs(b[1] - a[1] - 1) > .01)' "$before" "$(of 3 rect)"
tap 480 220
wait_until "the card of the note" 5 is commentCard enabled true
sleep 0.4
to $(probe middle commentField); pointer c
wtype " tomorrow"
click tool-select
step "a longer comment"
expect "the comment was added" eval 'of 3 text | grep -q tomorrow'
tap 330 230
wait_until "the card of the drawing" 5 is commentCard enabled true
sleep 0.4
shot drawing-card
expect "a drawing can be black" [ -n "$(probe middle 'color-#000000')" ]
click width-6
step "a wider line"
expect "6 points" equals 4 width 6
click 'color-#e5484d'
step "a red drawing"
expect "red" equals 4 color '"#e5484d"'
press Escape
tap 150 300
soon "a click chooses the text box" is edit 'chosenBox.kind' '"textbox"'
sleep 0.4
expect "without a card" is commentCard enabled ""
shot textbox-chosen
press Escape
expect "Escape lets go of it" is edit chosen null
tap 150 300
before=$(of 5 rect)
expect "no background and no border at first, but round corners" eval 'equals 5 fill "\"\"" && equals 5 border 0 && equals 5 radius 4'
click boxFill
sleep 0.4
shot fills
click 'color-#fff3c4'
step "a background"
click boxBorder
sleep 0.4
click 'color-#4c8dff'
step "a border"
shot borders
press Escape
sleep 0.3
expect "they are on and the text stayed" eval 'equals 5 fill "\"#fff3c4\"" && equals 5 border 1 && equals 5 borderColor "\"#4c8dff\"" && [ "$(of 5 rect)" = "$before" ]'
click boxText
sleep 0.4
click 'color-#000000'
step "black text"
expect "the border keeps its color" eval 'equals 5 color "\"#000000\"" && equals 5 borderColor "\"#4c8dff\""'
sleep 0.3
shot textbox-framed
read -r x y < <(probe middle handle-se)
pull "$x" "$y" $((x - 60)) $((y + 10))
step "a narrower text box"
expect "no card after resizing" is commentCard enabled ""
expect "it is narrower and holds its text: $before to $(of 5 rect)" python3 -I -c 'import json, sys; a, b = map(json.loads, sys.argv[1:]); sys.exit(not (b[2] < a[2] - 30 and b[3] > a[3]))' "$before" "$(of 5 rect)"
sleep 0.2
shot resized
press Delete
soon "Delete removes the chosen one" count 5
sleep 0.4
shot deleted
to $(probe middleOfText Undo); pointer c
soon "Undo in the message brings it back" count 6
press Escape
all=$(page_info | looks)

steps=0
while [ "$(probe get window shownDocument.canUndo)" = true ] && [ "$steps" -lt 60 ]; do ctrl z; steps=$((steps + 1)); done
soon "undo leaves the page as it was, after $steps steps" count 0
soon "and the window shows it" agree
for _ in $(seq 1 "$steps"); do ctrl y; done
soon "redo brings everything back" eval '[ "$(page_info | looks)" = "$all" ]'
soon "and the window shows it" agree

n=$(of count)
click tool-draw
drag 100 380 200 400
ctrl z
sleep 1.2
expect "undo right after a stroke takes the stroke" count "$n"
click tool-textbox
tap 120 378
wtype "left open"
sleep 0.3
ctrl e
wait_until "browse mode" 5 is window shownDocument.mode '"browse"'
soon "leaving edit mode keeps the text being typed" equals -1 text '"left open"'
expect "the tools are gone" eval 'sleep 0.5; [ -z "$(probe middle editTools)" ]'
n=$(of count)
ctrl z
expect "undo while reading leaves earlier edits alone" count "$n"
drag 100 300 300 300
wait_until "a selection" 3 is pageView selection.settled true
sleep 0.3
click mark-highlight
step "another highlight while reading"
expect "in the color last used" equals -1 color '"#7bd88f"'
to $(probe middleOfText Undo); pointer c
soon "the message's Undo takes it back" count "$n"
ctrl z
expect "and nothing else" count "$n"

ctrl e
wait_until "the tools" 5 eval '[ -n "$(probe middle editTools)" ]'
sleep 0.5
click tool-draw
read -r x y < <(probe at 1 300 400)
to "$x" "$y"
pointer d; pointer s 30; pointer m $((x + 2)) "$y"; pointer s 30; pointer u; pointer s 80; pointer d
for i in $(seq 1 20); do pointer m $((x + i * 6)) $((y + i * 2)); pointer s 10; done
pointer s 100
pointer u
sleep 3.8
expect "a second stroke right after the first counts" eval 'count $((n + 1)) && [ "$(of -1 strokes | grep -o "\[" | wc -l)" = 3 ]'
ctrl z

ring() {
    local points x y
    mapfile -t points < <(python3 -I -c 'import math, sys
x, y, r = map(float, sys.argv[1:])
for i in range(25): print(round(x + r * math.sin(i * math.pi / 12), 1), round(y - r * math.cos(i * math.pi / 12), 1))' "$@")
    read -r x y < <(probe at 1 ${points[0]})
    to "$x" "$y"
    pointer d
    for i in "${points[@]:1}"; do
        read -r x y < <(probe at 1 $i)
        pointer m "$x" "$y"
        pointer s 12
    done
    sleep 0.2
    pointer u
}
kind_count() { page_info | python3 -I -c 'import json, sys; print(sum(a["kind"] == sys.argv[1] for a in json.load(sys.stdin)["annots"]))' "$1"; }
n=$(of count)
ring 400 330 35
sleep 1
drag 388 322 389 325
sleep 0.8
drag 412 322 413 325
sleep 0.8
drag 385 342 415 344
sleep 0.4
shot smiley
expect "a smiley waits as one drawing" eval 'is edit drawing.strokes.length 4 && count $n'
ctrl z
expect "Undo takes back its mouth only" eval 'is edit drawing.strokes.length 3 && count $n'
shot smiley-undone
click slot-undo
expect "and the button an eye" is edit drawing.strokes.length 2
ctrl y
expect "Redo brings the eye back" is edit drawing.strokes.length 3
click slot-redo
expect "and the button the mouth" is edit drawing.strokes.length 4
step "a smiley"
expect "it is one annotation" eval 'count $((n + 1)) && [ "$(of -1 strokes | grep -o "\[" | wc -l)" = 5 ]'
drag 100 400 112 412
ctrl z
ctrl z
soon "Undo takes back all of it now" count "$n"
ctrl y
soon "Redo repeats the steps in their order" count $((n + 1))
ctrl y
expect "and the stroke last" is edit drawing.strokes.length 1
ctrl z
ctrl z
soon "both are gone again" count "$n"
sleep 0.5
drag 372 318 373 330
sleep 0.4
drag 428 318 429 330
sleep 0.4
drag 360 354 440 356
sleep 0.4
ring 400 330 70
expect "also a large one with its face last" is edit drawing.strokes.length 4
step "a large smiley"
sleep 0.3
shot smiley-large
expect "is one annotation" count $((n + 1))
drag 100 400 112 412
drag 300 400 312 390
soon "a stroke far away sends the one before at once" count $((n + 2))
step "two ticks"
expect "and is a drawing of its own" count $((n + 3))

all=$(page_info | looks)
inks=$(kind_count ink)
click removeAll
sleep 0.5
shot remove-menu
expect "four choices with the drawing tool" eval '[ -n "$(probe middle remove-page-kind)" ] && [ -n "$(probe middle remove-all-kind)" ] && [ -n "$(probe middle remove-page)" ] && [ -n "$(probe middle remove-all)" ]'
click remove-page-kind
soon "no drawing is left" eval '[ "$(kind_count ink)" = 0 ]'
expect "everything else is" count $(($(echo "$all" | grep -o '"id"' | wc -l) - inks))
sleep 0.4
shot removed
expect "a message says how many" [ -n "$(probe middleOfText "$inks drawings removed")" ]
click removeAll
sleep 0.4
expect "no drawings to remove any more" eval '[ -z "$(probe middle remove-all-kind)" ] && [ -n "$(probe middle remove-all)" ]'
press Escape
sleep 0.3
to $(probe middleOfText Undo); pointer c
soon "one Undo brings them back" eval '[ "$(page_info | looks)" = "$all" ]'
click removeAll
sleep 0.4
click remove-page-kind
soon "no drawing is left again" eval '[ "$(kind_count ink)" = 0 ]'
drag 100 380 200 384
to $(probe middleOfText Undo); pointer c
soon "the message's Undo brings them back while a new stroke waits" eval '[ "$(page_info | looks)" = "$all" ] && is edit drawing.strokes.length 1'
step "the new stroke"
expect "is there as well" eval '[ "$(kind_count ink)" = $((inks + 1)) ]'
ctrl z
# the backend takes its time, and the user clicks twice
kill -STOP "$APP"
for i in 1 2; do
    click removeAll
    sleep 0.4
    click remove-page-kind
    sleep 0.4
done
kill -CONT "$APP"
soon "removing twice removes once" eval '[ "$(kind_count ink)" = 0 ]'
sleep 0.5
expect "and the message still offers Undo" [ -n "$(probe middleOfText Undo)" ]
to $(probe middleOfText Undo); pointer c
soon "which works" eval '[ "$(page_info | looks)" = "$all" ]'
ask scrollTo 3
sleep 0.6
click tool-select
click removeAll
sleep 0.4
shot remove-menu-select
expect "two choices with the select tool, and none for an empty page" eval '[ -z "$(probe middle remove-page)" ] && [ -z "$(probe middle remove-all-kind)" ] && [ -n "$(probe middle remove-all)" ]'
click remove-all
soon "all annotations are removed from another page" count 0
soon "the button has nothing to do" eval '[ -z "$(probe middle removeAll)" ]'
ctrl z
soon "one step brings them back" eval '[ "$(page_info | looks)" = "$all" ]'
soon "and the button" eval '[ -n "$(probe middle removeAll)" ]'
ctrl z
ctrl z
ctrl z
ask scrollTo 1
sleep 0.5
expect "back before the drawings" count "$n"

click tool-textbox
tap 120 405
wtype "keep $(printf '\U10FFFD') this $(printf '\U10FFFC')"
sleep 0.5
ctrl e
wait_until "browse mode" 5 is window shownDocument.mode '"browse"'
sleep 0.3
shot missing
ctrl e
soon "a text that can't be drawn is still there after reading" eval 'probe get edit typedText | grep -q "keep .* this ." && isnt edit typing null'
press BackSpace
for _ in 1 2 3 4 5 6; do press Left; done
press BackSpace
sleep 0.4
press Escape
soon "and is saved without them" equals -1 text '"keep  this "'
ctrl z
ctrl e
sleep 0.6

ctrl e
sleep 0.6
wtype h
soon "the hand leaves no tool" is edit tool '""'
start=$(rev)
drag 480 220 480 180
sleep 0.8
expect "it changes nothing" [ "$(rev)" = "$start" ]
click tool-textbox
expect "a tool puts the hand away" is window shownDocument.mode '"edit"'
expect "the tool is chosen" is edit tool '"textbox"'

ask scrollTo 1
sleep 0.5
tap 300 370
wtype "Größe 10 €, 中文, 日本語, مرحبا"
sleep 0.4
press Escape
step "a text box in several scripts"
press Escape
sleep 0.3
pointer m 5 5
box=$(of -1 rect)
sleep 0.5
shot before-saving
dpdf ipc doc.save "docId=$(doc)" "path=$W/home/saved.pdf" >"$W/out/save.txt"
expect "saving works" grep -q '"ok": *true' "$W/out/save.txt"
ctrl w
wait_until "no document" 5 eval '[ "$(ask shows)" != "$W/home/saved.pdf" ]'
open_pdf "$W/home/saved.pdf"
sleep 0.8
shot after-saving
crop=$(python3 -I -c 'import sys
r = float(sys.argv[1]); x, y, X, Y = (int(v) * r for v in sys.argv[2:])
print(f"{X - x:.0f}x{Y - y:.0f}+{x:.0f}+{y:.0f}")' "$r" $(probe at 1 295 355) $(probe at 1 465 410))
differ=$(differ before-saving after-saving "$crop")
check "the text box differs after reopening, in %" "$differ" 1
ctrl e
wait_until "the tools" 5 eval '[ -n "$(probe middle editTools)" ]'
sleep 0.5
to $(probe at 1 $(python3 -I -c 'import json, sys; x, y, w, h = json.loads(sys.argv[1]); print(x + 20, y + 8)' "$box"))
pointer c; pointer c
wait_until "the text box to open again" 3 eval '[ -n "$(probe middle textBoxEditor)" ]'
expect "with its text" is edit typedText '"Größe 10 €, 中文, 日本語, مرحبا"'
sleep 0.4
shot reopened
press Escape

python3 -I - "$W/pdfs" <<'PY'
import sys
# each /ByteRange has to leave out the /Contents after it, or the signature counts as broken
def fitted(data):
    unfitted = b"[0 0000000 0000000 0000000]"
    while (at := data.find(unfitted)) >= 0:
        start = data.index(b"/Contents", at) + 9
        end = data.index(b">", start) + 1
        data = data[:at] + b"[0 %07d %07d %07d]" % (start, end, len(data) - end) + data[at + len(unfitted):]
    return data
def pdf(name, *objects):
    data, places = b"%PDF-1.7\n", []
    for number, body in enumerate(objects, 1):
        places.append(len(data))
        data += f"{number} 0 obj\n{body}\nendobj\n".encode()
    table = "".join(f"{place:010d} 00000 n \n" for place in places)
    end = f"xref\n0 {len(objects) + 1}\n0000000000 65535 f \n{table}trailer\n<</Size {len(objects) + 1}/Root 1 0 R>>\nstartxref\n{len(data)}\n%%EOF\n"
    open(f"{sys.argv[1]}/{name}", "wb").write(fitted(data + end.encode()))
def stream(entries, content): return f"<<{entries}/Length {len(content)}>>\nstream\n{content}\nendstream"
page = "<</Type/Page/Parent 2 0 R/MediaBox[0 0 612 792]"
font = "<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>"
for name in "foreign.pdf", "other.pdf":
    pdf(name, "<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Count 1/Kids[3 0 R]>>", page + "/Annots[4 0 R]>>",
        "<</Type/Annot/Subtype/FreeText/Rect[100 600 300 616]/Contents(Foreign box)/DA(/Helv 12 Tf 0 g)/F 4/AP<</N 5 0 R>>/P 3 0 R>>",
        stream("/Type/XObject/Subtype/Form/BBox[0 0 200 16]/Resources<</Font<</Helv 6 0 R>>>>", "BT 0 g /Helv 12 Tf 2 4 Td (Foreign box) Tj ET"), font)
pdf("certified.pdf", "<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[4 0 R]/SigFlags 3>>>>", "<</Type/Pages/Count 1/Kids[3 0 R]>>",
    page + "/Annots[4 0 R 6 0 R]>>", "<</Type/Annot/Subtype/Widget/FT/Sig/T(Sig)/Rect[0 0 0 0]/P 3 0 R/V 5 0 R>>",
    "<</Type/Sig/Filter/Adobe.PPKLite/SubFilter/adbe.pkcs7.detached/ByteRange[0 0000000 0000000 0000000]/Contents<3080>/Reference[<</Type/SigRef/TransformMethod/DocMDP/TransformParams<</Type/TransformParams/P 2/V/1.2>>>>]>>",
    "<</Type/Annot/Subtype/Text/Rect[400 600 420 620]/Contents(Old)/C[1 .8 0]/F 4/P 3 0 R>>")
pdf("certified-box.pdf", "<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[4 0 R]/SigFlags 3>>>>", "<</Type/Pages/Count 1/Kids[3 0 R]>>",
    page + "/Annots[4 0 R 6 0 R]>>", "<</Type/Annot/Subtype/Widget/FT/Sig/T(Sig)/Rect[0 0 0 0]/P 3 0 R/V 5 0 R>>",
    "<</Type/Sig/Filter/Adobe.PPKLite/SubFilter/adbe.pkcs7.detached/ByteRange[0 0000000 0000000 0000000]/Contents<3080>/Reference[<</Type/SigRef/TransformMethod/DocMDP/TransformParams<</Type/TransformParams/P 2/V/1.2>>>>]>>",
    "<</Type/Annot/Subtype/FreeText/Rect[100 600 300 616]/Contents(Old box)/DA(/Helv 12 Tf 0 g)/F 4/P 3 0 R>>")
note = "<</Type/Annot/Subtype/Text/Rect[400 600 420 620]/C[1 .8 0]/F 4/Contents"
pdf("certified2.pdf", "<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[5 0 R]/SigFlags 3>>>>", "<</Type/Pages/Count 2/Kids[3 0 R 4 0 R]>>",
    page + "/Annots[5 0 R 7 0 R]>>", page + "/Annots[8 0 R]>>", "<</Type/Annot/Subtype/Widget/FT/Sig/T(Sig)/Rect[0 0 0 0]/P 3 0 R/V 6 0 R>>",
    "<</Type/Sig/Filter/Adobe.PPKLite/SubFilter/adbe.pkcs7.detached/ByteRange[0 0000000 0000000 0000000]/Contents<3080>/Reference[<</Type/SigRef/TransformMethod/DocMDP/TransformParams<</Type/TransformParams/P 2/V/1.2>>>>]>>",
    note + "(First)/P 3 0 R>>", note + "(Second)/P 4 0 R>>")
pdf("second.pdf", "<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Count 2/Kids[3 0 R 4 0 R]>>", page + ">>",
    page + "/Contents 5 0 R/Resources<</Font<</F 6 0 R>>>>>>", stream("", "BT /F 12 Tf 100 600 Td (Only the second page has text) Tj ET"), font)
PY
open_file() {
    open_pdf "$W/pdfs/$1"
    sleep 0.4
    ctrl e
    wait_until "the tools" 5 eval '[ -n "$(probe middle editTools)" ]'
    sleep 0.5
}
open_box() {
    to $(probe at 1 150 184)
    pointer c
    pointer s 60
    pointer c
    wait_until "the text box to open" 4 eval '[ -n "$(probe middle textBoxEditor)" ]'
    sleep 0.4
}
open_file foreign.pdf
open_box
press Escape
sleep 0.6
expect "looking into a text box changes nothing" eval '[ "$(rev)" = 1 ] && is window shownDocument.dirty false'
before=$(of 0 rect)
open_box
click boxText
sleep 0.4
click 'color-#e5484d'
sleep 0.4
click boxBorder
sleep 0.4
click 'color-#e5484d'
press Escape
sleep 0.4
press Escape
step "another app's text box in red with a border"
expect "its place and text are the same" eval 'equals 0 color "\"#e5484d\"" && equals 0 border 1 && [ "$(of 0 rect)" = "$before" ] && equals 0 text "\"Foreign box\""'
open_file other.pdf
click tool-select
to $(probe at 1 150 184)
pointer c
wait_until "the text box to be chosen" 5 isnt edit chosenBox null
kill -STOP "$APP"
wtype -k Delete
sleep 0.1
wtype -M ctrl -M shift -k Tab -m shift -m ctrl
sleep 0.5
kill -CONT "$APP"
sleep 0.8
expect "no Undo for a deletion in another tab" [ -z "$(probe middleOfText Undo)" ]
open_file second.pdf
ctrl a
sleep 0.4
click commentSelection
wait_until "the comment's card" 5 is commentCard enabled true
second=$(probe get window shownDocument.pages.1.0)
expect "a comment on all text opens where the text is" [ "$(probe get edit chosen.page)" = "$second" ]
press Escape

cp "$W/pdfs/second.pdf" "$W/pdfs/boxes.pdf"
open_file boxes.pdf
words="Some words that need two or three lines in a box"
for y in 200 340; do
    click tool-textbox
    tap 150 "$y"
    wait_until "the text box" 3 eval '[ -n "$(probe middle textBoxEditor)" ]'
    wtype "$words"
    sleep 0.3
    press Escape
    step "a text box to resize"
done
click tool-select
# resize HANDLE DX DY: in window pixels, let go at once
resize() {
    local x y i
    read -r x y < <(probe middle "handle-$1") || { fail "no handle $1"; return; }
    to "$x" "$y"
    pointer d
    for i in 1 2 3 4 5; do pointer m $((x + $2 * i / 5)) $((y + $3 * i / 5)); pointer s 8; done
    pointer u
    sleep 0.1
}
needed() {
    dpdf ipc textbox.layout "text=$words" fontSize=12 "width=$(of "$1" rect | python3 -I -c 'import json, sys; print(json.load(sys.stdin)[2])')" |
        python3 -I -c 'import json, sys; print(json.load(sys.stdin)["height"])'
}
# height N TEST: TEST compares the height of the Nth annotation, h, with what it needs, n
height() { python3 -I -c 'import json, sys; h, n = json.loads(sys.argv[1])[3], float(sys.argv[2]); sys.exit(not eval(sys.argv[3]))' "$(of "$1" rect)" "$(needed "$1")" "$2"; }
tap 160 200
for by in "e -60 0" "w 40 0" "s 0 -90" "se -50 -60" "n 0 90"; do
    resize $by
    step "resized by $by"
    expect "the box has room for its text" eval 'height 0 "h > n - .01" && equals 0 text "\"$words\""'
done
tap 160 340
sleep 0.4
expect "another box is measured at its own width" [ "$(probe get edit layout.height)" = "$(needed 1)" ]
resize e -40 0
resize s 0 -90
step "as low as it gets"
resize e -40 0
resize e 140 0
step "narrower and wider again"
expect "it is as high as the text again" height 1 "abs(h - n) < .01"
shot resized-boxes
dpdf ipc doc.save "docId=$(doc)" "path=$W/home/boxes.pdf" >>"$W/out/save.txt"
open_pdf "$W/home/boxes.pdf"
soon "both texts are in the saved file" eval 'equals 0 text "\"$words\"" && equals 1 text "\"$words\""'

cp "$W/pdfs/second.pdf" "$W/pdfs/clicks.pdf"
open_file clicks.pdf
typing() { [ -n "$(probe middle textBoxEditor)" ]; }
hover() { to $(probe at 1 "$1" "$2"); sleep 0.1; }
click tool-textbox
click boxText
sleep 0.4
click 'color-#000000'
sleep 0.3
click boxFill
sleep 0.4
click 'color-#dce9ff'
sleep 0.3
click boxBorder
sleep 0.4
click 'color-#e5484d'
sleep 0.2
shot border-menu
press Escape
sleep 0.3
hover 150 200
expect "the pointer promises a new box" is editPointer cursorShape 2
tap 150 200
wait_until "a text box" 3 typing
wtype "First words"
sleep 0.4
crop=$(python3 -I -c 'import sys
r = float(sys.argv[1]); x, y, X, Y = (int(v) * r for v in sys.argv[2:])
print(f"{X - x:.0f}x{Y - y:.0f}+{x:.0f}+{y:.0f}")' "$r" $(probe at 1 143 185) $(probe at 1 155 197))
# back into it before the document can know it
kill -STOP "$APP"
tap 400 400
tap 170 200
sleep 0.2
shot box-pending
kill -CONT "$APP"
soon "a click back into a box that was just left opens it" typing
expect "and makes no other one" count 1
wtype X
sleep 0.2
expect "the cursor is where the click was" eval 'probe get edit typedText | grep -q "^\"F.*X.*words\"$"'
press BackSpace
press Escape
step "a box looked at again"
hover 400 400
sleep 0.4
shot box-saved
differ=$(differ box-pending box-saved "$crop")
check "the round corner differs once it is saved, in %" "$differ" 5
expect "it has what was picked" eval 'equals 0 fill "\"#dce9ff\"" && equals 0 border 1 && equals 0 borderColor "\"#e5484d\"" && equals 0 color "\"#000000\"" && equals 0 radius 4'
hover 200 200
expect "the pointer promises typing on the text" is editPointer cursorShape 4
hover 146 200
expect "and a grip on the border" is editPointer cursorShape 9
pointer c
soon "a click on the border chooses the box" is edit 'chosenBox.kind' '"textbox"'
expect "no other box, and nothing is typed" eval 'count 1 && ! typing'
expect "handles and Delete are there" eval '[ -n "$(probe middle handle-se)" ] && [ -n "$(probe middle boxDelete)" ]'
sleep 0.3
shot box-chosen
click boxBorder
sleep 0.4
to $(probe middleOfText Square); pointer c
step "square corners"
expect "they are square and the rest is the same" eval 'equals 0 radius 0 && equals 0 border 1'
shot box-square
press Escape
sleep 0.3
before=$(of 0 rect)
drag 200 200 230 240
step "a box dragged by its text with the text tool"
expect "it moved: $before to $(of 0 rect)" python3 -I -c 'import json, sys; a, b = map(json.loads, sys.argv[1:]); sys.exit(abs(b[0] - a[0] - 30) > 1.5 or abs(b[1] - a[1] - 40) > 1.5)' "$before" "$(of 0 rect)"
before=$(of 0 rect)
resize e 60 0
step "a box resized with the text tool"
expect "it is wider" python3 -I -c 'import json, sys; a, b = map(json.loads, sys.argv[1:]); sys.exit(not b[2] > a[2] + 30)' "$before" "$(of 0 rect)"
tap 400 400
expect "a click beside a chosen box only lets go of it" eval 'is edit chosen null && ! typing'
tap 150 400
wait_until "another text box" 3 typing
wtype "Second words"
tap 240 240
soon "a click into another box opens it" is edit typedText '"First words"'
expect "both are there" count 2
tap 400 500
step "both boxes"
expect "neither lost its text" eval 'equals 0 text "\"First words\"" && equals 1 text "\"Second words\"" && equals 1 radius 0 && equals 1 fill "\"#dce9ff\""'
click tool-select
sleep 0.6
usual=$(probe get editTools width)
tools=$(for tool in select highlight note draw textbox; do probe middle tool-$tool; done)
tap 240 240
soon "the select tool chooses the box" is edit 'chosenBox.kind' '"textbox"'
expect "the tool bar is as wide as it reckons" [ "$(probe get editTools parent.usual)" = "$usual" ]
sleep 0.6
expect "no tool moves when its options come" [ "$(for tool in select highlight note draw textbox; do probe middle tool-$tool; done)" = "$tools" ]
tap 240 240
soon "a second click opens it" typing
press Escape
expect "looking into it changed nothing" count 2
tap 240 240
sleep 0.5
press Return
soon "so does Enter" typing
press Escape
tap 240 240
kill -STOP "$APP"
click boxFill
sleep 0.4
click color-
sleep 0.3
shot box-restyled
expect "a change shows before the document has it" is edit look.fill '""'
kill -CONT "$APP"
step "no background any more"
expect "the document agrees" eval 'equals 0 fill "\"\"" && equals 0 borderColor "\"#e5484d\""'
press Right
step "the arrow keys after a menu"
click boxDelete
soon "Delete in the tool bar removes the box" count 1
to $(probe middleOfText Undo); pointer c
soon "Undo brings it back" count 2
tap 240 240
sleep 0.5
tap 240 240
wait_until "the text box to open" 3 typing
ctrl a
press BackSpace
press Escape
soon "a box emptied while typing goes" count 1
soon "and the message offers it back" eval '[ -n "$(probe middleOfText Undo)" ]'
to $(probe middleOfText Undo); pointer c
soon "Undo returns it with its text" equals 0 text '"First words"'
# What follows a resize at once, while the height of the text isn't known yet
wide() { of 0 rect | python3 -I -c 'import json, sys; print(round(json.load(sys.stdin)[2]))'; }
for key in Escape Right Return Delete; do
    tap 400 400
    tap 240 240
    sleep 0.4
    before=$(wide)
    at=$(of 0 rect | cut -d, -f1 | tr -d '[')
    kill -STOP "$APP"
    resize e -20 0
    expect "the size waits for the text" is edit letting true
    press $key
    kill -CONT "$APP"
    sleep 0.3
    [ $key = Return ] && { soon "Return opens the box" typing; press Escape; }
    [ $key = Delete ] && { soon "Delete removes the box" count 1; ctrl z; }
    step "$key right after a resize"
    expect "the new size stays: $before to $(wide)" [ "$(wide)" -lt $((before - 8)) ]
    moved=$(awk "BEGIN { print $(of 0 rect | cut -d, -f1 | tr -d '[') - $at }")
    [ $key = Right ] && expect "and the box moves by 1 point" awk "BEGIN { exit !($moved > .99 && $moved < 1.01) }"
done
ctrl e
wait_until "browse mode" 5 is window shownDocument.mode '"browse"'
sleep 0.5
tap 240 240
wait_until "its card while reading" 5 is commentCard enabled true
sleep 0.4
shot box-reading
expect "with the text, and no field" eval '[ -n "$(probe middle copyComment)" ] && [ -z "$(probe middle commentField)" ]'
ctrl e
wait_until "the tools" 5 eval '[ -n "$(probe middle editTools)" ]'
soon "edit mode has its options instead" eval 'is commentCard enabled "" && is edit chosenBox.text "\"First words\""'
size 1100 760

cp "$W/pdfs/second.pdf" "$W/pdfs/turned.pdf"
open_file turned.pdf
click tool-textbox
tap 150 150
wait_until "a text box" 3 typing
wtype "$words"
press Escape
step "a text box to turn"
click tool-select
dpdf ipc doc.edit "docId=$(doc)" "baseRev=$(rev)" "op={\"type\":\"pages.rotate\",\"pages\":[\"$(probe get window shownDocument.pages.0.0 | tr -d '"')\"],\"by\":90}" >/dev/null
soon "the text lies sideways" equals 0 turns 1
sleep 0.8
middle_of() { of "$1" rect | python3 -I -c 'import json, sys; x, y, w, h = json.load(sys.stdin); print(round(x + w / 2), round(y + h / 2))'; }
# the text lies sideways, so its lines are as long as the box is high
lines() { of "$1" rect | python3 -I -c 'import json, sys; print(round(json.load(sys.stdin)[3], 2))'; }
tap $(middle_of 0)
soon "it is chosen" isnt edit chosenBox null
sleep 0.4
shot turned
before=$(lines 0)
for by in "e 30 0" "w 40 0" "w -50 0" "e -90 0"; do
    resize $by
    step "a turned box resized by $by"
    expect "its lines are as long as before" [ "$(lines 0)" = "$before" ]
done
resize s 0 -80
step "a turned box with shorter lines"
expect "its lines are shorter" python3 -I -c 'import sys; sys.exit(not float(sys.argv[1]) < float(sys.argv[2]) - 40)' "$(lines 0)" "$before"
sleep 0.3
shot turned-short
expect "it holds its text at that width" python3 -I -c 'import json, sys; sys.exit(not json.loads(sys.argv[1])[2] >= json.loads(sys.argv[2])["height"] - .01)' "$(of 0 rect)" "$(dpdf ipc textbox.layout "text=$words" fontSize=12 "width=$(lines 0)")"
tap $(middle_of 0)
wait_until "the turned text box to open" 3 typing
wtype X
sleep 0.4
shot turned-typing
expect "the cursor is where the click was" eval '! probe get edit typedText | grep -q "X\"$" && ! probe get edit typedText | grep -q "^\"X"'
before=$(lines 0)
press Escape
step "a turned box typed in"
expect "its lines keep their length" [ "$(lines 0)" = "$before" ]
sleep 0.4
shot turned-typed

cp "$W/pdfs/foreign.pdf" "$W/pdfs/third.pdf"
open_file third.pdf
ctrl f
wtype abc
click tool-draw
drag 100 400 250 420
sleep 3.6
expect "a stroke with the search open" count 2
ctrl z
soon "Undo takes it back, not the search field's text" count 1
note() {
    to $(probe at "${2:-1}" 410 182)
    pointer c
    wait_until "the card" 5 is commentCard enabled true
    sleep 0.4
    to $(probe middle commentField)
    pointer c
    wtype "$1"
    sleep 0.2
}
click tool-note
tap 410 182
wait_until "the card" 5 is commentCard enabled true
press Escape
click tool-select
note undone
probe undoAtOnce
sleep 0.6
press Escape
sleep 0.6
expect "an undone comment stays undone when the card closes" eval 'equals -1 text "\"\"" && is window shownDocument.canRedo true'

cp "$text" "$W/pdfs/long.pdf"
open_file long.pdf
click tool-textbox
tap 300 370
wtype "started"
ctrl l
wtype 1
ask scrollTo 40
wait_until "the text box to be out of sight" 5 eval '[ -z "$(probe middle textBoxEditor)" ]'
ask scrollTo 1
wait_until "the text box to be back" 5 eval '[ -n "$(probe middle textBoxEditor)" ]'
sleep 0.3
wtype 2
sleep 0.2
expect "the text box leaves the keyboard to the page number" is edit typedText '"started"'
press Escape
press Escape

open_file certified.pdf
refuse() {
    wait_until "the question" 5 eval '[ -n "$(probe middle signature-cancel)" ]'
    sleep 0.3
    click signature-cancel
    sleep 0.6
}
click tool-textbox
tap 120 300
wtype "a long text"
sleep 0.4
press Escape
refuse
expect "a refused text is open again" eval 'is edit typedText "\"a long text\"" && isnt edit typing null'
shot refused
ctrl e
refuse
wait_until "browse mode" 5 is window shownDocument.mode '"browse"'
expect "it isn't there while reading" is edit typing null
expect "but known to be unsent" is edit refused.length 1
ctrl e
soon "and it returns with edit mode" eval 'is edit typedText "\"a long text\"" && isnt edit typing null'
sleep 0.4
ctrl a
press BackSpace
press Escape
expect "emptied it is gone" eval 'is edit typing null && is edit refused.length 0'
click tool-draw
drag 100 400 250 420
refuse
expect "a refused drawing stays" is edit drawing.refused true
shot refused-drawing
drag 100 380 250 390
refuse
expect "another stroke joins it" is edit drawing.strokes.length 2
drag 400 300 440 310
refuse
refuse
expect "two refused drawings" eval 'is edit drawing.refused true && is edit refused.length 1'
shot two-refused
ctrl z
soon "undo takes one away and the other stays" eval 'is edit drawing.refused true && is edit refused.length 0'
ctrl z
sleep 0.2
expect "undo takes it away" eval 'is edit drawing null && is edit refused.length 0'
click tool-select
to $(probe at 1 410 182)
pointer c
wait_until "the card" 5 is commentCard enabled true
sleep 0.3
to $(probe middle commentField)
pointer c
wtype " and new"
sleep 0.2
press Escape
refuse
wait_until "the card again" 5 is commentCard enabled true
expect "a refused comment is on its card again" eval 'probe get commentField text | grep -q "and new"'
press Escape
refuse
wait_until "the card again" 5 is commentCard enabled true
to $(probe middle commentField)
pointer c
wtype "er"
click tool-highlight
refuse
expect "Save is there for it" [ -n "$(probe middle slot-save)" ]
expect "one question for one text" eval '[ -z "$(probe middle signature-cancel)" ] && probe get commentField text | grep -q "and newer"'
wtype -M ctrl -k Tab -m ctrl
refuse
expect "also when the tab changes" eval '[ -z "$(probe middle signature-cancel)" ] && isnt window shownDocument.path "\"$W/pdfs/certified.pdf\""'
open_pdf "$W/pdfs/certified.pdf"
wait_until "the card again" 5 is commentCard enabled true
expect "with the comment" eval 'probe get commentField text | grep -q "and newer"'
click tool-select
refuse
wait_until "the card again" 5 is commentCard enabled true
for how in Escape click; do
    ctrl e
    refuse
    wait_until "browse mode" 5 is window shownDocument.mode '"browse"'
    if [ $how = click ]; then tap 150 300; else press Escape; fi
    sleep 0.3
    expect "the user is told" [ -n "$(probe middleOfText "Couldn't make the change")" ]
    expect "reading after $how: no card, and the comment is known to be unsent" eval 'is commentCard enabled "" && is edit refused.length 1'
    if [ $how = click ]; then
        ctrl w
        wait_until "the question about closing" 5 eval '[ -n "$(probe middle save-cancel)" ]'
        fact "ok   closing the tab asks"
        shot refused-closing
        sleep 0.4
        click save-cancel
        sleep 0.4
    fi
    ctrl e
    wait_until "the card again" 5 is commentCard enabled true
    expect "after $how it is on its card" eval 'probe get commentField text | grep -q "and newer"'
    sleep 0.4
done
shot refused-comment
press Escape
wait_until "the question" 5 eval '[ -n "$(probe middle signature-continue)" ]'
sleep 0.3
click signature-continue
soon "and saved once agreed" eval 'of 0 text | grep -q "and new"'
expect "nothing is left behind" is edit refused.length 0

cp "$W/pdfs/certified.pdf" "$W/pdfs/certified4.pdf"
open_file certified4.pdf
click tool-draw
drag 100 300 250 320
refuse
click removeAll
sleep 0.4
click remove-all
wait_until "the question" 5 eval '[ -n "$(probe middle signature-continue)" ]'
sleep 0.3
click signature-continue
soon "the note is removed" count 0
expect "the refused drawing stays" is edit drawing.refused true
ctrl z

cp "$W/pdfs/certified2.pdf" "$W/pdfs/certified3.pdf"
open_file certified3.pdf
page_of() { probe get window "shownDocument.pages.$1.0" | tr -d '"'; }
change() { dpdf ipc doc.edit "docId=$(doc)" "baseRev=$(rev)" "op=$1" confirmSigned=true >>"$W/out/changes.txt"; }
click tool-select
click removeAll
sleep 0.4
click remove-all
refuse
expect "a signed document asks before removing all" count 1
note " lost"
click slot-organize
refuse
change "{\"type\":\"annot.delete\",\"ids\":[$(of 0 id)]}"
soon "a comment without its annotation is let go" is edit refused.length 0
expect "and the user is told" [ -n "$(probe middleOfText "The annotation for an unsaved text is gone")" ]
open_file certified2.pdf
one=$(page_of 0)
note " one"
click slot-organize
refuse
expect "a comment refused at the way to the page grid waits" is edit refused.length 1
click slot-organize
wait_until "the card again" 5 is commentCard enabled true
expect "and is back after it" eval 'probe get commentField text | grep -q "First one"'
sleep 0.4
ask scrollTo 2
# the card of the first note stays at the top, above where the second note is then
ask scrollBy 0 -100
sleep 0.4
to $(probe at 2 410 182)
pointer c
refuse
note " two" 2
click slot-organize
refuse
sleep 0.6
expect "two comments wait" is edit refused.length 2
change "{\"type\":\"pages.delete\",\"pages\":[\"$one\"]}"
click slot-organize
wait_until "the card of the second note" 5 is commentCard enabled true
expect "a comment on a deleted page hides no other" eval 'probe get commentField text | grep -q "Second two"'
press Escape
soon "the second one is in the document" eval '[ "$(probe get edit refused.length)" = 1 ] && [ "$(of 0 text)" = "\"Second two\"" ]'
ctrl z
sleep 0.4
ctrl z
wait_until "the card of the first note" 5 is commentCard enabled true
expect "the other is back with its page" eval 'probe get commentField text | grep -q "First one"'
click slot-organize
sleep 0.6

odd=$(printf '\U10FFFD')
halt() { kill -STOP "$APP"; }
box() { echo "{\"page\":\"$(page_of 0)\",\"kind\":\"textbox\",\"rect\":[$1,160,20],\"fontSize\":12,\"color\":\"#000000\",\"text\":\"$2\"}"; }
resume() { kill -CONT "$APP"; sleep 0.8; }
fresh() {
    cp "$W/pdfs/second.pdf" "$W/pdfs/$1.pdf"
    open_file "$1.pdf"
    change "{\"type\":\"annot.add\",\"annots\":[$(box 100,300 "$2")]}"
    step "a document with a text box"
    click tool-textbox
}
fresh late1 "Other box"
tap 100 100
wait_until "a text box" 3 typing
sleep 0.3
halt
wtype "Precious text $odd"
tap 150 308
resume
expect "a text refused while another box is open waits" eval 'is edit typedText "\"Other box\"" && is edit refused.length 1'
tap 400 400
soon "and is back once that one closes" eval 'typing && probe get edit typedText | grep -q "Precious text ." && is edit refused.length 0'
ctrl a
press BackSpace
press Escape
open_again() {
    fresh "$1" "Old text"
    tap 150 308
    wait_until "the text box" 3 typing
    sleep 0.4
    ctrl a
    halt
    wtype "New long text $odd"
    tap 400 400
    tap 130 308
    sleep 0.3
}
open_again late2
resume
expect "a text refused while its box is open again stays there alone" eval 'typing && probe get edit typedText | grep -q "New long text ." && is edit refused.length 0'
ctrl a
wtype "New long text"
sleep 0.3
press Escape
step "the text without the character"
expect "it is in" eval 'equals 0 text "\"New long text\"" && ! typing && is edit refused.length 0'
open_again late3
ctrl a
wtype "Corrected text"
resume
tap 400 400
step "a newer text than the refused one"
sleep 0.4
expect "the refused one doesn't come back" eval 'equals 0 text "\"Corrected text\"" && ! typing && is edit refused.length 0'
# the newer version is on its way already, and has only a color of its own
open_again late4
click boxFill
sleep 0.4
click 'color-#dce9ff'
sleep 0.3
tap 400 400
sleep 0.2
resume
soon "a refused text comes back with what was made of it since" eval 'typing && probe get edit typedText | grep -q "New long text ." && is edit look.fill "\"#dce9ff\"" && is edit refused.length 0'
ctrl a
wtype "Mine"
sleep 0.3
press Escape
step "that text"
expect "both are in" eval 'equals 0 text "\"Mine\"" && equals 0 fill "\"#dce9ff\""'

click tool-textbox
tap 100 100
wait_until "a text box" 3 typing
wtype "Brand new"
sleep 0.4
halt
tap 400 400
tap 130 100
sleep 0.1
isnt edit awaited null && fact "ok   the click waits for the box"
ctrl z
resume
soon "an undone box isn't waited for" is edit awaited null
ctrl y
sleep 0.8
expect "so redo opens nothing" eval 'count 2 && ! typing'

sed 's/Contents(Foreign box)/Contents()          /; s/(Foreign box) Tj/()            Tj/' "$W/pdfs/foreign.pdf" >"$W/pdfs/blank.pdf"
open_file blank.pdf
click tool-textbox
tap 150 184
wait_until "the blank box" 3 typing
click boxFill
sleep 0.4
click 'color-#dce9ff'
sleep 0.3
press Escape
step "a blank box"
expect "has its new background" equals 0 fill '"#dce9ff"'

cp "$text" "$W/pdfs/far.pdf"
open_file far.pdf
last=$(page_of 499)
change "{\"type\":\"annot.add\",\"annots\":[{\"page\":\"$last\",\"kind\":\"textbox\",\"rect\":[50,550,500,40],\"text\":\"Far away\",\"fontSize\":12,\"color\":\"#000000\"}]}"
sleep 0.4
on_last() { dpdf ipc page.info "docId=$(doc)" "page=$last" | python3 -I -c 'import json, sys; print(len(json.load(sys.stdin)["annots"]))'; }
click tool-textbox
halt
press End
sleep 1
to $(probe at 500 300 570)
expect "the pointer promises nothing on a page that isn't read" [ "$(probe cursor)" = 0 ]
pointer c
sleep 0.3
expect "a click there waits" eval '! typing && isnt edit awaited null'
resume
soon "and opens the box that turns out to be there" is edit typedText '"Far away"'
press Escape
expect "without another one on top" [ "$(on_last)" = 1 ]
press Home
sleep 1
halt
ask scrollTo 450
sleep 0.8
to $(probe at 450 300 300)
pointer c
sleep 0.3
resume
soon "where there is none, it makes one" eval 'typing && [ "$(probe get edit typing.page)" = "$(probe get window shownDocument.pages.449.0)" ]'
press Escape

fresh small "Small box"
click tool-select
ask zoom 50
sleep 0.6
tap 130 308
soon "a click chooses a small box" is edit 'chosenBox.kind' '"textbox"'
expect "without handles over its text" eval '[ -n "$(probe middle handle-se)" ] && [ -z "$(probe middle handle-n)" ]'
to $(probe at 1 180 308)
pointer c
soon "a second click opens it" typing
press Escape

cp "$W/pdfs/second.pdf" "$W/pdfs/one.pdf"
open_file one.pdf
change "{\"type\":\"annot.add\",\"annots\":[$(box 100,200 "Some words"),$(box 100,400 "Other words"),
    {\"page\":\"$(page_of 0)\",\"kind\":\"note\",\"rect\":[400,150,20,20],\"color\":\"#ffd54a\",\"text\":\"A remark\"},
    {\"page\":\"$(page_of 0)\",\"kind\":\"ink\",\"strokes\":[[350,300,450,340]],\"color\":\"#000000\",\"width\":2,\"text\":\"\"},
    {\"page\":\"$(page_of 0)\",\"kind\":\"highlight\",\"quads\":[[100,100,200,100,100,120,200,120]],\"color\":\"#ffd54a\",\"text\":\"\"}]}"
step "annotations to edit"
reading() { is window shownDocument.mode '"browse"'; }
read_only() { eval 'is edit only "\"\"" && ! typing && is commentCard enabled "" && [ -z "$(probe middle boxOptions)" ]'; }
ctrl e
wait_until "browse mode" 5 reading
sleep 0.6
start=$(page_info | looks)
all_but() { page_info | looks | python3 -I -c 'import json, sys; a = json.load(sys.stdin); del a[int(sys.argv[1])]; print(json.dumps(a))' "$1"; }
edit_one() {
    tap "$1" "$2"
    wait_until "its card" 5 is commentCard enabled true
    sleep 0.4
    click editAnnotation
}
tap 410 160
wait_until "the card of the note" 5 is commentCard enabled true
sleep 0.4
shot one-card
expect "the card offers Edit and Delete, and no field" eval '[ -n "$(probe middle editAnnotation)" ] && [ -n "$(probe middle deleteAnnotation)" ] && [ -z "$(probe middle commentField)" ] && [ -z "$(probe middle color-#7bd88f)" ]'
others=$(all_but 2)
click editAnnotation
sleep 0.4
wtype " more"
sleep 0.2
shot one-note
expect "Edit makes the comment writable, without the tools" eval '[ -n "$(probe middle commentField)" ] && [ -n "$(probe middle color-#7bd88f)" ] && [ -z "$(probe middle editTools)" ] && [ -z "$(probe middle slot-undo)" ] && [ -z "$(probe middle slot-organize)" ] && reading'
click 'color-#7bd88f'
step "another color while reading"
drag 410 160 440 180
step "a note moved while reading"
expect "its card stays open next to it" eval '[ -n "$(probe middle commentField)" ] && is commentCard opacity 1'
sleep 0.3
shot one-note-moved
expect "it moved by 30 and 20 points: $(of 2 rect)" python3 -I -c 'import json, sys; r = json.loads(sys.argv[1]); sys.exit(abs(r[0] - 430) > 1.5 or abs(r[1] - 170) > 1.5)' "$(of 2 rect)"
at=$(of 2 rect | cut -d, -f1 | tr -d '[')
press Right
step "and by a key"
expect "by 1 point" python3 -I -c 'import sys; sys.exit(abs(float(sys.argv[1]) - float(sys.argv[2]) - 1) > .01)' "$(of 2 rect | cut -d, -f1 | tr -d '[')" "$at"
press Return
wtype " again"
tap 250 380
step "a click outside"
soon "ends it and keeps the comment" eval 'equals 2 text "\"A remark more again\"" && equals 2 color "\"#7bd88f\"" && read_only && reading'
expect "nothing else changed" [ "$(all_but 2)" = "$others" ]
before=$(probe get edit view.scrollY)
press Down
sleep 0.4
expect "the arrow keys are for the pages again" isnt edit view.scrollY "$before"
ask scrollTo 1
sleep 0.4
drag 440 180 400 160
press Escape
expect "and the note stays where it is" [ "$(all_but 2)" = "$others" ]
for _ in 1 2 3 4 5 6; do ctrl z; done
soon "Undo takes all of it back, and nothing from before" eval '[ "$(page_info | looks)" = "$start" ]'

edit_one 400 320
sleep 0.3
shot one-drawing
click width-6
step "a wider line while reading"
press Escape
soon "Escape ends it" eval 'read_only && equals 3 width 6'
ctrl z

others=$(all_but 0)
edit_one 180 210
wait_until "the text box to open" 4 typing
sleep 0.5
wtype " and more words that need another line"
sleep 0.3
shot one-box
expect "with handles, its options and no card" eval '[ -n "$(probe middle handle-se)" ] && [ -n "$(probe middle boxFill)" ] && [ -z "$(probe middle editTools)" ] && is commentCard enabled ""'
before=$(rev)
resize e -50 0
sleep 0.3
resize s 0 60
sleep 0.2
wide=$(probe get edit typedBox.2)
high=$(probe get edit typedBox.3)
expect "the handles resize it: $wide by $high" awk "BEGIN { exit !($wide < 140 && $high > 60) }"
to $(probe at 1 $((100 + ${wide%.*} / 2 + 20)) 196)
drag $((100 + ${wide%.*} / 2 + 20)) 196 $((100 + ${wide%.*} / 2 + 60)) 226
expect "its frame moves it: $(probe get edit typedBox)" python3 -I -c 'import json, sys; b = json.loads(sys.argv[1]); sys.exit(abs(b[0] - 140) > 1.5 or abs(b[1] - 230) > 1.5)' "$(probe get edit typedBox)"
click boxFill
sleep 0.4
click 'color-#fff3c4'
sleep 0.3
click boxBorder
sleep 0.4
shot one-box-border
click 'color-#e5484d'
press Escape
sleep 0.2
wtype "!"
shot one-box-changed
expect "nothing is in the document yet" [ "$(rev)" = "$before" ]
tap 180 410
step "a click on another box"
soon "only ends it" eval 'read_only && reading'
expect "all of it is in one step" [ "$(rev)" = $((before + 1)) ]
expect "text, size and colors are in: $(of 0 rect)" eval 'equals 0 text "\"Some words and more words that need another line!\"" && equals 0 fill "\"#fff3c4\"" && equals 0 borderColor "\"#e5484d\"" && of 0 rect | grep -q "^\[1[34][0-9.]*, 2[23]"'
expect "nothing else changed" [ "$(all_but 0)" = "$others" ]
sleep 0.4
shot one-box-done
ctrl z
soon "and one Undo takes it back" eval '[ "$(page_info | looks)" = "$start" ]'
expect "Undo has nothing more to take" is window shownDocument.canUndo false

tap 410 160
wait_until "the card of the note" 5 is commentCard enabled true
sleep 0.4
click deleteAnnotation
soon "Delete on the card removes it" eval 'count 4 && read_only'
sleep 0.4
shot one-deleted
to $(probe middleOfText Undo); pointer c
soon "and the message brings it back" eval '[ "$(page_info | looks)" = "$start" ]'
edit_one 180 210
wait_until "the text box to open" 4 typing
sleep 0.4
wtype " typed"
click boxDelete
soon "a text box is deleted while it is open" eval 'count 4 && read_only'
sleep 0.4
to $(probe middleOfText Undo); pointer c
soon "and comes back with what was typed" eval 'count 5 && equals 0 text "\"Some words typed\""'
ctrl z

edit_one 180 210
wait_until "the text box to open" 4 typing
sleep 0.3
wtype " tab"
wtype -M ctrl -M shift -k Tab -m shift -m ctrl
sleep 0.6
open_pdf "$W/pdfs/one.pdf"
soon "a tab change keeps the text" eval 'equals 0 text "\"Some words tab\"" && read_only'
edit_one 180 210
wait_until "the text box to open" 4 typing
sleep 0.3
wtype " mode"
ctrl e
wait_until "the tools" 5 eval '[ -n "$(probe middle editTools)" ]'
soon "switching to edit mode keeps the text" eval 'equals 0 text "\"Some words tab mode\"" && ! typing && is edit only "\"\""'
sleep 0.5
expect "the options of the box are gone" [ -z "$(probe middle boxOptions)" ]
ctrl e
wait_until "browse mode" 5 reading
sleep 0.5
edit_one 410 160
sleep 0.3
wtype " open"
ctrl e
wait_until "the tools" 5 eval '[ -n "$(probe middle editTools)" ]'
soon "with an open card, too" eval 'equals 2 text "\"A remark open\"" && is edit chosen.kind "\"note\"" && [ -n "$(probe middle commentField)" ]'
press Escape
ctrl e
wait_until "browse mode" 5 reading
sleep 0.5
edit_one 180 210
wait_until "the text box to open" 4 typing
sleep 0.3
wtype " saved"
ctrl s
soon "saving puts it into the file" eval 'is window shownDocument.dirty false && equals 0 text "\"Some words tab mode saved\""'
edit_one 180 210
wait_until "the text box to open" 4 typing
sleep 0.3
wtype " closing"
ctrl w
wait_until "the question about closing" 5 eval '[ -n "$(probe middle save-cancel)" ]'
sleep 0.4
click save-cancel
sleep 0.4
expect "closing asks, and the text is still open" eval 'typing && probe get edit typedText | grep -q closing && reading'
tap 200 206
wtype "$(printf '\U10FFFD')"
sleep 0.4
tap 250 380
expect "a text that can't be drawn stays open" typing
shot one-missing
ctrl e
wait_until "the tools" 5 eval '[ -n "$(probe middle editTools)" ]'
expect "also in edit mode" eval 'typing && is edit only "\"\"" && [ -z "$(probe middle handle-se)" ]'
tap 200 206
ctrl a
wtype "Some other words"
sleep 0.3
press Escape
soon "and goes in once it can be drawn" equals 0 text '"Some other words"'
ctrl e
wait_until "browse mode" 5 reading

edit_one 180 210
wait_until "the text box to open" 4 typing
sleep 0.3
ctrl a
kill -STOP "$APP"
wtype "Precious text $odd"
tap 250 380
tap 410 160
kill -CONT "$APP"
wait_until "the card of the note" 5 is commentCard enabled true
sleep 0.5
expect "waits, and that card is only for reading" eval '! typing && is edit refused.length 1 && [ -z "$(probe middle commentField)" ]'
press Escape
soon "then the text is open again, still while reading" eval 'typing && reading && probe get edit typedText | grep -q "Precious text ."'
tap 200 206
ctrl a
wtype "Precious text"
sleep 0.4
press Escape
soon "and goes in without the character" eval 'equals 0 text "\"Precious text\"" && read_only && is edit refused.length 0'

to 230 134
pointer c
sleep 0.8
note_row() { to $(probe middleOfText "$(of 2 text | tr -d '"')"); pointer c; }
edit_one 180 210
wait_until "the text box to open" 4 typing
sleep 0.3
wtype " listed"
note_row
wait_until "the card of the note" 5 is commentCard enabled true
soon "a click in the list keeps the text" eval 'equals 0 text "\"Precious text listed\"" && ! typing && is edit only "\"\""'
expect "and the note is only read" [ -z "$(probe middle commentField)" ]
press Escape
beside() {
    edit_one 180 210
    wait_until "the text box to open" 4 typing
    sleep 0.3
    wtype "$odd"
    sleep 0.4
    note_row
    wait_until "the card of the note" 5 is commentCard enabled true
    sleep 0.4
}
beside
shot one-list
expect "a text that can't be drawn stays open beside the card" typing
click boxDelete
soon "Delete in its options removes the box, not the note" eval 'count 4 && [ "$(kind_count note)" = 1 ] && ! typing && is edit only "\"\""'
sleep 0.4
to $(probe middleOfText Undo); pointer c
soon "Undo brings the box back" count 5
press Escape
beside
click deleteAnnotation
soon "deleting the note" count 4
expect "leaves that text alone" eval 'typing && probe get edit typedText | grep -q "listed."'
to $(probe middleOfText Undo); pointer c
soon "and so does its Undo" eval 'count 5 && typing'
tap 200 206
ctrl a
wtype "Precious text"
sleep 0.3
press Escape
soon "which goes in later" eval 'equals 0 text "\"Precious text\"" && read_only'
to 50 134
pointer c
sleep 0.5

cp "$W/pdfs/certified.pdf" "$W/pdfs/certified5.pdf"
open_pdf "$W/pdfs/certified5.pdf"
sleep 0.4
edit_one 410 182
sleep 0.3
wtype " again"
sleep 0.2
tap 250 300
refuse
wait_until "the card again" 5 is commentCard enabled true
expect "a refused comment is on its card, still while reading" eval 'reading && probe get commentField text | grep -q "Old again"'
wtype -M ctrl -M shift -k Tab -m shift -m ctrl
refuse
sleep 0.4
open_pdf "$W/pdfs/certified5.pdf"
wait_until "the card again" 5 is commentCard enabled true
expect "also after a tab change" eval 'reading && probe get commentField text | grep -q "Old again"'
sleep 0.4
click deleteAnnotation
refuse
refuse
expect "nothing is deleted, and the comment is still there" eval 'count 1 && probe get commentField text | grep -q "Old again"'
soon "the note is still the one being edited" eval 'is edit chosen.kind "\"note\"" && isnt edit only "\"\""'
press Escape
wait_until "the question" 5 eval '[ -n "$(probe middle signature-continue)" ]'
sleep 0.3
click signature-continue
soon "it is in once agreed" eval 'equals 0 text "\"Old again\"" && read_only && is edit refused.length 0'
open_pdf "$W/pdfs/certified-box.pdf"
sleep 0.4
edit_one 150 184
wait_until "the text box to open" 4 typing
sleep 0.3
wtype " and $odd"
sleep 0.4
click boxDelete
refuse
soon "a refused deletion of a text box leaves what was typed" eval 'count 1 && typing && reading && probe get edit typedText | grep -q "Old box and ."'
ctrl a
wtype "Old box"
sleep 0.3
press Escape
soon "which can be put back as it was" read_only

open_pdf "$W/pdfs/locked-annotations.pdf"
sleep 0.4
for what in editAnnotation deleteAnnotation; do
    tap 410 142
    wait_until "the card" 5 is commentCard enabled true
    sleep 0.4
    click $what
    wait_until "the question about the restrictions" 5 eval '[ -n "$(probe middle restricted-copy)" ]'
    sleep 0.4
    [ $what = editAnnotation ] && shot one-restricted
    press Escape
    sleep 0.5
    expect "$what on a restricted document asks and changes nothing" eval '[ "$(rev)" = 1 ] && is edit only "\"\"" && [ -z "$(probe middle commentField)" ]'
    press Escape
done

open_pdf "$W/home/saved.pdf"
wait_until "the tools" 5 eval '[ -n "$(probe middle editTools)" ]'
sleep 0.5

click tool-draw
read -r x y < <(probe at 1 80 150)
to "$x" "$y"
probe draw 1
sleep 0.5
from=$(wc -l <"$W/out/app.log")
pointer d
for i in $(seq 1 400); do pointer m $((x + i % 200 * 2)) $((y + i / 2 + i % 7 * 3)); pointer s 5; done
sleep 3
read -r n longest p99 _ < <(frames "$from")
pointer u
probe draw 0
fact "     drawing: $n frames, 99th percentile of the gaps $p99 ms"
speed "longest gap between frames while drawing, in ms" "$longest" 33
wait_until "the stroke to be done" 5 calm
ctrl z

click tool-highlight
theme false
shot dark
click removeAll
sleep 0.5
shot dark-remove-menu
press Escape
within() { python3 -I -c 'import json, sys; x, w, all = map(float, sys.argv[1:]); sys.exit(not (x >= 0 and x + w <= all))' "$(probe get editTools x)" "$(probe get editTools width)" "$(probe get editTools parent.width)"; }
size 760 760
sleep 0.4
shot beside-sidebar
expect "the tools fit beside the sidebar" within
size 480 760
sleep 0.4
shot narrow-dark
click tool-markup
sleep 0.5
shot narrow-menu
press Escape
sleep 0.3
click removeAll
sleep 0.5
shot narrow-remove-menu
press Escape
size 420 760
before=$(probe middle tool-draw)
click tool-textbox
sleep 0.5
shot narrowest
expect "all tools fit into the narrowest window" eval 'within && [ -n "$(probe middle removeAll)" ]'
expect "and none moves for the text tool" [ "$(probe middle tool-draw)" = "$before" ]
click boxStyle
sleep 0.5
shot narrowest-style
menu=$(probe middle corners)
expect "one menu has all options there" eval '[ -n "$menu" ] && [ -n "$(probe middle color-#fff3c4)" ]'
press Escape
sleep 0.3
open_pdf "$W/pdfs/one.pdf"
is window shownDocument.mode '"edit"' && ctrl e
wait_until "browse mode" 5 reading
sleep 0.6
edit_one 180 210
wait_until "the text box to open" 4 typing
sleep 0.6
shot narrowest-one-box
expect "the options of the one text box fit there" python3 -I -c 'import sys; x, w, all = map(float, sys.argv[1:]); sys.exit(not (x >= 0 and x + w <= all))' "$(probe get boxOptions x)" "$(probe get boxOptions width)" "$(probe get boxOptions parent.width)"
click boxBorder
sleep 0.5
shot narrowest-one-menu
press Escape
sleep 0.3
press Escape
edit_one 400 320
sleep 0.4
shot narrowest-one-card
press Escape
open_pdf "$W/home/saved.pdf"
sleep 0.5
size 480 760
theme true
click tool-select
drag 100 300 300 300
sleep 0.6
shot narrow-selection

# the size of the text in a box
cp "$W/pdfs/text.pdf" "$W/pdfs/sizes.pdf"
size 1100 760
open_pdf "$W/pdfs/sizes.pdf"
# the window takes the new document a moment after it is known to show
wait_until "the window to have it" 5 is window shownDocument.path "\"$W/pdfs/sizes.pdf\""
is window shownDocument.mode '"edit"' || ctrl e
wait_until "edit mode" 5 is window shownDocument.mode '"edit"'
wait_until "the tools" 5 eval '[ -n "$(probe middle tool-textbox)" ]'
shown() { wait_until "$1" 5 eval "[ \"\$(probe solid $1)\" = 1 ]"; }
typed() { is edit typedLook.fontSize "$1"; }
editor_height() { probe get textBoxEditor height; }
higher() { awk "BEGIN { exit !($(editor_height) > $1) }"; }
chord() { wtype -M ctrl -M shift -k "$1" -m shift -m ctrl; }
click tool-textbox
tap 120 300
wait_until "the text box" 5 eval '[ -n "$(probe middle textBoxEditor)" ]'
wtype "Big words"
expect "a new box starts at 12 points" typed 12
low=$(editor_height)
click boxSize
shown size-24
shot textbox-sizes
click size-24
soon "a size picked while typing is used at once" typed 24
soon "and the box grows with the text" higher "$low"
wtype " and more"
soon "the keys are back in the box" is edit typedText '"Big words and more"'
tap 420 200
step "a box with larger text"
expect "it has the size" equals -1 fontSize 24
n=$(of count)
ctrl z
soon "the size is part of typing the box, one step" count $((n - 1))
ctrl y
soon "and comes back with it" count "$n"
click tool-select
tap 130 300
soon "the box is chosen" is edit 'chosenBox.kind' '"textbox"'
chord period
soon "Ctrl+Shift+. makes the chosen box larger" equals -1 fontSize 30
step "a larger box"
chord comma
soon "Ctrl+Shift+, makes it smaller" equals -1 fontSize 24
step "a smaller box"
chord greater
soon "also on layouts where Shift gives >" equals -1 fontSize 30
step "a larger box again"
ctrl z
soon "each change of a chosen box is one step" equals -1 fontSize 24
step "one size back"
click boxSize
shown size-18
click size-18
soon "a size picked for the chosen box" equals -1 fontSize 18
step "a picked size"
press Escape
click tool-textbox
tap 120 180
wait_until "another text box" 5 eval '[ -n "$(probe middle textBoxEditor)" ]'
expect "new boxes get the last size" typed 18
expect "which is stored" wait_until "the session file" 5 grep -q '"size": 18' "$W/state/dpdf/session.json"
wtype "typed "
click boxSize
shown size-typed
click size-typed
ctrl a
wtype "200"
press Return
expect "a size out of range isn't taken" typed 18
ctrl a
wtype "13.5"
press Return
soon "a typed size is taken" typed 13.5
soon "and the menu closes" eval '[ -z "$(probe middle size-typed)" ]'
wtype "size"
soon "with the keys back in the box" is edit typedText '"typed size"'
click boxSize
shown size-typed
shot textbox-size-typed
press Escape
theme false
click boxSize
shown size-24
shot textbox-sizes-dark
press Escape
size 420 760
click boxStyle
shown size-24
shot textbox-sizes-narrow-dark
theme true
shot textbox-sizes-narrow
click size-36
soon "the size is in the one menu of a narrow window" typed 36
press Escape

# Another app's callout keeps its bend, arrow and cloud while it is edited, also on a turned page.
theme true
size 1100 760
open_file callout.pdf
open_box
shot callout-editing
press Escape
click tool-select
drag 150 184 170 214
step "a moved callout"
expect "with its arrow and cloud" eval 'equals 0 ending "\"ClosedArrow\"" && equals 0 cloud 1'
sleep 0.5
shot callout-moved
dpdf ipc doc.edit "docId=$(doc)" "baseRev=$(rev)" "op={\"type\":\"pages.rotate\",\"pages\":[\"$(probe get window shownDocument.pages.0.0 | tr -d '"')\"],\"by\":90}" >/dev/null
sleep 1
to $(probe at 1 186 170)
pointer c
pointer s 60
pointer c
wait_until "the turned callout to open" 4 eval '[ -n "$(probe middle textBoxEditor)" ]'
sleep 0.5
shot callout-editing-turned
press Escape
finish
