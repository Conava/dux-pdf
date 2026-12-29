# How a document opens: at fit page, at fit width when that was chosen last, or at the zoom it was left with, also after
# a restart and in a window of another size.
# headless-timeout: 420

cat >"$W/tree/FitProbe.qml" <<'Q'
import QtQuick
import Quickshell.Io

QtObject {
    id: root

    property var window: null
    readonly property var quick: window?.contentItem?.Window.window ?? null
    // the scales of the frames drawn since "watch"
    property var scales: []
    property var tops: []

    function find(item) {
        if (!item || item.objectName === "pageView")
            return item;
        for (const child of item.children) {
            const found = find(child);
            if (found)
                return found;
        }
        return null;
    }
    function view() {
        return find(window?.contentItem ?? null);
    }
    function named(name, item) {
        const at = item ?? quick?.contentItem ?? null;
        if (!at || at.objectName === name)
            return at;
        for (const child of at.children) {
            const found = named(name, child);
            if (found)
                return found;
        }
        return null;
    }
    function swapped() {
        const v = view();
        if (v?.visible && v.geometry.count > 0 && !scales.includes(v.geometry.scale))
            scales = scales.concat(v.geometry.scale);
        if (v && !tops.includes(v.scrollY))
            tops = tops.concat(v.scrollY);
    }
    onQuickChanged: quick?.frameSwapped.connect(root, root.swapped)

    property IpcHandler handler: IpcHandler {
        target: "fit"

        function watch(): void {
            root.scales = [];
            root.tops = [];
        }
        // how many different places the view's top was in since "watch"
        function moves(): int {
            return root.tops.length;
        }
        function top(): int {
            return root.view().scrollY;
        }
        // how far below the view's top its scroll range ends
        function end(): int {
            const v = root.view();
            return Math.max(0, v.geometry.height - v.viewHeight);
        }
        // a point at the left of the last page, where the dock doesn't reach, and the view's bottom edge there
        function beside(): string {
            const v = root.view();
            const last = v.pages[v.pages.length - 1];
            const at = v.mapToItem(null, v.mapFromPage(last[0], Qt.point(30, 100)));
            return Math.round(at.x) + " " + Math.round(at.y) + " " + Math.round(v.mapToItem(null, 0, v.height).y - 1);
        }
        function page(): int {
            return root.view().currentPage + 1;
        }
        // how far the last page ends above the tool dock, negative when the dock covers it
        function clear(): int {
            const v = root.view();
            const dock = root.named("editTools");
            const last = v.pages[v.pages.length - 1];
            return dock ? Math.floor(dock.mapToItem(v, 0, 0).y - v.mapFromPage(last[0], Qt.point(0, last[2])).y) : -100000;
        }
        // the middle of an item, in the window
        function spot(name: string): string {
            const item = root.named(name);
            if (!item?.visible)
                return "";
            const at = item.mapToItem(null, item.width / 2, item.height / 2);
            return Math.round(at.x) + " " + Math.round(at.y);
        }
        function checked(name: string): string {
            return String(root.named(name)?.checked ?? "");
        }
        function seen(): int {
            return root.scales.length;
        }
        function mode(): string {
            return root.view().fitMode;
        }
        // "page" for the current page whole, centered and as large as it can be, "width" for one as wide as the view
        function fits(): string {
            const v = root.view();
            const g = v.geometry;
            const i = v.currentPage;
            const wide = v.viewWidth - 2 * v.pageGap;
            const high = v.viewHeight - 2 * v.pageGap;
            const centered = g.lefts[i] - v.scrollX === Math.floor((v.viewWidth - g.widths[i]) / 2);
            const whole = g.widths[i] <= wide && g.heights[i] <= high && g.tops[i] - v.scrollY === v.pageGap;
            if (centered && whole && (g.widths[i] === wide || g.heights[i] === high))
                return "page";
            return centered && g.widths[i] === wide ? "width" : "no";
        }
        function zoom(): string {
            return root.view().zoom.toFixed(4);
        }
        function widthZoom(): string {
            const v = root.view();
            return (v.scaleToFit("width", "") / v.fullScale).toFixed(6);
        }
    }
}
Q
sed -i '$d' "$W/tree/shell.qml"
printf '\n    FitProbe {\n        window: windowLoader.item\n    }\n}\n' >>"$W/tree/shell.qml"
fit() { DPDF_LOG_LEVEL=warn dpdf qs ipc -p "$W/tree" call fit "$@"; }
expect() { wait_until "$1" 10 "${@:2}" && fact "ok   $1"; }
is() { [ "$(fit "$1")" = "$2" ]; }
ctrl() { wtype -M ctrl -k "$1" -m ctrl; }
config=$W/config/dpdf/config.json
# the default, fit page, isn't written into the file
stored() { [ "$(python3 -I -c 'import json, sys; print(json.load(open(sys.argv[1])).get("fit", "page"))' "$config" 2>/dev/null)" = "$1" ]; }
opened() {
    open_pdf "$1"
    # past the fade from the document before
    sleep 0.6
}
closed() {
    ctrl w
    wait_until "the tab to close" 10 eval '! ask_is "$1" shows'
    sleep 0.5
}
quit() {
    dpdf ipc ui.quit >/dev/null 2>&1
    wait_until "the app to end" 20 eval '! kill -0 $APP 2>/dev/null'
}
wide() { [ "$(hyprctl clients | awk -v pid="$UI" '/^\tsize:/ { split($2, s, ",") } /^\tpid:/ && $2 == pid { print s[1] }')" = "$1" ]; }
size() {
    float_window
    hyprctl dispatch "hl.dsp.window.resize({x=$1,y=$2})" >/dev/null
    hyprctl dispatch 'hl.dsp.window.center({})' >/dev/null
    wait_until "the window to be $1 wide" 10 wide "$1"
    sleep 0.8
}
for name in first second next page width percent full old-zoom old-full; do cp "$W/pdfs/text.pdf" "$W/pdfs/$name.pdf"; done
pdf() { echo "$W/pdfs/$1.pdf"; }

stop "$APP"
start_app
fit watch
opened "$(pdf first)"
expect "a document without a place opens at fit page" eval 'is mode page && is fits page'
expect "at one zoom from its first frame" is seen 1
shot default-page

ctrl 0
expect "Ctrl+0 is a chosen zoom" wait_until "100 %" 5 is zoom 1.0000
opened "$(pdf second)"
expect "which the next document doesn't take" eval 'is mode page && is fits page'
expect "and nothing about a fit is stored" [ ! -e "$config" ]

ctrl 1
expect "Ctrl+1 is remembered" stored width
closed "$(pdf second)"
ctrl w
sleep 0.5
opened "$(pdf first)"
expect "a file left at 100 % comes back at 100 %" is zoom 1.0000
closed "$(pdf first)"
fit watch 2>/dev/null
opened "$(pdf next)"
expect "the next document opens at fit width" eval 'is mode width && is fits width'
expect "at one zoom from its first frame" is seen 1
ctrl equal
expect "zooming doesn't change what is remembered" eval 'wait_until "a zoom" 5 is mode "" && stored width'
ctrl w
sleep 0.5

quit
start_app
opened "$W/pdfs/links.pdf"
expect "after a restart, fit width still" eval 'is mode width && is fits width'
shot remembered-width
ctrl 2
expect "Ctrl+2 is remembered" stored page
ctrl 1
wait_until "fit width" 5 stored width
# the zoom button's menu is the other way to choose
ctrl w
sleep 0.5

# one file left at each
opened "$(pdf page)"
ctrl 2
wait_until "fit page" 5 is fits page
closed "$(pdf page)"
opened "$(pdf width)"
ctrl 1
wait_until "fit width" 5 is fits width
closed "$(pdf width)"
opened "$(pdf percent)"
ctrl 0
ctrl equal
wait_until "a zoom" 5 is mode ""
sleep 0.5
percent=$(fit zoom)
closed "$(pdf percent)"
# a chosen zoom that happens to be the full width
opened "$(pdf full)"
ctrl 1
wait_until "fit width" 5 is fits width
# the zoom is still on its way when the page first fits
sleep 0.8
full=$(fit zoom)
ask zoom "$(awk "BEGIN { print $full * 100 }")"
wait_until "a zoom" 5 is mode ""
closed "$(pdf full)"
opened "$(pdf first)"
ctrl 2
wait_until "fit page chosen last" 5 stored page

quit
start_app
size 1200 800
opened "$(pdf width)"
expect "left at fit width, at fit width in a smaller window, though fit page was chosen since" eval 'is mode width && is fits width'
opened "$(pdf percent)"
expect "left at a percentage, at that percentage" eval 'is mode "" && is zoom "$percent"'
opened "$(pdf full)"
expect "also when it was the width of the window then" eval 'is mode "" && is zoom "$full"'
ctrl 1
wait_until "fit width chosen last" 5 stored width
opened "$(pdf page)"
expect "left at fit page, at fit page in a smaller window, though fit width was chosen since" eval 'is mode page && is fits page'
shot restored-page
opened "$(pdf width)"
expect "each tab keeps its own fit" eval 'is mode width && is fits width'
opened "$(pdf page)"
expect "and back" eval 'is mode page && is fits page'
width_zoom=$(fit widthZoom)

# positions as older versions wrote them, without a fit
quit
python3 -I - "$W/state/dpdf/positions.json" "$(pdf old-zoom)" "$(pdf old-full)" "$width_zoom" <<'P'
import json, sys
file, zoomed, full, width = sys.argv[1:]
data = json.load(open(file))
data["entries"] += [{"path": "file://" + zoomed, "page": 2, "y": 0, "zoom": 1.5},
                    {"path": "file://" + full, "page": 2, "y": 0, "zoom": float(width)}]
json.dump(data, open(file, "w"))
P
start_app
size 1200 800
opened "$(pdf old-zoom)"
expect "an older position keeps its zoom" eval 'is mode "" && is zoom 1.5000'
opened "$(pdf old-full)"
expect "an older one as wide as the window follows the window" eval 'is mode width && is fits width'
size 1500 900
expect "also when it changes" is fits width

# a new document, and the first file of a window that just started
ctrl 2
wait_until "fit page" 5 stored page
quit
start_app
dpdf ipc ui.open new=true >/dev/null
new_pages() { ask info | grep -q '"page":0'; }
wait_until "the new document's pages" 10 new_pages
sleep 1
wtype -k Escape
sleep 0.8
expect "a new document shows its page whole" eval 'is mode page && is fits page'
shot new-document
quit
launch_app "$(pdf old-zoom)"
wait_until "the file" 20 ask_is "$(pdf old-zoom)" shows
quit
rm "$W/state/dpdf/positions.json"
launch_app "$(pdf first)"
wait_until "the file" 20 ask_is "$(pdf first)" shows
sleep 0.6
expect "the first file of a fresh window opens at fit page" eval 'is mode page && is fits page'
expect "at one zoom from its first frame" is seen 1
shot fresh-window

# clicks an item of the window by its object name
choose() {
    read -r x y <<<"$(fit spot "$1")"
    pointer m "$(hyprctl clients | awk -v x="$x" '/^\tat:/ { split($2, at, ","); print at[1] + x; exit }')" "$(hyprctl clients | awk -v y="$y" '/^\tat:/ { split($2, at, ","); print at[2] + y; exit }')"
    pointer c
    sleep 0.8
}

# closing the tab while the zoom is still on its way to a fit keeps the fit
quick_close() {
    opened "$(pdf next)"
    wtype -M ctrl -k "$1" -m ctrl
    sleep 0.8
    wtype -M ctrl -k "$2" -k w -m ctrl
    sleep 0.8
    opened "$(pdf next)"
}
quick_close 1 2
expect "fit page chosen just before closing the tab is kept" eval 'is mode page && stored page'
closed "$(pdf next)"
quick_close 2 1
expect "and so is fit width" eval 'is mode width && stored width'
wtype -M ctrl -k 2 -m ctrl
sleep 0.8
closed "$(pdf next)"

# the tool dock of edit mode lies over the bottom of the view, and the end of a document scrolls out from under it
quit
start_app
free() { [ "$(fit clear)" -ge 0 ]; }
edit() {
    ctrl e
    sleep 1
}
at_top() {
    wtype -k Home
    sleep 0.8
}
opened "$W/pdfs/adobe-form.pdf"
zoom=$(fit zoom)
top=$(fit top)
edit
expect "edit mode keeps the zoom and the place" eval 'is zoom "$zoom" && is top "$top"'
shot dock-before
expect "at fit page the dock covers the bottom of a one-page form" eval '! free'
wtype -k End
sleep 0.8
expect "End brings it above the dock" free
shot dock-after
at_top
wtype -k Next
sleep 0.8
expect "so does Page Down" free
at_top
wtype -k space
sleep 0.8
expect "and Space" free
at_top
read -r x y <<<"$(fit spot pageView)"
pointer m "$x" "$y"
pointer w 20
sleep 1
expect "and the wheel" free
fit watch
edit
expect "leaving edit mode there goes back into the range" eval 'is top "$(fit end)" && is zoom "$zoom"'
expect "and glides there" [ "$(fit moves)" -gt 3 ]
mkdir -p "$W/config/dms"
echo '{"reduceMotion": true}' >"$W/config/dms/settings.json"
sleep 0.8
edit
wtype -k End
sleep 0.5
fit watch
edit
expect "without motion it is there at once" eval 'is top "$(fit end)" && [ "$(fit moves)" -le 2 ]'
echo '{}' >"$W/config/dms/settings.json"
sleep 0.8

# the last of many pages
opened "$(pdf first)"
edit
wtype -k End
sleep 0.8
expect "the last of 500 pages scrolls above the dock, and is the current one" eval 'free && is page 500'
top=$(fit top)
choose slot-organize
sleep 1
wtype -k Escape
sleep 1.2
expect "opening and closing Organize leaves it there" eval 'free && is top "$top"'
at_top
ask scrollTo 500
sleep 0.5
expect "going to the last page shows its top" is page 500
wtype -k Next
sleep 0.8
expect "and Page Down from there brings its bottom above the dock" free
at_top
ask scrollTo 500
sleep 0.5
read -r x y bottom <<<"$(fit beside)"
pointer m "$x" "$y"
pointer d
sleep 0.2
pointer m "$x" "$bottom"
expect "selecting down to the edge scrolls it above the dock too" free
pointer u
wtype -k Escape
wtype -k End
sleep 0.8
closed "$(pdf first)"
opened "$(pdf first)"
expect "a place kept from there is within the range of browse mode" eval 'is mode page && is page 500 && is top "$(fit end)"'

# a narrow window
size 600 700
opened "$W/pdfs/adobe-form.pdf"
edit
wtype -k End
sleep 0.8
expect "in a narrow window too" free
shot dock-narrow
edit

# the More menu has both fits where the bar has no zoom button
more() {
    read -r x y <<<"$(fit spot slot-more)"
    pointer m "$(hyprctl clients | awk -v x="$x" '/^\tat:/ { split($2, at, ","); print at[1] + x; exit }')" "$(hyprctl clients | awk -v y="$y" '/^\tat:/ { split($2, at, ","); print at[2] + y; exit }')"
    pointer c
    sleep 0.6
}
marked() { [ "$(fit checked more-fitWidth) $(fit checked more-fitPage)" = "$1" ]; }
more
expect "the More menu marks the fit that is on" marked "false true"
shot more-fit
choose more-fitWidth
expect "its Fit width fits the width, and is remembered" eval 'is mode width && stored width'
more
expect "and is marked then" marked "true false"
choose more-fitPage
expect "its Fit page fits the page, and is remembered" eval 'is mode page && stored page'
more
choose more-fitPage
more
expect "chosen again, it stays marked" marked "false true"
wtype -k Escape
finish
