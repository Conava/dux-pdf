# The sidebar, what it asks for on a long document, and frames while the thumbnails scroll.
# headless-timeout: 240

cat >"$W/tree/SidebarProbe.qml" <<'Q'
import QtQuick
import Quickshell.Io
import qs.Common
import qs.Services

QtObject {
    id: root

    property var window: null
    readonly property Item content: window?.contentItem ?? null
    readonly property var quick: content?.Window.window ?? null
    property var times: []
    property real speed: 0
    property real until: 0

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
    function list(label) {
        return find(content, item => item.step !== undefined && item.label === label);
    }
    function shownList() {
        return list({
            "thumbs": "Pages",
            "toc": "Contents",
            "annots": "Annotations"
        }[SessionData.sidebarView]);
    }
    function rows(view) {
        return view.contentItem.children.filter(row => row.index !== undefined && row.index >= 0 && row.visible && row.height > 0).sort((a, b) => a.y - b.y);
    }
    function rect(item) {
        const at = item.mapToItem(null, 0, 0);
        return [at.x, at.y, item.width, item.height].map(Math.round).join(" ");
    }
    function swapped() {
        if (driver.running)
            times.push(Date.now());
    }
    onQuickChanged: quick?.frameSwapped.connect(root, root.swapped)

    property FrameAnimation driver: FrameAnimation {
        onTriggered: {
            const view = root.list("Pages");
            const next = view.contentY + root.speed * frameTime;
            if (next > view.originY + view.contentHeight - view.height || next < view.originY)
                root.speed = -root.speed;
            else
                view.contentY = next;
            if (Date.now() >= root.until)
                running = false;
        }
    }

    property IpcHandler handler: IpcHandler {
        target: "sidebar"

        function ready(): string {
            return root.quick ? "1" : "0";
        }
        function view(name: string): void {
            SessionData.sidebarView = name;
        }
        // rows that exist, rows in the model, pictures wanted of the backend, rows with their picture
        function counts(): string {
            const view = root.shownList();
            if (!view)
                return "none";
            const doc = Documents.current;
            const wanted = Tiles.lists[(doc?.docId ?? "") + "/sidebar"]?.size ?? 0;
            const sharp = root.rows(view).filter(row => root.find(row, item => item.status !== undefined && item.key !== undefined)?.status === Image.Ready).length;
            return [root.rows(view).length, view.count, wanted, sharp].join(" ");
        }
        function row(index: int): string {
            const view = root.shownList();
            const found = view ? root.rows(view).find(row => row.index === index) : null;
            return found ? root.rect(found) : "";
        }
        function rowName(index: int): string {
            const found = root.rows(root.shownList()).find(row => row.index === index);
            const named = root.find(found, item => item.Accessible.name !== "");
            return named?.Accessible.name ?? "";
        }
        function marked(): string {
            const found = root.rows(root.shownList()).find(row => row.isSelected);
            return found?.Accessible.name ?? "";
        }
        function current(): string {
            return SessionData.sidebarView;
        }
        function cursor(): int {
            return root.shownList()?.currentIndex ?? -1;
        }
        function segment(index: int): string {
            const group = root.find(root.content, item => item.labelOnlySelected === true);
            const parts = group.children.filter(child => child.first !== undefined);
            return parts[index] ? root.rect(parts[index]) : "";
        }
        function toggle(index: int): string {
            const view = root.shownList();
            const row = root.rows(view).find(row => row.index === index);
            const button = root.find(row, item => item.iconName !== undefined && item.visible);
            return button ? root.rect(button) : "";
        }
        function slot(name: string): string {
            const found = root.find(root.content, item => item.objectName === name);
            return found ? root.rect(found) : "";
        }
        function focusList(): void {
            root.shownList().forceActiveFocus(Qt.TabFocusReason);
        }
        function focused(): string {
            // a list view hands the focus on to its current row
            let at = root.quick?.activeFocusItem ?? null;
            while (at && at.label === undefined)
                at = at.parent;
            return at?.label ?? "";
        }
        function scroll(speed: real, seconds: real): void {
            root.times = [];
            root.speed = speed;
            root.until = Date.now() + seconds * 1000;
            root.driver.start();
        }
        function scrolling(): string {
            return root.driver.running ? "1" : "0";
        }
        function frames(): string {
            const gaps = root.times.slice(1).map((t, i) => t - root.times[i]);
            return [root.times.length, Math.max(0, ...gaps), gaps.filter(g => g > 33).length, gaps.filter(g => g > 20).length].join(" ");
        }
    }
}
Q
kill "$APP"
wait_until "the first start to end" 10 eval '! kill -0 $APP 2>/dev/null'
sed -i '$d' "$W/tree/shell.qml"
printf '\n    SidebarProbe {\n        window: windowLoader.item\n    }\n}\n' >>"$W/tree/shell.qml"
start_app
side() { DPDF_LOG_LEVEL=warn dpdf qs ipc -p "$W/tree" call sidebar "$@"; }
wait_until "the probe" 10 eval '[ "$(side ready)" = 1 ]'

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
    hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
    hyprctl dispatch "hl.dsp.window.resize({x=$1,y=$2})" >/dev/null
    hyprctl dispatch 'hl.dsp.window.center({})' >/dev/null
    sleep 0.8
}
key() { hyprctl dispatch "hl.dsp.send_shortcut({mods=\"\", key=\"$1\"})" >/dev/null; sleep 0.15; }
click_at() {
    local x y w h
    read -r x y w h <<<"$1"
    [ -n "${h:-}" ] || { fail "nothing to click: $2"; return; }
    pointer m $(hyprctl clients | awk -v x="$x" -v y="$y" -v w="$w" -v h="$h" '/^\tat:/ { split($2, at, ","); printf "%d %d", at[1] + x + w / 2, at[2] + y + h / 2; exit }')
    sleep 0.1
    pointer c
    sleep 0.4
}
counts() { read -r rows total wanted sharp < <(side counts); }
thumbs_sharp() { counts && [ "$rows" -gt 0 ] && [ "$sharp" -ge "$((rows < 3 ? rows : 3))" ]; }
three() {
    side view thumbs
    wait_until "thumbnails" 10 thumbs_sharp
    sleep 0.5
    shot "$1-pages"
    side view toc
    sleep 0.7
    shot "$1-contents"
    side view annots
    sleep 0.9
    shot "$1-annotations"
}
page() { ask info | tr ',' '\n' | sed -n 's/.*"page"://p'; }

theme true
open_pdf "$W/pdfs/links.pdf"
three links-light
theme false
sleep 0.6
three links-dark
theme true
sleep 0.4

entries() { [ "$(side counts | cut -d' ' -f2)" "$1" "$2" ]; }
side view toc
expect "contents lists the entries" wait_until "the entries" 10 entries -ge 4
counts
all=$total
click_at "$(side toggle 0)" "the chevron"
expect "a chevron closes an entry" wait_until "fewer entries" 5 entries -lt "$all"
shot contents-closed
click_at "$(side toggle 0)" "the chevron"
side focusList
key Home
key Left
expect "Left closes an entry" wait_until "fewer entries" 5 entries -lt "$all"
key Right
expect "Right opens it again" wait_until "all entries" 5 entries = "$all"
click_at "$(side row 2)" "a contents entry"
wait_until "page of the entry" 5 eval '[ "$(page)" -gt 0 ]'
shot contents-clicked

# entries of deleted and inserted pages, with one closed all the time
sed 's/Section/Chapter/g' "$W/pdfs/links.pdf" >"$W/pdfs/chapters.pdf"
cp "$W/pdfs/links.pdf" "$W/pdfs/mixed.pdf"
open_pdf "$W/pdfs/mixed.pdf"
doc=$(dpdf ipc doc.open "path=$W/pdfs/mixed.pdf" | python3 -I -c 'import json, sys; d = json.load(sys.stdin); print(d["docId"], d["pages"][2][0])')
read -r id third <<<"$doc"
side view toc
wait_until "all entries" 10 entries = 4
click_at "$(side toggle 0)" "the chevron"
dpdf ipc doc.setMode "docId=$id" mode=edit >/dev/null
dpdf ipc doc.edit "docId=$id" baseRev=1 "op={\"type\":\"pages.delete\",\"pages\":[\"$third\"]}" >/dev/null
expect "an entry goes with its page" wait_until "one entry less" 10 entries = 2
dpdf ipc doc.edit "docId=$id" baseRev=2 "op={\"type\":\"pages.insert\",\"after\":null,\"from\":{\"kind\":\"file\",\"path\":\"$W/pdfs/chapters.pdf\",\"range\":\"1-4\"}}" >/dev/null
expect "inserted pages bring theirs" wait_until "four more entries" 10 entries = 6
expect "and only the closed entry is closed" grep -q "Chapter 2" <<<"$(side rowName 1)"
sleep 0.5
shot contents-mixed
names() { for row in 0 1 2 3 4 5; do side rowName "$row"; done; }
before=$(names)
dpdf ipc doc.save "docId=$id" >/dev/null
dpdf ipc doc.close "docId=$id" >/dev/null
open_pdf "$W/pdfs/mixed.pdf"
side view toc
expect "the saved file has the same entries" wait_until "six entries" 10 entries = 6
expect "with the same names" [ "$(names)" = "$before" ]

side view annots
sleep 0.6
expect "a document without annotations says so" [ "$(side counts | cut -d' ' -f2)" = 0 ]

open_pdf "$W/pdfs/annotations.pdf"
side view annots
annotations_listed() { [ "$(side counts | cut -d' ' -f2)" -ge 4 ]; }
expect "annotations lists a heading and the annotations" wait_until "the list" 10 annotations_listed
expect "rows are named" [ -n "$(side rowName 1)" ]
fact "     first annotation row: $(side rowName 1)"
three annots-light
theme false
sleep 0.6
three annots-dark
theme true
sleep 0.4
# the switcher itself changes the view
shows() { [ "$(side current)" = "$1" ]; }
segment=0
for view in thumbs toc annots; do
    click_at "$(side segment $segment)" "segment $segment"
    expect "the switcher shows $view" wait_until "$view" 5 shows "$view"
    segment=$((segment + 1))
    sleep 0.4
done
click_at "$(side row 1)" "an annotation"
shot annotation-clicked

# a page that goes and comes back while the list is shown
cp "$W/pdfs/annotations.pdf" "$W/pdfs/back.pdf"
open_pdf "$W/pdfs/back.pdf"
doc=$(dpdf ipc doc.open "path=$W/pdfs/back.pdf" | python3 -I -c 'import json, sys; d = json.load(sys.stdin); print(d["docId"], d["pages"][0][0])')
read -r id first <<<"$doc"
listed() { [ "$(side counts | cut -d' ' -f2)" "$1" "$2" ]; }
side view annots
wait_until "the annotations" 10 listed -ge 4
dpdf ipc doc.setMode "docId=$id" mode=edit >/dev/null
dpdf ipc doc.edit "docId=$id" baseRev=1 "op={\"type\":\"pages.delete\",\"pages\":[\"$first\"]}" >/dev/null
expect "a deleted page's annotations leave the list" wait_until "an empty list" 10 listed = 0
dpdf ipc doc.undo "docId=$id" baseRev=2 >/dev/null
expect "a page that comes back has its annotations listed again" wait_until "the annotations again" 10 listed -ge 4

# and one that was already gone when the list was first read
cp "$W/pdfs/annotations.pdf" "$W/pdfs/gone.pdf"
side view thumbs
open_pdf "$W/pdfs/gone.pdf"
doc=$(dpdf ipc doc.open "path=$W/pdfs/gone.pdf" | python3 -I -c 'import json, sys; d = json.load(sys.stdin); print(d["docId"], d["pages"][0][0])')
read -r id first <<<"$doc"
dpdf ipc doc.setMode "docId=$id" mode=edit >/dev/null
dpdf ipc doc.edit "docId=$id" baseRev=1 "op={\"type\":\"pages.delete\",\"pages\":[\"$first\"]}" >/dev/null
side view annots
sleep 0.6
expect "nothing is listed for a page deleted before" wait_until "an empty list" 10 listed = 0
dpdf ipc doc.undo "docId=$id" baseRev=2 >/dev/null
expect "and it is read once it comes back" wait_until "its annotations" 10 listed -ge 4

# contents that don't fit start closed, and stay as the user leaves them
cp "$W/pdfs/long-contents.pdf" "$W/pdfs/long.pdf"
side view toc
open_pdf "$W/pdfs/long.pdf"
expect "a long list starts closed" wait_until "12 chapters" 10 entries = 12
ask scrollTo 7
marks() { grep -q "$1" <<<"$(side marked)"; }
expect "the closed chapter of the page in view is marked" wait_until "chapter 2" 10 marks "Chapter 2,"
expect "and following the page opens nothing" entries = 12
shot contents-long-closed
click_at "$(side toggle 1)" "the chevron of chapter 2"
expect "the chevron opens a chapter" wait_until "its sections" 10 entries = 16
expect "and the section of the page is marked" wait_until "section 2.1" 10 marks "Section 2.1,"
open_pdf "$W/pdfs/links.pdf"
expect "another document has its own list" wait_until "4 entries" 10 entries = 4
open_pdf "$W/pdfs/long.pdf"
expect "it stays open after switching tabs" wait_until "16 entries" 10 entries = 16
sed 's/Section 2\.1/Sectiom 2.1/' "$W/pdfs/long-contents.pdf" >"$W/pdfs/changed.pdf"
mv "$W/pdfs/changed.pdf" "$W/pdfs/long.pdf"
expect "the changed file is read again" wait_until "the new title" 20 marks "Sectiom 2.1,"
expect "and what was open stays open" entries = 16
shot contents-long-opened
open_pdf "$W/pdfs/titled-contents.pdf"
expect "a single title is opened" wait_until "title and chapters" 10 entries = 31
shot contents-titled

open_pdf "$W/pdfs/text.pdf"
side view thumbs
wait_until "thumbnails" 10 thumbs_sharp
sleep 1.5
counts
fact "     500 pages at rest: $rows thumbnails exist, $wanted pictures wanted"
check "thumbnails that exist on a 500-page document" "$rows" 14
check "pictures wanted for the sidebar" "$wanted" 14
expect "all 500 are in the list" [ "$total" = 500 ]
before=$(cpu_ticks "$UI")
sleep 5
check "CPU ticks of the window in 5 s at rest with 500 pages" "$(($(cpu_ticks "$UI") - before))" 5

click_at "$(side row 1)" "the second thumbnail"
on_page() { [ "$(page)" = "$1" ]; }
expect "a click on a thumbnail goes to its page" wait_until "page 2" 5 on_page 1
shot thumb-clicked

ask scrollTo 250
wait_until "the sidebar to follow" 5 eval '[ -n "$(side row 249)" ]'
wait_until "thumbnails there" 10 thumbs_sharp
sleep 0.5
shot follows-page

side focusList
key Down
key Down
cursor_is() { [ "$(side cursor)" = "$1" ]; }
expect "arrows move the cursor, not the pages" wait_until "row 252" 5 cursor_is 251
expect "the list keeps the keys" [ "$(side focused)" = Pages ]
shot keyboard
key Return
wait_until "Enter to open the page" 5 eval '[ "$(page)" = 251 ]'
key End
expect "End goes to the last page" wait_until "the last row" 5 cursor_is 499
key Home

side view toc
sleep 0.5
open_pdf "$W/pdfs/links.pdf"
sleep 0.5
side focusList
key Down
key Down
key Return
wait_until "Enter on a contents entry" 5 eval '[ "$(page)" -gt 0 ]'
fact "     contents by keys: page index $(page), cursor $(side cursor)"
side view annots
open_pdf "$W/pdfs/annotations.pdf"
wait_until "the annotations" 10 annotations_listed
side focusList
expect "the cursor starts below the heading" wait_until "row 2" 5 cursor_is 1
key Down
expect "arrows move through annotations" wait_until "row 3" 5 cursor_is 2
shot keyboard-annotations

open_pdf "$W/pdfs/text.pdf"
side view thumbs
wait_until "thumbnails" 10 thumbs_sharp
side scroll 6000 6
wait_until "the fast scroll to end" 12 eval '[ "$(side scrolling)" = 0 ]'
read -r frames longest over33 over20 < <(side frames)
fact "     fast scroll through thumbnails: $frames frames, $over20 gaps over 20 ms, $over33 over 33 ms"
speed "longest gap between frames in ms" "$longest" 33
speed "too few frames" "$((300 - frames))" 0
wait_until "thumbnails after the scroll" 10 thumbs_sharp
shot after-scroll

size 480 800
# the panel closes itself in a narrow window and opens as an overlay
open_overlay() {
    click_at "$(side slot slot-sidebar)" "the sidebar button"
    sleep 0.4
}
expect "a narrow window starts without the panel" [ "$(side counts | cut -d' ' -f3)" = 0 ]
open_overlay
for mode in light dark; do
    theme "$([ "$mode" = light ] && echo true || echo false)"
    sleep 0.6
    three "narrow-$mode"
done
side view thumbs
sleep 0.5
wait_until "thumbnails in the overlay" 10 thumbs_sharp
click_at "$(side row "$(page)")" "a thumbnail in the overlay"
expect "choosing a page closes the overlay" wait_until "no panel" 5 eval '[ "$(side counts | cut -d" " -f3)" = 0 ]'
key Down
sleep 0.3
shot narrow-closed
open_overlay
expect "the sidebar button opens the overlay again" wait_until "the panel" 5 eval '[ "$(side counts | cut -d" " -f3)" -gt 0 ]'
click_at "450 400 1 1" "beside the panel"
expect "a tap beside the overlay closes it" wait_until "no panel" 3 eval '[ "$(side counts | cut -d" " -f3)" = 0 ]'

open_pdf "$W/pdfs/long.pdf"
side view toc
open_overlay
expect "a narrow window doesn't decide again" wait_until "16 entries" 10 entries = 16
for mode in light dark; do
    theme "$([ "$mode" = light ] && echo true || echo false)"
    sleep 0.6
    shot "narrow-long-contents-$mode"
done
finish
