# Saving and its questions. Poppler reads what ends up in the files, and a stand-in for the file chooser portal answers
# the file dialogs.
# headless-timeout: 580
# headless-scale: 1.5

cat >"$W/tree/SavingProbe.qml" <<'Q'
import QtQuick
import Quickshell.Io
import qs.Modules.Comments
import qs.Modules.Edit
import qs.Services

QtObject {
    id: root

    property var window: null
    property string last: ""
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

    // the only call that wants an answer once the window has gone is the one to quit
    property Connections calls: Connections {
        target: Backend
        function onLastCallIdChanged() {
            if (root.window?.visible === false)
                console.info("asked to quit");
        }
    }

    property IpcHandler handler: IpcHandler {
        target: "saving"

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
            const item = root.all(root.content, found => found.objectName === name, [])[0];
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
        function edit(op: string): void {
            root.last = "";
            const change = JSON.parse(op);
            const page = Documents.current.pages[0];
            for (const annot of change.annots ?? [])
                annot.page = page[0];
            if (change.type === "pages.delete")
                change.pages = [page[0]];
            Documents.current.edit(change, answer => root.last = answer.code || "ok");
        }
        function saveThenDelete(): void {
            const document = Documents.current;
            const begun = () => {
                if (!document.saving)
                    return;
                document.savingChanged.disconnect(begun);
                Qt.callLater(() => document.edit({ "type": "pages.delete", "pages": [document.pages[0][0]] }, null));
            };
            document.savingChanged.connect(begun);
            root.window.run("save");
        }
        // as if an edit never got its answer
        function hang(on: bool): void {
            Documents.current.busy = on;
        }
        function highlight(): void {
            root.last = "";
            const page = Documents.current.pages[0];
            Documents.current.markup("highlight", {
                "from": { "page": page[0], "x": 0, "y": 0 },
                "to": { "page": page[0], "x": page[1], "y": page[2] },
                "unit": "char"
            }, "#ffd54f", answer => root.last = answer.code || "ok");
        }
        function textBox(): void {
            EditState.pick("textbox");
            EditState.typeNew(Documents.current.pages[0][0], { "x": 100, "y": 300 }, { "x": 300, "y": 340 });
        }
        // for what the keyboard here can't type
        function fill(name: string, text: string): void {
            const field = root.all(root.content, item => item.objectName === name, [])[0];
            const input = field.text === undefined ? root.all(field, item => item instanceof TextEdit, [])[0] : field;
            input.text = text;
        }
        function missing(): string {
            return EditState.typedMissing;
        }
        function typed(): string {
            return EditState.typing ? EditState.typedText : "";
        }
        function insert(paths: string): void {
            Inserts.add(Documents.current, paths.split("|").map(path => ({ "path": path, "name": path })), null, false);
        }
        function comment(): void {
            const page = Documents.current.pages[0][0];
            const card = root.all(root.content, item => item instanceof CommentCard, [])[0];
            Documents.current.request("page.info", { "page": page }, answer => card.editFor(page, answer.annots.find(annot => annot.kind === "note").id));
        }
        function focus(name: string): void {
            root.all(root.content, found => found.objectName === name, [])[0].forceActiveFocus(Qt.TabFocusReason);
        }
        function last(): string {
            return root.last;
        }
        function closeWindow(): void {
            root.window.requestClose();
        }
        // as when a file is opened from outside while the window closes
        function comeBack(): void {
            root.window.comeBack();
        }
        function closeOthers(): void {
            root.window.closeOthers(Documents.current);
        }
    }
}
Q
sed -i '$d' "$W/tree/shell.qml"
printf '\n    SavingProbe {\n        window: windowLoader.item\n    }\n}\n' >>"$W/tree/shell.qml"
stop "$APP"
docs=$W/home/Documents
mkdir -p "$docs"
python3 "$(dirname "$LIB")/portal.py" "$W/chosen" "$W/out/dialogs.log" >"$W/out/portal.log" 2>&1 &
PORTAL=$!
trap 'shot end 2>/dev/null; chmod -R u+w "$docs"; kill "$PORTAL" 2>/dev/null; cleanup' EXIT
start_app
# the app learns of the pointer with its first use and misses what that did
pointer m 5 5
sleep 0.3

probe() { DPDF_LOG_LEVEL=warn dpdf qs ipc -p "$W/tree" call saving "$@"; }
says() { [ "$(probe "${@:2}" | tr -d '\n')" = "$1" ]; }
is() { [ "$(probe get "$1" | tr -d '\n')" = "$2" ]; }
expect() {
    local what=$1
    shift
    if "$@"; then fact "ok   $what"; else fail "$what"; fi
}
expect_soon() { wait_until "$1" 8 "${@:2}"; fact "ok   $1"; }
theme() {
    mkdir -p "$W/config/dms" "$W/state/dms"
    echo '{}' >"$W/config/dms/settings.json"
    echo "{\"isLightMode\": $1}" >"$W/state/dms/session.json"
}
press() {
    hyprctl dispatch "hl.dsp.send_shortcut({mods=\"${2:-}\", key=\"$1\"})" >/dev/null
    sleep 0.12
}
write() { for letter in $(echo "$1" | grep -o .); do press "$letter"; done; }
there() { [ -n "$(probe place "$1")" ]; }
click() {
    local x y w h
    wait_until "$1 to show" 5 there "$1"
    # past the dialog's entry
    sleep 0.45
    read -r x y w h < <(probe place "$1")
    pointer m $(hyprctl clients | awk -v x="$x" -v y="$y" -v w="$w" -v h="$h" '/^\tat:/ { split($2, at, ","); printf "%d %d", at[1] + x + w / 2, at[2] + y + h / 2; exit }')
    sleep 0.1
    pointer c
}
asks() { wait_until "the question: $1" 8 says "$1" dialog; }
settings() {
    probe run settings
    wait_until "the settings" 5 is settingsOpen true
    click settings-author
    sleep 0.2
}
left() { wait_until "the settings to close" 5 is settingsOpen false; }
quiet() {
    wait_until "no dialog" 8 says "" dialog
    # a dialog keeps the keys until it has faded out
    sleep 0.3
}
open_file() {
    dpdf "$1" >/dev/null 2>&1
    wait_until "$1 to open" 20 is shownDocument.path "\"$1\""
    wait_until "$1 to be ready" 10 is shownDocument.ready true
}
edit_mode() {
    is shownDocument.editing true || probe run edit
    wait_until "edit mode" 5 is shownDocument.editing true
    wait_until "the end of its motion" 5 is shownDocument.busy false
}
note() { probe edit "{\"type\":\"annot.add\",\"annots\":[{\"kind\":\"note\",\"rect\":[100,100,20,20],\"color\":\"#ffd54f\",\"text\":\"$1\"}]}"; }
dirty() { wait_until "unsaved changes" 5 is shownDocument.dirty true; }
type_box() {
    # only a page on screen has something to type in
    ask scrollTo 1
    wait_until "page 1" 5 ask_is 1 sharp
    probe textBox
    wait_until "the text box" 5 there textBoxEditor
    sleep 0.3
}
saved() { wait_until "the document to be saved" 10 is shownDocument.dirty false; }
clean_close() {
    local id
    id=$(probe get current.docId)
    probe run close
    closed() { ! is current.docId "$id"; }
    wait_until "the tab to close" 5 closed
}
info() { pdfinfo "$1" 2>/dev/null | sed -n "s/^$2: *//p"; }
annots() { python3 -c 'import re, sys; print(len(re.findall(rb"/Subtype */" + sys.argv[2].encode() + rb"\b", open(sys.argv[1], "rb").read())))' "$1" "$2"; }
has() { [ "$(annots "$1" "$2")" -ge 1 ]; }
hash() { sha256sum "$1" | cut -d' ' -f1; }
same_file() { [ "$(hash "$1")" = "$2" ]; }
ended() { ! kill -0 "$APP" 2>/dev/null && ! kill -0 "$UI" 2>/dev/null; }
look() {
    sleep 0.5
    shot "$1-light"
    theme false
    sleep 0.7
    shot "$1-dark"
    size 480 760
    shot "$1-narrow-dark"
    theme true
    sleep 0.7
    shot "$1-narrow"
    hyprctl dispatch 'hl.dsp.window.float({action="unset"})' >/dev/null
    sleep 0.6
}
size() {
    hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
    hyprctl dispatch "hl.dsp.window.resize({x=$1,y=$2})" >/dev/null
    hyprctl dispatch 'hl.dsp.window.center({})' >/dev/null
    sleep 0.7
}
theme true

slots() { for slot in sidebar tools undo redo organize save edit search print more; do echo "$slot $(probe place "slot-$slot")"; done; }
same_slots() {
    awk 'NF > 1 && NR == FNR { seen[$1] = $0; next } NF > 1 && ($1 in seen) { n++; if (seen[$1] != $0) { print "moved:", seen[$1], "->", $0; bad = 1 } } END { exit bad || n < 3 }' "$W/out/slots-edit.txt" "$W/out/slots-$1.txt"
}

notes=$docs/notes.pdf
cp "$W/pdfs/links.pdf" "$notes"
open_file "$notes"
probe run properties
asks Properties
look properties-browse
expect "properties can only be read in browse mode" [ -z "$(probe place properties-apply)" ]
press Escape
press F CTRL
expect_soon "a shortcut works while the dialog fades out" is searchOpen true
quiet
press Escape
wait_until "the end of the search" 5 is searchOpen false
slots >"$W/out/slots-browse.txt"
edit_mode
sleep 0.5
slots >"$W/out/slots-edit.txt"
expect "the toolbar's buttons stay in place in edit mode" same_slots browse
click slot-organize
wait_until "the page grid" 5 is gridOpen true
sleep 0.5
slots >"$W/out/slots-grid.txt"
shot grid
# undo and redo go to the start of the bar there, where the reading tools were
sed -i '/^undo \|^redo /d' "$W/out/slots-grid.txt"
expect "and in the page grid" same_slots grid
click slot-organize
wait_until "the pages" 5 is gridOpen false
click slot-search
wait_until "the search field" 5 is searchOpen true
sleep 0.5
slots >"$W/out/slots-search.txt"
expect "and while searching" same_slots search
click slot-search
wait_until "the end of the search" 5 is searchOpen false
probe run properties
asks Properties
look properties-edit
press A CTRL
write "plan"
press Return
quiet
dirty
expect "Enter applies the properties" says "notes.pdf*" tabs
press S CTRL
saved
expect "Ctrl+S puts the title in the file" [ "$(info "$notes" Title)" = plan ]
expect_soon "a toast says Saved" says Saved toast
shot saved
probe run properties
asks Properties
press A CTRL
write "lost"
press Escape
quiet
expect "Escape leaves the properties as they were" is shownDocument.dirty false

note one
dirty
probe focus slot-save
press space
saved
press End
expect_soon "the keys go back to the pages when the save button turns off" eval 'ask info | grep -q "\"page\":4"'
note one
dirty
probe run saveAs
wait_until "the file dialog" 5 grep -q "^save notes.pdf $docs\$" "$W/out/dialogs.log"
sleep 0.5
expect "a canceled file dialog saves nothing" says "notes.pdf*" tabs
echo "$docs/second.pdf" >"$W/chosen"
before=$(hash "$notes")
probe run saveAs
wait_until "the second file" 10 says second.pdf tabs
expect "save as writes the new file" has "$docs/second.pdf" Text
expect "and leaves the old one" same_file "$notes" "$before"
clean_close

open_file "$notes"
edit_mode
note two
dirty
cp "$W/pdfs/mixed.pdf" "$notes"
theirs=$(hash "$notes")
press S CTRL
asks "Overwrite notes.pdf?"
look changed
press Escape
quiet
expect "canceling leaves the other program's file" same_file "$notes" "$theirs"
expect "and the changes" is shownDocument.dirty true
press S CTRL
asks "Overwrite notes.pdf?"
echo "$docs/mine.pdf" >"$W/chosen"
click save-accept
wait_until "the file next to it" 10 says mine.pdf tabs
expect "save as leaves the other program's file" same_file "$notes" "$theirs"
clean_close
cp "$W/pdfs/links.pdf" "$notes"
open_file "$notes"
edit_mode
note three
dirty
cp "$W/pdfs/mixed.pdf" "$notes"
press S CTRL
asks "Overwrite notes.pdf?"
sleep 0.5
click save-give-up
saved
expect "Overwrite writes the document" has "$notes" Text
clean_close

mkdir -p "$docs/fixed"
cp "$W/pdfs/links.pdf" "$docs/fixed/plan.pdf"
chmod 444 "$docs/fixed/plan.pdf"
chmod 555 "$docs/fixed"
open_file "$docs/fixed/plan.pdf"
edit_mode
note four
dirty
press S CTRL
asks "Couldn't save plan.pdf"
look failed
echo "$docs/plan.pdf" >"$W/chosen"
click save-accept
wait_until "the file in another folder" 10 is shownDocument.path "\"$docs/plan.pdf\""
expect "a read-only folder leads to another place" has "$docs/plan.pdf" Text
expect "which starts in Documents" grep -q "^save plan.pdf $docs\$" "$W/out/dialogs.log"
clean_close

echo "$docs/new.pdf" >"$W/chosen"
probe run new
wait_until "the new document" 10 is shownDocument.path '""'
wait_until "its page" 5 is shownDocument.ready true
expect "a new document has a name" says '"Untitled"' get title
note five
dirty
press S CTRL
wait_until "the new file" 10 says new.pdf tabs
expect "a new document asks for its place" has "$docs/new.pdf" Text
clean_close

signed=$docs/signed.pdf
cp "$(dirname "$LIB")/../../core/internal/pdfwrite/testdata/signed.pdf" "$signed"
valid() { pdfsig -nssdir "$W/nss" "$signed" 2>/dev/null | grep -q 'Signature is Valid'; }
open_file "$signed"
probe highlight
dirty
expect "a highlight on a signed file asks nothing" says "" dialog
press S CTRL
saved
expect "and saves without a question" valid
expect "with the highlight in the file" has "$signed" Highlight
edit_mode
before=$(hash "$signed")
probe edit '{"type":"pages.delete"}'
asks "Break the digital signature?"
look signature
press Return
sleep 0.3
expect "Enter alone doesn't break a signature" says "Break the digital signature?" dialog
click signature-cancel
quiet
wait_until "the answer" 5 says CANCELED last
expect "canceled, the page stays" is shownDocument.dirty false
probe edit '{"type":"pages.delete"}'
asks "Break the digital signature?"
click signature-continue
quiet
dirty
press S CTRL
saved
expect "after Continue the page is gone" [ "$(info "$signed" Pages)" = 2 ]
clean_close

echo "" >"$W/chosen"
open_file "$docs/second.pdf"
edit_mode
type_box
write typed
expect "a text being typed is no change yet" is shownDocument.dirty false
probe run close
asks "Save changes to second.pdf?"
fact "ok   but closing asks about it"
click save-cancel
quiet
press S CTRL
saved
clean_close
open_file "$docs/second.pdf"
edit_mode
type_box
write again
press F CTRL
wait_until "the search field" 5 is searchOpen true
expect "searching finishes the text" is shownDocument.dirty true
type_box
write more
press Escape
expect "Escape finishes the text and leaves the search open" is searchOpen true
press Escape
press S CTRL
wait_until "a toast" 5 says Saved toast
saved
expect "Ctrl+S saves a text that is being typed" [ "$(annots "$docs/second.pdf" FreeText)" = 3 ]

note slow
dirty
kill -STOP "$APP"
press S CTRL
expect_soon "a long save says so" says "Saving…" toast
probe run close
asks "Save changes to second.pdf?"
fact "ok   closing meanwhile asks after a while"
kill -CONT "$APP"
wait_until "the tab to close once the save is done" 10 is current null
quiet
expect "saved before it closed" [ "$(annots "$docs/second.pdf" FreeText)" = 3 ]

# U+2FE0, which means nothing
glyph=$(printf 'mine \342\277\240')
cp "$W/pdfs/links.pdf" "$docs/glyph.pdf"
open_file "$docs/glyph.pdf"
edit_mode
type_box
probe fill textBoxEditor "$glyph"
undrawn() { [ -n "$(probe missing | tr -d '\n')" ]; }
wait_until "the missing character" 5 undrawn
note other
dirty
press S CTRL
saved
says_missing() { probe toast | grep -q '^No font has'; }
expect_soon "a save without the unfinished text says so" says_missing
probe run close
asks "Save changes to glyph.pdf?"
press Return
quiet
expect "Save keeps the tab open for a text that isn't in the file" [ "$(probe typed)" = "$glyph" ]
expect "and says why" says_missing
probe run close
asks "Save changes to glyph.pdf?"
sleep 0.5
click save-give-up
wait_until "the tab to close" 5 is current null

cp "$W/pdfs/links.pdf" "$docs/insert.pdf"
open_file "$docs/insert.pdf"
edit_mode
pages=$(($(info "$docs/insert.pdf" Pages) + $(info "$W/pdfs/mixed.pdf" Pages) + $(info "$W/pdfs/links.pdf" Pages)))
kill -STOP "$APP"
probe insert "$W/pdfs/mixed.pdf|$W/pdfs/links.pdf"
probe run close
asks "Save changes to insert.pdf?"
fact "ok   closing asks while pages are being inserted"
press Return
sleep 0.3
kill -CONT "$APP"
wait_until "the tab to close after the insert" 15 is current null
expect "Save waits for all inserted pages" [ "$(info "$docs/insert.pdf" Pages)" = "$pages" ]

cp "$W/pdfs/links.pdf" "$docs/twice.pdf"
open_file "$docs/twice.pdf"
edit_mode
note first
dirty
kill -STOP "$APP"
press S CTRL
wait_until "the save to begin" 5 is shownDocument.saving true
note second
press S CTRL
kill -CONT "$APP"
wait_until "both notes" 10 is shownDocument.busy false
expect "a second Ctrl+S during a save isn't forgotten" wait_until "the second save" 5 is shownDocument.dirty false
expect "and both changes are in the file" [ "$(annots "$docs/twice.pdf" Text)" = 2 ]

note third
dirty
echo "$docs/plain" >"$W/chosen"
probe run saveAs
wait_until "the new file" 10 says plain.pdf tabs
expect "save as adds .pdf" has "$docs/plain.pdf" Text
cp "$W/pdfs/mixed.pdf" "$docs/other.pdf"
before=$(hash "$docs/other.pdf")
echo "$docs/other" >"$W/chosen"
probe run saveAs
asks "Overwrite other.pdf?"
look exists
press Escape
quiet
expect "and asks before it overwrites a file that way" same_file "$docs/other.pdf" "$before"
probe run saveAs
asks "Overwrite other.pdf?"
sleep 0.5
click save-give-up
wait_until "the file to be replaced" 10 says other.pdf tabs
clean_close

python3 - "$docs/certified.pdf" <<'P'
import sys
# each /ByteRange has to leave out the /Contents after it, or the signature counts as broken
def fitted(data):
    unfitted = b"[0 0000000 0000000 0000000]"
    while (at := data.find(unfitted)) >= 0:
        start = data.index(b"/Contents", at) + 9
        end = data.index(b">", start) + 1
        data = data[:at] + b"[0 %07d %07d %07d]" % (start, end, len(data) - end) + data[at + len(unfitted):]
    return data
data, places = b"%PDF-1.7\n", []
for number, body in enumerate((
        "<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[4 0 R]/SigFlags 3>>>>", "<</Type/Pages/Count 1/Kids[3 0 R]>>",
        "<</Type/Page/Parent 2 0 R/MediaBox[0 0 612 792]/Annots[4 0 R 6 0 R]>>",
        "<</Type/Annot/Subtype/Widget/FT/Sig/T(Sig)/Rect[0 0 0 0]/P 3 0 R/V 5 0 R>>",
        "<</Type/Sig/Filter/Adobe.PPKLite/SubFilter/adbe.pkcs7.detached/ByteRange[0 0000000 0000000 0000000]/Contents<3080>"
        "/Reference[<</Type/SigRef/TransformMethod/DocMDP/TransformParams<</Type/TransformParams/P 2/V/1.2>>>>]>>",
        "<</Type/Annot/Subtype/Text/Rect[400 600 420 620]/Contents(Old)/C[1 .8 0]/F 4/P 3 0 R>>"), 1):
    places.append(len(data))
    data += f"{number} 0 obj\n{body}\nendobj\n".encode()
table = "".join(f"{place:010d} 00000 n \n" for place in places)
data += f"xref\n0 7\n0000000000 65535 f \n{table}trailer\n<</Size 7/Root 1 0 R>>\nstartxref\n{len(data)}\n%%EOF\n".encode()
open(sys.argv[1], "wb").write(fitted(data))
P
refuse() {
    asks "Break the digital signature?"
    click signature-cancel
}
still_typed() { [ "$(probe typed)" = mine ]; }
cp "$docs/certified.pdf" "$docs/comment.pdf"
before=$(hash "$docs/certified.pdf")
open_file "$docs/certified.pdf"
edit_mode
type_box
write mine
press Escape
refuse
quiet
expect_soon "a refused text is open again" still_typed
probe run close
asks "Save changes to certified.pdf?"
fact "ok   closing its tab asks, although the document has no change"
click save-accept
refuse
quiet
expect "refused again, the tab stays with the text" still_typed
expect "and the file as it was" same_file "$docs/certified.pdf" "$before"
probe closeWindow
asks "Save changes to certified.pdf?"
fact "ok   closing the window asks as well"
sleep 0.5
click save-cancel
quiet
expect "and Cancel keeps the text" still_typed
probe run close
asks "Save changes to certified.pdf?"
click save-accept
asks "Break the digital signature?"
click signature-continue
wait_until "the tab to close" 10 is current null
expect "once agreed, the text is saved and the tab closed" has "$docs/certified.pdf" FreeText
open_file "$docs/comment.pdf"
edit_mode
ask scrollTo 1
probe comment
wait_until "the comment" 5 there commentField
sleep 0.4
probe fill commentField "new words"
probe run close
refuse
asks "Save changes to comment.pdf?"
sleep 1.5
expect "a refused comment keeps the question open" says "Save changes to comment.pdf?" dialog
click save-accept
asks "Break the digital signature?"
click signature-continue
wait_until "the tab to close" 10 is current null
expect "and is saved once agreed" grep -qaE 'new words|6E657720776F726473|006E006500770020' "$docs/comment.pdf"

huge=$docs/huge.pdf
python3 - "$huge" <<'P'
import struct, sys, zlib
file, table = b"%PDF-1.7\n", struct.pack(">BIH", 0, 0, 65535)
for number, content in enumerate(("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[3 0 R]/Count 1>>",
                                  "<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]>>"), 1):
    table += struct.pack(">BIH", 1, len(file), 0)
    file += b"%d 0 obj%s\nendobj\n" % (number, content.encode())
table += struct.pack(">BIH", 1, 9, 0) * 20000
start, size = len(file), len(table) // 7
table = zlib.compress(table + struct.pack(">BIH", 1, start, 0))
file += b"%d 0 obj<</Type/XRef/W[1 4 2]/Size %d/Root 1 0 R/Filter/FlateDecode/Length %d>>stream\n" % (size, size + 1, len(table))
open(sys.argv[1], "wb").write(file + table + b"\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n" % start)
P
before=$(hash "$huge")
open_file "$huge"
edit_mode
note huge
dirty
press S CTRL
asks "Couldn't save huge.pdf"
expect "an older Saved is gone by then" says "" toast
look toolarge
expect "a file too large to save offers no other place" [ -z "$(probe place save-accept)" ]
press Escape
quiet
expect "it stays as it was" same_file "$huge" "$before"
probe run close
asks "Save changes to huge.pdf?"
fact "ok   and closing it still asks"
sleep 0.5
click save-give-up
quiet

old=$docs/old.pdf
# version 1.3 can't be appended to, so saving has to ask
sed '1s/^%PDF-1\.[0-9]/%PDF-1.3/' "$(dirname "$LIB")/../../core/internal/pdfwrite/testdata/signed.pdf" >"$old"
open_file "$old"
edit_mode
note signed
dirty
press S CTRL
asks "Break the digital signature?"
probe closeWindow
sleep 2.5
expect "the signature question stays alone while closing" says "Break the digital signature?" dialog
click signature-cancel
asks "Save changes to old.pdf?"
fact "ok   and the question about closing follows"
sleep 0.5
click save-cancel
quiet
probe run undo
saved
clean_close

behind=$docs/behind.pdf
cp "$W/pdfs/links.pdf" "$behind"
from_outside() {
    sleep 0.4
    dpdf "$behind" >/dev/null 2>&1
    wait_until "the other file" 10 is shownDocument.path "\"$behind\""
    sleep 0.6
}
cp "$W/pdfs/links.pdf" "$docs/enter.pdf"
open_file "$docs/enter.pdf"
edit_mode
note enter
dirty
probe run close
asks "Save changes to enter.pdf?"
from_outside
expect "a question stays when another file opens" says "Save changes to enter.pdf?" dialog
press Return
wait_until "the tab to close" 10 says behind.pdf tabs
expect "Enter saves, although the other file took the focus" has "$docs/enter.pdf" Text

open_file "$docs/enter.pdf"
edit_mode
note other
dirty
cp "$W/pdfs/mixed.pdf" "$docs/enter.pdf"
before=$(hash "$docs/enter.pdf")
echo "" >"$W/chosen"
press S CTRL
asks "Overwrite enter.pdf?"
sleep 0.4
press Return
quiet
expect "Enter doesn't overwrite a file" same_file "$docs/enter.pdf" "$before"
press S CTRL
asks "Overwrite enter.pdf?"
from_outside
press Return
quiet
expect "nor after another file opened" same_file "$docs/enter.pdf" "$before"
probe run tab2
wait_until "the changed document" 5 is shownDocument.dirty true
press S CTRL
asks "Overwrite enter.pdf?"
sleep 0.5
press Tab
press Tab
press Return
quiet
expect "Tab leads past Cancel to Overwrite, and Enter presses it" has "$docs/enter.pdf" Text
clean_close
edit_mode
probe run properties
asks Properties
sleep 0.4
dpdf "$docs/enter.pdf" >/dev/null 2>&1
wait_until "the other file" 10 is shownDocument.path "\"$docs/enter.pdf\""
sleep 0.6
press A CTRL
write typed
press Return
quiet
expect_soon "typing goes on in a dialog's field when another file opens" says "behind.pdf*|enter.pdf" tabs
clean_close
probe run undo
saved
settings
press A CTRL
write typed
dpdf "$docs/enter.pdf" >/dev/null 2>&1
left
author_is() { grep -q "\"author\": \"$1\"" "$W/config/dpdf/config.json"; }
expect_soon "what was typed in the settings is stored when a file opens" author_is typed
wait_until "the other file" 10 is shownDocument.path "\"$docs/enter.pdf\""
clean_close

python3 - "$docs/certified.pdf" "$docs/again.pdf" <<'P'
import sys
data = open(sys.argv[1], "rb").read()
open(sys.argv[2], "wb").write(data[:data.index(b"%%EOF") + 6])
P
open_file "$docs/again.pdf"
edit_mode
type_box
write mine
press Escape
refuse
quiet
expect_soon "a refused text" still_typed
probe run tab1
wait_until "the first tab" 5 is shownDocument.path "\"$behind\""
refuse
quiet
probe closeWindow
asks "Save changes to again.pdf?"
wait_until "the text to be open again" 5 still_typed
sleep 0.6
press Return
asks "Break the digital signature?"
fact "ok   Enter saves, although the refused text took the focus"
sleep 0.4
press Return
sleep 0.4
expect "and doesn't break the signature" says "Break the digital signature?" dialog
click signature-cancel
quiet
expect "the text is still there" still_typed
probe run close
asks "Save changes to again.pdf?"
sleep 0.5
click save-give-up
quiet
clean_close

cp "$(dirname "$LIB")/../../core/internal/pdfwrite/testdata/signed.pdf" "$docs/under.pdf"
open_file "$docs/under.pdf"
edit_mode
note under
dirty
chmod 444 "$docs/under.pdf"
chmod 555 "$docs"
probe saveThenDelete
asks "Break the digital signature?"
sleep 1.5
click signature-cancel
asks "Couldn't save under.pdf"
fact "ok   the signature question can be answered before a failed save asks"
press Escape
quiet
chmod 755 "$docs"
probe run close
asks "Save changes to under.pdf?"
sleep 0.5
click save-give-up
quiet

echo "" >"$W/chosen"
locked=$docs/locked.pdf
cp "$W/pdfs/locked.pdf" "$locked"
before=$(hash "$locked")
open_file "$locked"
ask scrollTo 2
probe run edit
asks "This document is restricted"
look restricted
at=$(ask info | tr ',' '\n' | grep -e '"page"' -e '"zoom"')
click restricted-copy
wait_until "the copy" 15 is shownDocument.path "\"$docs/locked (copy).pdf\""
expect "the copy can be edited at once" is shownDocument.editing true
expect "at the same place" [ "$(ask info | tr ',' '\n' | grep -e '"page"' -e '"zoom"')" = "$at" ]
expect "the original isn't touched" same_file "$locked" "$before"
expect "the copy has no restrictions" [ "$(info "$docs/locked (copy).pdf" Encrypted)" = no ]
clean_close
probe run tab1
probe run edit
asks "This document is restricted"
click restricted-remove
wait_until "the restrictions to go" 15 is shownDocument.canEdit true
expect "the same file is open for editing" is shownDocument.path "\"$locked\""
expect "at the same place, too" [ "$(ask info | tr ',' '\n' | grep -e '"page"' -e '"zoom"')" = "$at" ]
expect "its restrictions are gone" [ "$(info "$locked" Encrypted)" = no ]
clean_close
chmod 755 "$docs/fixed"
cp "$W/pdfs/locked.pdf" "$docs/fixed/"
chmod 444 "$docs/fixed/locked.pdf"
chmod 555 "$docs/fixed"
open_file "$docs/fixed/locked.pdf"
probe run edit
asks "This document is restricted"
click restricted-remove
wait_until "the message" 10 says "No permission to change this file" toast
expect "a file that can't be written keeps the question" says "This document is restricted" dialog
look restricted-refused
echo "$docs/copied.pdf" >"$W/chosen"
click restricted-copy
wait_until "the copy elsewhere" 15 is shownDocument.path "\"$docs/copied.pdf\""
expect "its file dialog suggests a name in Documents" grep -qF "save locked (copy).pdf $docs" "$W/out/dialogs.log"
clean_close
probe run tab1
clean_close

settings
look settings
click settings-author
sleep 0.2
press A CTRL
write "robin"
press Return
press Escape
left
cp "$W/pdfs/links.pdf" "$docs/author.pdf"
open_file "$docs/author.pdf"
edit_mode
note six
dirty
press S CTRL
saved
expect "a new comment carries the author name" grep -qaE '/T ?\(robin\)|/T ?<[Ff][Ee][Ff][Ff]0072' "$docs/author.pdf"
settings
press A CTRL
press BackSpace
press Escape
left
wait_until "the empty name in the settings" 5 grep -q '"author": ""' "$W/config/dpdf/config.json"
fact "ok   the author name can be empty"

open_file "$notes"
edit_mode
note seven
dirty
first=$(hash "$docs/author.pdf")
second=$(hash "$notes")
probe run tab1
edit_mode
note eight
dirty
expect "two documents have changes" says "author.pdf*|notes.pdf*" tabs
probe closeWindow
asks "Save changes to author.pdf?"
look close
click save-give-up
# the second half of a double click must not answer the next question
sleep 0.25
pointer c
asks "Save changes to notes.pdf?"
expect "the document the question is about shows" is shownDocument.title '"notes.pdf"'
click save-cancel
quiet
expect "cancel at the second keeps both open with their changes" says "author.pdf*|notes.pdf*" tabs
expect "and both files as they were" [ "$(hash "$docs/author.pdf") $(hash "$notes")" = "$first $second" ]
probe run tab1
wait_until "the first tab" 5 is shownDocument.title '"author.pdf"'
probe closeOthers
asks "Save changes to notes.pdf?"
press Return
wait_until "the other tab to close" 10 says "author.pdf*" tabs
expect "saved before it closed" [ "$(hash "$notes")" != "$second" ]

chmod 444 "$docs/author.pdf"
chmod 555 "$docs"
probe closeWindow
asks "Save changes to author.pdf?"
press Return
asks "Couldn't save author.pdf"
echo "$docs/fixed/author.pdf" >"$W/chosen"
sleep 0.5
dialogs=$(wc -l <"$W/out/dialogs.log")
click save-accept
asked_again() { [ "$(wc -l <"$W/out/dialogs.log")" -gt "$dialogs" ]; }
expect_soon "another place can be chosen while closing" asked_again
sleep 0.5
asks "Couldn't save author.pdf"
press Escape
asks "Save changes to author.pdf?"
press Escape
quiet
expect "after a failed save the changes are still there" says "author.pdf*" tabs
chmod 755 "$docs"
chmod 644 "$docs/author.pdf"

probe run undo
[ -d "$docs/fixed" ]
echo wait >"$W/chosen"
cp "$W/pdfs/links.pdf" "$docs/clean.pdf"
open_file "$docs/clean.pdf"
probe run saveAs
sleep 0.4
probe run close
sleep 0.4
expect "a tab doesn't close under a file dialog" is shownDocument.title '"clean.pdf"'
echo "$docs/fixed/clean.pdf" >"$W/chosen"
asks "Couldn't save clean.pdf"
press Escape
quiet
expect "a failed save shows although the tab is closing" is shownDocument.title '"clean.pdf"'
clean_close
edit_mode
note nine
dirty

# closed by the compositor, which takes the window away before anyone can ask
hyprctl dispatch 'hl.dsp.window.close({})' >/dev/null
asks "Save changes to author.pdf?"
sleep 0.5
shot closed-by-compositor
expect "the window comes back to ask" [ "$(hyprctl clients | grep -c 'mapped: 1')" -ge 1 ]
click save-cancel
quiet
expect "with the changes" says "author.pdf*" tabs
dpdf ipc ui.quit >/dev/null 2>&1 &
asks "Save changes to author.pdf?"
click save-accept
wait_until "the app to end" 10 ended
expect "saved on the way out" [ "$(hash "$docs/author.pdf")" != "$first" ]

start_app
open_file "$notes"
edit_mode
probe run properties
asks Properties
probe fill property-title "typed title"
probe closeWindow
asks "Save changes to notes.pdf?"
press Return
wait_until "the app to end" 10 ended
expect "what was typed in the properties is saved on closing" [ "$(info "$notes" Title)" = "typed title" ]
start_app
settings
probe fill settings-author "somebody"
probe closeWindow
wait_until "the app to end" 10 ended
expect "and what was typed in the settings" author_is somebody

start_app
open_file "$notes"
edit_mode
note settings
dirty
settings
probe fill settings-author "someone"
probe closeWindow
asks "Save changes to notes.pdf?"
shot settings-question
expect_soon "the settings are stored before the question" author_is someone
press Escape
quiet
expect "which leaves the settings open when it is canceled" is settingsOpen true
click settings-author
sleep 0.2
probe fill settings-author "anyone"
probe closeWindow
asks "Save changes to notes.pdf?"
sleep 0.5
click save-give-up
wait_until "the app to end" 10 ended
expect "the question works above the settings" author_is anyone

start_app
windows() { [ "$(hyprctl clients | grep -c 'mapped: 1')" = "$1" ]; }
echo wait >"$W/chosen"
open_file "$notes"
probe run saveAs
sleep 0.4
hyprctl dispatch 'hl.dsp.window.close({})' >/dev/null
wait_until "the window to go" 5 windows 0
dpdf >/dev/null 2>&1
expect_soon "starting the app again brings the window back" windows 1
sleep 3
expect "and nothing closes any more" says "" dialog
hyprctl dispatch 'hl.dsp.window.close({})' >/dev/null
sleep 0.5
echo "$docs/fixed/notes.pdf" >"$W/chosen"
asks "Couldn't save notes.pdf"
expect_soon "a save that failed brings the window back" windows 1
press Escape
quiet

echo "" >"$W/chosen"
edit_mode
click slot-organize
wait_until "the page grid" 5 is gridOpen true
probe insert "$W/pdfs/password.pdf"
asks "Password required"
probe closeWindow
wait_until "the question about closing" 8 there save-accept
sleep 0.4
click save-accept
asks "Password required"
sleep 0.3
pages=$(($(info "$notes" Pages) + 3))
write reader
press Return
wait_until "the app to end" 15 ended
expect "saving on closing waits for the password of inserted pages" [ "$(info "$notes" Pages)" = "$pages" ]

start_app
open_file "$notes"
edit_mode
note restart
dirty
restart() {
    dpdf restart -c "$W/tree" >"$W/out/restart.log" 2>&1
    echo "$?" >"$W/restarted"
}
rm -f "$W/restarted"
restart &
asks "Save changes to notes.pdf?"
press Escape
wait_until "the answer to the restart" 5 test -s "$W/restarted"
expect "a restart that was canceled fails" [ "$(cat "$W/restarted")" != 0 ]
expect "and leaves the app as it was" says "notes.pdf*" tabs
rm -f "$W/restarted"
restart &
asks "Save changes to notes.pdf?"
sleep 0.5
click save-give-up
wait_until "the restart" 15 test -s "$W/restarted"
wait_until "the end of the old app" 2 ended
old_app=$APP
new_app() {
    APP=$(basename "$XDG_RUNTIME_DIR"/dpdf-*.sock .sock)
    APP=${APP#dpdf-}
    [ "$APP" != "$old_app" ] && kill -0 "$APP"
}
wait_until "the new app" 15 new_app
expect_soon "a restart after the question starts the app again" says "" tabs
UI=$(pgrep -P "$APP" | head -1)

open_file "$notes"
edit_mode
note open
dirty
before=$(hash "$notes")
probe closeWindow
asks "Save changes to notes.pdf?"
from_outside
quiet
expect "opening a file ends the quitting" says "notes.pdf*|behind.pdf" tabs
expect "without saving" same_file "$notes" "$before"
probe run tab1
wait_until "the changed document" 5 is shownDocument.dirty true
probe run undo
saved
probe run tab2
rm -f "$W/restarted"
probe hang true
restart &
wait_until "the window to be asked" 5 is dialogOpen true
probe run close
wait_until "an answer to the restart" 5 test -s "$W/restarted"
expect "a tab closed by hand ends a waiting restart" [ "$(cat "$W/restarted")" != 0 ]
probe hang false
wait_until "the tab to close" 5 says notes.pdf tabs

settings
probe fill settings-author "nobody"
kill -STOP "$APP"
probe closeWindow
expect_soon "settings without an answer don't hold up quitting for good" says "Couldn't save the settings" toast
expect "and the window stays" is quitting false
kill -CONT "$APP"
probe closeWindow
wait_until "the app to end" 10 ended
fact "ok   closing it again works"

start_app
open_file "$notes"
edit_mode
note held
dirty
settings
probe fill settings-author "held"
kill -STOP "$APP"
probe closeWindow
asks "Save changes to notes.pdf?"
click save-give-up
quiet
probe comeBack
probe closeWindow
asks "Save changes to notes.pdf?"
kill -CONT "$APP"
expect_soon "a write that was held back arrives" author_is held
sleep 1
expect "and doesn't finish a closing that was canceled" says "Save changes to notes.pdf?" dialog
press Escape
quiet
probe run undo
saved
click settings-author
sleep 0.2
probe fill settings-author "twice"
kill -STOP "$APP"
probe closeWindow
probe closeWindow
quits=$(grep -c "asked to quit" "$W/out/app.log")
kill -CONT "$APP"
wait_until "the app to end" 10 ended
expect "closing twice during a write stores it" author_is twice
expect "and quits once" [ $(($(grep -c "asked to quit" "$W/out/app.log") - quits)) = 1 ]
finish
