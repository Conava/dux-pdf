# White patches in a scanned page, a deletion the user refuses, messages after a tab switch, and Ctrl+Q.
# headless-timeout: 240
# headless-scale: 1.5

cat >"$W/tree/PatchesProbe.qml" <<'Q'
import QtQuick
import Quickshell.Io
import qs.Common
import qs.Modules.Edit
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
    function named(name) {
        return find(content, item => item.objectName === name && item.visible);
    }
    function texts(item, into) {
        if (!item.visible)
            return into;
        if (item.text && item.elide !== undefined)
            into.push(item.text);
        for (const child of item.children)
            texts(child, into);
        return into;
    }

    property IpcHandler handler: IpcHandler {
        target: "patches"

        function ready(): string {
            return root.content ? "1" : "0";
        }
        function get(name: string, path: string): string {
            let value = name === "window" ? root.window : name === "edit" ? EditState : name === "toast" ? ToastService : name === "session" ? SessionData : root.named(name);
            for (const part of path.split("."))
                value = value?.[part];
            return JSON.stringify(value) ?? "";
        }
        function sidebar(view: string): void {
            SessionData.sidebarView = view;
        }
        function noteProtection(): void {
            ToastService.show(Inserts.lostProtection({
                "protected": true
            }, Documents.current));
        }
        function texts(): string {
            return root.texts(root.content, []).join("\n");
        }
        function headingCovered(): string {
            const rect = item => item.mapToItem(null, 0, 0, item.width, item.height);
            const heading = root.find(root.content, item => item.text === "Recent" && item.visible);
            const one = rect(heading);
            const other = rect(root.named("start-settings"));
            return one.x < other.x + other.width && other.x < one.x + one.width ? "1" : "0";
        }
        function middle(name: string): string {
            const item = root.named(name);
            if (!item || !item.enabled)
                return "";
            const at = item.mapToItem(null, item.width / 2, item.height / 2);
            return Math.round(at.x) + " " + Math.round(at.y);
        }
        function at(page: int, x: real, y: real): string {
            const view = root.named("pageView");
            const at = view.mapToItem(null, view.mapFromPage(view.pages[page - 1][0], Qt.point(x, y)));
            return Math.round(at.x) + " " + Math.round(at.y);
        }
    }
}
Q
sed -i '$d' "$W/tree/shell.qml"
printf '\n    PatchesProbe {\n        window: windowLoader.item\n    }\n}\n' >>"$W/tree/shell.qml"
probe() { DPDF_LOG_LEVEL=warn dpdf qs ipc -p "$W/tree" call patches "$@"; }
restart() {
    stop "$APP"
    start_app
    wait_until "the probe" 10 eval '[ "$(probe ready)" = 1 ]'
    sleep 0.5
}

expect() {
    local what=$1
    shift
    if "$@"; then fact "ok   $what"; else fail "$what"; fi
}
is() { [ "$(probe get "$1" "$2")" = "$3" ]; }
isnt() { ! is "$@"; }
soon() { local what=$1; shift; for _ in $(seq 1 60); do "$@" && break; sleep 0.05; done; expect "$what" "$@"; }
there() { [ -n "$(probe middle "$1")" ]; }
gone() { ! there "$1"; }
says() { probe texts | grep -qxF -- "$1"; }
theme() {
    mkdir -p "$W/config/dms" "$W/state/dms"
    echo '{}' >"$W/config/dms/settings.json"
    echo "{\"isLightMode\": $1}" >"$W/state/dms/session.json"
    sleep 0.6
}
size() {
    hyprctl clients | grep -q 'floating: 1' || hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
    hyprctl dispatch "hl.dsp.window.resize({x=$1,y=$2})" >/dev/null
    hyprctl dispatch 'hl.dsp.window.move({x=0,y=0})' >/dev/null
    wait_until "the window to be $1 wide" 5 is window width "$1"
    sleep 0.6
}
ctrl() { wtype -M ctrl -k "$1" -m ctrl; sleep 0.2; }
press() { wtype -k "$1"; sleep 0.2; }
to() { pointer m $(($1 + 1)) "$2"; pointer m "$1" "$2"; sleep 0.1; }
click() {
    local at
    at=$(probe middle "$1")
    [ -n "$at" ] || { fail "nothing to click: $1"; return; }
    to $at
    pointer c
    sleep 0.2
}
tap() { to $(probe at 1 "$1" "$2"); pointer c; sleep 0.4; }
doc() { probe get window shownDocument.docId | tr -d '"'; }
# how many annotations of page 1 are patches, and how many there are
annots() {
    dpdf ipc page.info "docId=$(doc)" page="$(probe get window shownDocument.pages.0.0 | tr -d '"')" | python3 -I -c 'import json, sys
a = json.load(sys.stdin)["annots"]
print(sum(x.get("patch", False) for x in a), len(a))'
}
annots_are() { [ "$(annots)" = "$1" ]; }
theme true
restart

size 1100 760
shot start-light
click start-settings
wait_until "the settings" 5 there settings-back
sleep 0.4
shot settings-start
press Escape
wait_until "the settings to close" 5 gone settings-back
ctrl comma
wait_until "the settings by key" 5 there settings-back
fact "ok   Ctrl+comma opens the settings without a document"
press Escape
wait_until "the settings to close" 5 gone settings-back
theme false
size 420 600
shot start-narrow
size 1100 760

theme true
probe sidebar annots
open_pdf "$W/pdfs/patches.pdf"
soon "the sidebar has the shapes by their names" eval 'says Ellipse && says Line && says Polygon && says "Connected lines" && says Stamp'
expect "the backend knows the patches" annots_are "3 11"
expect "none of them is listed" [ "$(probe texts | grep -c '^Rectangle, Scan Cleaner$')" = 2 ]
tap 75 147
expect "a click on a patch opens nothing" gone commentCard
expect "the pointer doesn't point at one" is pagePointer cursorShape 0
tap 225 247
soon "a click on a shape opens its card" there commentCard
sleep 0.3
shot reading-light
theme false
shot reading-dark
press Escape
ctrl comma
wait_until "the settings over a document" 5 there settings-back
press Escape
wait_until "the settings to close" 5 gone settings-back

drag_edge() {
    to "$1" 500
    pointer d
    for x in 1 2 3 4 5; do pointer m $(($1 + ($2 - $1) * x / 5)) 500; pointer s 20; done
    sleep 0.2
    pointer u
    sleep 0.2
}
drag_edge 264 310
expect "dragging its edge makes the sidebar wider" is session sidebarWidth 310
soon "and is kept" eval 'grep -q "\"sidebarWidth\": 310" "$W/state/dpdf/session.json"'
drag_edge 310 700
expect "up to its limit" is session sidebarWidth 360
to 360 500
pointer c
pointer s 60
pointer c
soon "a double click brings the usual width back" is session sidebarWidth 264
sleep 0.4

ctrl e
wait_until "the tools" 5 there editTools
soon "they are listed while editing" eval '[ "$(probe texts | grep -c "^Rectangle, Scan Cleaner$")" = 4 ]'
tap 75 147
soon "and a click opens one" there commentCard
sleep 0.3
shot editing-dark
theme true
shot editing-light
click deleteAnnotation
soon "one can be deleted" annots_are "2 10"
soon "a message offers to undo it" is toast active true
ctrl z
soon "it is back" annots_are "3 11"
click removeAll
sleep 0.4
click remove-all
soon "removing all leaves the patches" annots_are "3 3"
soon "and counts without them" is toast message '"25 annotations removed"'
open_pdf "$W/pdfs/text.pdf"
sleep 0.4
expect "its Undo doesn't stay for another document" is toast active false

python3 -I - "$W/pdfs/certified.pdf" <<'PY'
import sys
# each /ByteRange has to leave out the /Contents after it, or the signature counts as broken
def fitted(data):
    unfitted = b"[0 0000000 0000000 0000000]"
    while (at := data.find(unfitted)) >= 0:
        start = data.index(b"/Contents", at) + 9
        end = data.index(b">", start) + 1
        data = data[:at] + b"[0 %07d %07d %07d]" % (start, end, len(data) - end) + data[at + len(unfitted):]
    return data
page = "<</Type/Page/Parent 2 0 R/MediaBox[0 0 612 792]"
objects = ["<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[4 0 R]/SigFlags 3>>>>", "<</Type/Pages/Count 1/Kids[3 0 R]>>",
    page + "/Annots[4 0 R 6 0 R]>>", "<</Type/Annot/Subtype/Widget/FT/Sig/T(Sig)/Rect[0 0 0 0]/P 3 0 R/V 5 0 R>>",
    "<</Type/Sig/Filter/Adobe.PPKLite/SubFilter/adbe.pkcs7.detached/ByteRange[0 0000000 0000000 0000000]/Contents<3080>/Reference[<</Type/SigRef/TransformMethod/DocMDP/TransformParams<</Type/TransformParams/P 2/V/1.2>>>>]>>",
    "<</Type/Annot/Subtype/Text/Rect[400 600 420 620]/Contents(Old)/C[1 .8 0]/F 4/P 3 0 R>>"]
data, places = b"%PDF-1.7\n", []
for number, body in enumerate(objects, 1):
    places.append(len(data))
    data += f"{number} 0 obj\n{body}\nendobj\n".encode()
table = "".join(f"{place:010d} 00000 n \n" for place in places)
end = f"xref\n0 {len(objects) + 1}\n0000000000 65535 f \n{table}trailer\n<</Size {len(objects) + 1}/Root 1 0 R>>\nstartxref\n{len(data)}\n%%EOF\n"
open(sys.argv[1], "wb").write(fitted(data + end.encode()))
PY
open_pdf "$W/pdfs/certified.pdf"
sleep 0.4
tap 410 182
wait_until "the card" 5 there editAnnotation
sleep 0.4
click editAnnotation
soon "the comment can be edited" there commentField
to $(probe middle commentField)
pointer c
wtype " and new"
sleep 0.2
wtype -M ctrl -k Tab -m ctrl
wait_until "the question about the signature" 5 there signature-cancel
sleep 0.4
shot signature
click signature-cancel
sleep 0.5
expect "the refused comment waits" is edit refused.length 1
open_pdf "$W/pdfs/text.pdf"
sleep 0.4
ctrl e
wait_until "the tools" 5 there editTools
sleep 4.5
open_pdf "$W/pdfs/certified.pdf"
soon "it comes back with its document" there commentField
expect "going there from a document in edit mode says nothing" eval 'is toast active false || isnt toast message "\"Couldn'"'"'t make the change\""'
press Escape
wait_until "the question" 5 there signature-continue
sleep 0.4
click signature-continue
soon "it is in once agreed" is edit refused.length 0
sleep 0.5
cp "$W/pdfs/certified.pdf" "$W/pdfs/certified2.pdf"
open_pdf "$W/pdfs/certified2.pdf"
sleep 0.4
ctrl e
wait_until "the tools" 5 there editTools
sleep 0.4
tap 410 182
wait_until "the card" 5 there deleteAnnotation
sleep 0.4
click deleteAnnotation
wait_until "the question" 5 there signature-cancel
sleep 0.4
click signature-cancel
soon "an annotation that isn't deleted after all stays chosen" eval 'annots_are "0 1" && is edit chosen.kind "\"note\""'
shot refused-delete

press Escape
ctrl q
wait_until "the question about unsaved changes" 5 there save-cancel
sleep 0.4
shot quit-light
press Escape
wait_until "the question to go" 5 gone save-cancel
expect "Ctrl+Q asks first, and Escape stays" is window visible true
theme false
size 420 600
ctrl q
wait_until "the question again" 5 there save-cancel
sleep 0.4
shot quit-narrow-dark
press Escape
wait_until "the question to go" 5 gone save-cancel

probe noteProtection
sleep 0.5
shot note-narrow

size 420 600
theme true
stop "$APP"
# or the unsaved changes would come back instead of the start page
rm -r "$W/state/dpdf/recovery"
# only for the app: where the locale isn't installed, "qs ipc" would print a warning in front of each reply
export LANG=ar_EG.UTF-8
ask() { LC_ALL=C.UTF-8 DPDF_LOG_LEVEL=warn dpdf qs ipc -p "$W/tree" call headless "$@"; }
probe() { LC_ALL=C.UTF-8 DPDF_LOG_LEVEL=warn dpdf qs ipc -p "$W/tree" call patches "$@"; }
start_app
wait_until "the probe" 10 eval '[ "$(probe ready)" = 1 ]'
size 420 600
wait_until "the recent files" 5 says Recent
shot start-rtl
expect "from right to left the settings button stands beside the heading" [ "$(probe headingCovered)" = 0 ]
open_pdf "$W/pdfs/patches.pdf"
click slot-sidebar
sleep 0.8
shot sidebar-rtl
press Escape
ctrl q
soon "Ctrl+Q without changes ends the app" eval '! kill -0 $APP 2>/dev/null'
finish
