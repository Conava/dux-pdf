pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Templates as T
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Services
import "GridLogic.js" as Logic

FocusScope {
    id: root

    property PdfDocument document: null
    property int currentPage: 0
    property bool compact: false
    property bool suspended: false

    signal pageActivated(string page)

    readonly property string docId: document?.docId ?? ""

    readonly property real pixelRatio: Window.window?.devicePixelRatio ?? Screen.devicePixelRatio
    // cards have the shape of the document's pages
    readonly property real aspect: Logic.boxAspect(document?.pages ?? [])
    readonly property real sizeFactor: compact ? 0.85 : 1
    readonly property real sidePadding: compact ? Style.spacingM : Style.spacingXL
    readonly property real minimumCellWidth: Logic.boxSize(aspect, SessionData.pageGridSize * sizeFactor).width + sidePadding
    // a page is never so high that it can't be seen whole
    readonly property real tallest: Math.max(210, flickable.height * 0.7)
    readonly property real sheetWidth: Math.max(1, Math.floor(Math.min(cellWidth - sidePadding, tallest / aspect)))
    readonly property real sheetHeight: Math.round(sheetWidth * aspect)
    readonly property real sheetTop: Style.spacingL
    readonly property real margin: compact ? Style.spacingM : Style.spacingXL
    readonly property real gap: compact ? Style.spacingS : Style.spacingM
    readonly property int columns: Logic.columns(area.width - 2 * margin, minimumCellWidth, gap)
    readonly property real cellWidth: (area.width - 2 * margin - (columns - 1) * gap) / columns
    readonly property real cellHeight: sheetTop + sheetHeight + Style.spacingXL + Style.spacingL
    readonly property real fullHeight: heightFor(order.length)
    readonly property int sharpWidth: Logic.pictureWidth(Math.round(sheetWidth * pixelRatio))
    // follows once the size has settled
    property int pictureWidth: 0
    // with more pages than this on their way they fade in at their new places instead
    readonly property int mostGliding: 60
    readonly property int cellsPerFrame: 2

    // the document's, or the one a drag would lead to
    property var order: []
    property var slots: ({})
    property var entries: ({})
    property var fresh: ({})
    // cells still on their way, which may be out of view or gone, with the time they arrive
    property var kept: ({})

    // Ids that are gone stay in here, so they come back selected.
    property var selection: ({})
    readonly property var selected: order.filter(id => selection[id] === true)
    property string current: ""
    property string anchor: ""
    property bool keyboardUsed: false
    readonly property bool pagesFocused: pagesItem.activeFocus
    property string hovered: ""
    // the page last read
    property string here: ""
    // the selection made when the overview opened, until the user makes one
    property var opening: null
    property int wheelRest: 0

    property var turns: ({})
    property var rotating: []
    property int moving: 0

    readonly property bool dragging: dragged.length > 0
    property var dragged: []
    property var lifted: ({})
    property string lead: ""
    property var base: []
    property int dragSlot: -1
    property point pointer: Qt.point(0, 0)
    property int dropAt: -1
    property bool dropping: false

    property string wantedDocument: ""
    property string lastWants: ""
    property bool filling: false
    property bool placed: false
    property int heldSlot: 0
    property real heldOffset: 0
    readonly property var life: ({
            "over": false
        })

    // "first:last", one value so they change together
    readonly property string near: rowRange(1)

    function slotX(slot: int): real {
        const column = slot % columns;
        return margin + (I18n.isRtl ? columns - 1 - column : column) * (cellWidth + gap);
    }

    function slotY(slot: int): real {
        return margin + Math.floor(slot / columns) * (cellHeight + gap);
    }

    function rowRange(around: int): string {
        const first = Math.floor((flickable.contentY - margin) / (cellHeight + gap)) - around;
        const last = Math.floor((flickable.contentY + flickable.height - margin) / (cellHeight + gap)) + around;
        return Math.max(0, first * columns) + ":" + (last * columns + columns - 1);
    }

    // With a slot kept free this has one page more than fits.
    function idsIn(range: string, ids: var): var {
        const [first, last] = range.split(":").map(Number);
        return ids.slice(dropAt < 0 ? first : Math.max(0, first - 1), last + 1);
    }

    function heightFor(count: int): real {
        return margin + Math.ceil((dropAt < 0 ? count : count + 1) / columns) * (cellHeight + gap) + dock.height + Style.spacingXL;
    }

    function makeCells(): void {
        const needed = new Set(idsIn(rowRange(0), order).concat(Object.keys(kept)));
        const around = new Set(idsIn(near, order));
        let left = cellsPerFrame;
        for (let i = made.count - 1; i >= 0; i--) {
            const page = made.get(i).page;
            const known = needed.delete(page);
            if (around.delete(page) || known)
                continue;
            if (left > 0) {
                made.remove(i);
                left--;
            }
        }
        for (const page of needed) {
            made.append({
                "page": page
            });
            around.delete(page);
        }
        for (const page of around) {
            if (left-- <= 0)
                break;
            made.append({
                "page": page
            });
        }
        filling = left <= 0;
    }

    function turnBetween(page: string, before: int, after: int): real {
        const from = turns[page + "/" + before];
        const to = turns[page + "/" + after];
        if (from === undefined || to === undefined)
            return 0;
        const turned = (((to - from) % 360) + 360) % 360;
        return turned > 180 ? turned - 360 : turned;
    }

    function show(ids: var, pages: var, animated: bool): void {
        const nextSlots = {};
        ids.forEach((id, index) => nextSlots[id] = dropAt >= 0 && index >= dropAt ? index + 1 : index);
        const before = idsIn(rowRange(0), order);
        const seen = animated ? [...new Set(before.concat(idsIn(rowRange(0), ids)))] : [];
        const moved = seen.filter(id => slots[id] !== undefined && nextSlots[id] !== undefined && slots[id] !== nextSlots[id]);
        const glide = moved.length <= mostGliding;
        const staying = (glide ? moved : []).concat(before.filter(id => animated && !pages[id]));
        if (staying.length > 0) {
            // cells coming from out of view are made at their old place first
            const now = Date.now();
            const next = {};
            for (const id in kept) {
                if (kept[id] > now)
                    next[id] = kept[id];
            }
            for (const id of staying)
                next[id] = now + settle.interval;
            kept = next;
            makeCells();
            settle.restart();
        }
        const added = {};
        if (animated)
            for (const id of ids) {
                if (!entries[id])
                    added[id] = true;
            }
        const currentIndex = order.indexOf(current);
        fresh = added;
        keepScrolled(ids.length, animated);
        entries = pages;
        slots = nextSlots;
        order = ids;
        makeCells();
        fresh = {};
        for (let i = 0; i < cells.count; i++)
            (cells.itemAt(i) as PageCell)?.update(animated, glide);
        if (nextSlots[current] === undefined)
            current = ids[Math.min(currentIndex < 0 ? currentPage : currentIndex, ids.length - 1)] ?? "";
        refresh();
    }

    function keepScrolled(count: int, animated: bool): void {
        const most = Math.max(0, heightFor(count) - flickable.height);
        if (!animated || flickable.contentY <= most)
            return;
        flickable.heldHeight = flickable.contentY + flickable.height;
        scrollTo(most);
    }

    function scrollTo(y: real): void {
        flickable.stopMomentum();
        scrolling.stop();
        if (Style.reduceMotion) {
            flickable.contentY = y;
            flickable.heldHeight = 0;
            return;
        }
        scrolling.to = y;
        scrolling.start();
    }

    function reveal(page: string): void {
        const slot = slots[page];
        if (slot === undefined)
            return;
        const top = slotY(slot) - Style.spacingS;
        const bottom = slotY(slot) + cellHeight + Style.spacingS + dock.height + Style.spacingL;
        const from = scrolling.running ? scrolling.to : flickable.contentY;
        const y = Math.max(0, Math.min(top, Math.max(from, bottom - flickable.height)));
        if (y !== from)
            scrollTo(y);
    }

    // Goes to the first of the places, unless one of them can be seen already.
    function showPlaces(places: var): void {
        // what is under the pointer stays there
        if (dragging || mouse.pressed || dropAt >= 0)
            return;
        const from = scrolling.running ? scrolling.to : flickable.contentY;
        const to = from + flickable.height - dock.height - Style.spacingL;
        const seen = places.some(place => {
            const slot = slots[place.page];
            const middle = slot === undefined ? -1 : slotY(slot) + cellHeight / 2;
            return middle >= from && middle <= to;
        });
        if (!seen)
            reveal(places[0].page);
    }

    function showFirst(): void {
        if (placed || !entries[current] || flickable.height < 1)
            return;
        placed = true;
        heldSlot = slots[current];
        heldOffset = (flickable.height - cellHeight) / 2;
        holdPlace();
    }

    function holdPlace(): void {
        const y = Math.max(0, Math.min(fullHeight - flickable.height, slotY(heldSlot) - heldOffset));
        const slot = heldSlot;
        flickable.contentY = y;
        heldSlot = slot;
        heldOffset = slotY(slot) - y;
    }

    function notePlace(): void {
        heldSlot = Logic.slotAt(margin, flickable.contentY + flickable.height / 2, root, order.length, false);
        heldOffset = slotY(heldSlot) - flickable.contentY;
    }

    function sync(animated: bool): void {
        const pages = {};
        const ids = [];
        const turned = Object.assign({}, turns);
        const turn = rotating[0];
        for (const page of document?.pages ?? []) {
            const id = page[0];
            const key = id + "/" + page[3];
            const before = entries[id]?.[3];
            ids.push(id);
            pages[id] = page;
            if (turned[key] === undefined)
                turned[key] = (turned[id + "/" + before] ?? 0) + (before !== page[3] && turn?.pages.includes(id) ? turn.by : 0);
        }
        turns = turned;
        // Later moves are on their way and already shown.
        const waits = moving > 1 && ids.length === order.length && ids.every(id => entries[id]);
        const next = waits ? (dragging ? base : order) : ids;
        if (dragging) {
            base = next;
            dragged = dragged.filter(id => pages[id]);
            if (dragged.length > 0) {
                dragSlot = slotUnder(pointer, base.length);
                show(preview(dragSlot), pages, animated);
                return;
            }
            endDrag();
        }
        if (dropping && ids.some(id => !entries[id])) {
            dropping = false;
            dropAt = -1;
        }
        show(next, pages, animated);
    }

    function refresh(): void {
        const asking = !suspended && docId !== "" && flickable.height > 0;
        if (wantedDocument && (!asking || wantedDocument !== docId)) {
            Tiles.want(wantedDocument, "grid", 1, []);
            wantedDocument = "";
            lastWants = "";
        }
        if (!asking)
            return;
        const wanted = [...new Set(idsIn(rowRange(0), order).concat(idsIn(near, order)))].map(id => ({
                    "page": id,
                    "rev": entries[id][3],
                    "fit": pictureWidth
                }));
        const wants = wanted.map(entry => entry.page + "/" + entry.rev).sort().join(" ") + pictureWidth;
        if (wants === lastWants)
            return;
        lastWants = wants;
        wantedDocument = docId;
        Tiles.want(docId, "grid", 1, wanted);
    }

    function select(ids: var): void {
        const next = {};
        for (const id of ids)
            next[id] = true;
        selection = next;
    }

    function selectAll(): void {
        select(order);
    }

    function selectOnly(page: string): void {
        select(page === "" ? [] : [page]);
        current = page;
        anchor = page;
    }

    function toggle(page: string): void {
        const next = Object.assign({}, selection);
        if (next[page])
            delete next[page];
        else
            next[page] = true;
        selection = next;
        current = page;
        anchor = page;
    }

    function extendTo(page: string): void {
        const to = order.indexOf(page);
        const from = slots[anchor] === undefined ? to : order.indexOf(anchor);
        select(order.slice(Math.min(from, to), Math.max(from, to) + 1));
        current = page;
    }

    function click(page: string, modifiers: int): void {
        if (modifiers & Qt.ShiftModifier)
            extendTo(page);
        else if (modifiers & Qt.ControlModifier)
            toggle(page);
        else if (selected.length === 1 && selection[page] && selection !== opening)
            selection = {};
        else
            selectOnly(page);
        current = page;
    }

    function dismiss(): bool {
        if (dragging) {
            // the button is still down, and moving on would start again
            mouse.held = "";
            endDrag();
            show(base, entries, true);
            return true;
        }
        // nothing was chosen yet, so there is nothing to leave before the overview
        if (selected.length === 0 || selection === opening)
            return false;
        selection = {};
        return true;
    }

    function edit(op: var, done: var): void {
        const life = root.life;
        document.edit(op, answer => {
            if (life.over)
                return;
            done(answer);
            if (!answer.ok && answer.code !== "CANCELED")
                ToastService.show(answer.code === "LASTPAGE" ? I18n.tr("Can't delete every page", "why deleting isn't possible") : I18n.tr("Couldn't change the pages", "toast"));
        });
    }

    function rotate(by: int): void {
        rotatePages(selected, by);
    }

    function rotatePages(pages: var, by: int): void {
        if (pages.length === 0)
            return;
        rotating = rotating.concat({
            "pages": pages,
            "by": by
        });
        edit({
            "type": "pages.rotate",
            "pages": pages,
            "by": by
        }, () => rotating = rotating.slice(1));
    }

    function remove(): void {
        PageEdits.remove(document, selected, false);
    }

    // the selection, or else the page with the keyboard
    function targets(): var {
        return selected.length > 0 ? selected : current === "" ? [] : [current];
    }

    // selects new pages and brings them into view
    function showNew(ids: var): void {
        select(ids);
        current = ids[0];
        anchor = ids[0];
        reveal(ids[0]);
    }

    function act(what: string): void {
        const pages = targets();
        if (pages.length === 0)
            return;
        const after = pages[pages.length - 1];
        const life = root.life;
        const took = ids => {
            if (!life.over)
                root.showNew(ids);
        };
        switch (what) {
        case "cut":
            PageEdits.cut(document, pages);
            break;
        case "copy":
            PageEdits.copy(document, pages);
            break;
        case "paste":
            PageEdits.paste(document, after, took);
            break;
        case "duplicate":
            PageEdits.duplicate(document, pages, took);
            break;
        case "blank":
            inserter.blank(after);
            break;
        case "image":
            inserter.image(after);
            break;
        case "pdf":
            inserter.pdf(after);
            break;
        case "rotateLeft":
            rotatePages(pages, 270);
            break;
        case "rotateRight":
            rotatePages(pages, 90);
            break;
        case "delete":
            PageEdits.remove(document, pages, false);
            break;
        }
    }

    function zoomStep(direction: int, at: var): void {
        zoomTo(Logic.zoomedPercent(direction, SessionData.pageGridSize, {
            "width": area.width - 2 * margin,
            "columns": columns,
            "gap": gap,
            "pad": sidePadding,
            "base": Logic.boxSize(aspect, 100 * sizeFactor).width,
            "widest": tallest / aspect
        }), at);
    }

    // What is at that point of the view stays there, without one the current page if it is in view.
    function zoomTo(percent: int, at: var): void {
        if (percent === SessionData.pageGridSize || dragging || order.length === 0)
            return;
        let point = at;
        if (!point) {
            const slot = slots[current] ?? 0;
            const y = slotY(slot) + cellHeight / 2 - flickable.contentY;
            point = y > 0 && y < flickable.height ? Qt.point(slotX(slot) + cellWidth / 2, y) : Qt.point(area.width / 2, flickable.height / 2);
        }
        const slot = Logic.slotAt(point.x, point.y + flickable.contentY, root, order.length, I18n.isRtl);
        const part = (point.y + flickable.contentY - slotY(slot)) / cellHeight;
        flickable.stopMomentum();
        scrolling.stop();
        SessionData.pageGridSize = percent;
        heldSlot = slot;
        heldOffset = point.y - part * cellHeight;
        holdPlace();
    }

    function move(pages: var, at: int): void {
        const next = Logic.regroup(order, pages, at);
        if (next.every((id, slot) => id === order[slot]))
            return;
        show(next, entries, true);
        commit(pages);
    }

    function commit(pages: var): void {
        moving++;
        edit({
            "type": "pages.move",
            "pages": pages,
            "before": order[order.indexOf(pages[pages.length - 1]) + 1] ?? null
        }, () => {
            moving--;
            if (moving === 0)
                sync(true);
        });
    }

    function moveByKeys(step: int): void {
        if (selected.length === 0)
            selectOnly(current);
        const pages = selected;
        move(pages, Logic.stepped(order, pages, step));
        reveal(step < 0 ? pages[0] : pages[pages.length - 1]);
    }

    function slotUnder(point: point, count: int): int {
        return Logic.slotAt(point.x, point.y + flickable.contentY, root, count, I18n.isRtl);
    }

    function pageUnder(x: real, y: real): string {
        const slot = Logic.slotAt(x, y, root, dropAt < 0 ? order.length : order.length + 1, I18n.isRtl);
        const left = slotX(slot);
        const top = slotY(slot);
        if (slot === dropAt || x < left || x >= left + cellWidth || y < top || y >= top + cellHeight)
            return "";
        return order[dropAt >= 0 && slot > dropAt ? slot - 1 : slot];
    }

    function beginDrag(page: string): void {
        if (!selection[page])
            selectOnly(page);
        const held = {};
        for (const id of selected)
            held[id] = true;
        scrolling.stop();
        lead = page;
        base = order;
        dragSlot = -1;
        lifted = held;
        dragged = selected;
    }

    function preview(slot: int): var {
        const index = dropAt >= 0 && slot > dropAt ? slot - 1 : slot;
        const at = Math.max(0, index - Math.max(0, dragged.indexOf(lead)));
        return Logic.regroup(base, dragged, at);
    }

    function follow(): void {
        const slot = slotUnder(pointer, base.length);
        if (slot === dragSlot)
            return;
        dragSlot = slot;
        const next = preview(slot);
        if (next.some((id, slot) => id !== order[slot]))
            show(next, entries, true);
    }

    function endDrag(): void {
        dragged = [];
        lifted = {};
    }

    function drop(): void {
        const pages = dragged;
        const changed = order.some((id, slot) => id !== base[slot]);
        endDrag();
        current = lead;
        if (changed)
            commit(pages);
    }

    function makeRoom(point: point): void {
        pointer = point;
        const at = slotUnder(point, order.length + 1);
        if (at === dropAt)
            return;
        dropAt = at;
        show(order, entries, true);
    }

    function closeRoom(): void {
        if (dropAt < 0)
            return;
        dropping = false;
        dropAt = -1;
        show(order, entries, true);
    }

    function handleKey(event: var): void {
        const plain = event.modifiers & ~Qt.KeypadModifier;
        const steps = {
            [Qt.Key_Left]: I18n.isRtl ? 1 : -1,
            [Qt.Key_Right]: I18n.isRtl ? -1 : 1,
            [Qt.Key_Up]: -columns,
            [Qt.Key_Down]: columns
        };
        const step = steps[event.key];
        if (dragging) {
            event.accepted = true;
            return;
        }
        if (plain === Qt.AltModifier && step !== undefined) {
            keyboardUsed = true;
            moveByKeys(step);
            event.accepted = true;
            return;
        }
        if ((plain & ~Qt.ShiftModifier) !== 0)
            return;
        const at = Math.max(0, order.indexOf(current));
        const page = Math.max(1, Math.floor(flickable.height / (cellHeight + gap))) * columns;
        switch (event.key) {
        case Qt.Key_Left:
        case Qt.Key_Right:
        case Qt.Key_Up:
        case Qt.Key_Down:
            if (at + step >= 0 && at + step < order.length)
                walkTo(at + step, plain);
            break;
        case Qt.Key_PageUp:
            walkTo(at - page, plain);
            break;
        case Qt.Key_PageDown:
            walkTo(at + page, plain);
            break;
        case Qt.Key_Home:
            walkTo(0, plain);
            break;
        case Qt.Key_End:
            walkTo(order.length - 1, plain);
            break;
        case Qt.Key_Space:
            toggle(current);
            break;
        case Qt.Key_Return:
        case Qt.Key_Enter:
            pageActivated(current);
            break;
        case Qt.Key_Delete:
        case Qt.Key_Backspace:
            remove();
            break;
        case Qt.Key_Menu:
        case Qt.Key_F10:
            if (event.key === Qt.Key_F10 && plain !== Qt.ShiftModifier)
                return;
            openPageMenu(current, slotX(slots[current]) + cellWidth / 2, slotY(slots[current]) + cellHeight / 2 - flickable.contentY);
            break;
        default:
            return;
        }
        keyboardUsed = true;
        event.accepted = true;
    }

    function walkTo(index: int, modifiers: int): void {
        const page = order[Math.max(0, Math.min(order.length - 1, index))];
        if (modifiers & Qt.ShiftModifier)
            extendTo(page);
        else
            anchor = page;
        current = page;
        reveal(page);
    }

    // Not on the grid itself: that would give the focus back to the button that had it last.
    function focusPages(): void {
        pagesItem.forceActiveFocus();
    }

    function localFile(url: string): var {
        const path = AppPaths.fromUrl(url);
        return {
            "path": path || null,
            "name": AppPaths.baseName(path || url)
        };
    }

    function openPageMenu(page: string, x: real, y: real): void {
        if (!selection[page])
            selectOnly(page);
        pageMenu.openAt(x, y);
    }

    onDocIdChanged: {
        turns = {};
        rotating = [];
        sync(false);
    }
    onColumnsChanged: {
        if (placed)
            replace.restart();
    }
    onCellHeightChanged: {
        if (placed)
            replace.restart();
    }
    onSharpWidthChanged: {
        if (pictureWidth === 0)
            pictureWidth = sharpWidth;
        else
            sharpen.restart();
    }
    onSuspendedChanged: refresh()
    onNearChanged: {
        makeCells();
        refresh();
    }
    onPictureWidthChanged: refresh()
    Component.onCompleted: {
        pictureWidth = sharpWidth;
        sync(false);
        current = order[currentPage] ?? "";
        anchor = current;
        here = current;
        if (document?.editing && current !== "") {
            select([current]);
            opening = selection;
        }
        placed = false;
        showFirst();
        focusPages();
    }
    Component.onDestruction: {
        life.over = true;
        PageEdits.withdraw();
        if (wantedDocument)
            Tiles.want(wantedDocument, "grid", 1, []);
    }

    Connections {
        target: Inserts
        function onFinished(document, pages) {
            if (document !== root.document)
                return;
            if (root.dropping)
                root.closeRoom();
            if (pages.length === 0)
                return;
            root.showNew(pages);
        }
    }

    Connections {
        target: root.document
        function onPagesChanged() {
            root.sync(true);
        }
    }

    ListModel {
        id: made
    }

    FrameAnimation {
        running: root.filling
        onTriggered: root.makeCells()
    }

    // A timer rather than Qt.callLater, which would still run while the grid goes away.
    Timer {
        id: replace

        interval: 0
        onTriggered: root.holdPlace()
    }

    Timer {
        id: sharpen

        interval: Timing.settle
        onTriggered: root.pictureWidth = root.sharpWidth
    }

    Timer {
        id: settle

        interval: Style.expressiveDurations.expressiveDefaultSpatial
        onTriggered: {
            root.kept = {};
            root.makeCells();
        }
    }

    // As wide as the window from the start, below the sidebar while that slides away.
    Item {
        id: area

        anchors.top: parent.top
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        width: Math.max(root.width, root.Window.width)

        T.Control {
            id: pagesItem

            anchors.fill: parent
            focus: true
            focusPolicy: Qt.TabFocus
            Accessible.role: Accessible.List
            Accessible.name: I18n.tr("Pages", "accessible name of the page grid")
            onVisualFocusChanged: {
                if (visualFocus)
                    root.keyboardUsed = true;
            }
            Keys.onPressed: event => root.handleKey(event)

            DFlickable {
                id: flickable

                // more than its pages need while the view moves up to their end
                property real heldHeight: 0

                anchors.fill: parent
                contentWidth: width
                contentHeight: Math.max(root.fullHeight, heldHeight)
                // the window's resize edges are Style.spacingS wide and lie over everything, so the thumb stays further in
                verticalScrollBar.bottomPadding: Style.spacingS + Style.spacingXXS
                verticalScrollBar.transform: Translate {
                    x: (flickable.verticalScrollBar.x < flickable.width / 2 ? 1 : -1) * Style.spacingS
                }
                // the mouse drags pages, touch scrolls
                acceptedButtons: Qt.NoButton

                onContentYChanged: root.notePlace()
                onHeightChanged: {
                    root.showFirst();
                    root.refresh();
                }

                DAnim {
                    id: scrolling

                    target: flickable
                    property: "contentY"
                    duration: Style.expressiveDurations.normal
                    easing.bezierCurve: Style.expressiveCurves.emphasizedDecel
                    onFinished: flickable.heldHeight = 0
                }

                MouseArea {
                    id: mouse

                    property string held: ""
                    property point pressedAt: Qt.point(0, 0)

                    width: flickable.contentWidth
                    height: Math.max(flickable.contentHeight, flickable.height)
                    acceptedButtons: Qt.LeftButton | Qt.RightButton
                    hoverEnabled: true
                    cursorShape: root.dragging ? Qt.ClosedHandCursor : root.hovered !== "" ? Qt.PointingHandCursor : Qt.ArrowCursor

                    onExited: root.hovered = ""
                    onPressed: event => {
                        if (root.dragging || held !== "")
                            return;
                        root.focusPages();
                        root.keyboardUsed = false;
                        held = root.pageUnder(event.x, event.y);
                        pressedAt = Qt.point(event.x, event.y - flickable.contentY);
                        if (event.button !== Qt.RightButton || held === "")
                            return;
                        const at = mapToItem(area, event.x, event.y);
                        root.openPageMenu(held, at.x, at.y);
                        held = "";
                    }
                    onPositionChanged: event => {
                        root.hovered = root.dragging ? "" : root.pageUnder(event.x, event.y);
                        if (held === "" || !(event.buttons & Qt.LeftButton))
                            return;
                        const at = Qt.point(event.x, event.y - flickable.contentY);
                        root.pointer = at;
                        if (!root.dragging && Math.hypot(at.x - pressedAt.x, at.y - pressedAt.y) >= Application.styleHints.startDragDistance)
                            root.beginDrag(held);
                        if (root.dragging)
                            root.follow();
                    }
                    onReleased: event => {
                        if (event.button !== Qt.LeftButton)
                            return;
                        const page = held;
                        held = "";
                        if (root.dragging)
                            root.drop();
                        else if (page !== "" && root.pageUnder(event.x, event.y) === page)
                            root.click(page, event.modifiers);
                    }
                    onDoubleClicked: event => {
                        if (event.button === Qt.LeftButton && held !== "" && !(event.modifiers & (Qt.ShiftModifier | Qt.ControlModifier)))
                            root.pageActivated(held);
                        held = "";
                    }
                    onCanceled: {
                        held = "";
                        if (root.dragging)
                            root.dismiss();
                    }

                    WheelHandler {
                        acceptedDevices: PointerDevice.Mouse | PointerDevice.TouchPad
                        blocking: false
                        onWheel: event => {
                            scrolling.stop();
                            flickable.heldHeight = 0;
                            event.accepted = false;
                        }
                    }

                    WheelHandler {
                        acceptedDevices: PointerDevice.Mouse | PointerDevice.TouchPad
                        acceptedModifiers: Qt.ControlModifier
                        onWheel: event => {
                            const [steps, rest] = Logic.wheelSteps(root.wheelRest, event.angleDelta.y);
                            root.wheelRest = rest;
                            const at = Qt.point(event.x, event.y - flickable.contentY);
                            for (let i = 0; i < Math.abs(steps); i++)
                                root.zoomStep(Math.sign(steps), at);
                        }
                    }
                }

                Rectangle {
                    x: root.slotX(Math.max(0, root.dropAt))
                    y: root.slotY(Math.max(0, root.dropAt))
                    width: root.cellWidth
                    height: root.cellHeight
                    visible: root.dropAt >= 0
                    radius: Style.cornerRadiusL
                    color: Style.withAlpha(Style.primary, Style.stateLayerDrag)
                    border.width: Style.focusRingWidth
                    border.color: Style.primary

                    DIcon {
                        anchors.centerIn: parent
                        name: "add"
                        size: Style.iconSizeLarge
                        color: Style.primary
                    }
                }

                Repeater {
                    id: cells

                    model: made

                    PageCell {
                        required property string page

                        grid: root
                        pageId: page
                    }
                }
            }
        }

        FrameAnimation {
            readonly property real zone: Style.minimumTouchTargetSize
            readonly property real fastest: 1400
            readonly property real pull: {
                if (!root.dragging)
                    return 0;
                const above = zone - root.pointer.y;
                const below = root.pointer.y - (area.height - zone);
                return Math.max(-1, Math.min(1, (above > 0 ? -above : below > 0 ? below : 0) / zone));
            }
            readonly property real end: Math.max(0, root.fullHeight - flickable.height)

            running: pull < 0 && flickable.contentY > 0 || pull > 0 && flickable.contentY < end
            onTriggered: {
                flickable.contentY = Math.max(0, Math.min(end, flickable.contentY + pull * fastest * Math.min(frameTime, 0.05)));
                root.follow();
            }
        }

        DropArea {
            anchors.fill: parent
            keys: ["text/uri-list"]
            enabled: root.document !== null
            onPositionChanged: drag => root.makeRoom(Qt.point(drag.x, drag.y))
            onExited: {
                if (!root.dropping)
                    root.closeRoom();
            }
            onDropped: drop => {
                const files = drop.urls.map(url => root.localFile(url.toString()));
                const after = root.dropAt < 0 ? root.order[root.order.length - 1] : root.order[root.dropAt - 1] ?? null;
                if (files.some(file => file.path !== null))
                    drop.accept(Qt.CopyAction);
                root.dropping = true;
                Inserts.add(root.document, files, after, false);
            }
        }

        Item {
            id: ghost

            readonly property real sheetWidth: 96
            readonly property real sheetHeight: 136
            readonly property real tilt: 3
            readonly property real liftedFrom: 1.4
            readonly property var page: root.entries[root.lead] ?? null

            property real shown: root.dragging ? 1 : 0

            x: root.pointer.x
            y: root.pointer.y
            visible: root.dragging
            opacity: Math.max(0, Math.min(1, shown))
            scale: liftedFrom + (1 - liftedFrom) * shown
            rotation: tilt

            Behavior on shown {
                enabled: root.dragging && !Style.reduceMotion
                DAnim {
                    duration: Style.expressiveDurations.expressiveFastSpatial
                    easing.bezierCurve: Style.expressiveCurves.expressiveFastSpatial
                }
            }

            PagePaper {
                id: ghostSheet

                anchors.centerIn: parent
                docId: root.docId
                page: root.lead
                rev: ghost.page?.[3] ?? 0
                pageWidth: ghost.page?.[1] ?? 1
                pageHeight: ghost.page?.[2] ?? 1
                maximumWidth: ghost.sheetWidth
                maximumHeight: ghost.sheetHeight
                fit: root.pictureWidth
                elevation: Style.elevationLevel4
                turn: (before, after) => root.turnBetween(root.lead, before, after)
            }

            Rectangle {
                anchors.horizontalCenter: ghostSheet.right
                anchors.verticalCenter: ghostSheet.top
                width: Math.max(height, number.implicitWidth + 2 * Style.spacingS)
                height: Style.iconSize
                visible: root.dragged.length > 1
                radius: Style.fullRadius(width, height)
                color: Style.primary

                StyledText {
                    id: number

                    anchors.centerIn: parent
                    text: root.dragged.length
                    font.pixelSize: Style.fontSizeSmall
                    font.weight: Style.fontWeightMedium
                    color: Style.buttonText
                }
            }
        }

        PageDock {
            id: dock

            anchors.left: parent.left
            anchors.right: parent.right
            anchors.bottom: parent.bottom
            anchors.margins: Style.spacingL
            compact: root.compact
            selected: root.selected.length
            count: root.order.length
            busy: inserter.busy
            onCleared: {
                root.selection = {};
                root.focusPages();
            }
            onRotated: by => root.rotate(by)
            onRemoved: {
                root.remove();
                root.focusPages();
            }
            onInsertRequested: inserter.openMenu(insertButton)
        }

        PageInserter {
            id: inserter

            anchors.fill: parent
            document: root.document
            place: () => root.selected[root.selected.length - 1] ?? root.order[root.order.length - 1] ?? null
        }

        PageMenu {
            id: pageMenu

            document: root.document
            pages: root.selected
            keys: true
            onChosen: what => root.act(what)
        }
    }
}
