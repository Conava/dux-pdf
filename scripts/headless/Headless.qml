import QtQuick
import Quickshell.Io
import "Common/PageGeometry.js" as Geometry

// Looks inside the window for the scenarios. run.sh adds it to a copy of the UI tree, the app never ships it.
QtObject {
    id: root

    property var window: null
    readonly property Item content: window?.contentItem ?? null
    readonly property var quick: content?.Window.window ?? null

    property var times: []
    property var bare: []
    property var waits: []
    property real started: 0
    property var step: null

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
    function view() {
        return find(content, item => item.objectName === "pageView");
    }
    function flickable() {
        return find(view(), item => item.contentY !== undefined);
    }
    function pageItems(v) {
        const found = [];
        const walk = item => {
            if (item.setOf !== undefined)
                found.push(item);
            else
                for (const child of item.children)
                    walk(child);
        };
        walk(v);
        return found;
    }
    function visiblePages() {
        const v = view();
        const area = {
            "left": v.scrollX,
            "right": v.scrollX + v.viewWidth,
            "top": v.scrollY,
            "bottom": v.scrollY + v.viewHeight
        };
        const [first, last] = Geometry.visible(v.geometry, area.top, area.bottom);
        const items = pageItems(v);
        const pages = [];
        for (let i = first; i <= last; i++) {
            const item = items.find(p => p.index === i) ?? null;
            const set = item?.setOf(item.currentSet) ?? null;
            const images = {};
            for (const image of set?.children ?? []) {
                if (image.modelData !== undefined && image.settled)
                    images[image.modelData] = image;
            }
            pages.push({
                "item": item,
                "index": i,
                "area": Math.max(0, Math.min(area.bottom, v.geometry.tops[i] + v.geometry.heights[i]) - Math.max(area.top, v.geometry.tops[i])) * Math.min(v.viewWidth, v.geometry.widths[i]),
                "tiles": Geometry.tilesIn(v.geometry, i, area, v.document.tilePx).map(tile => images[tile.join(",")] ?? null)
            });
        }
        return pages;
    }
    function sharp() {
        const v = view();
        const pages = v.zooming ? [] : visiblePages();
        return pages.length > 0 && pages.every(page => page.tiles.every(tile => tile !== null));
    }
    // Share of the visible page area that shows neither a stand-in nor all of its tiles
    function bareShare() {
        let all = 0;
        let empty = 0;
        for (const page of visiblePages()) {
            all += page.area;
            if (!page.item?.shown && page.tiles.some(tile => tile === null))
                empty += page.area;
        }
        return all > 0 ? empty / all : 0;
    }
    function quantile(values, q) {
        const sorted = values.slice().sort((a, b) => a - b);
        return sorted.length > 0 ? sorted[Math.min(sorted.length - 1, Math.floor(q * sorted.length))] : -1;
    }
    function swapped() {
        step?.();
    }
    onQuickChanged: quick?.frameSwapped.connect(root, root.swapped)

    // logical pixels per second
    property real speed: 0
    property real until: 0
    property FrameAnimation driver: FrameAnimation {
        onTriggered: {
            const f = root.flickable();
            const next = f.contentY + root.speed * frameTime;
            if (next > f.contentHeight - f.height || next < 0)
                root.speed = -root.speed;
            else
                f.contentY = next;
            if (Date.now() < root.until)
                return;
            running = false;
            root.stopped();
        }
    }
    property var stopped: () => {}

    // The frame reported by the end may have been drawn before it, so the time counts to the end of the next one.
    function measure(act, done) {
        let seen = false;
        root.started = Date.now();
        act();
        root.step = () => {
            if (!seen) {
                seen = done();
                quick.update();
                return;
            }
            root.step = null;
            root.waits.push(Date.now() - root.started);
        };
        quick.update();
    }

    property IpcHandler handler: IpcHandler {
        target: "headless"

        function ready(): string {
            return root.quick && root.view() ? "1" : "0";
        }
        function shows(): string {
            return root.view()?.document && root.sharp() ? root.view().document.path : "";
        }
        function zoom(percent: real): void {
            root.view().zoomTo(percent / 100);
        }
        function fit(mode: string): void {
            root.view().fitMode = mode;
        }
        function sharp(): string {
            return root.sharp() ? "1" : "0";
        }
        function info(): string {
            const v = root.view();
            return JSON.stringify({
                "zoom": v.zoom,
                "page": v.currentPage,
                "scroll": [v.scrollX, v.scrollY],
                "view": [v.viewWidth, v.viewHeight],
                "ratio": v.pixelRatio,
                "scale": v.pageScale
            });
        }
        function scrollY(): string {
            return root.view().scrollY;
        }
        function scrollTo(page: int): void {
            const v = root.view();
            v.scrollToPage(v.pages[page - 1][0], 0);
        }
        function scrollBy(x: real, y: real): void {
            const v = root.view();
            v.scrollTo(v.scrollX + x, v.scrollY + y);
        }
        function scroll(speed: real, seconds: real): void {
            root.times = [];
            root.bare = [];
            root.speed = speed;
            root.until = Date.now() + seconds * 1000;
            root.step = () => {
                root.times.push(Date.now());
                root.bare.push(root.bareShare());
            };
            root.stopped = () => root.step = null;
            root.driver.start();
        }
        function scrolling(): string {
            return root.driver.running ? "1" : "0";
        }
        // frames, longest gap, 99th percentile, share of gaps over 17 ms in %, mean and largest bare share in %
        function scrollStats(): string {
            root.step = null;
            const gaps = root.times.slice(1).map((t, i) => t - root.times[i]);
            const mean = root.bare.reduce((a, b) => a + b, 0) / Math.max(1, root.bare.length);
            return [root.times.length, root.quantile(gaps, 1), root.quantile(gaps, 0.99), (100 * gaps.filter(g => g > 17).length / Math.max(1, gaps.length)).toFixed(2), (100 * mean).toFixed(3), (100 * root.quantile(root.bare, 1)).toFixed(1)].join(" ");
        }
        function stop(speed: real, seconds: real): void {
            root.speed = speed;
            root.until = Date.now() + seconds * 1000;
            root.stopped = () => root.measure(() => {}, root.sharp);
            root.driver.start();
        }
        function jump(page: int, until: string): void {
            const v = root.view();
            root.measure(() => v.scrollToPage(v.pages[page - 1][0], 0), until === "sharp" ? root.sharp : () => root.bareShare() === 0);
        }
        function waiting(): string {
            return root.driver.running || root.step ? "1" : "0";
        }
        // count, median, 95th percentile and maximum of the measured waits in ms, which it forgets
        function waitStats(): string {
            const w = root.waits;
            console.info("waits:", w.join(" "));
            root.waits = [];
            return [w.length, root.quantile(w, 0.5), root.quantile(w, 0.95), root.quantile(w, 1)].join(" ");
        }
        // "PATH X Y WIDTH HEIGHT" for every visible tile, in device pixels of the window
        function tiles(): string {
            const v = root.view();
            const lines = [];
            for (const page of root.visiblePages()) {
                for (const tile of page.tiles) {
                    if (!tile?.picture?.path)
                        continue;
                    const at = tile.mapToItem(null, 0, 0);
                    lines.push([tile.picture.path, at.x * v.pixelRatio, at.y * v.pixelRatio, tile.picture.w, tile.picture.h].join(" "));
                }
            }
            return lines.join("\n");
        }
        // "X Y WIDTH HEIGHT" of the vertical scroll bar's thumb in the window
        function thumb(): string {
            const thumb = root.flickable().verticalScrollBar.contentItem;
            const at = thumb.mapToItem(null, 0, 0);
            return [at.x, at.y, thumb.width, thumb.height].map(Math.round).join(" ");
        }
        function selected(): string {
            return Object.keys(root.view().selection.quads).length > 0 ? "1" : "0";
        }
        function area(): string {
            const v = root.view();
            const at = v.mapToItem(null, 0, 0);
            return [at.x, at.y, v.width, v.height].map(n => Math.round(n * v.pixelRatio)).join(" ");
        }
    }
}
