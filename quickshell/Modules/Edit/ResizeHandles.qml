pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Common

Item {
    id: root

    // the way of the pointer is measured here, because the handles move with it
    required property Item page
    required property real line

    signal grabbed(string edges)
    signal dragged(real dx, real dy)
    signal released
    signal canceled

    Repeater {
        model: ["nw", "n", "ne", "e", "se", "s", "sw", "w"]

        MouseArea {
            id: handle

            required property string modelData
            readonly property real side: Style.spacingS
            property point pressedAt: Qt.point(0, 0)

            objectName: "handle-" + modelData
            x: (modelData.includes("w") ? 0 : modelData.includes("e") ? root.width : root.width / 2) - width / 2
            y: (modelData.includes("n") ? 0 : modelData.includes("s") ? root.height : root.height / 2) - height / 2
            width: 2 * side
            height: 2 * side
            // on a small frame those in the middle would cover what is in it
            visible: pressed || (["n", "s"].includes(modelData) ? root.height : ["e", "w"].includes(modelData) ? root.width : Infinity) >= 3 * side
            preventStealing: true
            cursorShape: ({
                    "n": Qt.SizeVerCursor,
                    "s": Qt.SizeVerCursor,
                    "e": Qt.SizeHorCursor,
                    "w": Qt.SizeHorCursor,
                    "nw": Qt.SizeFDiagCursor,
                    "se": Qt.SizeFDiagCursor
                })[modelData] ?? Qt.SizeBDiagCursor

            containmentMask: QtObject {
                // all of a tiny frame would be handles
                function contains(point: point): bool {
                    const x = handle.x + point.x;
                    const y = handle.y + point.y;
                    const middle = x > root.width / 4 && x < root.width * 3 / 4 && y > root.height / 4 && y < root.height * 3 / 4;
                    return !middle && point.x >= 0 && point.y >= 0 && point.x <= handle.width && point.y <= handle.height;
                }
            }

            onPressed: mouse => {
                pressedAt = mapToItem(root.page, mouse.x, mouse.y);
                root.grabbed(modelData);
            }
            onPositionChanged: mouse => {
                const at = mapToItem(root.page, mouse.x, mouse.y);
                root.dragged(at.x - pressedAt.x, at.y - pressedAt.y);
            }
            onReleased: root.released()
            onCanceled: root.canceled()

            Rectangle {
                anchors.centerIn: parent
                width: handle.side
                height: handle.side
                radius: Style.cornerRadiusXXS
                color: AnnotationKinds.paper
                border.width: root.line
                border.color: AnnotationKinds.accent
            }
        }
    }
}
