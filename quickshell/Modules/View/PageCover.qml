pragma ComponentBehavior: Bound

import QtQuick
import qs.DCommon.Common

// Shows the pages as they were while those of a new version are drawn, which would be white until then.
Loader {
    id: root

    required property var view
    required property Item pages

    readonly property int longest: Timing.settleLong
    // a window that isn't drawn at the moment gives no picture
    readonly property int patience: Timing.settleShort
    // in whole device pixels, or the picture would be blurred
    readonly property size area: Qt.size(Math.ceil(pages.width * view.pixelRatio), Math.ceil(pages.height * view.pixelRatio))

    property bool shown: false
    property bool taken: false
    property var waiting: null
    property string takenAt: ""
    property real shownAt: 0

    function where(): string {
        return [view.scrollX, view.scrollY, view.pageScale, area].join();
    }

    // then comes with the picture, or without one after a moment.
    function capture(then: var): void {
        drop();
        waiting = then;
        if (view.suspended) {
            goOn();
            return;
        }
        takenAt = where();
        active = true;
        late.restart();
    }

    function goOn(): void {
        late.stop();
        const then = waiting;
        waiting = null;
        then?.();
    }

    function show(): void {
        if (!taken || takenAt !== where()) {
            drop();
            return;
        }
        shownAt = Date.now();
        shown = true;
    }

    function drop(): void {
        active = false;
        shown = false;
        taken = false;
    }

    active: false
    // It is only drawn as part of the scene, so until it is needed it lies outside the view.
    x: shown ? pages.x : -2 * width
    y: pages.y

    sourceComponent: ShaderEffectSource {
        width: root.area.width / root.view.pixelRatio
        height: root.area.height / root.view.pixelRatio
        sourceItem: root.pages
        sourceRect: Qt.rect(0, 0, width, height)
        textureSize: root.area
        live: false
        smooth: false
        onScheduledUpdateCompleted: {
            root.taken = true;
            root.goOn();
        }
    }

    Timer {
        id: late

        interval: root.patience
        onTriggered: root.goOn()
    }

    FrameAnimation {
        running: root.shown
        onTriggered: {
            if (root.view.suspended || root.view.drawn() || Date.now() - root.shownAt >= root.longest)
                root.drop();
        }
    }
}
