# Undo and redo go to their change when it is out of view, on the pages and in the overview.
# headless-timeout: 180

cat >"$W/tree/UndoProbe.qml" <<'Q'
import QtQuick
import Quickshell.Io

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

    property IpcHandler handler: IpcHandler {
        target: "undo"

        function ready(): string {
            return root.content ? "1" : "0";
        }
        function middle(name: string): string {
            const item = root.named(name);
            const at = item?.enabled ? item.mapToItem(null, item.width / 2, item.height / 2) : null;
            return at ? Math.round(at.x) + " " + Math.round(at.y) : "";
        }
        function at(x: real, y: real): string {
            const view = root.named("pageView");
            const at = view.mapToItem(null, view.mapFromPage(view.pages[0][0], Qt.point(x, y)));
            return Math.round(at.x) + " " + Math.round(at.y);
        }
        function scroll(): string {
            return root.named("pageView").scrollY;
        }
        // where the last page is in the view
        function last(): string {
            const view = root.named("pageView");
            return Math.round(view.mapFromPage(view.pages[view.pages.length - 1][0], Qt.point(0, 0)).y);
        }
        function page(): string {
            return root.named("pageView").currentPage + 1;
        }
        // whether that place on page 1 is in the view
        function sees(y: real): string {
            const view = root.named("pageView");
            const at = view.mapFromPage(view.pages[0][0], Qt.point(0, y)).y;
            return at > 0 && at < view.height ? "1" : "0";
        }
        function steps(): string {
            const document = root.window.shownDocument;
            return document.canUndo + " " + document.canRedo;
        }
        function width(): string {
            return root.window.width;
        }
        // the first and last page whose cells are whole in the overview
        function cells(): string {
            const grid = root.find(root.content, item => item.minimumCellWidth !== undefined);
            if (!grid)
                return "";
            const whole = [];
            const walk = item => {
                if (item.pageId !== undefined && item.presence !== undefined) {
                    const top = item.mapToItem(grid, 0, 0).y;
                    if (top >= 0 && top + item.height <= grid.height)
                        whole.push(item.slot + 1);
                } else {
                    item.children.forEach(walk);
                }
            };
            walk(grid);
            return Math.min(...whole) + " " + Math.max(...whole);
        }
    }
}
Q
stop "$APP"
sed -i '$d' "$W/tree/shell.qml"
printf '\n    UndoProbe {\n        window: windowLoader.item\n    }\n}\n' >>"$W/tree/shell.qml"
mkdir -p "$W/config/dpdf"
echo '{"fit":"width"}' >"$W/config/dpdf/config.json"
start_app

probe() { DPDF_LOG_LEVEL=warn dpdf qs ipc -p "$W/tree" call undo "$@"; }
says() { [ "$(probe "${@:2}")" = "$1" ]; }
wait_until "the probe" 10 says 1 ready
expect() {
    local what=$1
    shift
    if "$@"; then fact "ok   $what"; else fail "$what"; fi
}
soon() {
    wait_until "$1" 5 "${@:2}"
    fact "ok   $1"
}
to() { pointer m $(($1 + 1)) "$2"; pointer m "$1" "$2"; sleep 0.12; }
click() {
    wait_until "$1 to show" 6 eval '[ -n "$(probe middle '"'$1'"')" ]'
    sleep 0.35
    to $(probe middle "$1")
    pointer c
    sleep 0.3
}
ctrl() { wtype -M ctrl -k "$1" -m ctrl; }
press() { wtype -k "$1"; }
# where the view is once it stopped moving
rest() {
    local at='' now
    while now=$(probe scroll) && [ "$now" != "$at" ]; do at=$now; sleep 0.2; done
    echo "$at"
}
away() { [ "$(probe page)" -gt 2 ]; }
at_end() { [[ -n "$(probe cells)" && "$(probe cells)" != "1 "* ]]; }
sharp() { wait_until "a sharp page" 10 ask_is 1 sharp; }

open_pdf "$W/pdfs/text.pdf"
float_window
hyprctl dispatch 'hl.dsp.window.resize({x=1100,y=760})' >/dev/null
hyprctl dispatch 'hl.dsp.window.move({x=0,y=0})' >/dev/null
wait_until "the window to be small" 5 says 1100 width
sharp
rest >/dev/null

read -r x y < <(probe at 100 124)
read -r x2 y2 < <(probe at 300 142)
to "$x" "$y"
pointer d
for i in $(seq 1 10); do pointer m $((x + (x2 - x) * i / 10)) $((y + (y2 - y) * i / 10)); pointer s 12; done
pointer u
click mark-highlight
soon "a highlight on page 1" says "true false" steps
press End
soon "another page is in view" away
rest >/dev/null
sharp
shot away
ctrl z
soon "undo takes the highlight back" says "false true" steps
soon "and goes to where it was" says 1 sees 130
rest >/dev/null
sharp
shot undone
press End
soon "another page is in view again" away
rest >/dev/null
ctrl y
soon "redo goes there too" says 1 sees 130
at=$(rest)
sharp
shot redone
ctrl z
soon "undo of what is in view" says "false true" steps
expect "leaves the view alone" [ "$(rest)" = "$at" ]

# The card of a comment keeps the keyboard after undo made it send what was typed.
ctrl e
wait_until "the tools" 6 eval '[ -n "$(probe middle tool-textbox)" ]'
sleep 0.5
read -r x y < <(probe at 100 124)
read -r x2 y2 < <(probe at 300 142)
to "$x" "$y"
pointer d
for i in $(seq 1 10); do pointer m $((x + (x2 - x) * i / 10)) $((y + (y2 - y) * i / 10)); pointer s 12; done
pointer u
click commentSelection
wait_until "the comment's field" 6 eval '[ -n "$(probe middle commentField)" ]'
sleep 0.4
wtype "abc"
for what in comment highlight; do
    to 900 400
    pointer w 40
    soon "scrolled away from the $what" away
    rest >/dev/null
    click slot-undo
    soon "the toolbar's undo goes to the $what" says 1 sees 130
    rest >/dev/null
done
says "false true" steps || fail "two steps were undone"

click slot-organize
soon "the overview shows the first pages" eval '[[ "$(probe cells)" == "1 "* ]]'
click pages-rotate-right
soon "page 1 is turned" says "true false" steps
press End
soon "the last pages are in view" at_end
sleep 0.6
shot overview-away
ctrl z
soon "undo in the overview goes to page 1" eval '[[ "$(probe cells)" == "1 "* ]]'
sleep 0.6
shot overview-undone

# While the button is down nothing moves, or what is under the pointer would be another place.
hold() {
    to "$1" "$2"
    pointer d
    for i in $(seq 1 8); do pointer m $(($1 + i * 6)) "$2"; pointer s 12; done
    sleep 0.2
}
ctrl y
soon "page 1 is turned again" says "true false" steps
press End
soon "the last pages are back in view" at_end
sleep 0.6
hold 120 500
ctrl z
soon "undo while a page is dragged" says "false true" steps
sleep 0.6
shot overview-dragged
expect "leaves the overview where it is" at_end
press Escape
pointer u
sleep 0.3
click slot-organize
soon "the pages are back" [ -n "$(probe scroll)" ]
ctrl y
soon "page 1 is turned once more" says "true false" steps
press End
soon "another page is in view" away
rest >/dev/null
at=$(probe last)
hold 500 400
ctrl z
soon "undo while text is selected" says "false true" steps
rest >/dev/null
shot pages-dragged
expect "leaves the pages where they are" says "$at" last
pointer u
sleep 0.3
ctrl y
soon "page 1 is turned for the last time" says "true false" steps
click tool-textbox
press End
soon "another page is in view once more" away
rest >/dev/null
at=$(probe last)
hold 500 400
ctrl z
soon "undo while a text box is drawn" says "false true" steps
rest >/dev/null
expect "leaves the pages there too" says "$at" last
pointer u
finish
