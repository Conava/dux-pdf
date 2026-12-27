# A file that is built anew while it is open: without changes, with some, with a password, and what the bar looks like.
# headless-scale: 1.5
# headless-timeout: 180

cat >"$W/tree/ReloadProbe.qml" <<'Q'
import QtQuick
import Quickshell.Io
import qs.Services

QtObject {
    id: root

    property var window: null
    readonly property Item content: window?.contentItem?.Window.window?.contentItem ?? null
    // what each frame since "note" showed: the document, whether its pages were drawn, and whether they were covered
    property var frames: []
    property FrameAnimation noting: FrameAnimation {
        running: false
        onTriggered: {
            const view = root.named("pageView");
            root.frames.push([view.document?.docId ?? "", view.drawn(), root.cover().shown]);
            view.Window.window.update();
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
        return find(content, item => item.objectName === name && item.visible);
    }
    function cover() {
        return find(named("pageView"), item => typeof item.takenAt === "string");
    }

    property IpcHandler handler: IpcHandler {
        target: "reload"

        function ready(): string {
            return root.content ? "1" : "0";
        }
        function get(name: string, path: string): string {
            let value = name === "window" ? root.window : root.named(name);
            for (const part of path.split("."))
                value = value?.[part];
            return JSON.stringify(value) ?? "";
        }
        // the page near the middle, how far down it the view starts in points, zoom and sideways position
        function place(): string {
            const view = root.named("pageView");
            const top = view.mapToPage(view.currentPageId, Qt.point(0, 0));
            return [view.currentPage, top.y.toFixed(1), view.zoom.toFixed(3), view.scrollX].join(" ");
        }
        // where that page is in the window, in device pixels
        function pageTop(): string {
            const view = root.named("pageView");
            return String(Math.round(view.mapToItem(null, 0, 0).y * view.pixelRatio) + view.geometry.tops[view.currentPage] - view.scrollY);
        }
        function middle(name: string): string {
            const item = root.named(name);
            const at = item?.enabled ? item.mapToItem(null, item.width / 2, item.height / 2) : null;
            return at ? Math.round(at.x) + " " + Math.round(at.y) : "";
        }
        function says(text: string): string {
            return root.find(root.content, item => item.text === text && item.visible) ? "1" : "0";
        }
        function change(): void {
            const document = Documents.current;
            document.setMode("edit");
            document.edit({
                "type": "annot.add",
                "annots": [
                    {
                        "page": document.pages[0][0],
                        "kind": "highlight",
                        "color": "#ffd54a",
                        "quads": [[60, 90, 300, 90, 60, 115, 300, 115]]
                    }
                ]
            }, null);
        }
        function run(id: string): void {
            root.window.run(id);
        }
        function grid(on: string): void {
            root.window.gridOpen = on === "1";
        }
        function note(): void {
            root.frames = [];
            root.noting.start();
        }
        // frames of the new document, those of them that were covered, and those that showed it unfinished
        function noted(): string {
            root.noting.stop();
            const fresh = root.frames.filter(frame => frame[0] !== root.frames[0][0]);
            return [fresh.length, fresh.filter(frame => frame[2]).length, fresh.filter(frame => !frame[1] && !frame[2]).length].join(" ");
        }
        function capture(): void {
            root.named("pageView").capture(null);
        }
        // the picture over pages that have lost their tiles
        function hold(): void {
            const view = root.named("pageView");
            view.coverPages();
            view.tilesByPage = {};
        }
        function covered(): string {
            return root.cover().shown ? "1" : "0";
        }
        function redraw(): void {
            const view = root.named("pageView");
            view.lastWants = "";
            view.refresh();
        }
    }
}
Q
sed -i '$d' "$W/tree/shell.qml"
printf '\n    ReloadProbe {\n        window: windowLoader.item\n    }\n}\n' >>"$W/tree/shell.qml"
kill "$APP"
wait_until "the first start to end" 10 all_gone "$APP" "$UI"
start_app
probe() { LC_ALL=C.UTF-8 DPDF_LOG_LEVEL=warn dpdf qs ipc -p "$W/tree" call reload "$@"; }
wait_until "the probe" 10 eval '[ "$(probe ready)" = 1 ]'

expect() {
    local what=$1
    shift
    if "$@"; then fact "ok   $what"; else fail "$what"; fi
}
is() { [ "$(probe get "$1" "$2")" = "$3" ]; }
isnt() { ! is "$@"; }
soon() { local what=$1; shift; for _ in $(seq 1 100); do "$@" && break; sleep 0.05; done; expect "$what" "$@"; }
there() { [ -n "$(probe middle "$1")" ]; }
gone() { ! there "$1"; }
pages() { is window shownDocument.pages.length "$1"; }
click() {
    local at
    at=$(probe middle "$1")
    [ -n "$at" ] || { fail "nothing to click: $1"; return; }
    pointer m $at
    sleep 0.1
    pointer c
    sleep 0.15
}
theme() {
    mkdir -p "$W/config/dms" "$W/state/dms"
    echo '{}' >"$W/config/dms/settings.json"
    echo "{\"isLightMode\": $1}" >"$W/state/dms/session.json"
    sleep 0.7
}
size() {
    hyprctl clients | grep -q 'floating: 1' || hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
    hyprctl dispatch "hl.dsp.window.resize({x=$1,y=$2})" >/dev/null
    hyprctl dispatch 'hl.dsp.window.move({x=0,y=0})' >/dev/null
    wait_until "the window to be $1 wide" 5 is window width "$1"
    sleep 0.5
}
# build FILE VERSION PAGES
build() {
    python3 -I - "$@" <<'P'
import sys

path, version, count = sys.argv[1], sys.argv[2], int(sys.argv[3])
objects = ["<</Type/Catalog/Pages 2 0 R>>", "", "<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>"]
kids = []
for page in range(1, count + 1):
    lines = "".join(f"0 -22 Td (Line {line} of version {version}, set in plain words.) Tj " for line in range(1, 28))
    text = f"BT /F 26 Tf 60 730 Td (Version {version}, page {page}) Tj /F 13 Tf {lines}ET"
    objects += [f"<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]/Resources<</Font<</F 3 0 R>>>>/Contents {len(objects) + 2} 0 R>>"]
    kids += [f"{len(objects)} 0 R"]
    objects += [f"<</Length {len(text)}>>stream\n{text}\nendstream"]
objects[1] = f"<</Type/Pages/Count {count}/Kids[{' '.join(kids)}]>>"
data, starts = b"%PDF-1.7\n", []
for number, content in enumerate(objects, 1):
    starts.append(len(data))
    data += f"{number} 0 obj\n{content}\nendobj\n".encode()
table = "".join(f"{start:010d} 00000 n \n" for start in starts)
end = len(data)
data += f"xref\n0 {len(starts) + 1}\n0000000000 65535 f \n{table}trailer<</Size {len(starts) + 1}/Root 1 0 R>>\nstartxref\n{end}\n%%EOF\n".encode()
open(path, "wb").write(data)
P
}

theme true
report=$W/pdfs/report.pdf
build "$report" 1 9
open_pdf "$report"
size 1100 760

ask zoom 120
ask scrollTo 4
ask scrollBy 40 200
wait_until "sharp pages" 5 ask_is 1 sharp
sleep 0.8
shot clean-before
probe capture
sleep 0.2
probe hold
shot covered
expect "the cover was still there for the picture" [ "$(probe covered)" = 1 ]
probe redraw
wait_until "the cover to go" 5 eval '[ "$(probe covered)" = 0 ]'
wait_until "sharp pages again" 5 ask_is 1 sharp
check "pages under the cover look as before, difference in %" "$(magick compare -metric RMSE "$W/out/clean-before.png" "$W/out/covered.png" null: 2>&1 | sed 's/.*(\(.*\))/\1/' | awk '{ print $1 * 100 }')" 0.5

before=$(probe place)
probe note
build "$report" 2 9
soon "the new version is loaded without a word" isnt window shownDocument.docId '"d1"'
wait_until "its pages" 5 ask_is 1 sharp
sleep 0.3
read -r fresh covered bare < <(probe noted)
fact "frames of the new version: $fresh, covered $covered, unfinished $bare"
expect "the old picture covers it until it is drawn" [ "$covered" -gt 0 ]
check "frames that showed unfinished pages" "$bare" 0
expect "the place stays: $before" [ "$(probe place)" = "$before" ]
expect "no bar" gone changed-reload
shot clean-after

probe run sidebar
probe run edit
sleep 0.4
probe grid 1
sleep 0.4
build "$report" 3 3
soon "a shorter version" pages 3
sleep 0.4
expect "the page grid stays open" is window gridOpen true
shot grid
probe grid 0
soon "its last page is in view" is pageView currentPage 2
expect "it is still being edited" is window shownDocument.mode '"edit"'

ask scrollTo 1
probe change
wait_until "a change" 5 is window shownDocument.dirty true
top=$(probe pageTop)
build "$report" 4 5
wait_until "the bar" 5 there changed-reload
sleep 0.5
expect "the pages stay where they are in the window" [ "$(probe pageTop)" = "$top" ]
expect "nothing is loaded" pages 3
shot bar
theme false
shot bar-dark
size 480 700
shot bar-narrow-dark
theme true
click changed-dismiss
soon "the bar is closed" gone changed-reload
wtype -M ctrl -k s -m ctrl
soon "saving still asks" there save-give-up
wtype -k Escape
soon "and is canceled" gone save-give-up
size 1100 760
build "$report" 5 6
wait_until "the bar for the next change" 5 there changed-reload
click changed-reload
wait_until "the question" 5 there reload-accept
sleep 0.4
shot question
click reload-cancel
soon "Cancel keeps the changes" gone reload-cancel
expect "they are there" is window shownDocument.dirty true
sleep 0.4
click changed-reload
wait_until "the question again" 5 there reload-accept
sleep 0.4
click reload-accept
soon "Reload loads the new version" pages 6
soon "without the changes and the bar" eval 'is window shownDocument.dirty false && gone changed-reload'

head -c 1500 "$report" >"$W/half" && cat "$W/half" >"$report"
sleep 1.2
expect "half of a file changes nothing" pages 6
build "$report" 5 6
sleep 1.2
# another version, with a wrong end
sed -i 's/ersion 5/ersion 8/g; /^startxref/{n;s/.*/7/}' "$report"
wait_until "the bar for a damaged file" 5 there changed-reload
sleep 0.4
expect "it isn't loaded by itself" isnt window shownDocument.diskNotice '""'
before=$(probe get window shownDocument.docId)
click changed-reload
soon "it is loaded when asked for" isnt window shownDocument.docId "$before"
soon "without the bar" gone changed-reload
shot repaired
cp "$W/pdfs/password.pdf" "$report"
wait_until "the bar for a file with a password" 5 there changed-reload
sleep 0.4
size 480 700
shot password-narrow
click changed-reload
soon "the password is asked for in the same tab" eval '[ "$(probe says "Password required")" = 1 ]'
sleep 0.4
shot password-asked

kill "$APP"
wait_until "the app to end" 10 all_gone "$APP" "$UI"
export LANG=ar_EG.UTF-8
ask() { LC_ALL=C.UTF-8 DPDF_LOG_LEVEL=warn dpdf qs ipc -p "$W/tree" call headless "$@"; }
build "$report" 6 4
start_app
wait_until "the probe" 10 eval '[ "$(probe ready)" = 1 ]'
size 1100 760
open_pdf "$report"
probe change
wait_until "a change" 5 is window shownDocument.dirty true
build "$report" 7 4
wait_until "the bar from right to left" 5 there changed-reload
sleep 0.5
shot bar-rtl
size 480 700
shot bar-narrow-rtl
finish
