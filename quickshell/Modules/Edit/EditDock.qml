pragma ComponentBehavior: Bound

import QtQuick
import qs.DCommon.Common
import qs.Modules.Edit
import qs.Modules.View
import qs.Widgets

Item {
    id: root

    property PageView view: null
    property bool shown: false
    // something that lies above the right end of the bar and comes and goes with it
    property Component above: null
    readonly property real reserve: shown ? pill.height + margin + Style.spacingM + (extra.item ? extra.height + Style.spacingS : 0) : 0
    readonly property real margin: Style.spacingL
    property real barX: Math.round((width - pill.width) / 2)
    readonly property alias bar: pill
    default property alias content: pill.content

    property bool entered: false
    readonly property rect typed: {
        const page = EditState.typing?.page;
        if (!page || !view || view.indexById[page] === undefined)
            return Qt.rect(0, 0, 0, 0);
        const [x, y, width, height] = EditState.typedBox;
        const toView = view.pageScale / view.pixelRatio;
        const corner = view.mapFromPage(page, Qt.point(x, y));
        const warning = EditState.typedMissing === "" ? 0 : Style.buttonHeightXS;
        return Qt.rect(corner.x, corner.y, width * toView, height * toView + warning);
    }
    readonly property bool inTheWay: typed.width > 0 && typed.bottom > pill.restingY - Style.spacingS && typed.top < pill.restingY + pill.height && typed.right > pill.x && typed.left < pill.x + pill.width

    signal gone

    function clearTyped(): void {
        if (typed.width <= 0 || !shown)
            return;
        const over = typed.bottom + Style.spacingM - pill.restingY;
        const room = typed.top - Style.spacingM;
        if (over > 0 && room > 0)
            view.scrollTo(view.scrollX, view.scrollY + Math.min(over, room) * view.pixelRatio);
    }

    onShownChanged: {
        entered = shown;
        Qt.callLater(clearTyped);
        if (!shown && (Style.reduceMotion || pill.risen === 0))
            gone();
    }
    Component.onCompleted: {
        entered = shown;
        Qt.callLater(clearTyped);
    }

    Connections {
        target: EditState
        function onTypedBoxChanged() {
            Qt.callLater(root.clearTyped);
        }
        function onTypedMissingChanged() {
            Qt.callLater(root.clearTyped);
        }
    }

    Loader {
        id: extra

        x: pill.x + pill.width - width
        y: pill.y - height - Style.spacingS
        width: (item as Item)?.implicitWidth ?? 0
        height: (item as Item)?.implicitHeight ?? 0
        opacity: pill.opacity
        visible: pill.visible
        enabled: pill.enabled
        sourceComponent: root.above
    }

    FloatingToolbar {
        id: pill

        readonly property real restingY: root.height - height - root.margin
        property real risen: root.entered && !root.inTheWay ? 1 : 0

        x: root.barX
        y: restingY + (1 - risen) * (height + root.margin)
        width: implicitWidth
        height: implicitHeight
        opacity: Math.max(0, Math.min(1, risen))
        visible: risen > 0
        enabled: root.shown && !root.inTheWay

        Behavior on risen {
            enabled: !Style.reduceMotion
            DAnim {
                duration: root.shown && !root.inTheWay ? Style.expressiveDurations.expressiveFastSpatial : Style.expressiveDurations.expressiveEffects
                easing.bezierCurve: root.shown && !root.inTheWay ? Style.expressiveCurves.expressiveFastSpatial : Style.expressiveCurves.emphasizedAccel
                onRunningChanged: {
                    if (!running && !root.shown)
                        root.gone();
                }
            }
        }
    }
}
