# Printing through the desktop's dialog. A stand-in for the print portal chooses, and Poppler reads what it is handed.
# Every step waits for a state; the limits are only there so a broken run ends.
# headless-timeout: 580

cat >"$W/tree/PrintProbe.qml" <<'Q'
import QtQuick
import Quickshell.Io
import qs.Modules.Edit
import qs.Services

QtObject {
    id: root

    property var window: null
    // the root of the whole window: dialogs lie beside the window's own content
    readonly property Item content: (window?.contentItem as Item)?.Window.window?.contentItem ?? null

    function all(item, wanted, found) {
        if (!item?.visible)
            return found;
        if (wanted(item))
            found.push(item);
        for (const child of item.children)
            all(child, wanted, found);
        return found;
    }
    function named(name) {
        return all(content, item => item.objectName === name, [])[0];
    }

    property IpcHandler handler: IpcHandler {
        target: "printing"

        function get(path: string): string {
            let value = root.window;
            for (const name of path.split("."))
                value = value?.[name];
            return JSON.stringify(value) ?? "";
        }
        function run(id: string): void {
            root.window.run(id);
        }
        function dialog(): string {
            return root.all(root.content, item => item.overlayOpen === true && item.enabled, []).map(item => item.title).join("|");
        }
        function place(name: string): string {
            const item = root.named(name);
            if (!item)
                return "";
            const at = item.mapToItem(null, 0, 0);
            return [at.x, at.y, item.width, item.height].join(" ");
        }
        function toast(): string {
            return ToastService.active ? ToastService.message : "";
        }
        function tabs(): string {
            return Documents.tabs.map(tab => tab.title + (tab.dirty ? "*" : "")).join("|");
        }
        function printing(): string {
            return String(root.named("print-flow")?.asked.length ?? "");
        }
        function write(text: string): void {
            const page = Documents.current.pages[0][0];
            Documents.current.edit({ "type": "annot.add", "annots": [{ "page": page, "kind": "textbox", "rect": [100, 500, 300, 40], "text": text, "fontSize": 14, "color": "#000000" }] }, null);
        }
        function textBox(): void {
            EditState.pick("textbox");
            EditState.typeNew(Documents.current.pages[0][0], [100, 300], [300, 340]);
        }
        function typed(): string {
            return EditState.typing ? EditState.typedText : "";
        }
    }
}
Q
sed -i '$d' "$W/tree/shell.qml"
printf '\n    PrintProbe {\n        window: windowLoader.item\n    }\n}\n' >>"$W/tree/shell.qml"
stop "$APP"
docs=$W/home/Documents
mkdir -p "$docs" "$W/config/dms" "$W/state/dms"
echo '{}' >"$W/config/dms/settings.json"
echo '{"isLightMode": true}' >"$W/state/dms/session.json"
python3 "$(dirname "$LIB")/portal.py" "$W/chosen" "$W/out/dialogs.log" >"$W/out/portal.log" 2>&1 &
PORTAL=$!
trap 'shot end 2>/dev/null; kill "$PORTAL" 2>/dev/null; cleanup' EXIT
start_app

probe() { DPDF_LOG_LEVEL=warn dpdf qs ipc -p "$W/tree" call printing "$@"; }
says() { [ "$(probe "${@:2}" | tr -d '\n')" = "$1" ]; }
is() { [ "$(probe get "$1" | tr -d '\n')" = "$2" ]; }
# long enough for any machine: nothing here measures speed
soon() { wait_until "$1" 60 "${@:2}"; }
expect() {
    soon "$@"
    fact "ok   $1"
}
press() { hyprctl dispatch "hl.dsp.send_shortcut({mods=\"${2:-}\", key=\"$1\"})" >/dev/null; }
logged() { [ "$(grep -c "^$1" "$W/out/dialogs.log")" = "$2" ]; }
idle() { says 0 printing; }
open_file() {
    dpdf "$1" >/dev/null 2>&1
    soon "$1 to open" is shownDocument.path "\"$1\""
    soon "$1 to be ready" is shownDocument.ready true
}
edit_mode() {
    probe run edit
    soon "edit mode" is shownDocument.editing true
    soon "the end of its motion" is shownDocument.busy false
}
click() {
    local x y w h
    there() { [ -n "$(probe place "$1")" ]; }
    soon "$1 to show" there "$1"
    read -r x y w h < <(probe place "$1")
    pointer m $(hyprctl clients | awk -v x="$x" -v y="$y" -v w="$w" -v h="$h" '/^\tat:/ { split($2, at, ","); printf "%d %d", at[1] + x + w / 2, at[2] + y + h / 2; exit }')
    pointer c
}
pages() { pdfinfo "$1" 2>/dev/null | sed -n 's/^Pages: *//p'; }
# whether page 1 has ink at X Y WIDTH HEIGHT, in points: text is drawn as shapes, which pdftotext can't read
inked() {
    pdftoppm -gray -r 72 -f 1 -l 1 -singlefile -x "$2" -y "$3" -W "$4" -H "$5" "$1" "$W/crop" || return 2
    python3 -I -c 'import sys; data = open(sys.argv[1], "rb").read().split(b"\n", 3)[3]; sys.exit(all(v == 255 for v in data))' "$W/crop.pgm"
}
blank() { inked "$@"; [ $? = 1 ]; }
# only for how a screenshot looks, nothing is decided by it
look() {
    sleep 1
    shot "$1"
}
hash() { sha256sum "$1" | cut -d' ' -f1; }

paper=$docs/paper.pdf
cp "$W/pdfs/links.pdf" "$paper"
before=$(hash "$paper")
open_file "$paper"
edit_mode
expect "nothing is where the changes will go" blank "$paper" 100 290 300 260
probe write "not saved yet"
soon "the change" is shownDocument.dirty true
probe textBox
soon "the text box" test -n "$(probe place textBoxEditor)"
for letter in t y p e d; do press "$letter"; done
soon "the typed text" says typed typed

# pages 2 and 3 are chosen as the dialog counts them, from 0
echo "print-pages=ranges page-ranges=0-1" >"$W/chosen"
echo wait >"$W/chosen.print"
press P CTRL
expect "Ctrl+P hands the chosen pages to the portal" test -f "$W/out/printed-1.pdf"
expect "and says that it takes a while" says "Preparing to print…" toast
look preparing
echo >"$W/chosen.print"
soon "the answer" idle
printed=$W/out/printed-1.pdf
expect "the dialog is called Print" logged "prepare-print Print$" 1
expect "two pages" [ "$(pages "$printed")" = 2 ]
expect "with the unsaved change" inked "$printed" 100 500 300 40
expect "and the text that was still being typed" inked "$printed" 100 290 200 30
expect "the document stays unsaved" is shownDocument.dirty true
expect "and its file untouched" [ "$(hash "$paper")" = "$before" ]

echo >"$W/chosen"
press P CTRL
soon "the second dialog" logged prepare-print 2
expect "a canceled dialog is silent and over" idle
[ ! -e "$W/out/printed-2.pdf" ] || fail "a canceled dialog prints"

echo "print-pages=all" >"$W/chosen"
click slot-organize
soon "the page grid" is gridOpen true
press P CTRL
expect "printing works in the page grid" test -f "$W/out/printed-2.pdf"
soon "the answer" idle
expect "with all pages" [ "$(pages "$W/out/printed-2.pdf")" = "$(pages "$paper")" ]
click slot-organize
soon "the pages" is gridOpen false

click slot-print
expect "the toolbar's Print button opens the print dialog" logged prepare-print 4
expect "and prints every page" test -f "$W/out/printed-3.pdf"
soon "the answer" idle

probe run save
soon "the saved file" is shownDocument.dirty false
echo wait >"$W/chosen"
press P CTRL
soon "the waiting dialog" logged prepare-print 5
probe run close
expect "closing the tab closes the dialog" logged close 1
expect "and the tab" says "" tabs

open_file "$paper"
click slot-more
menu_open() { [ -n "$(probe place more-print)" ]; }
soon "the menu" menu_open
expect "the menu has Print…" menu_open
look menu
press Escape
menu_closed() { ! menu_open; }
soon "the menu to close" menu_closed
press P CTRL
soon "the waiting dialog" logged prepare-print 6
dpdf ipc ui.quit >/dev/null 2>&1
ended() { ! kill -0 "$APP" 2>/dev/null; }
expect "closing the window closes the dialog" logged close 2
expect "and ends the app" ended
[ ! -e "$W/out/printed-4.pdf" ] || fail "a closed dialog prints"

kill "$PORTAL"
wait "$PORTAL" 2>/dev/null
owned() { dbus-send --session --print-reply --dest=org.freedesktop.DBus /org/freedesktop/DBus org.freedesktop.DBus.NameHasOwner string:org.freedesktop.portal.Desktop | grep -q 'boolean true'; }
gone() { ! owned; }
soon "the portal to be gone" gone
start_app
open_file "$paper"
press P CTRL
expect "without a portal the app says why" says "Printing needs the desktop portal, which isn't available" toast
look no-portal

cp "$W/pdfs/unprintable.pdf" "$docs/unprintable.pdf"
open_file "$docs/unprintable.pdf"
press P CTRL
expect "a document that forbids printing asks about its restrictions" says "This document is restricted" dialog
look restricted
finish
