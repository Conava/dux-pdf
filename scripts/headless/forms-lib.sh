# shellcheck shell=bash
# Helpers for the scenarios with forms: the "forms" IPC target, the app with a light theme, and the waits.

cat >"$W/tree/FormsProbe.qml" <<'Q'
import QtQuick
import Quickshell.Io
import qs.DCommon.Common
import qs.Modules.Forms
import qs.Services

QtObject {
    id: root

    property var window: null
    property int labelTook: -1
    property int pressedFor: -1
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
    function box(item) {
        if (!item)
            return "";
        const at = item.mapToItem(null, 0, 0);
        return [at.x, at.y, item.width, item.height].map(value => value.toFixed(2)).join(" ");
    }
    function view() {
        return named("pageView");
    }
    function fieldsOf(page) {
        const v = view();
        return v.overlays[v.pages[page - 1]?.[0]]?.fields ?? [];
    }

    property IpcHandler handler: IpcHandler {
        target: "forms"

        function get(path: string): string {
            let value = root.window;
            for (const name of path.split("."))
                value = value?.[name];
            return JSON.stringify(value) ?? "";
        }
        function run(id: string): void {
            root.window.run(id);
        }
        // the open field as "name page"
        function current(): string {
            const what = FormState.current;
            return what ? what.field.name + " " + (root.view().indexById[what.page] + 1) : "";
        }
        function text(): string {
            return FormState.text;
        }
        // into the open field, as an input method commits it
        function type(text: string): void {
            const item = root.window.contentItem.Window.window.activeFocusItem;
            item.remove(item.selectionStart, item.selectionEnd);
            item.insert(item.cursorPosition, text);
        }
        function values(page: int, name: string): string {
            const field = root.fieldsOf(page).find(field => field.name === name);
            return field ? JSON.stringify(FormState.valuesOf(field)) : "";
        }
        function fields(page: int): int {
            return root.fieldsOf(page).length;
        }
        // the open editor and the field it belongs to: its name, and how far the two are apart at most
        function fit(): string {
            const editor = root.named("fieldEditor");
            const spot = editor?.parent?.parent;
            if (!spot)
                return "";
            const a = root.box(spot).split(" "), b = root.box(editor).split(" ");
            return spot.objectName + " " + Math.max(...a.map((value, i) => Math.abs(value - b[i]))).toFixed(2);
        }
        function place(name: string): string {
            return root.box(root.named(name));
        }
        // nothing is on its way and no value lies over a page
        function calm(): string {
            const document = root.window.shownDocument;
            return document && !document.busy && document.queue.length === 0 && Object.keys(FormState.pending).length === 0 ? "1" : "0";
        }
        function covers(): int {
            return root.all(root.content, item => item.objectName === "fieldCover", []).length;
        }
        function refused(): int {
            return Object.keys(FormState.refused).length;
        }
        function menu(): string {
            const menu = FormState.menu;
            if (!menu)
                return "";
            const at = menu.parent.mapToItem(null, menu.x, menu.y);
            const window = root.content;
            const inside = at.x >= 0 && at.y >= 0 && at.x + menu.width <= window.width && at.y + menu.height <= window.height;
            return [inside ? "inside" : "outside", menu.choices.length, menu.contentItem.contentItem.children.length].join(" ");
        }
        // 1 while the tint of the fields is one that shows on white paper
        function faint(): string {
            const t = FormState.tint;
            return 0.299 * t.r + 0.587 * t.g + 0.114 * t.b < 0.85 ? "1" : "0";
        }
        function toast(): string {
            return ToastService.active ? ToastService.message : "";
        }
        function dialog(): string {
            return root.all(root.content, item => item.overlayOpen === true && item.enabled, []).map(item => item.title).join("|");
        }
        function bar(): string {
            const found = root.all(root.content, item => item.shown === true && item.message !== undefined, []);
            return found.map(item => item.message).join("|");
        }
        function dismissBar(): void {
            root.all(root.content, item => item.shown === true && item.message !== undefined, [])[0]?.dismissed();
        }
        function hand(on: string): void {
            Documents.pointerTool = on === "1" ? "hand" : "select";
        }
        function whole(): string {
            const item = root.window.contentItem.Window.window.activeFocusItem;
            return item?.text && item.selectedText.length === item.text.length ? "1" : "0";
        }
        // the window point of a point on the first page
        function onPage(x: real, y: real): string {
            const view = root.view();
            const at = view.mapToItem(null, view.mapFromPage(view.pages[0][0], Qt.point(x, y)));
            return [at.x, at.y, 0, 0].join(" ");
        }
        // the name of what has the keyboard, else of what it is in
        function focus(): string {
            let item = root.window.contentItem.Window.window.activeFocusItem;
            while (item && !item.objectName)
                item = item.parent;
            return item?.objectName ?? "";
        }
        function focused(): string {
            return root.window.contentItem.Window.window.activeFocusItem?.text ?? "";
        }
        // whether the text cursor lies in what can be seen of the open field
        function cursor(): string {
            const item = root.window.contentItem.Window.window.activeFocusItem;
            const editor = root.named("fieldEditor");
            if (!editor || item?.cursorRectangle === undefined)
                return "";
            const at = item.mapToItem(editor, item.cursorRectangle);
            const middle = at.y + at.height / 2;
            return middle >= 0 && middle <= editor.height ? "inside" : "outside " + middle.toFixed(1) + " of " + editor.height.toFixed(1);
        }
        function reply(): string {
            return root.named("replyField")?.text ?? "";
        }
        // of the pointer over the pages
        function shape(): int {
            return root.named("pagePointer")?.cursorShape ?? -1;
        }
        // of the pointer over a field that a click acts on
        function fieldShape(): string {
            const found = root.all(root.content, item => item.objectName === "fieldPointer" && item.containsMouse, [])[0];
            return found ? String(found.cursorShape) : "";
        }
        // 1 while the keyboard is in something that is typed into
        function keyboard(): string {
            return root.content?.Window.activeFocusItem?.cursorPosition !== undefined ? "1" : "0";
        }
        function label(): string {
            return root.all(root.content, item => item.objectName === "fieldLabel" && item.wanted, [])[0]?.label ?? "";
        }
        // the characters of fields of one character each, a dot for an empty one
        function letters(page: int, names: string): string {
            return names.split(" ").map(name => {
                const field = root.fieldsOf(page).find(field => field.name === name);
                return field ? FormState.valuesOf(field)[0] ?? "." : "?";
            }).join("");
        }
        // 1 once the pages have stopped scrolling
        function rests(): string {
            return root.view().resting ? "1" : "0";
        }
        // from now on: how long the label took to show, and how long a button looked pressed, in ms
        function watch(name: string): void {
            const label = root.all(root.content, item => item.objectName === "fieldLabel", [])[0];
            const button = root.named("field-" + name);
            root.labelTook = root.pressedFor = -1;
            let over = 0, down = 0;
            label.textChanged.connect(() => over = Date.now());
            label.presentingChanged.connect(() => {
                if (label.presenting)
                    root.labelTook = Date.now() - over;
            });
            button.Accessible.pressedChanged.connect(() => {
                if (button.Accessible.pressed)
                    down = Date.now();
                else
                    root.pressedFor = Date.now() - down;
            });
        }
        // 1 once the label has shown, and not before the delay that every tooltip has. Timers may be a twentieth early.
        function labelWaited(): string {
            return root.labelTook < 0 ? "" : root.labelTook >= 0.9 * Style.tooltipDelay ? "1" : "0 after " + root.labelTook;
        }
        function pressedFor(): int {
            return root.pressedFor;
        }
        function tool(): string {
            return Documents.pointerTool;
        }
        function accessible(name: string): string {
            const item = root.named(name);
            return item ? [item.Accessible.name, item.Accessible.role].join("|") : "";
        }
    }
}
Q
sed -i '$d' "$W/tree/shell.qml"
printf '\n    FormsProbe {\n        window: windowLoader.item\n    }\n}\n' >>"$W/tree/shell.qml"
stop "$APP"
docs=$W/home/Documents
mkdir -p "$docs" "$W/config/dms" "$W/state/dms"
echo '{}' >"$W/config/dms/settings.json"
theme() { echo "{\"isLightMode\": $1}" >"$W/state/dms/session.json"; }
theme true
python3 "$(dirname "$LIB")/portal.py" "$W/chosen" "$W/out/dialogs.log" >"$W/out/portal.log" 2>&1 &
PORTAL=$!
trap 'shot end 2>/dev/null; kill "$PORTAL" 2>/dev/null; cleanup' EXIT
for f in questions questions-signed questions-restricted invoice choices adobe-form form buttons; do
    cp "$W/pdfs/$f.pdf" "$docs/$f.pdf"
done
start_app

probe() { DPDF_LOG_LEVEL=warn dpdf qs ipc -p "$W/tree" call forms "$@"; }
says() { [ "$(probe "${@:2}" | tr -d '\n')" = "$1" ]; }
is() { [ "$(probe get "$1" | tr -d '\n')" = "$2" ]; }
soon() { wait_until "$1 (now: $(probe "${@: -1}" 2>/dev/null | head -c 200))" 60 "${@:2}"; }
expect() {
    wait_until "$1" 60 "${@:2}"
    fact "ok   $1"
}
press() { hyprctl dispatch "hl.dsp.send_shortcut({mods=\"${2:-}\", key=\"$1\"})" >/dev/null; }
types() {
    local i c
    for ((i = 0; i < ${#1}; i++)); do
        c=${1:i:1}
        case $c in
        " ") press space ;;
        ,) press comma ;;
        !) press 1 SHIFT ;;
        [A-Z]) press "${c,}" SHIFT ;;
        *) press "$c" ;;
        esac
    done
}
open_file() {
    dpdf "$1" >/dev/null 2>&1
    soon "$1 to open" is shownDocument.path "\"$1\""
    soon "$1 to be ready" is shownDocument.ready true
}
form_ready() {
    open_file "$1"
    soon "the form of $1" is shownDocument.form '"fields"'
    some() { [ "$(probe fields 1)" -gt 0 ] 2>/dev/null; }
    soon "the fields of $1" some
    soon "the pages of $1" ask_is 1 sharp
}
calm() { soon "the change to arrive" says 1 calm; }
drawn() {
    calm
    soon "the new picture" says 0 covers
    soon "the pages" ask_is 1 sharp
}
# moves the pointer onto the middle of the item with this object name and clicks
click() {
    local x y w h
    there() { [ -n "$(probe place "$1")" ]; }
    soon "$1 to show" there "$1"
    read -r x y w h < <(probe place "$1")
    pointer m $(hyprctl clients | awk -v x="$x" -v y="$y" -v w="$w" -v h="$h" '/^\tat:/ { split($2, at, ","); printf "%d %d", at[1] + x + w / 2, at[2] + y + h / 2; exit }')
    pointer c
}
opened() { [[ $(probe current) == "$1 "* ]]; }
# clicks on a field and waits until it has the keyboard
into() {
    click "field-$1"
    soon "$1 to open" opened "$1"
}
select_all() {
    press a CTRL
    soon "all of the field to be selected" says 1 whole
}
# the editor lies exactly on its field
fits() {
    local name apart
    read -r name apart < <(probe fit)
    [ "$name" = "field-$1" ] && awk -v apart="$apart" 'BEGIN { exit !(apart <= 0.6) }'
}
# only for how a screenshot looks, nothing is decided by it
look() {
    sleep 1
    shot "$1"
}
