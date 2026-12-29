# The window around the pages, and that closing ends everything.
# headless-timeout: 560
# headless-scale: 1.5

cat >"$W/tree/FrameProbe.qml" <<'Q'
import QtQuick
import Quickshell.Io
import qs.Services

QtObject {
    id: root

    property var window: null
    readonly property Item content: window?.contentItem ?? null

    function find(item, name) {
        if (!item || item.objectName === name)
            return item;
        for (const child of item.children) {
            const found = find(child, name);
            if (found)
                return found;
        }
        return null;
    }

    function search(item, wanted) {
        if (wanted(item))
            return item;
        for (const child of item.children) {
            const found = search(child, wanted);
            if (found)
                return found;
        }
        return null;
    }
    function rect(item) {
        const at = item.mapToItem(null, 0, 0);
        return [at.x, at.y, item.width, item.height].join(" ");
    }

    property string seen: ""
    function dropArea(item) {
        if (item.containsDrag !== undefined && item.keys !== undefined)
            return item;
        for (const child of item.children) {
            const found = dropArea(child);
            if (found)
                return found;
        }
        return null;
    }

    property IpcHandler handler: IpcHandler {
        target: "frame"

        function ready(): string {
            return root.content ? "1" : "0";
        }
        function get(path: string): string {
            let value = root.window;
            for (const name of path.split("."))
                value = value?.[name];
            return JSON.stringify(value) ?? "";
        }
        function titles(): string {
            return Documents.tabs.map(tab => tab.title).join(" ");
        }
        function watchDrops(): void {
            const area = root.dropArea(root.content);
            area.entered.connect(drag => root.seen += "entered " + drag.formats.join(",") + "; ");
            area.dropped.connect(drop => root.seen += "dropped " + drop.urls.join(",") + "; ");
        }
        function drops(): string {
            return root.seen;
        }
        // a button or menu entry by what it says, menus included
        function button(text: string): string {
            const item = root.search(root.content.Window.window.contentItem, item => item.text === text && item.visible && item.width > 0);
            return item ? root.rect(item) : "";
        }
        function tip(start: string): string {
            const item = root.search(root.content, item => String(item.tooltipText).startsWith(start) && item.visible && item.width > 0);
            return item ? root.rect(item) : "";
        }
        function tab(title: string): string {
            const item = root.search(root.content, item => item.closable !== undefined && item.title === title);
            return item ? root.rect(item) : "";
        }
        function tabClose(title: string): string {
            const tab = root.search(root.content, item => item.closable !== undefined && item.title === title);
            const button = tab ? root.search(tab, item => item.iconName === "close" && item.visible) : null;
            return button ? root.rect(button) : "";
        }
        function shown(part: string): string {
            return root.search(root.content.Window.window.contentItem, item => String(item.text).includes(part) && item.visible && item.width > 0)?.text ?? "";
        }
        function failAs(code: string): void {
            Documents.current.errorCode = code;
        }
        // by objectName, dialogs and menus included
        function named(name: string): string {
            const item = root.search(root.content.Window.window.contentItem, item => item.objectName === name && item.visible && item.width > 0);
            return item ? root.rect(item) : "";
        }
        function field(name: string): string {
            const item = root.search(root.content, item => item.visible && item.Accessible?.name === name);
            return item ? root.rect(item) : "";
        }
        function at(page: int, x: real, y: real): string {
            const view = root.find(root.content, "pageView");
            const at = view.mapToItem(null, view.mapFromPage(view.pages[page - 1][0], Qt.point(x, y)));
            return Math.round(at.x) + " " + Math.round(at.y);
        }
        function focusRow(path: string): void {
            root.search(root.content, item => item.modelData?.path === path).forceActiveFocus();
        }
        function cell(slot: int): string {
            const cell = root.search(root.content, item => item.pageId !== undefined && item.presence !== undefined && item.slot === slot && !item.gone);
            return cell ? root.rect(cell) : "";
        }
        function grid(path: string): string {
            let value = root.search(root.content, item => item.minimumCellWidth !== undefined && item.visible);
            for (const name of path.split("."))
                value = value?.[name];
            return JSON.stringify(value) ?? "";
        }
        function fitMode(): string {
            return root.find(root.content, "pageView").fitMode;
        }
        function tool(): string {
            return Documents.pointerTool;
        }
        function run(id: string): void {
            root.window.run(id);
        }
        function focusOn(name: string): void {
            root.find(root.content, name).forceActiveFocus(Qt.TabFocusReason);
        }
        function focused(): string {
            return root.window.contentItem.Window.window.activeFocusItem?.objectName ?? "";
        }
        function place(name: string): string {
            const item = root.find(root.content, name);
            if (!item?.visible || item.opacity < 1 || item.available === false)
                return "";
            return root.rect(item);
        }
        function recent(): string {
            return Documents.recent.map(item => `${item.title}:${item.exists}`).join(" ");
        }
        function recentRow(path: string): string {
            const row = root.search(root.content, item => item.modelData?.path === path);
            return row ? root.rect(row) : "";
        }
        // what is at the top of the view, in pages from the start: 6.5 is halfway down page 7
        function topOfView(): string {
            const view = root.find(root.content, "pageView");
            const at = view.placeNear(Qt.point(0, view.pageGap / view.pixelRatio));
            const page = view.indexById[at.page];
            return page + at.y / view.pages[page][2];
        }
        function tabCutOff(): string {
            const strip = root.search(root.content, item => item.tabInfo !== undefined && item.revealCurrent !== undefined);
            const view = strip.children.find(child => child.contentX !== undefined);
            const left = strip.positions[strip.currentIndex] - view.contentX;
            return Math.max(0, -left) + " " + Math.max(0, left + strip.widths[strip.currentIndex] - view.width);
        }
    }
}
Q
sed -i '$d' "$W/tree/shell.qml"
printf '\n    FrameProbe {\n        window: windowLoader.item\n    }\n}\n' >>"$W/tree/shell.qml"
frame() { DPDF_LOG_LEVEL=warn dpdf qs ipc -p "$W/tree" call frame "$@"; }
stop "$APP"
start_app
tab() { [ "$(frame get "current.$1")" = "$2" ]; }
is() { [ "$(frame get "$1")" = "$2" ]; }
at() { [ "$(frame get shownDocument.path)" = "\"$1\"" ] && [ "$(ask sharp)" = 1 ]; }
open_file() { dpdf "$1" >/dev/null 2>&1; }
expect() {
    local what=$1
    shift
    if "$@"; then fact "ok   $what"; else fail "$what"; fi
}
theme() {
    mkdir -p "$W/config/dms" "$W/state/dms"
    echo '{}' >"$W/config/dms/settings.json"
    echo "{\"isLightMode\": $1}" >"$W/state/dms/session.json"
}
size() {
    float_window
    hyprctl dispatch "hl.dsp.window.resize({x=$1,y=$2})" >/dev/null
    hyprctl dispatch 'hl.dsp.window.center({})' >/dev/null
    wait_until "the window to be $1 wide" 5 is width "$1"
    # past the motion of anything that moved out of the way
    sleep 0.5
}
press() {
    hyprctl dispatch "hl.dsp.send_shortcut({mods=\"${2:-}\", key=\"$1\"})" >/dev/null
    sleep 0.15
}
zoom() { ask info | tr -d ' ' | grep -o '"zoom":[0-9.]*' | cut -d: -f2; }
zoomed() { awk "BEGIN { exit !($(zoom) $1 $2) }"; }
steady() {
    local last=
    for _ in $(seq 40); do
        [ "$last" = "$(zoom)" ] && return
        last=$(zoom)
        sleep 0.2
    done
}
is_tool() { [ "$(frame tool)" = "$1" ]; }
click() { click_rect "$(frame place "$1")" "$1" "${2:-c}"; }
click_rect() {
    local x y w h
    read -r x y w h <<<"$1"
    [ -n "${h:-}" ] || { fail "nothing to click: $2"; return; }
    pointer m $(hyprctl clients | awk -v x="$x" -v y="$y" -v w="$w" -v h="$h" '/^\tat:/ { split($2, at, ","); printf "%d %d", at[1] + x + w / 2, at[2] + y + h / 2; exit }')
    sleep 0.1
    pointer "${3:-c}"
}
# a logical point of the screen, which the tiled window fills
at_point() {
    pointer m "$1" "$2"
    sleep 0.1
    if [ -n "${3:-}" ]; then pointer "$3"; fi
}
# in steps, so both ends see the motion
drag() {
    at_point "$1" "$2"
    pointer d
    sleep 0.15
    for step in 1 2 3 4 5 6 7 8; do
        at_point $(($1 + ($3 - $1) * step / 8)) $(($2 + ($4 - $2) * step / 8))
    done
    sleep 0.3
    pointer u
    sleep 0.4
}
order() { [ "$(frame titles)" = "$1" ]; }
clients() { hyprctl clients | grep -c '^Window '; }
closes() {
    local p left='' pids="$APP $UI $(pgrep -P "$APP" | tr '\n' ' ') $(pgrep -P "$UI" | tr '\n' ' ')"
    "$@"
    for _ in $(seq 1 40); do
        left=''
        for p in $pids; do kill -0 "$p" 2>/dev/null && left="$left $p:$(cat "/proc/$p/comm" 2>/dev/null)"; done
        [ -z "$left" ] && break
        sleep 0.1
    done
    [ -z "$left" ] || { fact "     left:$left"; return 1; }
    left=$(ls -d "$XDG_RUNTIME_DIR"/dpdf-* 2>/dev/null)
    [ -z "$left" ] || { fact "     left: $left"; return 1; }
}
slots() { for slot in sidebar tools undo redo organize save edit search print more; do echo "$slot $(frame place "slot-$slot")"; done; }
# same_slots A B [LEAST]: the slots in both files, at least LEAST of them, lie in the same places
same_slots() {
    [ "$(wc -l <"$1")" -gt 0 ] && awk -v least="${3:-5}" 'NF > 1 && NR == FNR { seen[$1] = $0; next } NF > 1 && ($1 in seen) { n++; if (seen[$1] != $0) { print "moved:", seen[$1], "->", $0; bad = 1 } } END { exit bad || n < least }' "$1" "$2"
}
text=$W/pdfs/text.pdf
links=$W/pdfs/links.pdf

theme true
wait_until "the start page" 5 is current null
sleep 0.5
shot start-empty

open_file "$text"
wait_until "the first page" 20 at "$text"
expect "a file from the command line opens in the running app" tab title '"text.pdf"'
expect "a second dpdf FILE returns at once and succeeds" timeout 5 dpdf "$links"
wait_until "the second file" 20 at "$links"
expect "it opens in the running window" [ "$(clients) $(pgrep -P "$APP" | head -1)" = "1 $UI" ]
sleep 0.4
shot two-tabs
open_file "$text"
wait_until "the first tab again" 5 at "$text"
expect "an open file isn't opened twice" is current.docId "$(frame get shownDocument.docId)"
frame run nextTab
wait_until "the next tab" 5 at "$links"
frame run tab1
wait_until "the first tab" 5 at "$text"

ask scrollTo 40
wait_until "page 40" 5 ask_is 1 sharp
ask zoom 150
wait_until "150 %" 5 ask_is 1 sharp
before=$(ask info)
frame run tab2
wait_until "the second tab" 5 at "$links"
frame run tab1
wait_until "the first tab" 5 at "$text"
expect "a tab keeps its place and zoom" [ "$before" = "$(ask info)" ]
frame run fitWidth
sleep 0.5

# tab_order FIRST NEXT...: Tab goes from the first button through the others
tab_order() {
    local name
    frame focusOn "$1"
    shift
    for name in "$@"; do
        press Tab
        [ "$(frame focused)" = "$name" ] || { fact "     Tab went to $(frame focused), not $name"; return 1; }
    done
}
# the search field is open and lies over none of the bar's buttons before it
apart() {
    local field slot
    field=$(frame place searchField)
    [ -n "$field" ] || return 1
    for slot in organize save edit; do
        awk -v f="$field" -v b="$(frame place "slot-$slot")" -v n="$slot" 'BEGIN { split(f, s); if (split(b, o) == 4 && s[1] + s[3] > o[1] && o[1] + o[3] > s[1]) { print "covers", n; exit 1 } }' || return 1
    done
}
slots >"$W/out/slots-browse.txt"
click slot-edit
expect "the Edit button turns editing on" wait_until "edit mode" 5 is shownDocument.mode '"edit"'
sleep 0.5
slots >"$W/out/slots-edit.txt"
shot edit
expect "the toolbar's buttons stay in place in edit mode" same_slots "$W/out/slots-browse.txt" "$W/out/slots-edit.txt"
expect "organize comes before edit" tab_order slot-organize slot-edit slot-search slot-print slot-more
frame run dismiss
click slot-search
wait_until "the search field" 3 is searchOpen true
sleep 0.4
shot search-edit
expect "while editing, the search leaves organize, save and edit alone" apart
click slot-search
wait_until "the search to close" 3 is searchOpen false
click slot-edit
expect "and off" wait_until "browse mode" 5 is shownDocument.mode '"browse"'

expect "the toolbar ends in edit, search, print and more, in that order for Tab too" tab_order slot-edit slot-search slot-print slot-more
frame run dismiss
click slot-search
wait_until "the search field" 3 is searchOpen true
sleep 0.4
slots >"$W/out/slots-search.txt"
shot search
expect "they stay in place while searching" same_slots "$W/out/slots-browse.txt" "$W/out/slots-search.txt"
expect "the search leaves the buttons alone" apart
click slot-search
wait_until "the search to close" 3 is searchOpen false

click slot-more
sleep 0.5
shot more
pointer c
sleep 0.4

click slot-sidebar
wait_until "the sidebar to close" 3 is sidebarOpen false
sleep 0.6
shot sidebar-closed
click slot-sidebar
wait_until "the sidebar to open" 3 is sidebarOpen true

theme false
sleep 0.6
shot dark
theme true

frame run fitWidth
ask scrollTo 1
moved() { [ "$(ask scrollY)" "$1" "$2" ]; }
press Next
wait_until "Page Down to scroll" 3 moved -gt 500
sleep 0.4
press End
wait_until "End to go to the last page" 3 moved -gt 500000
press Home
wait_until "Home to go back" 3 moved -lt 100
scrollx() { ask info | tr -d ' \n' | grep -o '"scroll":\[[0-9.]*' | cut -d'[' -f2; }
# moves KEY MODS WHAT READ TEST: TEST compares what READ prints after the key, $now, with before, $was
moves() {
    local read=$4 was
    was=$($read)
    press "$1" "$2"
    expect "$3" wait_until "$3" 3 eval "now=\$($read); was=$was; awk \"BEGIN { exit !($5) }\""
    sleep 0.5
}
moves space "" "Space pages down" "ask scrollY" '$now > $was + 100'
moves space SHIFT "Shift+Space pages up" "ask scrollY" '$now < $was - 100'
moves Down "" "Down scrolls down" "ask scrollY" '$now > $was'
moves Up "" "Up scrolls up" "ask scrollY" '$now < $was'
moves Next "" "Page Down again" "ask scrollY" '$now > $was'
moves Prior "" "Page Up goes back" "ask scrollY" '$now < $was'
ask zoom 300
sleep 1
moves Right SHIFT "Shift+Right goes right on a wide page" scrollx '$now > $was'
moves Left SHIFT "Shift+Left goes left" scrollx '$now < $was'
was=$(zoom)
at_point $(($(frame get width) / 2)) $(($(frame get height) / 2))
wtype -M ctrl -s 1500 -m ctrl &
held=$!
sleep 0.15
pointer w -2
wait "$held"
expect "Ctrl and the wheel zoom" wait_until "the zoom" 3 zoomed "!=" "$was"
frame run fitWidth
ask scrollTo 1
sleep 0.5
click_rect "$(frame field "Page number")" "the page field"
sleep 0.3
press 3
press Return
page_index() { ask info | tr -d ' ' | grep -o '"page":[0-9]*' | cut -d: -f2; }
on_page() { [ "$(page_index)" = "$1" ]; }
expect "a tap on the page field takes a page number" wait_until "page 3" 3 on_page 2
ask scrollTo 1
sleep 0.5
click_rect "$(frame field "Page number")" "the page field"
sleep 0.3
press 3
press Escape
# a field that kept the keys would take the H
press H
expect "Escape leaves the page field" wait_until "the hand" 3 is_tool hand
expect "and the page stays" on_page 0
press V
wait_until "the select tool" 3 is_tool select
press L CTRL
press 7
press V
press Return
wait_until "page 7" 3 moved -gt 5000
press H
expect "H takes the hand, and V in a field only types" is_tool hand
press V
expect "V takes the selection tool" is_tool select
theme false

open_file "$W/pdfs/password.pdf"
wait_until "the password page" 20 tab stage '"password"'
sleep 0.4
shot password
press x
press Return
wait_until "the wrong password to be refused" 10 tab passwordWrong true
press BackSpace
for letter in r e a d e r; do press "$letter"; done
click_rect "$(frame button Unlock)" "Unlock"
wait_until "the password to open the file" 10 at "$W/pdfs/password.pdf"
fact "ok   the password opens the file"
open_file "$W/pdfs/not-a-pdf.pdf"
wait_until "the message" 20 tab stage '"failed"'
expect "a file that isn't a PDF says so" tab errorCode '"NOTPDF"'
sleep 0.4
shot failed
open_file "$W/pdfs/missing.pdf"
wait_until "the message about a missing file" 20 tab errorCode '"NOTFOUND"'
theme true
sleep 0.4
shot missing
# what the page says for each code, and whether it offers another try
for row in "NOTFOUND|File not found|1" "EACCES|No permission to open this file|1" "NOTPDF|Not a PDF file|0" \
    "DAMAGED|This file is damaged|0" "TOOLARGE|This file is larger than 2 GB|0" \
    "TOOMANY|This file has more than 20,000 pages|0" "EIO|Couldn't open this file|1"; do
    IFS='|' read -r code title retry <<<"$row"
    frame failAs "$code"
    sleep 0.1
    offered=0
    [ -z "$(frame button "Try again")" ] || offered=1
    expect "a document that fails with $code says \"$title\", another try: $retry" \
        [ "$(frame button "$title" | wc -w) $offered" = "4 $retry" ]
done
frame failAs NOTFOUND
cp "$links" "$W/pdfs/missing.pdf"
click_rect "$(frame button "Try again")" "Try again"
wait_until "Try again to open the file that is there now" 10 at "$W/pdfs/missing.pdf"
fact "ok   Try again opens the file"

frame run tab1
wait_until "the first tab" 5 at "$text"

# the keys no other scenario presses, and entries of the More and zoom menus
setpriv --pdeathsig TERM python3 -I "$(dirname "$LIB")/portal.py" "$W/pick" "$W/out/dialogs.txt" 2>"$W/out/portal.log" &
PORTAL=$!
press 0 CTRL
expect "Ctrl+0 shows the actual size" wait_until "actual size" 5 zoomed "==" 1
full=1
press equal CTRL
expect "Ctrl+= zooms in" wait_until "Ctrl+=" 3 zoomed ">" "$full"
press 0 CTRL
expect "Ctrl+0 goes back" wait_until "Ctrl+0" 3 zoomed "==" "$full"
press minus CTRL
expect "Ctrl+- zooms out" wait_until "Ctrl+-" 3 zoomed "<" "$full"
press F9
expect "F9 closes the sidebar" wait_until "F9" 3 is sidebarOpen false
press F9
wait_until "F9 to open it again" 3 is sidebarOpen true
press F3
expect "F3 opens the search" wait_until "F3" 3 is searchOpen true
press Escape
wait_until "the search to close" 3 is searchOpen false
press 2 ALT
expect "Alt+2 shows the second tab" wait_until "Alt+2" 5 at "$links"
press 1 ALT
wait_until "Alt+1" 5 at "$text"
press Return ALT
expect "Alt+Enter opens the properties" wait_until "Alt+Enter" 5 is dialogOpen true
wait_until "the paper's row" 5 eval '[ -n "$(frame shown "210 ×")" ]'
size_row=$(frame shown "210 ×")
expect "the properties name the paper: $size_row" eval '[[ $size_row == *"297 mm"* && $size_row == *A4* ]]'
press Escape
wait_until "the properties to close" 5 is dialogOpen false
sleep 0.4
: >"$W/pick"
press S "CTRL SHIFT"
expect "Ctrl+Shift+S asks where to save" wait_until "the save dialog" 5 grep -q "^save text.pdf" "$W/out/dialogs.txt"
sleep 0.4
cp "$links" "$W/pdfs/picked.pdf"
echo "$W/pdfs/picked.pdf" >"$W/pick"
press O CTRL
expect "Ctrl+O opens the file chosen" wait_until "the chosen file" 10 at "$W/pdfs/picked.pdf"
press W CTRL
wait_until "Ctrl+W to close it" 5 eval '[[ " $(frame titles) " != *" picked.pdf "* ]]'
frame run tab1
wait_until "the first tab" 5 at "$text"
click slot-more
sleep 0.5
press Down
press Return
expect "the More menu's first entry makes a new document" wait_until "a new document" 10 tab path '""'
press W CTRL
wait_until "it to close" 5 eval '! tab path "\"\""'

# menu BUTTON ENTRY: clicks the entry of the menu the toolbar button opens
menu() {
    # a dialog that is still fading out would take the click
    sleep 0.6
    click "$1"
    sleep 0.5
    click_rect "$(frame button "$2")" "$2"
    sleep 0.3
}
# entry ENTRY WHAT CHECK: an entry of the More menu and what it has to lead to
entry() {
    menu slot-more "$1"
    expect "More, $1: $2" wait_until "$2" 10 eval "$3"
}
says() { [ -n "$(frame button "$1")" ]; }
press_button() {
    sleep 0.4
    click_rect "$(frame button "$1")" "$1"
}
edited=$W/pdfs/menu.pdf
cp "$text" "$edited"
echo "$edited" >"$W/pick"
entry "Open…" "the chosen file opens" 'at "$edited"'
entry "Properties" "the properties" '[ -n "$(frame named properties-close)" ]'
press_button Close
expect "its Close button closes it" wait_until "no dialog" 5 is dialogOpen false
entry "Settings" "the settings" '[ -n "$(frame named settings-back)" ]'
click settings-back
expect "the settings' back button closes them" wait_until "the document" 5 is settingsOpen false
: >"$W/pick"
asked=$(grep -c "^save" "$W/out/dialogs.txt")
entry "Save as…" "a file dialog" '[ "$(grep -c "^save" "$W/out/dialogs.txt")" -gt "$asked" ]'
sleep 0.5
click slot-edit
wait_until "edit mode" 5 is shownDocument.mode '"edit"'
entry "Properties" "the dialog in edit mode" 'says Apply'
press_button Cancel
expect "Cancel closes the properties" wait_until "no dialog" 5 is dialogOpen false
menu slot-more "Properties"
expect "the dialog can apply again" wait_until "Apply" 5 says Apply
press_button Apply
expect "Apply closes them" wait_until "no dialog" 5 is dialogOpen false
sleep 0.4

# annotations of page 1: how many of a kind, or one field of the last of a kind
annots() {
    dpdf ipc page.info "docId=$(frame get shownDocument.docId | tr -d '"')" "page=$(frame get shownDocument.pages.0.0 | tr -d '"')" |
        python3 -I -c 'import json, sys
a = [x for x in json.load(sys.stdin)["annots"] if x["kind"] == sys.argv[1]]
print(len(a) if len(sys.argv) < 3 else a[-1].get(sys.argv[2]) if a else "")' "$@"
}
has() { [ "$(annots "$1")" = "$2" ]; }
tap() { click_rect "$(frame at 1 "$1" "$2") 0 0" "the page"; }
select_text() {
    local wx wy a b c d
    read -r wx wy < <(hyprctl clients | awk '/^\tat:/ { split($2, at, ","); print at[1], at[2]; exit }')
    read -r a b < <(frame at 1 100 "$1")
    read -r c d < <(frame at 1 300 "$1")
    drag $((wx + a)) $((wy + b)) $((wx + c)) $((wy + d))
}
sharp() { wait_until "a sharp page" 5 ask_is 1 sharp; sleep 0.3; }
sharp
for kind in underline strikeout; do
    select_text 124
    click "mark-$kind"
    expect "the selection bar's $kind marks the text" wait_until "$kind" 5 has "$kind" 1
done
entry "Save" "the change is saved" 'is shownDocument.dirty false'
click tool-textbox
tap 120 250
wait_until "a text box" 5 eval '[ -n "$(frame named textBoxEditor)" ]'
wtype a
press Tab
press Tab SHIFT
wtype b
press A CTRL
press Tab
press Z CTRL
press Escape
expect "Tab in a text box writes four spaces, Shift+Tab nothing" wait_until "the four spaces" 5 eval '[ "$(annots textbox text)" = "a    b" ]'
click slot-save
expect "the Save button saves" wait_until "saved" 8 is shownDocument.dirty false
press Z CTRL
expect "Ctrl+Z takes the box back" wait_until "no box" 5 has textbox 0
press Z "CTRL SHIFT"
expect "Ctrl+Shift+Z brings it again" wait_until "the box" 5 has textbox 1
click tool-select
sleep 0.4
tap 130 250
sleep 0.5
for corners in "Square|0" "Rounded|4"; do
    click boxBorder
    sleep 0.4
    press_button "${corners%|*}"
    expect "${corners%|*} corners" wait_until "the corners" 5 eval '[ "$(annots textbox radius)" = "${corners#*|}" ]'
    press Escape
    sleep 0.3
done
press Escape
for tool in "Hand (|hand" "Select (|select"; do
    click_rect "$(frame tip "${tool%|*}")" "${tool#*|}"
    expect "the toolbar's ${tool#*|} button" wait_until "the tool" 3 is_tool "${tool#*|}"
    sleep 0.3
done
press S CTRL
wait_until "saved" 8 is shownDocument.dirty false

# the page grid
pages_are() { [ "$(frame grid order.length)" = "$1" ]; }
chosen() { [ "$(frame grid selected.length)" = "$1" ]; }
cell() { click_rect "$(frame cell "$1")" "cell $1" "${2:-c}"; }
current() { [ "$(frame grid "slots.$(frame grid current | tr -d '"')")" = "$1" ]; }
click slot-organize
wait_until "the grid" 8 eval '[ -n "$(frame cell 1)" ]'
sleep 1
all=$(frame grid order.length)
press_button "Select all"
expect "the grid's Select all" wait_until "all chosen" 5 chosen "$all"
click_rect "$(frame tip "Clear the selection")" "the dock's clear button"
expect "the dock clears the selection" wait_until "none chosen" 5 chosen 0
cell 1
press End
expect "End goes to the last page" wait_until "the last" 3 current $((all - 1))
press Home
wait_until "the first" 3 current 0
press Next
expect "Page Down moves on a screen" wait_until "further" 3 eval '! current 0'
press Prior
expect "Page Up moves back" wait_until "the first" 3 current 0
press Right SHIFT
expect "Shift+Right extends the selection" wait_until "two chosen" 3 chosen 2
press BackSpace
expect "Backspace deletes them" wait_until "two fewer" 8 pages_are $((all - 2))
press Z CTRL
wait_until "them back" 8 pages_are "$all"
press Escape
sleep 1
narrow_page() { frame get shownDocument.pages.1.1; }
width=$(narrow_page)
page_entry() {
    sleep 1
    cell 1 r
    sleep 0.5
    press_button "$1"
    expect "the page menu's $1" wait_until "$1" 8 eval "$2"
}
page_entry "Rotate right" '[ "$(narrow_page)" != "$width" ]'
page_entry "Rotate left" '[ "$(narrow_page)" = "$width" ]'
page_entry "Insert blank page after" 'pages_are $((all + 1))'
page_entry "Delete" 'pages_are "$all"'
insert_from() {
    sleep 0.8
    echo "$1" >"$W/pick"
    click_rect "$(frame named pages-insert)" Insert
    sleep 0.5
    press_button "Pages from PDF…"
    wait_until "the dialog" 8 eval '[ -n "$(frame named insert-accept)" ]'
    sleep 0.5
}
insert_from "$text"
press_button Cancel
no_insert_dialog() { [ -z "$(frame named insert-accept)" ]; }
expect "the insert dialog's Cancel adds nothing" eval 'wait_until "the dialog to close" 5 no_insert_dialog; sleep 1; pages_are "$all"'
insert_from "$text"
press_button Range
sleep 0.3
wtype "2-3"
sleep 0.3
click_rect "$(frame named insert-accept)" Insert
expect "Range and Insert add those pages" wait_until "two more" 10 pages_are $((all + 2))
sleep 1.5
press Home
sleep 0.8
x=$(frame cell 2)
# the second click at once: two calls of click_rect can be too far apart on a busy machine
click_rect "$x" "cell 2"
pointer c
expect "a double click in the grid opens the pages" wait_until "the pages" 5 is gridOpen false
expect "at the page clicked" wait_until "page 3" 5 on_page 2
press S CTRL
wait_until "saved" 8 is shownDocument.dirty false
press W CTRL
wait_until "it to close" 8 eval '[[ " $(frame titles) " != *" menu.pdf "* ]]'
frame run tab2
wait_until "the second tab" 5 at "$links"
click_rect "$(frame tab text.pdf)" "the first tab"
expect "a click on a tab shows it" wait_until "the first tab" 5 at "$text"
frame run tab1
wait_until "the first tab" 5 at "$text"
frame run fitWidth

click zoom
sleep 0.5
click_rect "$(frame button "150%")" "150%"
expect "a percentage of the zoom menu sets it" wait_until "150 %" 5 zoomed "==" 1.5
steady
click zoom
sleep 0.5
shot menu-zoom
click_rect "$(frame button "Fit page")" "Fit page"
expect "the zoom menu fits the page" wait_until "fit page" 3 eval '[ "$(frame fitMode)" = page ]'
click zoom
sleep 0.5
click_rect "$(frame button "Fit width")" "Fit width"
expect "and the width" wait_until "fit width" 3 eval '[ "$(frame fitMode)" = width ]'
steady
full=$(zoom)
click_rect "$(frame tip "Zoom in")" "Zoom in"
expect "the toolbar's plus zooms in" wait_until "plus" 3 zoomed ">" "$full"
steady
full=$(zoom)
click_rect "$(frame tip "Zoom out")" "Zoom out"
expect "and its minus zooms out" wait_until "minus" 3 zoomed "<" "$full"
frame run fitWidth
sleep 0.4
# a tab is 240 wide with 8 between, the first one's middle at 140
at_point 388 24 r
sleep 0.5
shot menu-tab
press Escape
sleep 0.3

titles=$(frame titles)
read -r one two rest <<<"$titles"
drag 100 24 400 24
shot tab-dragged
expect "a tab is dragged to another place" order "$two $one $rest"
expect "the dragged tab stays the current one" tab title '"text.pdf"'
drag 340 24 60 24
expect "and dragged back" order "$titles"

# A source of plain text/uri-list. A Qt one also offers the portal's file transfer, and there is no portal here.
cp "$links" "$W/pdfs/dropped.pdf"
GDK_BACKEND=wayland GTK_A11Y=none setpriv --pdeathsig TERM python3 -I "$(dirname "$LIB")/source.py" "$W/pdfs/dropped.pdf" >"$W/out/source.log" 2>&1 &
SOURCE=$!
two_windows() { [ "$(clients)" = 2 ]; }
wait_until "the drag source" 10 two_windows
hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch 'hl.dsp.window.resize({x=200,y=120})' >/dev/null
hyprctl dispatch 'hl.dsp.window.center({})' >/dev/null
sleep 0.6
frame watchDrops
mx=$(($(frame get width) / 2))
my=$(($(frame get height) / 2))
at_point $mx $my
pointer d
at_point $((mx + 15)) $((my + 2))
at_point $((mx + 35)) $((my + 5))
at_point $((mx - 100)) $((my + 10))
at_point $((mx + 200)) $((my + 50))
at_point $((mx + 400)) $((my + 150))
sleep 0.3
pointer u
sleep 0.6
shot dropped
fact "     drop area saw: $(frame drops)"
expect "a file dropped on the window opens" tab title '"dropped.pdf"'
stop "$SOURCE"
one_window() { [ "$(clients)" = 1 ]; }
wait_until "the drag source to close" 5 one_window
click slot-edit
wait_until "edit mode" 5 is shownDocument.mode '"edit"'
sleep 1
click slot-organize
wait_until "the grid" 8 eval '[ -n "$(frame cell 0)" ]'
sleep 1
had=$(frame grid order.length)
GDK_BACKEND=wayland GTK_A11Y=none setpriv --pdeathsig TERM python3 -I "$(dirname "$LIB")/source.py" "$W/pdfs/dropped.pdf" >"$W/out/source.log" 2>&1 &
SOURCE=$!
two_windows() { [ "$(clients)" = 2 ]; }
wait_until "the drag source" 10 two_windows
hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch 'hl.dsp.window.resize({x=200,y=120})' >/dev/null
hyprctl dispatch 'hl.dsp.window.center({})' >/dev/null
sleep 0.6
at_point $mx $my
pointer d
at_point $((mx + 15)) $((my + 2))
at_point $((mx + 35)) $((my + 5))
at_point $((mx - 100)) $((my + 10))
at_point $((mx + 200)) $((my + 50))
at_point $((mx + 400)) $((my + 150))
sleep 0.3
pointer u
expect "a file dropped on the page grid adds its pages" wait_until "more pages" 10 eval '[ "$(frame grid order.length)" -gt "$had" ]'
stop "$SOURCE"
wait_until "the drag source to close" 5 one_window
press Z CTRL
wait_until "them gone" 8 eval '[ "$(frame grid order.length)" = "$had" ]'
press S CTRL
wait_until "saved" 8 is shownDocument.dirty false
if [ "$(frame get current.title)" = '"dropped.pdf"' ]; then frame run close; fi
frame run tab1
wait_until "the first tab" 5 at "$text"

press F11
wait_until "F11 to go fullscreen" 3 is fullscreen true
sleep 0.5
shot fullscreen
press F11
wait_until "F11 to leave fullscreen" 3 is fullscreen false
press F11
wait_until "F11" 3 is fullscreen true
press Escape
expect "Escape leaves fullscreen" wait_until "Escape" 3 is fullscreen false

# Hyprland can't minimize. A hidden workspace is the nearest thing.
expect "no minimize button on a tiling compositor" [ -z "$(frame place minimizeWindow)" ]
spot=$(ask info)
hyprctl dispatch 'hl.dsp.window.move({workspace="special:away", follow=false})' >/dev/null
sleep 1
hyprctl clients | grep -E 'workspace:|mapped|hidden' >"$W/out/away.txt"
expect "a file opened while the window is away arrives" timeout 5 dpdf "$links"
wait_until "the second tab" 10 tab title '"links.pdf"'
hyprctl dispatch 'hl.dsp.window.move({workspace="1", window="class:io.github.conava.DuxPdf"})' >/dev/null
hyprctl dispatch 'hl.dsp.focus({window="class:io.github.conava.DuxPdf"})' >/dev/null
wait_until "the window back" 10 at "$links"
shot back
frame run tab1
wait_until "the first tab" 5 at "$text"
expect "back from away, the tab is where it was" [ "$spot" = "$(ask info)" ]

copies=()
for i in 1 2 3; do cp "$links" "$W/pdfs/copy$i.pdf"; copies+=("$W/pdfs/copy$i.pdf"); done
dpdf "${copies[@]}" >/dev/null 2>&1
wait_until "the first copy" 10 tab title '"copy1.pdf"'
frame run tab5
sleep 0.4
size 480 800
expect "the last tab shows whole after the window got narrow" [ "$(frame tabCutOff)" = "0 0" ]
shot tabs-last
for tab in tab1 tab4 tab2 tab5; do
    frame run "$tab"
    sleep 0.6
    expect "$tab shows whole" [ "$(frame tabCutOff)" = "0 0" ]
done
frame run tab3
sleep 0.6
shot tabs-middle
frame run tab1
wait_until "the first tab" 5 at "$text"
wait_until "sharp pages" 5 ask_is 1 sharp
shot narrow
theme false
sleep 0.6
shot narrow-dark
theme true
sleep 0.6
slots >"$W/out/slots-narrow.txt"
click slot-search
sleep 0.5
slots >"$W/out/slots-narrow-search.txt"
shot narrow-search
expect "narrow, they stay in place while searching" same_slots "$W/out/slots-narrow.txt" "$W/out/slots-narrow-search.txt" 3
expect "narrow, the print button is left out" [ -z "$(frame place slot-print)" ]
expect "narrow, the search leaves edit alone" apart
click slot-search
sleep 0.3
click slot-sidebar
wait_until "the sidebar over the pages" 3 is sidebarOpen true
sleep 0.6
shot narrow-sidebar
frame run dismiss
wait_until "Escape to close it" 3 is sidebarOpen false
click slot-more
sleep 0.5
shot narrow-more
pointer c
sleep 0.3
frame run fitWidth
steady
was=$(zoom)
entry "Zoom in" "a larger page" 'zoomed ">" "$was"'
steady
was=$(zoom)
entry "Zoom out" "a smaller one" 'zoomed "<" "$was"'
steady
entry "Fit width" "the width" '[ "$(frame fitMode)" = width ]'
# the page controls end before the first button of the group on the right
controls_clear() {
    local name
    for name in zoom zoomIn; do
        awk -v a="$(frame place "$name")" -v b="$(frame place slot-organize)" -v n="$name" 'BEGIN { if (split(a, s) == 4 && split(b, o) == 4 && s[1] + s[3] > o[1]) { print n, "reaches", s[1] + s[3], "past", o[1]; exit 1 } }' || return 1
    done
}
edit_narrowest() {
    click slot-edit
    wait_until "edit mode" 5 is shownDocument.mode '"edit"'
    for width in 1000 860 800 720; do
        size "$width" 700
        shot "bar-$width"
        expect "$width wide, the page controls keep clear of the buttons" controls_clear
    done
    click slot-more
    sleep 0.5
    expect "without room for the zoom button, the More menu zooms" [ -n "$(frame button "Zoom in")" ]
    press Escape
    sleep 0.3
    size 420 700
    sleep 0.6
    shot narrowest-edit
    click slot-search
    wait_until "the search field" 3 is searchOpen true
    sleep 0.5
    shot narrowest-search
    expect "in the smallest window, the search leaves organize and edit alone" apart
    expect "and organize stays" [ -n "$(frame place slot-organize)" ]
    click slot-search
    wait_until "the search to close" 3 is searchOpen false
    click slot-edit
    wait_until "browse mode" 5 is shownDocument.mode '"browse"'
    size 480 800
}
edit_narrowest
# a button the window leaves out gives the keyboard back, or Space would still press it
left_out() {
    size 1000 700
    frame focusOn "$1"
    [ "$(frame focused)" = "$1" ] || { fact "     $1 didn't take the focus"; return 1; }
    size 420 700
    [ "$(frame focused)" != "$1" ] || { fact "     $1 kept the focus"; return 1; }
}
for button in slot-print zoomOut zoom zoomIn; do
    expect "a narrow window takes the keyboard from $button" left_out "$button"
done
size 1000 700
cp "$links" "$W/pdfs/leftout.pdf"
open_file "$W/pdfs/leftout.pdf"
wait_until "the file" 10 at "$W/pdfs/leftout.pdf"
click slot-edit
wait_until "edit mode" 5 is shownDocument.mode '"edit"'
sleep 1
frame run rotateRight
sleep 0.5
frame run rotateRight
sleep 0.5
frame run undo
wait_until "something to save and to redo" 5 is shownDocument.dirty true
sleep 0.5
for button in slot-save slot-redo; do
    expect "a narrow window takes the keyboard from $button" left_out "$button"
done
size 1000 700
press S CTRL
wait_until "saved" 8 is shownDocument.dirty false
press W CTRL
wait_until "it to close" 8 eval '[[ " $(frame titles) " != *" leftout.pdf "* ]]'
frame run tab1
wait_until "the first tab" 5 at "$text"
size 480 800
narrowed=$W/pdfs/narrowed.pdf
cp "$links" "$narrowed"
open_file "$narrowed"
wait_until "the file" 10 at "$narrowed"
click slot-edit
wait_until "edit mode" 5 is shownDocument.mode '"edit"'
sleep 1
click tool-markup
sleep 0.5
click_rect "$(frame named menu-underline)" "Underline"
sleep 0.5
select_text 137
expect "the folded tools' menu picks the underline" wait_until "an underline" 8 has underline 1
press Z CTRL
wait_until "it gone" 5 has underline 0
entry "Redo" "it is back" 'has underline 1'
click tool-textbox
sleep 0.5
click boxStyle
sleep 0.5
click_rect "$(frame named 'color-#fff3c4')" "a background"
sleep 0.3
press Escape
tap 120 250
wait_until "a text box" 5 eval '[ -n "$(frame named textBoxEditor)" ]'
wtype a
press Escape
expect "the folded style button's choice reaches the next box" wait_until "the box" 5 eval '[ "$(annots textbox fill)" = "#fff3c4" ]'
press Escape
press S CTRL
wait_until "saved" 8 is shownDocument.dirty false
click slot-organize
wait_until "the grid" 8 eval '[ -n "$(frame cell 0)" ]'
sleep 0.8
entry "Select all" "every page chosen" '[ "$(frame grid selected.length)" = "$(frame grid order.length)" ]'
press Escape
press Escape
sleep 0.5
press W CTRL
wait_until "it to close" 8 eval '[[ " $(frame titles) " != *" narrowed.pdf "* ]]'
frame run tab1
wait_until "the first tab" 5 at "$text"
for tool in "Hand (|hand" "Select (|select"; do
    click_rect "$(frame tip "${tool%|*}")" "${tool#*|}"
    expect "the narrow window's one pointer button takes the ${tool#*|}" wait_until "the tool" 3 is_tool "${tool#*|}"
    sleep 0.3
done
restricted=$W/pdfs/restricted.pdf
cp "$W/pdfs/locked.pdf" "$restricted"
open_file "$restricted"
wait_until "the file" 10 at "$restricted"
click slot-edit
expect "a restricted document asks before editing" wait_until "the question" 8 says "Create copy"
press_button Cancel
expect "its Cancel leaves the document as it is" eval 'wait_until "no question" 5 is dialogOpen false && is shownDocument.editing false'
# the dialog still has the keys while it fades out
sleep 0.8
press W CTRL
wait_until "it to close" 8 eval '[[ " $(frame titles) " != *" restricted.pdf "* ]]'
frame run tab1
wait_until "the first tab" 5 at "$text"

left_at=$(frame topOfView)
# the close button, by its place: the window floats now
expect "the close button ends window and backend" closes click closeWindow

rm "$W/pdfs/dropped.pdf"
sleep 0.5
started=$(date +%s%3N)
setpriv --pdeathsig TERM dpdf run -c "$W/tree" >>"$W/out/app.log" 2>&1 &
APP=$!
wait_until "the window" 10 ask_is 1 ready
fact "     window after a cold start: $(($(date +%s%3N) - started)) ms, polling included"
UI=$(pgrep -P "$APP" | head -1)
theme true
wait_until "the start page" 5 is current null
in_list() { [[ " $(frame recent) " == *" $1 "* ]]; }
wait_until "the recent files" 5 in_list text.pdf:true
sleep 0.6
shot start
: >"$W/pick"
asked=$(grep -c "^open" "$W/out/dialogs.txt")
click_rect "$(frame button Open)" "Open on the start page"
expect "the start page's Open button asks for a file" wait_until "the file dialog" 5 eval '[ "$(grep -c "^open" "$W/out/dialogs.txt")" -gt "$asked" ]'
sleep 0.4
click_rect "$(frame button "New document")" "New document on the start page"
expect "the start page's New document makes one" wait_until "a new document" 10 tab path '""'
press W CTRL
expect "and closing it leads back" wait_until "the start page" 5 is current null
sleep 0.5
gone=$W/pdfs/dropped.pdf
expect "a recent file that is gone is still listed" in_list dropped.pdf:false
click_rect "$(frame recentRow "$gone")" "the gone file"
sleep 0.4
expect "a click doesn't open it" is current null
press Escape
sleep 0.4
click_rect "$(frame recentRow "$gone")" "the gone file" r
sleep 0.5
shot start-menu
press Down
press Return
sleep 0.3
expect "its menu takes it off the list" [ -z "$(frame recentRow "$gone")" ]
frame focusRow "$links"
press Menu
expect "the Menu key opens a recent file's menu" wait_until "its menu" 5 says "Remove from list"
press Escape
sleep 0.4
click_rect "$(frame recentRow "$text")" "a recent file"
wait_until "the first page" 20 at "$text"
# at the top, as the window is larger now and the page in its middle can be another one
opened_at=$(frame topOfView)
fact "     left at $left_at pages, opened at $opened_at"
expect "the file opens where it was left" awk "BEGIN { d = $opened_at - $left_at; exit !($left_at > 5 && d < 0.01 && d > -0.01) }"
# the tabs' own buttons and menu
titles_are() { [ "$(frame titles)" = "$1" ]; }
open_file "$links"
wait_until "the second tab" 10 at "$links"
sleep 0.5
click_rect "$(frame tip "New tab")" "the new tab button"
expect "the new tab button shows the start page" wait_until "the start page" 5 is current null
frame run tab2
wait_until "the second tab" 5 at "$links"
sleep 0.5
click_rect "$(frame tabClose links.pdf)" "the tab's close button"
expect "a tab's button closes it" wait_until "one tab" 5 titles_are text.pdf
open_file "$links"
wait_until "the second tab" 10 at "$links"
sleep 0.5
click_rect "$(frame tab text.pdf)" "the first tab" r
sleep 0.5
click_rect "$(frame button "Close tab")" "Close tab"
expect "the tab's menu closes it" wait_until "one tab" 5 titles_are links.pdf
open_file "$text"
wait_until "two tabs" 10 at "$text"
sleep 0.5
click_rect "$(frame tab links.pdf)" "the other tab" r
sleep 0.5
click_rect "$(frame button "Close other tabs")" "Close other tabs"
expect "and closes the others" wait_until "one tab" 5 titles_are links.pdf
expect "a window closed by the compositor ends window and backend" closes hyprctl dispatch 'hl.dsp.window.close()'
finish
