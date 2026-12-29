# Reading with the mouse, and frames while a selection grows on a dense page.
# headless-scale: 1.5
# headless-timeout: 300
# headless-wayland-log

cat >"$W/tree/ReadingProbe.qml" <<'Q'
import QtQuick
import QtQuick.Controls
import QtTest
import Quickshell
import Quickshell.Io
import qs.Services

QtObject {
    id: root

    property var window: null
    readonly property Item content: window?.contentItem ?? null
    property TestEvent events: TestEvent {}
    // draws every frame, so a gap means a late one and not that nothing changed
    property FrameAnimation drawing: FrameAnimation {
        running: false
        onTriggered: root.content.Window.window.update()
    }
    property var noted: []
    property int notedPage: -1
    property FrameAnimation noting: FrameAnimation {
        running: false
        onTriggered: {
            const view = root.named("pageView");
            root.noted.push([view.geometry.tops[root.notedPage] - view.scrollY, view.geometry.widths[root.notedPage]]);
        }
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
        return find(content, item => item.objectName === name);
    }

    property IpcHandler handler: IpcHandler {
        target: "reading"

        function ready(): string {
            return root.content && root.named("pageView") ? "1" : "0";
        }
        function get(name: string, path: string): string {
            let value = name === "window" ? root.window : root.named(name);
            for (const part of path.split("."))
                value = value?.[part];
            return JSON.stringify(value) ?? "";
        }
        function set(name: string, path: string, value: string): void {
            const parts = path.split(".");
            const last = parts.pop();
            let target = root.named(name);
            for (const part of parts)
                target = target?.[part];
            target[last] = JSON.parse(value);
        }
        property string docId: ""
        function refuse(on: string): void {
            if (on === "1")
                docId = Documents.current.docId;
            Documents.current.docId = on === "1" ? "gone" : docId;
        }
        function edit(op: string): void {
            Documents.current.edit(JSON.parse(op), null);
        }
        function mode(name: string): void {
            Documents.current.setMode(name);
        }
        function unread(): void {
            const view = root.named("pageView");
            view.overlays[view.currentPageId].annots = [];
            view.overlays[view.currentPageId].reload();
        }
        function unmarked(): int {
            const view = root.named("pageView");
            return view.pages.filter(page => view.inView(page[0]) && !(view.overlays[page[0]]?.selected.length > 0)).length;
        }
        function page(number: int): string {
            return root.named("pageView").pages[number - 1][0];
        }
        function editComment(kind: string): void {
            const view = root.named("pageView");
            const annot = view.overlays[view.currentPageId].annots.find(annot => annot.kind === kind);
            root.named("commentCard").parent.editFor(annot.page, annot.id);
        }
        function whole(number: int): string {
            const view = root.named("pageView");
            const page = number - 1;
            const g = view.geometry;
            const alone = view.pages.filter(entry => view.inView(entry[0])).length === 1;
            return alone && g.tops[page] - view.scrollY === view.pageGap && g.heights[page] === view.viewHeight - 2 * view.pageGap ? "1" : "0";
        }
        // Notes where a page's top is and how wide the page is, once a frame until "steps" asks. The reply is how often
        // the way turned back, and the largest last step that came without a change of size, in device pixels.
        function note(number: int): void {
            root.noted = [];
            root.notedPage = number - 1;
            root.noting.start();
        }
        function steps(): string {
            const noted = root.noted;
            root.noting.stop();
            const way = Math.sign(noted[noted.length - 1][0] - noted[0][0]);
            let turned = 0;
            let jump = 0;
            for (let i = 1; i < noted.length; i++) {
                const step = noted[i][0] - noted[i - 1][0];
                if (step * way < 0)
                    turned++;
                if (noted[i][1] === noted[i - 1][1])
                    jump = Math.max(jump, Math.abs(step));
            }
            const sizes = new Set(noted.map(entry => entry[1])).size;
            return [sizes, turned, jump].join(" ");
        }
        function draw(on: string): void {
            root.drawing.running = on === "1";
        }
        function clip(): string {
            return Quickshell.clipboardText;
        }
        function middle(name: string): string {
            const item = root.named(name);
            const at = item?.mapToItem(null, item.width / 2, item.height / 2);
            return item?.visible ? Math.round(at.x) + " " + Math.round(at.y) : "";
        }
        // how far the thumb is from the right and bottom edges of the window, then its middle and its top left corner
        function thumb(name: string, which: string): string {
            const item = name === "grid" ? root.find(root.content, item => item.heldHeight !== undefined) : name === "recentList" ? root.named(name) : root.find(root.named(name), item => item.verticalScrollBar !== undefined);
            const thumb = (name === "recentList" ? item.ScrollBar.vertical : item[which + "ScrollBar"]).contentItem;
            const at = thumb.mapToItem(null, 0, 0);
            return [root.content.width - at.x - thumb.width, root.content.height - at.y - thumb.height, at.x + thumb.width / 2, at.y + thumb.height / 2, at.x, at.y].map(Math.round).join(" ");
        }
        function start(): void {
            Documents.showStart();
        }
        function grid(on: string): void {
            root.window.gridOpen = on === "1";
        }
        function at(page: int, x: real, y: real): string {
            const view = root.named("pageView");
            const at = view.mapToItem(null, view.mapFromPage(view.pages[page - 1][0], Qt.point(x, y)));
            return Math.round(at.x) + " " + Math.round(at.y);
        }
        function shiftClick(x: real, y: real, distance: real): void {
            root.events.mousePress(root.content, x, y + distance, Qt.LeftButton, Qt.ShiftModifier, -1);
            root.events.mouseRelease(root.content, x, y + distance, Qt.LeftButton, Qt.ShiftModifier, -1);
        }
        function refresh(): void {
            const card = root.named("commentCard").parent;
            card.refresh([card.annotation.page]);
        }
        // the virtual pointer has no middle button
        function middleDrag(x: real, y: real, distance: real): void {
            root.events.mousePress(root.content, x, y, Qt.MiddleButton, 0, -1);
            for (let i = 1; i <= 10; i++)
                root.events.mouseMove(root.content, x, y + distance * i / 10, -1, Qt.MiddleButton, 0);
        }
        function middleRelease(x: real, y: real): void {
            root.events.mouseRelease(root.content, x, y, Qt.MiddleButton, 0, -1);
        }
    }
}
Q
kill "$APP"
wait_until "the first start to end" 10 eval '! kill -0 $APP 2>/dev/null'
# stands in for the browser
printf '#!/bin/sh\nprintf "%%s\\n" "$@" >>"%s/out/opened.txt"\n' "$W" >"$W/bin/xdg-open"
chmod +x "$W/bin/xdg-open"
sed -i '$d' "$W/tree/shell.qml"
printf '\n    ReadingProbe {\n        window: windowLoader.item\n    }\n}\n' >>"$W/tree/shell.qml"
start_app
probe() { DPDF_LOG_LEVEL=warn dpdf qs ipc -p "$W/tree" call reading "$@"; }
wait_until "the probe" 10 eval '[ "$(probe ready)" = 1 ]'

expect() {
    local what=$1
    shift
    if "$@"; then fact "ok   $what"; else fail "$what"; fi
}
is() { [ "$(probe get "$1" "$2")" = "$3" ]; }
isnt() { ! is "$@"; }
theme() {
    mkdir -p "$W/config/dms" "$W/state/dms"
    echo '{}' >"$W/config/dms/settings.json"
    echo "{\"isLightMode\": $1}" >"$W/state/dms/session.json"
    sleep 0.6
}
size() {
    # a second time it would tile the window again
    [ -n "${floating:-}" ] || hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
    floating=1
    hyprctl dispatch "hl.dsp.window.resize({x=$1,y=$2})" >/dev/null
    hyprctl dispatch 'hl.dsp.window.move({x=0,y=0})' >/dev/null
    wait_until "the window to be $1 wide" 5 is window width "$1"
    sleep 0.5
}
key() { hyprctl dispatch "hl.dsp.send_shortcut({mods=\"$1\", key=\"$2\"})" >/dev/null; sleep 0.2; }
point() { read -r X Y < <(probe at "$@"); }
hover() { pointer m $((X + 1)) "$Y"; pointer m "$X" "$Y"; sleep 0.15; }
click() { hover; pointer c; sleep 0.3; }
drag() {
    local i
    hover
    pointer d
    for i in $(seq 1 20); do pointer m $((X + ($1 - X) * i / 20)) $((Y + ($2 - Y) * i / 20)); pointer s 12; done
    sleep 0.5
}
settled() { is pageView selection.settled true; }
rested() { is pageView resting true && [ "$(ask sharp)" = 1 ]; }
wait_rested() { sleep 0.2; wait_until "sharp pages at rest" 5 rested; }
open_zoomed() { open_pdf "$1"; ask zoom "$2"; wait_rested; sleep 0.3; }
apart() { awk "BEGIN { d = $1 - ($2); print d < 0 ? -d : d }"; }

text=$W/pdfs/text.pdf
theme true
open_zoomed "$text" 60
ratio=$(probe get pageView pixelRatio)

# all text takes seconds the first time, so its answer comes after the copy of a word
key CTRL A
key CTRL C
point 1 100 105
hover
pointer c; pointer c
wait_until "a word" 3 settled
key CTRL C
expect "a word is copied at once" [ "$(probe clip)" = edge ]
sleep 4
expect "a late answer doesn't replace it" [ "$(probe clip | head -c 100)" = edge ]
hover
expect "a text cursor over text" is pagePointer cursorShape 4
pointer c; pointer c
wait_until "a word" 3 settled
key CTRL C
expect "a double click selects a word: $(probe clip)" [ "$(probe clip)" = edge ]
probe refuse 1
probe shiftClick "$X" "$Y" 60
sleep 0.4
probe refuse 0
expect "a selection that can't grow stays" is pageView selection.settled true
key CTRL C
expect "and is what gets copied" [ "$(probe clip)" = edge ]
sleep 0.7
hover; pointer c; pointer c; pointer c
wait_until "a line" 3 settled
key CTRL C
expect "a triple click selects a line" [ "$(probe clip | wc -w)" -gt 10 ]
sleep 0.7
click
expect "a click clears the selection" is pageView selection.range null

ask scrollTo 2
ask scrollBy 0 -150
wait_rested
point 2 160 72
x=$X y=$Y
point 1 60 810
drag "$x" "$y"
pointer u
wait_until "a selection across pages" 3 settled
sleep 0.4
shot selection
read -r X Y < <(probe middle copySelection)
click
expect "copying across two pages: $(probe clip | tr '\n' '|')" [ "$(probe clip)" = "Page 1 of 500
Chapter 2" ]

ask fit page
wait_rested
point 2 60 110
hover
pointer d
read -r x y < <(probe at 2 500 780)
probe draw 1
sleep 0.3
from=$(wc -l <"$W/out/app.log")
for i in $(seq 0 249); do
    k=$((i % 100 < 50 ? i % 50 : 50 - i % 50))
    pointer m $((X + (x - X) * k / 50)) $((Y + (y - Y) * k / 50))
    pointer s 12
done
sleep 3.3
probe draw 0
read -r count longest p99 over < <(frames "$from")
fact "     selecting: $count frames, 99th percentile of the gaps $p99 ms"
speed "selecting: longest gap between frames in ms" "$longest" 33
pointer u
wait_until "the selection" 3 settled
key CTRL A
wait_until "all selected" 3 is pageView selection.everything true
sleep 0.4
shot all
from=$(wc -l <"$W/out/app.log")
ask scroll 3000 4
unmarked=0
for i in 1 2 3 4 5 6 7 8; do
    [ "$(probe unmarked)" = 0 ] || unmarked=$((unmarked + 1))
    sleep 0.35
done
read -r count longest p99 over < <(frames "$from")
fact "     scrolling with all selected: $count frames, 99th percentile of the gaps $p99 ms"
speed "scrolling with all selected: longest gap between frames in ms" "$longest" 33
check "times a page in view wasn't marked, of 8" "$unmarked" 0
wait_until "the end of the scroll" 5 ask_is 0 scrolling
wait_rested
click

open_zoomed "$W/pdfs/links.pdf" 100
# the links are there once one of them answers
point 1 100 167
hover
expect "a hand over a link" wait_until "the links" 10 is pagePointer cursorShape 13
for y in 197 227; do
    point 1 70 "$y"
    hover
    expect "no link at a file or a program" is pagePointer link null
done
point 1 100 167
hover
expect "its address shows at once" is linkTarget presenting true
sleep 0.4
shot link
pointer c
wait_until "the browser" 3 test -s "$W/out/opened.txt"
expect "the address opens as shown" [ "$(cat "$W/out/opened.txt")" = https://example.org/page ]
point 1 100 137
click
expect "a link leads to its page" is pageView currentPage 2

key "" H
expect "H takes the hand" is pagePointer hand true
ask scrollTo 1
wait_rested
point 1 100 137
hover
expect "it points at a link" is pagePointer cursorShape 13
from=$(ask scrollY)
drag "$X" $((Y - 90))
moved=$(($(ask scrollY) - from))
check "hand: difference between pointer and page in pixels, $moved moved" "$(apart "$moved" "90 * $ratio")" 1
expect "a closed hand while dragging" is pagePointer cursorShape 18
expect "nothing is selected" is pageView selection.range null
pointer u
sleep 0.5
expect "a drag from a link only moves the page" [ "$(($(ask scrollY) - from))" = "$moved" ]
point 1 300 300
hover
expect "an open hand" is pagePointer cursorShape 17
pointer d
for i in 1 2 3 4 5 6; do pointer m "$X" $((Y - i * 20)); pointer s 10; done
pointer u
sleep 0.1
let_go=$(ask scrollY)
sleep 1
expect "it glides on, from $let_go to $(ask scrollY)" [ "$(ask scrollY)" -gt "$let_go" ]
ask scrollTo 1
wait_rested
point 1 100 137
click
expect "a click follows a link" is pageView currentPage 2
key "" V
expect "V takes the select tool" is pagePointer hand false
from=$(ask scrollY)
probe middleDrag 800 300 80
moved=$((from - $(ask scrollY)))
probe middleRelease 800 380
check "middle button: difference between pointer and page in pixels, $moved moved" "$(apart "$moved" "80 * $ratio")" 1

open_zoomed "$W/pdfs/annotations.pdf" 100
point 1 100 137
click
wait_until "the card" 3 is commentCard opacity 1
sleep 0.4
shot comment
probe refuse 1
probe unread
sleep 0.5
probe refuse 0
ask scrollBy 0 30
sleep 0.5
ask scrollTo 1
wait_rested
expect "a page that couldn't be read is read again" isnt pageView "overlays.$(probe page 1).annots.length" 0
point 1 100 137
click
wait_until "the card" 3 is commentCard opacity 1
expect "the card shows the highlight's comment" is commentCard parent.annotation.text '"Check this line"'
read -r X Y < <(probe middle copyComment)
click
expect "the card's button copies the comment" [ "$(probe clip)" = "Check this line" ]
point 1 410 142
click
sleep 0.5
shot comment-note
expect "the card changes to the note" is commentCard parent.annotation.kind '"note"'
point 1 480 420
click
sleep 0.4
expect "a click beside it closes the card" is commentCard visible false

probe set commentCard parent.editable true
probe editComment note
sleep 0.8
wtype " typed"
probe refuse 1
probe refresh
sleep 0.3
probe refuse 0
expect "a failed request leaves the card and the text" is commentField text '"A remark in the margin\nwith a second line typed"'
expect "and it stays open" is commentCard parent.opened true
probe set commentCard parent.editable false
key "" Escape

open_pdf "$text"
ask fit width
ask scrollTo 3
wait_rested
key CTRL F
sleep 0.3
wtype "phrase that runs over the end"
wait_until "the first match" 5 isnt pageView currentMatch null
expect "the first match is on the current page" is pageView currentPage 2
wait_until "the end of the search" 15 is searchCount text '"3 of 500"'
fact "ok   the search counts 3 of 500"
sleep 0.4
shot search
point 3 100 230
hover
pointer c; pointer c
wait_until "a word beside the search" 3 settled
rev=$(probe get pageView document.rev)
read -r X Y < <(probe middle mark-highlight)
click
wait_until "the highlight" 3 isnt pageView document.rev "$rev"
sleep 0.5
expect "a highlight doesn't move the search" is searchCount text '"3 of 500"'
point 3 100 330
hover
pointer c; pointer c
wait_until "another word" 3 settled
before=$(probe clip)
key CTRL C
expect "keys reach the pages while the search is open" [ "$(probe clip)" != "$before" ]
page=$(probe get pageView currentMatch.page)
probe mode edit
probe edit "{\"type\":\"pages.delete\",\"pages\":[\"$(probe page 1)\"]}"
sleep 1.5
expect "the search goes through the pages left" is searchCount text '"2 of 499"'
expect "it keeps its match when a page goes" is pageView currentMatch.page "$page"
probe mode browse
key CTRL F
key "" Return
expect "Enter goes to the next" is searchCount text '"3 of 499"'
key SHIFT Return
key SHIFT F3
expect "Shift+Enter and Shift+F3 go back" is searchCount text '"1 of 499"'
read -r X Y < <(probe middle nextMatch)
click
expect "the down arrow goes to the next match" is searchCount text '"2 of 499"'
read -r X Y < <(probe middle previousMatch)
click
expect "the up arrow goes back" is searchCount text '"1 of 499"'
sleep 0.5
expect "the match is in view" is pageView currentPage 0
key CTRL A
# slow enough that each letter starts a search
wtype -d 90 "plain words"
wait_until "other matches" 5 isnt searchCount text '"1 of 499"'
sleep 3
fact "     plain words: $(probe get searchCount text)"
theme false
shot search-dark
key CTRL A
wtype "nowhere to be found"
wait_until "no result" 15 is searchCount text '"No results"'
key "" Escape
expect "closing the search drops its marks" is pageView matches '{}'

ask zoom 100
ask scrollTo 2
wait_rested
point 2 60 200
x=$X y=$Y
point 2 300 260
drag "$x" "$y"
pointer u
wait_until "a selection made upwards" 3 settled
sleep 0.4
shot selection-dark
theme true

whole() { [ "$(probe whole "$1")" = 1 ]; }
# rows of the page area, from its bottom, that hold a pixel as white as paper in the middle of the view
white_below() {
    shot "$1"
    python3 -I - "$W/out/$1.png" "$(ask area)" "$2" <<'P'
import sys
from PIL import Image
screen = Image.open(sys.argv[1]).convert("RGB")
x, y, w, h = map(int, sys.argv[2].split())
gap = int(sys.argv[3])
paper = [min(screen.getpixel((x + w // 2, y + row))) > 250 for row in range(h)]
print(sum(paper[:gap - 1]) + sum(paper[h - gap + 1:]), sum(paper[gap + 1:h - gap - 1]) * 100 // (h - 2 * gap - 2))
P
}
theme false
open_pdf "$W/pdfs/few-larger.pdf"
wait_rested
gap=$(probe get pageView pageGap)
expect "a document opens with a page of the size most have whole" [ "$(probe get pageView geometry.heights.1)" = $(($(probe get pageView viewHeight) - 2 * gap)) ]
ask fit width
wait_rested
expect "fit width goes by the size most pages have" [ "$(probe get pageView geometry.widths.1)" = $(($(probe get pageView viewWidth) - 2 * gap)) ]
# so large that page 5 lies in the middle of the view at every scale
ask zoom 300
ask scrollTo 5
ask scrollBy 0 100
wait_rested
probe note 5
key CTRL 2
wait_until "fit page" 3 is pageView fitMode '"page"'
sleep 0.4
read -r sizes turned jump < <(probe steps)
check "fit page glides to its place: times it turned back" "$turned" 0
check "fit page glides to its place: longest step at one size" "$jump" 2
expect "and passes sizes between: $sizes" [ "$sizes" -gt 3 ]
expect "fit page shows the page whole and no other" whole 5
wait_rested
read -r white paper < <(white_below fit-page "$gap")
check "fit page: rows of paper in the gaps above and below" "$white" 0
expect "fit page: $paper % of the rows between are paper" [ "$paper" -gt 85 ]
key "" Next
sleep 0.4
expect "Page Down shows the next page whole" whole 6
key "" Prior
key "" Prior
sleep 0.5
expect "Page Up twice shows the one before" whole 4
left=$(probe get pageView scrollX)
point 4 200 300
hover
pointer h 3
sleep 0.3
expect "a page that fits doesn't move sideways" is pageView scrollX "$left"
size 1200 700
expect "a smaller window keeps the page" whole 4
size 1500 860
expect "a larger one too" whole 4
ask scrollTo 20
wait_rested
expect "the scale stays on a larger page" [ "$(probe get pageView geometry.heights.3)" = $(($(probe get pageView viewHeight) - 2 * gap)) ]
key CTRL 1
sleep 0.5
expect "fit width goes by the page in view" [ "$(probe get pageView geometry.widths.19)" = $(($(probe get pageView viewWidth) - 2 * gap)) ]
ask zoom 100
wait_rested
left=$(probe get pageView scrollX)
point 20 750 200
hover
pointer h 3
sleep 0.3
expect "a page wider than the view moves sideways" isnt pageView scrollX "$left"
ask scrollTo 10
sleep 0.3
expect "and the pages after it are in the center again" is pageView scrollX "$left"
key "" End
sleep 0.5
ask scrollBy 0 100000
key CTRL 2
sleep 0.5
expect "the last page fits as a whole" whole 40
size 1500 760
size 1500 880
expect "and stays when the window grows" whole 40
echo '{"reduceMotion": true}' >"$W/config/dms/settings.json"
sleep 0.6
ask zoom 60
ask scrollTo 5
ask scrollBy 0 100
wait_rested
key CTRL 2
expect "without motion fit page ends on the same place" whole 5
key "" Next
expect "and so does Page Down" whole 6
theme true

key "" Escape
open_pdf "$text"
ask fit page
ask scrollTo 3
wait_rested
on_page() { [ "$(probe get pageView scrollY)" = $(($(probe get pageView geometry.tops.$(($1 - 1))) - $(probe get pageView pageGap))) ]; }
arrow() { hyprctl dispatch "hl.dsp.send_shortcut({mods=\"\", key=\"$1\"})" >/dev/null; }
key "" Right
sleep 0.4
expect "Right goes to the next page" on_page 4
key "" Left
sleep 0.4
expect "Left goes to the previous page" on_page 3
arrow Right; arrow Right; arrow Right
sleep 0.8
expect "quick presses count from the page on the way" on_page 6
ask scrollTo 1
key "" Left
sleep 0.4
expect "Left on the first page stays" on_page 1
ask scrollTo 3
key CTRL F
sleep 0.3
key "" Left
sleep 0.4
expect "arrows in a text field turn no page" on_page 3
key "" Escape
ask zoom 300
ask scrollTo 5
wait_rested
left=$(probe get pageView scrollX)
top=$(probe get pageView scrollY)
key "" Right
expect "a wider page first moves sideways" [ "$(probe get pageView scrollX)" -gt "$left" ]
expect "and stays on its page" [ "$(probe get pageView scrollY)" = "$top" ]
for i in $(seq 1 60); do
    on_page 5 || break
    x=$(probe get pageView scrollX)
    arrow Right
    sleep 0.1
done
sleep 0.3
expect "the edge reached, Right turns the page" on_page 6
expect "which starts at its left side" [ "$(probe get pageView scrollX)" -lt "$x" ]
key "" Left
sleep 0.3
expect "Left there goes back" on_page 5
expect "to the right side, where it was left" [ "$(probe get pageView scrollX)" = "$x" ]

# several pages in view: the last ones can't reach the top, and a turn that can't move counts for nothing
ask zoom 25
ask scrollBy 0 100000000
wait_rested
key "" Right
sleep 0.4
from=$(ask scrollY)
key "" Left
sleep 0.4
expect "at the end, one Left after Right goes back" [ "$(ask scrollY)" -lt "$from" ]

# The thumbs keep clear of the window's resize edges, which are Style.spacingS wide and lie over everything
ask zoom 300
ask scrollTo 5
wait_rested
read -r right bottom X Y x0 y0 < <(probe thumb pageView vertical)
check "page view: 10 px of room right of the vertical thumb, missing" $((10 - right)) 0
from=$(ask scrollY)
drag "$X" $((Y + 60))
pointer u
expect "the vertical thumb drags" [ "$(ask scrollY)" -gt "$from" ]
read -r right bottom X Y x0 y0 < <(probe thumb pageView horizontal)
check "page view: 10 px of room below the horizontal thumb, missing" $((10 - bottom)) 0
from=$(probe get pageView scrollX)
drag $((X - 60)) "$Y"
pointer u
expect "the horizontal thumb drags" [ "$(probe get pageView scrollX)" -lt "$from" ]
ask scrollBy 0 100000000
sleep 0.3
read -r right bottom rest < <(probe thumb pageView vertical)
expect "page view: the thumb ends 10 px above the bottom edge, not $bottom" [ "$bottom" = 10 ]
shot bars
ask fit width
ask scrollTo 3
wait_rested
point 3 300 300
hover
sleep 2
from=$(ask scrollY)
X=$(($(probe get window width) - 14))
click
sleep 0.4
expect "a click at the page's outer edge, the bar hidden, doesn't scroll" [ "$(ask scrollY)" = "$from" ]
ask zoom 100
probe grid 1
sleep 1
read -r right bottom X Y x0 y0 < <(probe thumb grid vertical)
check "page grid: 10 px of room right of its thumb, missing" $((10 - right)) 0
hover
sleep 0.4
shot bars-grid
probe grid 0

size 480 800
open_pdf "$W/pdfs/annotations.pdf"
wait_rested
sleep 0.3
point 1 410 142
click
wait_until "the card" 3 is commentCard opacity 1
sleep 0.4
shot comment-narrow
size 480 340
probe set commentCard parent.editable true
sleep 0.4
bottom=$(probe get commentCard y | cut -d. -f1)
bottom=$((bottom + $(probe get commentCard height | cut -d. -f1)))
check "low window: bottom of the card with its field" "$bottom" "$(probe get commentCard parent.height)"
shot comment-low
probe set commentCard parent.editable false
key "" Escape
size 480 800
key CTRL F
wtype "highlighted"
wait_until "the match" 5 is searchCount text '"1 of 1"'
sleep 0.4
shot search-narrow

key "" Escape
size 480 320
probe start
sleep 0.8
probe set recentList contentY $(($(probe get recentList contentHeight | cut -d. -f1) + $(probe get recentList bottomMargin | cut -d. -f1) - $(probe get recentList height | cut -d. -f1) + $(probe get recentList originY | cut -d. -f1)))
sleep 0.3
read -r right bottom X Y x0 y0 < <(probe thumb recentList vertical)
check "recent files: 10 px of room right of its thumb, missing" $((10 - right)) 0
check "recent files: 10 px of room below its thumb at the end, missing" $((10 - bottom)) 0
hover
sleep 0.4
shot bars-recent
finish
