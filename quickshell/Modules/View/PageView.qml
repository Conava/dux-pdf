pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Modules.Forms
import qs.Services
import "../../Common/PageContent.js" as Content
import "../../Common/PageGeometry.js" as Geometry

// The pages lie on a layer of their own that is moved by whole device pixels: inside the Flickable's content, whose
// offset reaches a million, single-precision matrices would blur them.
Item {
    id: root

    property var document: null
    // 1 is 100 %, a point being 96/72 of a logical pixel
    readonly property real zoom: pageScale / fullScale
    property string fitMode: "width"
    // by docId; without one the size most pages have counts
    property var fitPages: ({})
    property bool suspended: false
    property real bottomReserve: 0

    readonly property int currentPage: Geometry.pageNear(geometry, scrollY + viewHeight / 2)
    readonly property string currentPageId: pages[currentPage]?.[0] ?? ""

    readonly property alias selection: selection
    readonly property bool pressed: pointer.pressed || flickable.dragging || flickable.verticalScrollBar.pressed || flickable.horizontalScrollBar.pressed
    property var matches: ({})
    property var currentMatch: null
    property real matchShownAt: 0

    // Paper is white in both themes, so these don't follow it.
    readonly property color selectionColor: Style.withAlpha("#4c8dff", 0.38)
    readonly property color matchColor: Style.withAlpha("#ff9f43", 0.35)
    // on top of matchColor, so not strong enough to hide the text
    readonly property color currentMatchColor: Style.withAlpha("#ff9f43", 0.15)

    property bool resting: true
    property var overlays: ({})
    property int lastReading: 0

    readonly property var pages: document?.pages ?? []
    readonly property var indexById: {
        const found = {};
        for (let i = 0; i < pages.length; i++)
            found[pages[i][0]] = i;
        return found;
    }

    // from here on in device pixels
    readonly property real pixelRatio: Window.window?.devicePixelRatio ?? Screen.devicePixelRatio
    readonly property real fullScale: 96 / 72 * pixelRatio
    readonly property int viewWidth: Math.floor(width * pixelRatio)
    // rounded up, or a row of the page below would show at a fractional scale; the tolerance is for rounding errors
    readonly property int viewHeight: Math.ceil(height * pixelRatio - 0.01)
    readonly property int pageGap: Math.round(Style.spacingM * pixelRatio)
    readonly property real minimumZoom: 0.1
    readonly property real maximumZoom: 16
    readonly property int standInWidth: 320
    readonly property int zoomRestDelay: 120
    property real zoomSet: 1
    readonly property var usualSize: Geometry.usualSize(pages)
    readonly property real pageScale: fitMode === "" ? bounded(zoomSet * fullScale) : scaleToFit(fitMode, fitPages[document?.docId ?? ""] ?? "")
    readonly property var geometry: Geometry.layout(pages, pageScale, pageGap, pageGap, viewWidth)
    readonly property int scrollX: Math.round(flickable.contentX * pixelRatio)
    readonly property int scrollY: Math.round(flickable.contentY * pixelRatio)
    readonly property int scrollHeight: fullHeight()

    // The scale the tiles are drawn at. It follows pageScale once zooming rests.
    property real tileScale: pageScale
    readonly property bool zooming: tileScale !== geometry.scale
    property var tilesByPage: ({})

    property var shownGeometry: null
    property var shownPages: []
    property string shownDocument: ""
    // set while the bindings settle after another document came in, which is no zooming
    property bool arriving: false
    property point anchor: Qt.point(0, 0)
    property int direction: 1
    property int lastScrollY: 0
    // scrollY as of the current geometry; a taller window makes Flickable scroll before the geometry follows
    property int steadyY: 0
    property bool movesSideways: false
    // scrollTo sets both directions and then asks for tiles once
    property bool placing: false
    property string wantedDocument: ""
    property string lastWants: ""
    property point subpixel: Qt.point(0, 0)

    // One value, because two would change one after the other, and a jump back would build every page in between.
    readonly property string near: Geometry.visible(geometry, scrollY - viewHeight, scrollY + 2 * viewHeight).join(":")

    signal annotationActivated(string page, string id)
    signal emptyClicked
    signal contentRead

    function bounded(scale) {
        return Math.max(minimumZoom * fullScale, Math.min(Geometry.maxScale(pages, maximumZoom * fullScale), scale));
    }

    function scaleToFit(mode, id) {
        const page = pages[indexById[id]];
        return bounded(Geometry.fitScale(mode, page ? [page[1], page[2]] : usualSize, viewWidth, viewHeight, pageGap));
    }

    function fit(mode, id) {
        const docId = document?.docId ?? "";
        fitPages = Object.assign({}, fitPages, {
            [docId]: id
        });
        fitMode = mode;
        if (mode === "page")
            scrollToPage(id, 0);
    }

    function zoomTo(zoom, x, y) {
        anchor = Qt.point((x ?? width / 2) * pixelRatio, (y ?? height / 2) * pixelRatio);
        zoomSet = Math.max(minimumZoom, Math.min(Geometry.maxScale(pages, maximumZoom * fullScale) / fullScale, zoom));
        fitMode = "";
        anchor = Qt.point(0, 0);
    }

    function scrollToPage(id, y) {
        const page = indexById[id];
        if (page === undefined)
            return;
        flickable.stopMomentum();
        scrollTo(scrollX, geometry.tops[page] + (y ? y * pageScale : 0) - pageGap);
    }

    function ensureVisible(id, rect) {
        const page = indexById[id];
        if (page === undefined)
            return;
        const left = geometry.lefts[page] + rect[0] * pageScale;
        const top = geometry.tops[page] + rect[1] * pageScale;
        const right = left + rect[2] * pageScale;
        const bottom = top + rect[3] * pageScale;
        const inX = left >= scrollX && right <= scrollX + viewWidth;
        const seen = viewHeight - Math.round(bottomReserve * pixelRatio);
        const inY = top >= scrollY && bottom <= scrollY + seen;
        if (inX && inY)
            return;
        flickable.stopMomentum();
        const from = [flickable.contentX, flickable.contentY];
        const way = inY ? 0 : Math.abs((top + bottom - seen) / 2 - scrollY);
        scrollTo(inX ? scrollX : (left + right - viewWidth) / 2, inY ? scrollY : (top + bottom - seen) / 2);
        if (!Style.reduceMotion && !suspended && way < 2 * viewHeight)
            glide.startFrom(from[0], from[1]);
    }

    // Goes to the first of the places, unless one of them can be seen already.
    function showPlaces(places) {
        glide.complete();
        if (places.some(canSee))
            return;
        const first = places[0];
        if (first.rect)
            ensureVisible(first.page, first.rect);
        else
            scrollToPage(first.page, 0);
    }

    function canSee(place) {
        const page = indexById[place.page];
        if (page === undefined)
            return false;
        const [x, y, w, h] = place.rect ?? [0, 0, pages[page][1], pages[page][2]];
        // a smaller part of a page is enough to notice that it changed
        const share = place.rect ? 0.5 : 0.25;
        const shows = (start, length, from, room) => {
            const common = Math.min(start + length, from + room) - Math.max(start, from);
            return common >= 0 && common >= share * Math.min(length, room);
        };
        return shows(geometry.lefts[page] + x * pageScale, w * pageScale, scrollX, viewWidth) && shows(geometry.tops[page] + y * pageScale, h * pageScale, scrollY, viewHeight - Math.round(bottomReserve * pixelRatio));
    }

    function showMatch(match) {
        currentMatch = match;
        if (!match)
            return;
        matchShownAt = Date.now();
        ensureVisible(match.page, Content.bounds(match.quads));
    }

    function pageAt(point) {
        const page = Geometry.pageNear(geometry, scrollY + point.y * pixelRatio);
        if (page < 0)
            return null;
        const id = pages[page][0];
        const on = mapToPage(id, point);
        return on.x >= 0 && on.y >= 0 && on.x < pages[page][1] && on.y < pages[page][2] ? {
            "page": id,
            "x": on.x,
            "y": on.y
        } : null;
    }

    function placeNear(point) {
        const page = pages[Geometry.pageNear(geometry, scrollY + point.y * pixelRatio)];
        if (!page)
            return null;
        const on = mapToPage(page[0], point);
        return {
            "page": page[0],
            "x": Math.max(0, Math.min(page[1], on.x)),
            "y": Math.max(0, Math.min(page[2], on.y))
        };
    }

    function thingAt(point) {
        const at = pageAt(point);
        const content = at ? overlays[at.page] : null;
        const thing = content ? Content.thingAt(content, at.x, at.y, document.editing) : null;
        return thing ? Object.assign(thing, {
            "page": at.page
        }) : null;
    }

    function inView(id) {
        const page = indexById[id];
        return page !== undefined && !suspended && viewHeight > 0 && geometry.tops[page] < scrollY + viewHeight && geometry.tops[page] + geometry.heights[page] > scrollY;
    }

    // Answers go through here because the overlay may be gone by then. Those to an older reading are dropped.
    function readPage(id, reading) {
        const source = document;
        const size = pages[indexById[id]];
        const readerFor = answer => {
            const reader = source === document ? overlays[id] : null;
            if (reader?.reading !== reading)
                return null;
            if (!answer.ok)
                reader.stale = true;
            return answer.ok ? reader : null;
        };
        source.request("page.info", {
            "page": id
        }, answer => {
            const reader = readerFor(answer);
            if (!reader)
                return;
            reader.known = true;
            reader.current = true;
            reader.links = answer.links.map(link => Object.assign(link, {
                    "uri": Content.withoutLogin(link.uri)
                })).filter(link => link.page || Content.openable(link.uri));
            // replies are read in the card of their comment, and aren't on the page
            reader.annots = answer.annots.filter(annot => !annot.parent);
            reader.fields = answer.fields;
            contentRead();
        });
        const whole = {
            "from": {
                "page": id,
                "x": 0,
                "y": 0
            },
            "to": {
                "page": id,
                "x": size[1],
                "y": size[2]
            },
            "unit": "line"
        };
        source.request("text.select", whole, answer => {
            const reader = readerFor(answer);
            if (!reader)
                return;
            reader.lines = answer.pages[0]?.quads ?? [];
            contentRead();
        });
        source.request("text.copy", whole, answer => {
            const reader = readerFor(answer);
            if (reader)
                reader.text = answer.text;
        });
    }

    function halt() {
        const moving = flickable.flicking || flickable.isMomentumActive || glide.running;
        flickable.stopMomentum();
        glide.stop();
        return moving;
    }

    function snapped(length) {
        return Math.round(length * pixelRatio) / pixelRatio;
    }

    // Over a page only the thumb does, so the rest of the bar, which is invisible, leaves clicks to the page.
    function barTakes(bar, point) {
        if (point.x < 0 || point.y < 0 || point.x >= bar.width || point.y >= bar.height)
            return false;
        const thumb = bar.contentItem;
        const onThumb = bar.orientation === Qt.Vertical ? point.y >= thumb.y && point.y < thumb.y + thumb.height : point.x >= thumb.x && point.x < thumb.x + thumb.width;
        return onThumb || pageAt(bar.mapToItem(root, point)) === null;
    }

    function mapToPage(id, point) {
        const page = indexById[id] ?? 0;
        return Qt.point((point.x * pixelRatio + scrollX - geometry.lefts[page]) / pageScale, (point.y * pixelRatio + scrollY - geometry.tops[page]) / pageScale);
    }

    function mapFromPage(id, point) {
        const page = indexById[id] ?? 0;
        return Qt.point((geometry.lefts[page] + point.x * pageScale - scrollX) / pixelRatio, (geometry.tops[page] + point.y * pageScale - scrollY) / pixelRatio);
    }

    function fullHeight() {
        return geometry.height + Math.round(bottomReserve * pixelRatio);
    }

    function scrollTo(x, y) {
        glide.stop();
        const before = [scrollX, scrollY];
        const top = Math.max(0, Math.min(fullHeight() - viewHeight, Math.round(y)));
        placing = true;
        const [least, most] = limitSideways(top);
        flickable.contentX = Math.max(least, Math.min(most, Math.round(x))) / pixelRatio;
        flickable.contentY = top / pixelRatio;
        placing = false;
        steadyY = scrollY;
        if (scrollX !== before[0] || scrollY !== before[1])
            moved();
    }

    // The margins are negative: they take away room.
    function limitSideways(top) {
        const range = Geometry.sideways(geometry, top, top + viewHeight, pageGap, viewWidth);
        flickable.leftMargin = -range[0] / pixelRatio;
        flickable.rightMargin = width + (range[1] - geometry.width) / pixelRatio;
        movesSideways = range[1] > range[0];
        return range;
    }

    // The document is about to become docId with these pages, and the view stays where it is.
    function follow(docId, next) {
        const old = document?.docId ?? "";
        const fitted = indexById[fitPages[old]];
        if (fitted !== undefined)
            fitPages = Object.assign({}, fitPages, {
                [docId]: next[Math.min(fitted, next.length - 1)][0]
            });
        shownDocument = docId;
    }

    // Until the pages in view are drawn, the picture taken last covers them.
    function capture(then) {
        cover.capture(then);
    }

    function coverPages() {
        cover.show();
    }

    function drawn() {
        const [first, last] = Geometry.visible(geometry, scrollY, scrollY + viewHeight);
        for (let i = first; i <= last; i++) {
            const item = pageItems.itemFor(pages[i]?.[0]);
            if (!item?.isDrawn())
                return false;
        }
        return true;
    }

    function applyGeometry() {
        const before = shownGeometry;
        const docId = document?.docId ?? "";
        let target = {
            "x": (geometry.width - viewWidth) / 2,
            "y": 0
        };
        if (before && before.count > 0 && docId === shownDocument) {
            const old = shownPages;
            target = Geometry.zoomAt(before, geometry, scrollX, steadyY, anchor.x || viewWidth / 2, anchor.y, old === pages ? undefined : i => indexById[old[i][0]] ?? i);
        }
        shownGeometry = geometry;
        shownPages = pages;
        placing = true;
        flickable.contentWidth = geometry.width / pixelRatio;
        flickable.contentHeight = fullHeight() / pixelRatio;
        scrollTo(target.x, target.y);
        if (docId !== shownDocument) {
            shownDocument = docId;
            arriving = true;
            Qt.callLater(() => arriving = false);
        }
        if (arriving)
            tileScale = geometry.scale;
        else if (tileScale !== geometry.scale)
            zoomRest.restart();
        refresh();
    }

    // The layer's own position in the window has to be a whole device pixel too.
    function alignLayer() {
        const at = root.mapToItem(null, 0, 0);
        subpixel = Qt.point(Math.round(at.x * pixelRatio) / pixelRatio - at.x, Math.round(at.y * pixelRatio) / pixelRatio - at.y);
    }

    function moved() {
        if (placing)
            return;
        resting = false;
        scrollRest.restart();
        refresh();
    }

    function refresh() {
        const docId = document?.docId ?? "";
        if (wantedDocument && (wantedDocument !== docId || suspended)) {
            Tiles.want(wantedDocument, "pages", tileScale, []);
            wantedDocument = "";
            lastWants = "";
        }
        if (!docId || suspended || viewHeight < 1)
            return;
        let list = Geometry.wants(geometry, pages, {
            "left": scrollX,
            "right": scrollX + viewWidth,
            "top": scrollY,
            "bottom": scrollY + viewHeight
        }, direction, document.tilePx, standInWidth);
        const zooming = tileScale !== geometry.scale;
        if (zooming)
            list = list.filter(entry => entry.fit);
        const wants = `${tileScale} ${JSON.stringify(list)}`;
        if (wants === lastWants)
            return;
        lastWants = wants;
        wantedDocument = docId;
        Tiles.want(docId, "pages", tileScale, list);
        if (zooming)
            return;
        const tiles = {};
        for (const entry of list) {
            if (entry.tiles)
                tiles[entry.page] = (tiles[entry.page] ?? []).concat(entry.tiles.map(tile => tile.join(",")));
        }
        tilesByPage = tiles;
    }

    clip: true
    Accessible.role: Accessible.Document
    Accessible.name: document?.title ?? ""

    onGeometryChanged: applyGeometry()
    onSuspendedChanged: refresh()
    // The reserve only lengthens the scroll range, for the end to come out from under what lies over the view.
    onBottomReserveChanged: {
        // taken first, as Flickable pulls the view back as soon as its content gets shorter
        const from = [flickable.contentX, flickable.contentY];
        const out = scrollY > Math.max(0, fullHeight() - viewHeight);
        flickable.contentHeight = fullHeight() / pixelRatio;
        if (!out)
            return;
        scrollTo(scrollX, scrollY);
        if (!Style.reduceMotion && !suspended)
            glide.startFrom(from[0], from[1]);
    }
    onScrollYChanged: {
        direction = scrollY < lastScrollY ? -1 : 1;
        lastScrollY = scrollY;
        if (viewHeight === Math.ceil(flickable.height * pixelRatio - 0.01))
            steadyY = scrollY;
        if (!placing) {
            const [least, most] = limitSideways(scrollY);
            if (scrollX < least || scrollX > most)
                flickable.contentX = Math.max(least, Math.min(most, scrollX)) / pixelRatio;
        }
        moved();
    }
    onScrollXChanged: moved()
    onWidthChanged: Qt.callLater(alignLayer)
    onHeightChanged: {
        Qt.callLater(alignLayer);
        Qt.callLater(() => steadyY = scrollY);
        refresh();
    }
    onPixelRatioChanged: Qt.callLater(alignLayer)
    Component.onCompleted: {
        applyGeometry();
        Qt.callLater(alignLayer);
    }
    Component.onDestruction: {
        // told while the fields' state can still take it in, which it can't while the window is taken down
        if (FormState.view === root)
            FormState.view = null;
        if (wantedDocument)
            Tiles.want(wantedDocument, "pages", tileScale, []);
    }

    Timer {
        id: zoomRest

        interval: root.zoomRestDelay
        onTriggered: {
            root.tileScale = root.geometry.scale;
            root.refresh();
        }
    }

    Timer {
        id: scrollRest

        interval: root.zoomRestDelay
        onTriggered: root.resting = true
    }

    Connections {
        target: root.document
        function onAnnotationsChanged(pages) {
            for (const page of pages)
                root.overlays[page]?.reload();
        }
        function onFormRead() {
            for (const page in root.overlays)
                root.overlays[page].reload();
        }
    }

    ParallelAnimation {
        id: glide

        function startFrom(x, y) {
            across.from = x;
            across.to = flickable.contentX;
            down.from = y;
            down.to = flickable.contentY;
            start();
        }

        DAnim {
            id: across

            target: flickable
            property: "contentX"
            duration: Style.expressiveDurations.normal
            easing.bezierCurve: Style.expressiveCurves.emphasizedDecel
        }

        DAnim {
            id: down

            target: flickable
            property: "contentY"
            duration: across.duration
            easing.bezierCurve: across.easing.bezierCurve
        }
    }

    DFlickable {
        id: flickable

        anchors.fill: parent
        fadeEdges: false
        flickableDirection: Flickable.HorizontalAndVerticalFlick
        horizontalScrollBar.allowed: showScrollBar && root.movesSideways
        // The window's resize edges are Style.spacingS wide and lie over everything, so the thumbs stay further in.
        // Padding towards the page makes the thumbs easier to grab without moving them.
        verticalScrollBar.leftPadding: I18n.isRtl ? Style.spacingXXS : Style.scrollbarThickness
        verticalScrollBar.rightPadding: I18n.isRtl ? Style.scrollbarThickness : Style.spacingXXS
        verticalScrollBar.bottomPadding: Style.spacingS + Style.spacingXXS
        verticalScrollBar.transform: Translate {
            x: (flickable.verticalScrollBar.x < root.width / 2 ? 1 : -1) * Style.spacingS
        }
        verticalScrollBar.containmentMask: QtObject {
            function contains(point: point): bool {
                return root.barTakes(flickable.verticalScrollBar, point);
            }
        }
        horizontalScrollBar.topPadding: Style.scrollbarThickness
        horizontalScrollBar.leftPadding: Style.spacingS + Style.spacingXXS
        horizontalScrollBar.rightPadding: Style.spacingS + Style.spacingXXS
        horizontalScrollBar.transform: Translate {
            y: Style.scrollbarGap - Style.spacingS - Style.spacingXXS
        }
        horizontalScrollBar.containmentMask: QtObject {
            function contains(point: point): bool {
                return root.barTakes(flickable.horizontalScrollBar, point);
            }
        }
        acceptedButtons: pointer.hand ? Qt.LeftButton | Qt.MiddleButton : Qt.MiddleButton
        // the place that was grabbed stays under the pointer
        synchronousDrag: true
        onDraggingChanged: {
            if (dragging)
                glide.stop();
        }
        onFlickStarted: {
            if (Style.reduceMotion)
                cancelFlick();
        }

        Item {
            id: sheet

            parent: flickable
            x: root.subpixel.x
            y: root.subpixel.y
            width: parent.width
            height: parent.height

            PagePointer {
                id: pointer

                anchors.fill: parent
                view: root
                moving: flickable.dragging
            }

            Repeater {
                id: pageItems

                function itemFor(id) {
                    for (let i = 0; i < count; i++) {
                        const item = itemAt(i) as PageItem;
                        if (item?.pageId === id)
                            return item;
                    }
                    return null;
                }

                model: ScriptModel {
                    values: {
                        const [first, last] = root.near.split(":").map(Number);
                        return root.pages.slice(first, last + 1).map(page => page[0]);
                    }
                }

                PageItem {
                    required property string modelData

                    view: root
                    pageId: modelData
                }
            }

            WheelHandler {
                enabled: glide.running
                blocking: false
                onWheel: glide.stop()
            }

            WheelHandler {
                acceptedModifiers: Qt.ControlModifier
                acceptedDevices: PointerDevice.Mouse | PointerDevice.TouchPad
                onWheel: event => root.zoomTo(root.zoom * Math.pow(1.1, event.angleDelta.y / 120), event.x, event.y)
            }

            WheelHandler {
                orientation: Qt.Horizontal
                acceptedModifiers: Qt.NoModifier
                acceptedDevices: PointerDevice.Mouse | PointerDevice.TouchPad
                onWheel: event => root.scrollTo(root.scrollX - (event.pixelDelta.x || event.angleDelta.x / 2) * root.pixelRatio, root.scrollY)
            }

            PinchHandler {
                target: null
                onScaleChanged: delta => root.zoomTo(root.zoom * delta, centroid.position.x, centroid.position.y)
            }
        }
    }

    PageCover {
        id: cover

        view: root
        pages: sheet
    }

    Selection {
        id: selection

        anchors.fill: parent
        view: root
    }
}
