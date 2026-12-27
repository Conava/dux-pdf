pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Shapes
import qs.Common
import "EditLogic.js" as Logic

Rectangle {
    id: root

    property string fill: ""
    property color lineColor
    property real lineWidth: 0
    property real corners: 0
    property real padding: 0
    property var dash: []
    property real cloud: 0
    property bool cover: false
    required property real toView

    anchors.fill: parent
    readonly property bool cloudy: cloud > 0
    readonly property bool dashed: !cover && !cloudy && lineWidth > 0 && dash.length > 0

    // the middle of the line lies on the background's edge, as in the file
    // a cover also hides the soft edge of the one below
    anchors.margins: -(padding + lineWidth / 2) * toView - (cover ? 1 : 0)
    visible: cover || fill !== "" || lineWidth > 0
    color: cloudy ? "transparent" : cover ? AnnotationKinds.paper : dashed ? "transparent" : fill || "transparent"
    border.width: cover || dashed || cloudy ? 0 : lineWidth * toView
    border.color: lineColor
    border.pixelAligned: false
    radius: cover ? 0 : Logic.frameRadius(corners, lineWidth, width / toView - lineWidth, height / toView - lineWidth) * toView

    Loader {
        id: outline

        readonly property real line: root.lineWidth * root.toView

        anchors.fill: parent
        active: root.dashed
        sourceComponent: Shape {
            preferredRendererType: Shape.CurveRenderer

            ShapePath {
                strokeWidth: outline.line
                strokeColor: root.lineColor
                strokeStyle: ShapePath.DashLine
                dashPattern: root.dash.map(length => length / root.lineWidth)
                capStyle: ShapePath.FlatCap
                joinStyle: ShapePath.MiterJoin
                fillColor: root.fill || "transparent"

                PathRectangle {
                    x: outline.line / 2
                    y: outline.line / 2
                    width: root.width - outline.line
                    height: root.height - outline.line
                    radius: Math.max(0, root.radius - outline.line / 2)
                }
            }
        }
    }

    Loader {
        id: puffs

        readonly property real edge: root.cover ? 1 : 0

        anchors.fill: parent
        anchors.margins: edge
        active: root.cloudy
        sourceComponent: Shape {
            preferredRendererType: Shape.CurveRenderer

            ShapePath {
                id: puff

                readonly property real line: root.lineWidth

                scale: Qt.size(root.toView, root.toView)
                strokeWidth: root.cover ? (line + 2 / root.toView) * root.toView : line > 0 ? line * root.toView : -1
                strokeColor: root.cover ? AnnotationKinds.paper : root.lineColor
                strokeStyle: root.dash.length > 0 && !root.cover ? ShapePath.DashLine : ShapePath.SolidLine
                dashPattern: root.dash.map(length => length / Math.max(line, 0.1))
                joinStyle: ShapePath.RoundJoin
                fillColor: root.cover ? AnnotationKinds.paper : root.fill || "transparent"

                PathSvg {
                    path: Logic.cloudPath([puff.line / 2, puff.line / 2, puffs.width / root.toView - puff.line, puffs.height / root.toView - puff.line], root.cloud, puff.line)
                }
            }
        }
    }
}
