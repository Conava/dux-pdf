# After a crash the window has its tabs with unsaved changes again, also what was being typed or drawn.
# headless-timeout: 240
# headless-scale: 1.5

cat >"$W/tree/RecoveryProbe.qml" <<'Q'
import QtQuick
import Quickshell.Io
import qs.Services

QtObject {
    id: root

    property var window: null
    readonly property Item content: window?.contentItem?.Window.window?.contentItem ?? null

    function find(item, wanted) {
        if (!item?.visible || wanted(item))
            return item?.visible ? item : null;
        for (const child of item.children) {
            const found = find(child, wanted);
            if (found)
                return found;
        }
        return null;
    }

    property IpcHandler handler: IpcHandler {
        target: "recovery"

        // title:stage of each tab, a * for unsaved changes and brackets for the one in front
        function tabs(): string {
            return Documents.tabs.map(tab => {
                const text = tab.title + ":" + tab.stage + (tab.dirty ? "*" : "");
                return tab === Documents.current ? "[" + text + "]" : text;
            }).join(" ");
        }
        function bring(path: string): void {
            Documents.activate(Documents.tabs.findIndex(tab => tab.path === path));
        }
        function toast(): string {
            return ToastService.active ? ToastService.message : "";
        }
        function run(id: string): void {
            root.window.run(id);
        }
        function closeWindow(): void {
            root.window.requestClose();
        }
        function wrong(): string {
            return Documents.current?.passwordWrong ? "1" : "0";
        }
        function middle(name: string): string {
            const item = root.find(root.content, item => item.objectName === name || item.text === name && item.width > 0);
            if (!item?.enabled)
                return "";
            const at = item.mapToItem(null, item.width / 2, item.height / 2);
            return Math.round(at.x) + " " + Math.round(at.y);
        }
        function at(x: real, y: real): string {
            const view = root.find(root.content, item => item.objectName === "pageView");
            const at = view.mapToItem(null, view.mapFromPage(view.pages[0][0], Qt.point(x, y)));
            return Math.round(at.x) + " " + Math.round(at.y);
        }
    }
}
Q
stop "$APP"
trap 'shot end 2>/dev/null; cleanup' EXIT
sed -i '$d' "$W/tree/shell.qml"
printf '\n    RecoveryProbe {\n        window: windowLoader.item\n    }\n}\n' >>"$W/tree/shell.qml"

probe() { DPDF_LOG_LEVEL=warn dpdf qs ipc --pid "$(app_windows | tail -1)" call recovery "$@" 2>/dev/null; }
says() { [ "$(probe "${@:2}")" = "$1" ]; }
expect() {
    local what=$1
    shift
    if "$@"; then fact "ok   $what"; else fail "$what"; fi
}
tabs() {
    wait_until "$1 (there is: $(probe tabs))" 20 says "$2" tabs
    fact "ok   $1"
}
to() { pointer m $(($1 + 1)) "$2"; pointer m "$1" "$2"; sleep 0.12; }
click() {
    wait_until "$1 to show" 6 eval '[ -n "$(probe middle '"'$1'"')" ]'
    sleep 0.35
    to $(probe middle "$1")
    pointer c
    sleep 0.2
}
# line X Y X Y: on the page, with the button still down at the end
line() {
    local a b c d i
    read -r a b < <(probe at "$1" "$2")
    read -r c d < <(probe at "$3" "$4")
    to "$a" "$b"
    pointer d
    for i in $(seq 1 10); do pointer m $((a + (c - a) * i / 10)) $((b + (d - b) * i / 10)); pointer s 12; done
    sleep 0.25
}
tap() { to $(probe at "$1" "$2"); pointer c; sleep 0.2; }
ctrl() { wtype -M ctrl -k "$1" -m ctrl; sleep 0.2; }
sharp() { wait_until "a sharp page" 10 app_shows "$1"; }
app_shows() { [ "$(DPDF_LOG_LEVEL=warn dpdf qs ipc --pid "$(app_windows | tail -1)" call headless shows 2>/dev/null)" = "$1" ]; }
look() { backend look "$file" >"$W/$1.json"; }
same() { backend same "$W/$1.json" "$W/$2.json" "${@:3}" >>"$W/out/differences.txt" 2>&1; }
# annots FILE KIND FIELD: what the annotations of a kind have, one per line
annots() {
    python3 -I -c 'import json, sys
for page in json.load(open(sys.argv[1]))["annots"]:
    for annot in page:
        if annot["kind"] == sys.argv[2]: print(json.dumps(annot.get(sys.argv[3]), ensure_ascii=False))' "$W/$1.json" "$2" "$3"
}
has() { [ "$(annots "$1" "$2" "$3")" = "$4" ]; }
kept=$W/state/dpdf/recovery
folders() { find "$kept" -mindepth 1 -maxdepth 1 2>/dev/null | wc -l; }
# the interface hands over what is unfinished every 3 s
drafted() { [ -n "$(find "$kept" -name draft)" ]; }
unfinished() { wait_until "what isn't finished to be on disk" 8 drafted; sleep 3.3; }
hash() { sha256sum "$1" | cut -d' ' -f1; }

mkdir -p "$W/home/Documents" "$W/config/dms" "$W/state/dms"
echo '{}' >"$W/config/dms/settings.json"
echo '{"isLightMode": true}' >"$W/state/dms/session.json"
file=$W/home/Documents/review.pdf other=$W/home/Documents/other.pdf
cp "$W/pdfs/text.pdf" "$file"
cp "$W/pdfs/links.pdf" "$other"
original=$(hash "$file")

note='{"type":"annot.add","annots":[{"page":"@0","kind":"note","rect":[450,200,20,20],"color":"#ffd54a","text":"Too expensive"}]}'

# a comment that is being typed
launch_app "$file"
sharp "$file"
pointer m 5 5
sleep 0.3
ctrl e
click tool-highlight
line 60 130 300 130
pointer u
tabs "a highlight" "[review.pdf:ready*]"
click tool-select
tap 150 130
click commentField
wtype "Is this right"
unfinished
look before
crash_app
expect "the file is untouched" [ "$(hash "$file")" = "$original" ]
launch_app "$other"
tabs "the file opened at this start is in front, the other is back" "review.pdf:ready* [other.pdf:ready]"
expect "with a message" says "Unsaved changes are back" toast
sharp "$other"
shot front
probe bring "$file"
sharp "$file"
look after
expect "the comment is there" has after highlight text '"Is this right"'
sleep 0.4
shot recovered
ctrl z
look undone
expect "undo takes only the comment away" same before undone rev=+2 canRedo=true

# a text box, in a document that was brought back before
click tool-textbox
tap 120 300
wait_until "the text box" 5 eval '[ -n "$(probe middle textBoxEditor)" ]'
wtype "Half a sent"
unfinished
look before
crash_app
launch_app
tabs "without another file it is in front, and that one is gone" "[review.pdf:ready*]"
sharp "$file"
look after
expect "the text box is there" has after textbox text '"Half a sent"'
sleep 0.3
shot textbox
note_app
dpdf kill --force >>"$W/out/launch.log" 2>&1
wait_until "the app to be ended by force" 10 all_gone $APP $UI
launch_app
tabs "after dpdf kill --force it is back" "[review.pdf:ready*]"
look forced
expect "as it was" same after forced

# The second line of a drawing, with the button held. In a file of its own: after three crashes in a row within 10 s of
# a start, what wasn't finished is left out, and after a fourth all of it.
probe run close
click save-give-up
tabs "a tab closed with Don't save" ""
file=$W/home/Documents/drawing.pdf
cp "$W/pdfs/text.pdf" "$file"
launch_app "$file"
sharp "$file"
backend apply "$file" edit "$note" '{"type":"pages.rotate","pages":["@2"],"by":90}' '{"type":"pages.delete","pages":["@1"]}' undo
backend history "$file" >"$W/history.json"
sleep 0.5
click tool-draw
line 330 230 480 260
pointer u
line 480 230 330 260
unfinished
crash_app
pointer u
launch_app
tabs "after a crash while drawing it is back" "[drawing.pdf:ready*]"
look after
lines=$(annots after ink strokes | python3 -I -c 'import json, sys; print(sum(len(json.loads(line)) for line in sys.stdin))')
expect "with both lines ($lines)" [ "$lines" = 2 ]
sharp "$file"
sleep 0.3
shot drawing
ctrl z
backend history "$file" >"$W/history-after.json"
steps() { python3 -I -c 'import json, sys
def back(name):
    states = json.load(open(name))
    states = states[:[s["canUndo"] for s in states].index(False) + 1]
    states[0]["canRedo"] = True
    return states
a, b = back(sys.argv[1]), back(sys.argv[2])
print(len(a), len(b))
sys.exit(a != b or len(a) < 3)' "$W/$1.json" "$W/$2.json" >>"$W/out/differences.txt"; }
expect "and every step to undo is as it was" steps history history-after

# half a crash
look before
note_app
kill -9 $APP
wait_until "the window to end without its backend" 10 all_gone $UI
launch_app
tabs "after a crash of the backend it is back" "[drawing.pdf:ready*]"
look after
expect "as it was" same before after
note_app
backend=$APP
kill -9 $UI
wait_until "the backend to end without its window" 10 all_gone $backend
launch_app
tabs "after a crash of the window it is back" "[drawing.pdf:ready*]"
look after
expect "as it was too" same before after

probe run close
click save-give-up
tabs "it closes with Don't save too" ""
wait_until "its folder to be deleted" 5 eval '[ "$(folders)" = 0 ]'
note_app
probe closeWindow
wait_until "the window to close" 10 all_gone $APP $UI
launch_app
sleep 1
expect "doesn't come back" says "" tabs
expect "the file is still untouched" [ "$(hash "$file")" = "$original" ]

# a protected one
file=$W/home/Documents/contract.pdf
cp "$W/pdfs/password.pdf" "$file"
dpdf "$file" >/dev/null 2>&1
tabs "a protected file asks" "[contract.pdf:password]"
sleep 0.4
wtype -k r -k e -k a -k d -k e -k r -k Return
sharp "$file"
backend apply "$file" edit "$note"
sleep 0.4
click tool-textbox
tap 120 300
wait_until "the text box" 5 eval '[ -n "$(probe middle textBoxEditor)" ]'
wtype "Secret plan"
unfinished
look before
crash_app
expect "its changes can't be read on disk" eval '! grep -raqE "Too expensive|Secret plan" "$W/state"'
launch_app
tabs "after a crash it asks again" "[contract.pdf:password]"
sleep 0.6
shot password
crash_app
launch_app
tabs "and once more after a crash of that" "[contract.pdf:password]"
sleep 0.6
wtype -k n -k o -k Return
wait_until "a wrong password to be said" 10 says 1 wrong
sleep 0.4
shot password-wrong
wtype -k r -k e -k a -k d -k e -k r -k Return
tabs "the right one brings the changes back" "[contract.pdf:ready*]"
sharp "$file"
look after
expect "the note" has after note text '"Too expensive"'
expect "and the unfinished text" has after textbox text '"Secret plan"'
sleep 0.4
shot unlocked
ctrl z
look undone
expect "which undo takes away" same before undone rev=+2 canRedo=true

# damage in the middle of what was kept
backend apply "$file" redo undo redo
sleep 1
crash_app
python3 -I - "$kept"/*/log <<'P'
import sys
data = bytearray(open(sys.argv[1], "rb").read())
second = 4 + int.from_bytes(data[:4], "big")
data[second + 20] ^= 1
open(sys.argv[1], "wb").write(data)
P
launch_app
tabs "one that is damaged asks for its password" "[contract.pdf:password]"
sleep 0.4
wtype -k r -k e -k a -k d -k e -k r -k Return
tabs "and says that it can't be brought back" "[contract.pdf:failed]"
sleep 0.5
shot failed
click "Open the file"
tabs "the file itself opens" "[contract.pdf:password]"
sleep 0.4
wtype -k r -k e -k a -k d -k e -k r -k Return
tabs "without the changes" "[contract.pdf:ready]"
crash_app
launch_app
sleep 1
expect "which don't come back later" says "" tabs
finish
