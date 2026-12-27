# Redaction: marking text and areas, the question before applying, undo, saving under a name, what is left in the saved
# file, printing, search, a check that is canceled or outdated, the start page, a form, files that can't be redacted or
# changed, a signed file, a narrow window and reduced motion. Poppler reads what was printed and saved.
# headless-timeout: 600

cat >"$W/tree/RedactProbe.qml" <<'Q'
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
        if (!item?.visible || wanted(item))
            return item?.visible ? item : null;
        for (const child of item.children) {
            const found = find(child, wanted);
            if (found)
                return found;
        }
        return null;
    }
    function named(name) {
        return find(content, item => item.objectName === name && item.width > 0);
    }
    function texts(item, found) {
        if (!item.visible)
            return found;
        if (item.wrapMode !== undefined && typeof item.text === "string" && item.text !== "")
            found.push(item.text);
        for (const child of item.children)
            texts(child, found);
        return found;
    }

    property IpcHandler handler: IpcHandler {
        target: "redact"

        function middle(name: string): string {
            const item = root.named(name);
            if (!item?.enabled)
                return "";
            const at = item.mapToItem(null, item.width / 2, item.height / 2);
            return Math.round(at.x) + " " + Math.round(at.y);
        }
        // the key for it is lost while a window is still busy with what came before
        function edit(): void {
            const document = root.window.shownDocument;
            if (document && !document.editing)
                document.setMode("edit");
        }
        // also while it fades out, when its buttons are already disabled
        function gone(name: string): bool {
            return root.named(name) === null;
        }
        // a point of a page, in points from its top left corner, as a place in the window
        function at(page: int, x: real, y: real): string {
            const view = root.named("pageView");
            const at = view.mapToItem(null, view.mapFromPage(view.pages[page - 1][0], Qt.point(x, y)));
            return Math.round(at.x) + " " + Math.round(at.y);
        }
        // "marks tool dirty needsName canUndo pages"
        function state(): string {
            const document = root.window.shownDocument;
            return [EditState.marks, EditState.tool || "none", document?.dirty, document?.needsName, document?.canUndo, document?.pages.length].join(" ");
        }
        function title(): string {
            return root.window.shownDocument?.title ?? "";
        }
        function search(): string {
            return root.find(root.content, item => item.countText !== undefined)?.countText ?? "";
        }
        function overview(open: bool): void {
            root.window.gridOpen = open;
        }
        function start(): void {
            Documents.showStart();
        }
        // previews the start page has pictures of
        function pictures(): int {
            return Object.values(Previews.pictures).filter(picture => picture.file).length;
        }
        function toast(): string {
            return ToastService.active ? ToastService.message : "";
        }
        // what the dialog that has this button says
        function dialog(button: string): string {
            let item = root.named(button);
            while (item && item.supportingText === undefined)
                item = item.parent;
            return item ? root.texts(item, []).join("\n") : "";
        }
        function focused(): string {
            return root.content?.Window.window.activeFocusItem?.objectName ?? "";
        }
        function run(id: string): void {
            root.window.run(id);
        }
        function list(): void {
            SessionData.sidebarView = "annots";
        }
        // one mark on each of the first pages
        function areas(count: int): void {
            const view = root.named("pageView");
            for (let i = 0; i < count; i++)
                EditState.addArea(view.pages[i][0], [55, 40], [300, 90]);
        }
    }
}
Q
sed -i '$d' "$W/tree/shell.qml"
printf '\n    RedactProbe {\n        window: windowLoader.item\n    }\n}\n' >>"$W/tree/shell.qml"

stop "$APP"
docs=$W/home/Documents
mkdir -p "$docs" "$W/config/dms" "$W/state/dms"
echo '{}' >"$W/config/dms/settings.json"
echo '{"isLightMode": true}' >"$W/state/dms/session.json"
python3 "$(dirname "$LIB")/portal.py" "$W/chosen" "$W/out/dialogs.log" >"$W/out/portal.log" 2>&1 &
PORTAL=$!
trap 'thaw 2>/dev/null; shot end 2>/dev/null; kill "$PORTAL" 2>/dev/null; cleanup' EXIT
start_app

probe() { DPDF_LOG_LEVEL=warn dpdf qs ipc -p "$W/tree" call redact "$@" 2>/dev/null; }
says() { [ "$(probe "${@:2}")" = "$1" ]; }
states() { [[ "$(probe state)" == $1 ]]; }
contains() { probe "${@:2}" | grep -qF -- "$1"; }
expect() {
    wait_until "$1" 60 "${@:2}"
    fact "ok   $1"
}
# the backend held still can't end a check, however fast the machine is
freeze() { kill -STOP $APP; }
thaw() { kill -CONT $APP; }
# the pointer has no way to ask when the window has seen it
to() { pointer m $(($1 + 1)) "$2"; pointer m "$1" "$2"; sleep 0.12; }
settled() { sleep 0.5; }
click() {
    wait_until "$1 to show" 60 eval '[ -n "$(probe middle '"'$1'"')" ]'
    settled
    to $(probe middle "$1")
    pointer c
    sleep 0.3
}
drag() {
    to $(probe at "$1" "$2" "$3")
    pointer d
    sleep 0.1
    pointer m $(probe at "$1" "$4" "$5")
    sleep 0.1
    pointer m $(probe at "$1" "$4" "$5")
    sleep 0.2
    pointer u
    sleep 0.3
}
ctrl() { wtype -M ctrl -k "$1" -m ctrl; sleep 0.3; }
key() { wtype -k "$1"; sleep 0.3; }
edit_mode() { wait_until "the edit bar" 60 eval 'probe edit; [ -n "$(probe middle '"$1"')" ]'; }
sharp() { wait_until "a sharp page" 60 ask_is "$1" shows; }

file=$docs/report.pdf
redacted="$docs/report (redacted).pdf"
cp "$W/pdfs/personal.pdf" "$file"
original=$(sha256sum "$file" | cut -d' ' -f1)
open_pdf "$file"
pointer m 5 5
probe list
edit_mode tool-redact
settled

# text is selected and marked at once, elsewhere a rectangle is drawn
click tool-redact
drag 1 118 138 200 138
expect "dragging over text marks it" states "1 redact *"
drag 1 62 118 215 118
drag 1 50 255 250 330
expect "a drag where there is no text marks a rectangle" states "3 redact true false true 2"
settled
shot marks

# marks are deleted and brought back
to $(probe at 1 150 295)
pointer c
expect "a click on a mark opens its card" eval '[ -n "$(probe middle deleteAnnotation)" ]'
shot card
click deleteAnnotation
expect "the mark is deleted" states "2 *"
ctrl z
expect "undo brings it back" states "3 *"

ask scrollTo 2
sharp "$file"
drag 2 62 118 215 118
drag 2 50 255 250 330
expect "marks on the second page" states "5 *"

# the question says what the check found, and Enter alone removes nothing
click applyRedaction
expect "the question" eval '[ -n "$(probe middle redact-accept)" ]'
settled
shot question
probe dialog redact-accept >"$W/out/question.txt"
expect "it counts the areas" contains "Remove 5 marked areas?" dialog redact-accept
expect "it names the page that becomes a picture" contains "Page 2 becomes a picture." dialog redact-accept
expect "and points out the word that stays" contains "in the document properties." dialog redact-accept
key Return
settled
expect "Enter alone doesn't apply" states "5 *"
expect "the question is still there" eval '[ -n "$(probe middle redact-accept)" ]'
key Escape
expect "Escape closes it" says true gone redact-accept
expect "nothing was removed" states "5 *"

# by keyboard: to the button, then Space, with a search for the name open
ctrl f
wtype Oduya
expect "the search finds the name twice" eval '[[ "$(probe search)" == *" of 2" ]]'
click applyRedaction
expect "the question again" eval '[ -n "$(probe middle redact-accept)" ]'
settled
key Tab
key Tab
expect "Tab reaches Remove" says redact-accept focused
shot focused
key space
expect "the marks are gone and the pages are changed" states "0 redact true true true 2"
expect "the open search no longer finds the name" says "No results" search
key Escape
ask scrollTo 1
sharp "$file"
settled
shot applied
expect "the original is untouched" [ "$(sha256sum "$file" | cut -d' ' -f1)" = "$original" ]

echo "copies=1" >"$W/chosen"
ctrl p
expect "printed" test -s "$W/out/printed-1.pdf"
pdftotext "$W/out/printed-1.pdf" "$W/out/printed.txt"
for secret in Oduya "0151 496 0372"; do
    if grep -qF "$secret" "$W/out/printed.txt"; then fail "$secret was printed"; else fact "ok   $secret is not in what was printed"; fi
done
expect "the rest was printed" grep -qF "The radiators are warm." "$W/out/printed.txt"

ctrl z
expect "undo brings the marks back" states "5 redact true false *"
wtype -M ctrl -M shift -k z -m shift -m ctrl
expect "redo removes them again" states "0 redact true true *"

# closing says that the redaction isn't saved
probe run close
expect "closing asks" eval '[ -n "$(probe middle save-accept)" ]'
settled
shot closing
expect "about the redaction" contains "The redaction isn't saved yet." dialog save-accept
key Escape
expect "the closing question is closed" says true gone save-accept
expect "the tab stays" says report.pdf title

# the first save asks for a name
echo "$redacted" >"$W/chosen"
ctrl s
expect "saved" test -s "$redacted"
expect "the tab goes on with the new file" says "report (redacted).pdf" title
expect "without undo and unsaved changes" states "0 redact false false false 2"
expect "the suggested name" grep -qxF "save report (redacted).pdf $docs" "$W/out/dialogs.log"
ask scrollTo 1
sharp "$redacted"
settled
shot saved
pdftotext "$redacted" "$W/out/saved.txt"
for secret in Oduya "0151 496 0372"; do
    if grep -qF "$secret" "$W/out/saved.txt"; then fail "$secret is still in the saved file"; else fact "ok   $secret is not in the text of the saved file"; fi
done
expect "the rest of the text is" grep -qF "The radiators are warm." "$W/out/saved.txt"
expect "the original is as it was" [ "$(sha256sum "$file" | cut -d' ' -f1)" = "$original" ]

# a check can be canceled, and starts again when the document changed
cp "$W/pdfs/text.pdf" "$docs/long.pdf"
open_pdf "$docs/long.pdf"
edit_mode tool-redact
probe areas 3
expect "three marks" states "3 *"
freeze
click applyRedaction
wait_until "the check is announced" 30 contains "Checking" toast
shot checking
key Escape
expect "Escape ends the check" says "" toast
thaw
click applyRedaction
expect "checking again works, with all marks" contains "Remove 3 marked areas?" dialog redact-accept
settled
shot short
key Escape
expect "the question is closed" says true gone redact-accept
freeze
click applyRedaction
wait_until "the check is announced again" 30 contains "Checking" toast
ctrl z
thaw
expect "a change in between is checked anew" contains "Remove 2 marked areas?" dialog redact-accept
key Escape
expect "the question is closed" says true gone redact-accept

# deleting the redacted page keeps the document a redacted one, and undo takes both back
cp "$W/pdfs/personal.pdf" "$docs/gone.pdf"
open_pdf "$docs/gone.pdf"
edit_mode tool-redact
probe areas 1
expect "a mark on the first page" states "1 *"
click applyRedaction
click redact-accept
expect "applied" states "0 * true true true 2"
ask scrollTo 1
probe overview true
settled
key Delete
expect "the redacted page is deleted, and it still needs a name" states "0 * true true true 1"
shot deleted
probe overview false
settled
probe run close
expect "closing asks about the redaction" contains "The redaction isn't saved yet." dialog save-accept
key Escape
expect "the question is closed" says true gone save-accept
ctrl z
expect "undo brings the page back" states "0 * true true true 2"
ctrl z
expect "and then the mark, with nothing redacted" states "1 * true false *"
wtype -M ctrl -M shift -k z -m shift -m ctrl
expect "redo redacts again" states "0 * true true *"
wtype -M ctrl -M shift -k z -m shift -m ctrl
expect "and deletes the page again" states "0 * true true * 1"
echo "$docs/gone (redacted).pdf" >"$W/chosen"
ctrl s
expect "saved under a new name" says "gone (redacted).pdf" title
expect "as a new document" states "0 * false false false 1"
expect "the name was suggested" grep -qxF "save gone (redacted).pdf $docs" "$W/out/dialogs.log"
pdftotext "$docs/gone (redacted).pdf" "$W/out/gone.txt"
if grep -qF "Reported by" "$W/out/gone.txt"; then fail "the deleted page is still in the saved file"; else fact "ok   the deleted page is not in the saved file"; fi
expect "the other page is" grep -qF "The radiators are warm." "$W/out/gone.txt"

# the start page has no picture of what a file was before it was redacted
cp "$W/pdfs/personal.pdf" "$docs/same.pdf"
open_pdf "$docs/same.pdf"
probe start
expect "previews on the start page" eval '[ "$(probe pictures)" -ge 3 ]'
open_pdf "$docs/same.pdf"
edit_mode tool-redact
probe areas 1
expect "a mark on the heading" states "1 *"
click applyRedaction
click redact-accept
expect "applied" states "0 *"
before=$(ls "$XDG_RUNTIME_DIR"/dpdf-tiles-*/preview-*)
echo "$docs/same.pdf" >"$W/chosen"
ctrl s
expect "saved over the same name" states "0 * false false false 2"
for picture in $before; do
    if [ -e "$picture" ]; then fail "an old preview is left: $picture"; else fact "ok   old preview removed"; fi
done
probe start
expect "the previews are made anew" eval '[ "$(probe pictures)" -ge 3 ]'
settled
shot start

# in the dark theme: a filled field that is redacted and the totals that stay are both named
echo '{"isLightMode": false}' >"$W/state/dms/session.json"
cp "$W/pdfs/secret-form.pdf" "$docs/form.pdf"
open_pdf "$docs/form.pdf"
edit_mode tool-redact
sharp "$docs/form.pdf"
click tool-redact
drag 1 56 249 270 275
expect "a mark on the field" states "1 *"
click applyRedaction
expect "the lost value" contains "1 form field loses its value." dialog redact-accept
expect "the results that stay" contains "2 calculated results stay." dialog redact-accept
settled
shot dark-form
key Escape
expect "the question is closed" says true gone redact-accept

# a list of annotations that can't be read leaves no way to redact for certain
python3 -I - "$docs/broken.pdf" <<'PY'
import sys
text = b"BT /F1 12 Tf 60 720 Td (Mrs Oduya was here) Tj ET"
objects = [b"<</Type/Catalog/Pages 2 0 R>>", b"<</Type/Pages/Kids[3 0 R]/Count 1>>",
           b"<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]/Resources<</Font<</F1 4 0 R>>>>/Contents 5 0 R/Annots 7>>",
           b"<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>",
           b"<</Length %d>>\nstream\n" % len(text) + text + b"\nendstream"]
out, offsets = b"%PDF-1.7\n", []
for number, body in enumerate(objects, 1):
    offsets.append(len(out))
    out += b"%d 0 obj\n" % number + body + b"\nendobj\n"
table = len(out)
out += b"xref\n0 6\n0000000000 65535 f \n" + b"".join(b"%010d 00000 n \n" % at for at in offsets)
out += b"trailer\n<</Size 6/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n" % table
open(sys.argv[1], "wb").write(out)
PY
broken=$(sha256sum "$docs/broken.pdf" | cut -d' ' -f1)
open_pdf "$docs/broken.pdf"
edit_mode tool-redact
probe areas 1
expect "a mark" states "1 *"
click applyRedaction
expect "it says why not" contains "can't be removed for certain. Nothing was changed." dialog redact-cancel
settled
shot dark-refused
expect "there is nothing to accept" says true gone redact-accept
key Escape
expect "the message is closed" says true gone redact-cancel
expect "the file is as it was" [ "$(sha256sum "$docs/broken.pdf" | cut -d' ' -f1)" = "$broken" ]
echo '{"isLightMode": true}' >"$W/state/dms/session.json"

# a restricted file asks before anything can be marked
cp "$W/pdfs/locked-annotations.pdf" "$docs/locked.pdf"
open_pdf "$docs/locked.pdf"
probe edit
expect "the question about the restrictions" eval '[ -n "$(probe middle restricted-copy)" ]'
settled
shot restricted
key Escape
expect "the restriction question is closed" says true gone restricted-copy
expect "no edit bar" says true gone tool-redact

# a signed file asks
cp "$(dirname "$LIB")/../../core/internal/pdfwrite/testdata/signed.pdf" "$docs/signed.pdf"
open_pdf "$docs/signed.pdf"
edit_mode tool-redact
probe areas 1
expect "a mark" states "1 *"
click applyRedaction
expect "the question" eval '[ -n "$(probe middle redact-accept)" ]'
click redact-accept
expect "the question about the signature" eval '[ -n "$(probe middle signature-continue)" ]'
settled
shot signed
key Escape
expect "the signature stays without a yes" states "1 *"
expect "the signature question is closed" says true gone signature-continue

# eight pages with the same picture and date: the pages that keep them are named
python3 -I - "$docs/shared.pdf" <<'PY'
import sys
pages = 8
objects = [b"<</Type/Catalog/Pages 2 0 R>>", b"", b"<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>",
           b"<</Type/XObject/Subtype/Image/Width 2/Height 2/ColorSpace/DeviceRGB/BitsPerComponent 8/Length 12>>\nstream\n"
           + b"\xc8\x20\x20\x20\x80\x20\x20\x20\xc8\xc8\xc8\x20\nendstream",
           b"<</Title(Born 14.03.1978)>>"]
content = b"q 200 0 0 40 60 755 cm /P Do Q BT /F1 12 Tf 60 765 Td (Born 14.03.1978) Tj ET"
objects.append(b"<</Length %d>>\nstream\n" % len(content) + content + b"\nendstream")
kids = []
for _ in range(pages):
    kids.append(len(objects) + 1)
    objects.append(b"<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]/Resources<</Font<</F1 3 0 R>>/XObject<</P 4 0 R>>>>/Contents 6 0 R>>")
objects[1] = b"<</Type/Pages/Count %d/Kids[%s]>>" % (pages, b" ".join(b"%d 0 R" % k for k in kids))
out, offsets = b"%PDF-1.7\n", []
for number, body in enumerate(objects, 1):
    offsets.append(len(out))
    out += b"%d 0 obj\n" % number + body + b"\nendobj\n"
table = len(out)
out += b"xref\n0 %d\n0000000000 65535 f \n" % (len(objects) + 1) + b"".join(b"%010d 00000 n \n" % at for at in offsets)
out += b"trailer\n<</Size %d/Root 1 0 R/Info 5 0 R>>\nstartxref\n%d\n%%%%EOF\n" % (len(objects) + 1, table)
open(sys.argv[1], "wb").write(out)
PY
cp "$docs/shared.pdf" "$docs/shared-narrow.pdf"
open_pdf "$docs/shared.pdf"
edit_mode tool-redact
probe areas 1
expect "a mark on the first page" states "1 *"
click applyRedaction
expect "the other pages are named" contains "What is marked is also on 7 other pages and in the document properties." dialog redact-accept
settled
shot shared
key Escape
expect "the question is closed" says true gone redact-accept

# narrow: the button lies above the bar
cp "$W/pdfs/personal.pdf" "$docs/narrow.pdf"
open_pdf "$docs/narrow.pdf"
ctrl e
hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch 'hl.dsp.window.resize({x=420,y=900})' >/dev/null
hyprctl dispatch 'hl.dsp.window.move({x=0,y=0})' >/dev/null
sharp "$docs/narrow.pdf"
settled
click tool-markup
shot narrow-menu
click menu-redact
drag 1 50 255 250 330
expect "a mark in the narrow window" states "1 redact *"
settled
shot narrow-marks
click applyRedaction
expect "its question" eval '[ -n "$(probe middle redact-accept)" ]'
settled
shot narrow-question
key Escape
expect "the question is closed" says true gone redact-accept

echo '{"reduceMotion": true}' >"$W/config/dms/settings.json"
settled
click applyRedaction
expect "the question without motion" eval '[ -n "$(probe middle redact-accept)" ]'
shot reduced-question
click redact-accept
expect "applied without motion" states "0 *"
settled
shot reduced-applied
open_pdf "$docs/shared-narrow.pdf"
edit_mode tool-markup
probe areas 1
expect "a mark" states "1 *"
click applyRedaction
expect "the long question fits a narrow window" contains "7 other pages" dialog redact-accept
settled
shot shared-narrow
finish
