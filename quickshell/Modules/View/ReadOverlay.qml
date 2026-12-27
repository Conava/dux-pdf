pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.DCommon.Common
import "../../Common/PageContent.js" as Content

Item {
    id: root

    required property var view
    required property string pageId

    readonly property int rev: view.document?.pages[view.indexById[pageId] ?? -1]?.[3] ?? 0
    // with everything selected also before the page comes into view, which has to be marked by then
    readonly property bool wanted: view.selection.everything ? !view.suspended : view.resting && view.inView(pageId)

    property var links: []
    property var annots: []
    property var fields: []
    property bool known: false
    property bool current: false
    property var lines: []
    property string text: ""
    property bool stale: true
    // unique among all overlays a page ever had
    property int reading: 0
    property int tries: 0
    readonly property int maximumTries: 3

    readonly property var selected: view.selection.everything ? lines : view.selection.quads[pageId] ?? []
    readonly property var matches: view.matches[pageId] ?? []
    readonly property var match: view.currentMatch?.page === pageId ? view.currentMatch.quads : []

    function read(): void {
        if (!wanted || !stale || tries >= maximumTries)
            return;
        stale = false;
        tries++;
        reading = ++view.lastReading;
        view.readPage(pageId, reading);
    }

    function reload(): void {
        stale = true;
        current = false;
        tries = 0;
        Qt.callLater(read);
    }

    component Mark: Rectangle {
        required property var quad
        property real reach: 0
        readonly property real toView: root.view.pageScale / root.view.pixelRatio

        x: (quad[0] + quad[6]) / 2 * toView - width / 2
        y: (quad[1] + quad[7]) / 2 * toView - height / 2
        width: Math.hypot(quad[2] - quad[0], quad[3] - quad[1]) * toView + 2 * reach
        height: Math.hypot(quad[4] - quad[0], quad[5] - quad[1]) * toView + 2 * reach
        rotation: Math.atan2(quad[3] - quad[1], quad[2] - quad[0]) * 180 / Math.PI
    }

    component Marks: Repeater {
        id: marks

        property var quads: []
        property color fill

        // by position, so a selection that grows keeps the items it has
        model: ScriptModel {
            values: marks.quads.map((quad, i) => i)
        }

        Mark {
            required property int modelData

            quad: marks.quads[modelData] ?? [0, 0, 0, 0, 0, 0, 0, 0]
            color: marks.fill
        }
    }

    Accessible.role: Accessible.StaticText
    Accessible.name: text
    Accessible.ignored: text === ""

    onWantedChanged: read()
    onRevChanged: reload()
    Component.onCompleted: {
        view.overlays[pageId] = root;
        read();
    }
    Component.onDestruction: {
        if (view.overlays[pageId] === root)
            delete view.overlays[pageId];
    }

    Marks {
        quads: root.matches
        fill: root.view.matchColor
    }

    Marks {
        quads: Content.apart(root.selected)
        fill: root.view.selectionColor
    }

    Repeater {
        model: root.match

        Mark {
            required property var modelData

            quad: modelData
            reach: Style.spacingXXS
            radius: Style.cornerRadiusXXS
            color: root.view.currentMatchColor
            border.width: Style.focusRingWidth
            border.color: AnnotationKinds.ink

            DAnim on scale {
                // not for a match that only comes back into view
                running: !Style.reduceMotion && Date.now() - root.view.matchShownAt < duration
                from: 1.5
                to: 1
                duration: Style.expressiveDurations.expressiveFastSpatial
                easing.bezierCurve: Style.expressiveCurves.expressiveFastSpatial
            }
        }
    }
}
