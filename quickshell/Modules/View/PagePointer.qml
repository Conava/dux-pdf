pragma ComponentBehavior: Bound

import QtQuick
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Services
import "../../Common/PageContent.js" as Content

// Lies below the pages, so what they show on top gets a press first. A drag with the hand is the view's own flick.
MouseArea {
    id: root

    required property var view
    required property bool moving

    readonly property bool hand: Documents.pointerTool === "hand"
    readonly property Selection selection: view.selection

    property var target: null
    readonly property var link: target?.link ?? null
    readonly property string address: link?.uri ?? ""

    property bool selecting: false
    property point pressedAt: Qt.point(0, 0)
    property real pressedTime: 0
    property int clicks: 0
    property var start: null

    // device pixels per second
    readonly property real slowest: 240
    readonly property real fastest: 4000
    readonly property real gain: 12
    readonly property real pullX: selecting ? pull(mouseX, width) : 0
    readonly property real pullY: selecting ? pull(mouseY, height) : 0

    function pull(at: real, size: real): real {
        // the last pixel counts as past the edge, since the pointer can't leave a window that fills the screen
        const past = at < 1 ? at - 1 : Math.max(0, at - size + 2);
        return past === 0 ? 0 : Math.sign(past) * Math.min(fastest, slowest + Math.abs(past) * gain);
    }

    function look(): void {
        if (!pressed)
            target = containsMouse ? view.thingAt(Qt.point(mouseX, mouseY)) : null;
    }

    function beyondClick(at: point): bool {
        return Math.hypot(at.x - pressedAt.x, at.y - pressedAt.y) >= Application.styleHints.startDragDistance;
    }

    function activate(at: point): void {
        const thing = view.thingAt(at);
        if (thing?.link) {
            view.emptyClicked();
            follow(thing.link);
        } else if (thing?.annot)
            view.annotationActivated(thing.annot.page, thing.annot.id);
        else
            view.emptyClicked();
    }

    function follow(link: var): void {
        if (link.page)
            view.scrollToPage(link.page, link.y ?? 0);
        else if (Content.openable(link.uri))
            Qt.openUrlExternally(link.uri);
    }

    objectName: "pagePointer"
    hoverEnabled: true
    acceptedButtons: Qt.LeftButton
    cursorShape: {
        if (moving)
            return Qt.ClosedHandCursor;
        if (selection.held)
            return Qt.IBeamCursor;
        if (link || target?.annot)
            return Qt.PointingHandCursor;
        if (hand)
            return pressed ? Qt.ClosedHandCursor : Qt.OpenHandCursor;
        return target?.text ? Qt.IBeamCursor : Qt.ArrowCursor;
    }

    onContainsMouseChanged: look()
    onPressed: mouse => {
        view.forceActiveFocus(Qt.MouseFocusReason);
        const at = Qt.point(mouse.x, mouse.y);
        const now = Date.now();
        clicks = now - pressedTime < Application.styleHints.mouseDoubleClickInterval && !beyondClick(at) ? clicks % 3 + 1 : 1;
        pressedAt = at;
        pressedTime = now;
        // a finger scrolls with either tool
        if (hand || mouse.source !== Qt.MouseEventNotSynthesized)
            return;
        // a press that catches gliding pages does nothing else
        if (view.halt())
            clicks = 0;
        start = view.placeNear(at);
        selecting = start !== null;
        if (!selecting)
            return;
        if (mouse.modifiers & Qt.ShiftModifier && selection.range) {
            clicks = 0;
            selection.extend(start);
        } else if (clicks > 1) {
            selection.begin(start, clicks === 2 ? "word" : "line");
        } else {
            selection.clear();
        }
    }
    onPositionChanged: mouse => {
        if (!pressed) {
            look();
            return;
        }
        if (!selecting)
            return;
        const at = Qt.point(mouse.x, mouse.y);
        if (!selection.held) {
            if (!beyondClick(at))
                return;
            view.emptyClicked();
            selection.begin(start, "char");
        }
        selection.extend(view.placeNear(at));
    }
    onReleased: mouse => {
        selecting = false;
        if (selection.held)
            selection.finish();
        else if (clicks === 1 && !beyondClick(Qt.point(mouse.x, mouse.y)))
            activate(Qt.point(mouse.x, mouse.y));
        look();
    }
    onCanceled: {
        selecting = false;
        selection.finish();
    }

    Connections {
        target: root.view
        function onRestingChanged() {
            if (root.view.resting)
                root.look();
        }
        function onContentRead() {
            root.look();
        }
    }

    FrameAnimation {
        running: root.selection.held && (root.pullX !== 0 || root.pullY !== 0)
        onTriggered: {
            root.view.scrollTo(root.view.scrollX + root.pullX * frameTime, root.view.scrollY + root.pullY * frameTime);
            root.selection.extend(root.view.placeNear(Qt.point(root.mouseX, root.mouseY)));
        }
    }

    Item {
        id: spot

        readonly property point corner: root.link ? root.view.mapFromPage(root.target.page, Qt.point(root.link.rect[0], root.link.rect[1])) : Qt.point(0, 0)
        readonly property real toView: root.view.pageScale / root.view.pixelRatio

        x: corner.x
        y: corner.y
        width: root.link ? root.link.rect[2] * toView : 0
        height: root.link ? root.link.rect[3] * toView : 0
    }

    DTooltipHost {
        id: tooltip

        objectName: "linkTarget"
        readonly property bool wanted: root.link !== null && root.view.resting && !root.pressed && !root.moving

        target: spot
        multiline: true
        text: root.address ? Content.shownAddress(root.address) : (root.link ? I18n.tr("Page %1", "tooltip of a link to a page").arg((root.view.indexById[root.link.page] ?? 0) + 1) : "")
        // later, because the text of a new link isn't set yet
        onWantedChanged: wanted ? Qt.callLater(() => tooltip.wanted && tooltip.showNow()) : dismiss()
    }
}
