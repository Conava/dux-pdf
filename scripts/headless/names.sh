# Files whose names have bytes that are no text, next to files that look or decode the same: opened, saved, listed,
# brought back after a crash and put back after an interrupted save. After each step only the right file has another content.
# headless-timeout: 240
# headless-scale: 1.5

cat >"$W/tree/NamesProbe.qml" <<'Q'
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

    property IpcHandler handler: IpcHandler {
        target: "names"

        // title and path of each tab on a line, a * for unsaved changes
        function tabs(): string {
            return Documents.tabs.map(tab => tab.title + (tab.dirty ? "*" : "") + " " + tab.path).join("\n");
        }
        function current(): string {
            return Documents.current?.path ?? "";
        }
        function pageCount(): int {
            return Documents.current?.pages.length ?? 0;
        }
        function recent(): string {
            return Documents.recent.map(item => item.title + " " + item.path).join("\n");
        }
        function toast(): string {
            return ToastService.active ? ToastService.message : "";
        }
        function dialog(): string {
            return root.all(root.content, item => item.overlayOpen === true && item.enabled, []).map(item => item.title).join("|");
        }
        function run(id: string): void {
            root.window.run(id);
        }
        function closeWindow(): void {
            root.window.requestClose();
        }
        // by objectName or text, or a recent file by its path
        function middle(name: string): string {
            const item = root.all(root.content, item => item.objectName === name || item.text === name || item.modelData?.path === name, [])[0];
            const at = item?.mapToItem(null, item.width / 2, item.height / 2);
            return at ? Math.round(at.x) + " " + Math.round(at.y) : "";
        }
        function texts(): string {
            const found = [root.window.title];
            for (const item of root.all(root.content, () => true, []))
                found.push(item.text, item.title, item.tooltipText, item.Accessible?.name, item.Accessible?.description);
            return found.filter(text => typeof text === "string" && text !== "").join("\n");
        }
    }
}
Q
stop "$APP"
trap 'shot end 2>/dev/null; kill "${PORTAL:-}" "${SOURCE:-}" "${MANAGER:-}" 2>/dev/null; cleanup' EXIT
sed -i '$d' "$W/tree/shell.qml"
printf '\n    NamesProbe {\n        window: windowLoader.item\n    }\n}\n' >>"$W/tree/shell.qml"

probe() { DPDF_LOG_LEVEL=warn dpdf qs ipc --pid "$(app_windows | tail -1)" call names "$@" 2>/dev/null; }
says() { [ "$(probe "${@:2}")" = "$1" ]; }
expect() {
    local what=$1
    shift
    if "$@"; then fact "ok   $what"; else fail "$what"; fi
}
soon() { wait_until "$1" 10 "${@:2}"; fact "ok   $1"; }
to() { pointer m $(($1 + 1)) "$2"; pointer m "$1" "$2"; sleep 0.12; }
there() { [ -n "$(probe middle "$1")" ]; }
click() {
    wait_until "$1 to show" 6 there "$1"
    # past the dialog's entry
    sleep 0.45
    to $(probe middle "$1")
    pointer c
    sleep 0.2
}
ctrl() { wtype -M ctrl -k "$1" -m ctrl; sleep 0.2; }
ready() { [ "$(DPDF_LOG_LEVEL=warn dpdf qs ipc --pid "$(app_windows | tail -1)" call headless shows 2>/dev/null)" = "$1" ]; }
# shows NAME PAGES: the file with that address is in front, with its own content
shows() { ready "$1" && says "$2" pageCount; }
note() { backend apply "$1" edit '{"type":"annot.add","annots":[{"page":"@0","kind":"note","rect":[100,100,20,20],"color":"#ffd54a","text":"Mine"}]}'; }
contents() { (cd "$files" && find . -type f -print0 | LC_ALL=C sort -z | xargs -0 sha256sum); }
# changed WHAT [FILE...]: exactly these are new, gone or different since the last time
changed() {
    local what=$1 now wrong
    shift
    now=$(contents)
    wrong=$(LC_ALL=C comm -3 <(printf '%s\n' "$@" | LC_ALL=C sort) \
        <(diff -a <(echo "$known") <(echo "$now") | LC_ALL=C sed -n 's/^[<>] [0-9a-f]*  \.\///p' | LC_ALL=C sort -u) | grep -av '^[[:space:]]*$')
    known=$now
    [ -z "$wrong" ] || fact "     expected on the left, changed on the right: $(printf '%q' "$wrong")"
    expect "$what" [ -z "$wrong" ]
}
# what the user reads has neither an address nor the escaped byte of the folder
tidy() {
    local wrong
    sleep 0.5
    shot "$1"
    [ -n "$(probe texts)" ] || fail "$1: no text found in the window"
    wrong=$({ probe texts; hyprctl clients | grep -a 'title:'; } | grep -aiE 'file:|%FF')
    [ -z "$wrong" ] || fact "     $wrong"
    expect "$1: no address is shown" [ -z "$wrong" ]
}

files=$W/home/files
odd=$files/$'b\xff d'
at=file://$files/b%FF%20d
mkdir -p "$W/home/Documents" "$W/config/dms" "$W/state/dms"
echo '{}' >"$W/config/dms/settings.json"
echo '{"isLightMode": true}' >"$W/state/dms/session.json"
# Each with one page more than the one before, and all of them once more in a folder that looks like the first.
python3 -I - "$odd" "$files/b� d" <<'P'
import os
import sys

NAMES = [b"caf\xe9.pdf", b"caf\xe8.pdf", b"caf%E9.pdf", b"caf%25E9.pdf", "caf\ufffd.pdf".encode(), b"copy\xe8.pdf"]


def pdf(text, pages):
    text = text.replace("\\", "\\\\").encode()
    kids = b" ".join(b"%d 0 R" % (5 + page) for page in range(pages))
    drawing = b"BT /F1 28 Tf 60 700 Td (" + text + b") Tj ET"
    objects = [
        b"<< /Type /Catalog /Pages 2 0 R >>",
        b"<< /Type /Pages /Count %d /Kids [%s] >>" % (pages, kids),
        b"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
        b"<< /Length %d >>\nstream\n%s\nendstream" % (len(drawing), drawing),
    ] + [
        b"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents 4 0 R /Resources << /Font << /F1 3 0 R >> >> >>"
    ] * pages
    out, offsets = b"%PDF-1.7\n", []
    for number, content in enumerate(objects, 1):
        offsets.append(len(out))
        out += b"%d 0 obj\n%s\nendobj\n" % (number, content)
    table = b"".join(b"%010d 00000 n \n" % offset for offset in offsets)
    size = len(objects) + 1
    return out + b"xref\n0 %d\n0000000000 65535 f \n%strailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n" % (size, table, size, len(out))


for folder in map(os.fsencode, sys.argv[1:]):
    os.makedirs(folder)
    for index, name in enumerate(NAMES):
        path = os.path.join(folder, name)
        with open(path, "wb") as file:
            file.write(pdf(ascii(path[path.rindex(b"/files/") + 7:])[2:-1], index + 1))
P
known=$(contents)
python3 -I "$(dirname "$LIB")/portal.py" "$W/chosen" "$W/out/dialogs.log" >"$W/out/portal.log" 2>&1 &
PORTAL=$!

launch_app "$odd/"$'caf\xe9.pdf'
pointer m 5 5
sleep 0.3
soon "a file from the command line opens" shows "$at/caf%E9.pdf" 1
echo "$odd/"$'caf\xe8.pdf' >"$W/chosen"
probe run open
soon "one chosen in the file dialog too" shows "$at/caf%E8.pdf" 2

python3 -I "$(dirname "$LIB")/source.py" "$odd/caf%E9.pdf" >"$W/out/source.log" 2>&1 &
SOURCE=$!
source_there() { hyprctl clients | grep -q "class: io.test.Files"; }
source_gone() { ! source_there; }
wait_until "the other window" 10 source_there
hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch 'hl.dsp.window.resize({x=200,y=200})' >/dev/null
hyprctl dispatch 'hl.dsp.window.move({x=20,y=20})' >/dev/null
sleep 0.6
to 100 100
pointer d
for i in $(seq 1 20); do
    pointer m $((100 + 35 * i)) $((100 + 25 * i))
    pointer s 16
done
sleep 0.5
pointer u
soon "and one dropped on the window" shows "$at/caf%25E9.pdf" 3
kill "$SOURCE"
wait_until "the other window to go" 5 source_gone
three="caf�.pdf $at/caf%E9.pdf
caf�.pdf $at/caf%E8.pdf
caf%E9.pdf $at/caf%25E9.pdf"
expect "each has a tab with its name" says "$three" tabs
tidy tabs
dpdf "$odd/"$'caf\xe9.pdf' >>"$W/out/launch.log" 2>&1
soon "opening the first again brings its tab to the front" shows "$at/caf%E9.pdf" 1
expect "and adds none" says "$three" tabs
changed "opening changes no file"

edited() { [[ "$(probe tabs)" == *"* $1"* ]]; }
saved() { [[ $'\n'"$(probe tabs)" == *".pdf $1"* ]]; }
note "$at/caf%E9.pdf"
wait_until "unsaved changes" 5 edited "$at/caf%E9.pdf"
ctrl s
soon "it is saved" saved "$at/caf%E9.pdf"
changed "in its own file and no other" $'b\xff d/caf\xe9.pdf'

probe run properties
wait_until "the properties" 5 says Properties dialog
tidy properties
wtype -k Escape
wait_until "them to close" 5 says "" dialog
sleep 0.4

note "$at/caf%E9.pdf"
wait_until "unsaved changes" 5 edited "$at/caf%E9.pdf"
echo "$odd/"$'copy\xe8' >"$W/chosen"
probe run saveAs
soon "a name without .pdf that exists asks first" says "Overwrite copy�.pdf?" dialog
expect "the file dialog started in the file's folder, with its name as text" env LC_ALL=C grep -aqxF "save caf�.pdf $odd" "$W/out/dialogs.log"
tidy question
wtype -k Escape
wait_until "the question to close" 5 says "" dialog
sleep 0.4
changed "canceling it changes no file"
probe run saveAs
wait_until "the question again" 10 says "Overwrite copy�.pdf?" dialog
click save-give-up
soon "Overwrite saves there" saved "$at/copy%E8.pdf"
changed "and in no other file" $'b\xff d/copy\xe8.pdf'

note_app
probe closeWindow
wait_until "the window to close" 10 all_gone $APP $UI
launch_app
listed() { probe recent | grep -qxF "$1"; }
soon "the recent files have the one from the command line" listed "caf�.pdf $at/caf%E9.pdf"
expect "the one from the dialog" listed "caf�.pdf $at/caf%E8.pdf"
expect "the dropped one" listed "caf%E9.pdf $at/caf%25E9.pdf"
expect "the one from Save as" listed "copy�.pdf $at/copy%E8.pdf"
expect "and nothing else" [ "$(probe recent | wc -l)" = 4 ]
tidy recent
click "$at/caf%E8.pdf"
soon "a click on one opens it" shows "$at/caf%E8.pdf" 2

note "$at/caf%E8.pdf"
wait_until "unsaved changes" 5 edited "$at/caf%E8.pdf"
sleep 1
crash_app
changed "a crash changes no file"
launch_app
soon "after it the document is back with its changes" says "caf�.pdf* $at/caf%E8.pdf" tabs
expect "with a message" says "Unsaved changes are back" toast
soon "and its pages" shows "$at/caf%E8.pdf" 2
tidy recovered
ctrl s
soon "it is saved after that" saved "$at/caf%E8.pdf"
changed "in its own file and no other after the crash too" $'b\xff d/caf\xe8.pdf'

# writing to a file was cut off, as when it has a second name. The original is kept in a folder with an odd name too.
note_app
probe closeWindow
wait_until "the window to close" 10 all_gone $APP $UI
broken=$odd/$'caf\xe9.pdf'
state=$W/$'st\xffte'
original=$state/dpdf/backup/1/caf_.pdf
mkdir -p "${original%/*}"
cp "$broken" "$original"
cp "$broken" "$W/whole.pdf"
printf %s "$broken" >"${original%/*}/.path"
head -c 300 "$W/whole.pdf" >"$broken"
known=$(contents)
setpriv --pdeathsig TERM python3 -I "$(dirname "$LIB")/filemanager.py" "$W/out/shown.txt" 2>"$W/out/manager.log" &
MANAGER=$!
XDG_STATE_HOME=$state launch_app
soon "a message says that saving was interrupted" says "Saving caf�.pdf was interrupted" dialog
tidy interrupted
expect "with a path that can be read" eval 'probe texts | grep -qxF "$W/st�te/dpdf/backup/1/caf_.pdf"'
click kept-show
soon "its icon shows the original in the file manager" grep -qxF "file://$W/st%FFte/dpdf/backup/1/caf_.pdf" "$W/out/shown.txt"
sleep 0.5
tidy interrupted-tooltip
expect "asked once, for nothing else" [ "$(wc -l <"$W/out/shown.txt")" = 1 ]
changed "until then the file stays as it is"
click save-restore
soon "Restore original ends the message" says "" dialog
changed "it changes only that file" $'b\xff d/caf\xe9.pdf'
expect "which is whole again" cmp -s "$W/whole.pdf" "$broken"
placed() { [ -n "$(probe middle "$1")" ]; }
soon "a button is there for what was replaced" placed "Show replaced version"
sleep 0.5
tidy replaced
click "Show replaced version"
replaced=$(ls -d "$state"/dpdf/backup/*/caf_.pdf)
soon "the file manager shows it" grep -qxF "file://$W/st%FFte/dpdf/backup/$(basename "$(dirname "$replaced")")/caf_.pdf" "$W/out/shown.txt"
expect "it is what was in the file" [ "$(stat -c %s "$replaced")" = 300 ]
finish
