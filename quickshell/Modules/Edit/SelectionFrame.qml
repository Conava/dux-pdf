pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Shapes
import qs.Common
import qs.DCommon.Common
import qs.Modules.Edit
import "EditLogic.js" as Logic

Item {
    id: root

    required property var annot
    required property real toView
    required property Item page

    readonly property bool resizable: annot.can.resize && ["select", "textbox"].includes(EditState.tool)
    // the border of a text box shows inside of it
    readonly property real reach: {
        const own = Logic.frameReach(annot) * toView;
        return annot.kind !== "textbox" || own > 0 ? own + Style.spacingXS : Style.spacingXXS;
    }
    readonly property real line: 1.5
    readonly property var box: {
        const held = EditState.held?.id === annot.id ? EditState.held : null;
        const rect = held && EditState.heldBox ? EditState.heldBox : annot.rect;
        const move = held && !EditState.heldBox ? [EditState.heldX, EditState.heldY] : [0, 0];
        const turns = annot.turns ?? 0;
        const text = annot.kind === "textbox" && EditState.layout.ready ? EditState.layout.height : 0;
        const [x, y, width, height] = text > Logic.textHeight(rect, turns) ? Logic.fitted(rect, text, turns, ...EditState.sizeOf(annot.page)) : rect;
        return [x + move[0], y + move[1], width, height];
    }

    x: box[0] * toView - reach
    y: box[1] * toView - reach
    width: box[2] * toView + 2 * reach
    height: box[3] * toView + 2 * reach

    Accessible.role: Accessible.Graphic
    Accessible.name: AnnotationKinds.title(annot)
    Accessible.description: annot.text
    Accessible.selected: true

    ParallelAnimation {
        running: !Style.reduceMotion

        DAnim {
            target: root
            property: "scale"
            from: 1.06
            to: 1
            duration: Style.expressiveDurations.expressiveFastSpatial
            easing.bezierCurve: Style.expressiveCurves.expressiveFastSpatial
        }
        DAnim {
            target: root
            property: "opacity"
            from: 0
            to: 1
            duration: Style.expressiveDurations.expressiveFastEffects
            easing.bezierCurve: Style.expressiveCurves.expressiveFastEffects
        }
    }

    Rectangle {
        anchors.fill: parent
        visible: root.resizable
        color: "transparent"
        border.width: root.line
        border.color: AnnotationKinds.accent
    }

    Shape {
        anchors.fill: parent
        visible: !root.resizable

        ShapePath {
            strokeWidth: root.line
            strokeColor: AnnotationKinds.accent
            strokeStyle: ShapePath.DashLine
            dashPattern: [3, 2]
            fillColor: "transparent"

            PathRectangle {
                width: root.width
                height: root.height
                radius: Style.cornerRadiusXXS
            }
        }
    }

    Loader {
        anchors.fill: parent
        active: root.resizable
        sourceComponent: ResizeHandles {
            page: root.page
            line: root.line
            onGrabbed: edges => EditState.hold(EditState.chosen, edges)
            onDragged: (dx, dy) => EditState.drag(dx / root.toView, dy / root.toView)
            onReleased: EditState.letGo()
            onCanceled: EditState.held = null
        }
    }
}
