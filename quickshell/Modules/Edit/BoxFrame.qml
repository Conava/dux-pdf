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
    property bool cover: false
    required property real toView

    anchors.fill: parent
    readonly property bool dashed: !cover && lineWidth > 0 && dash.length > 0

    // the middle of the line lies on the background's edge, as in the file
    // a cover also hides the soft edge of the one below
    anchors.margins: -(padding + lineWidth / 2) * toView - (cover ? 1 : 0)
    visible: cover || fill !== "" || lineWidth > 0
    color: cover ? AnnotationKinds.paper : dashed ? "transparent" : fill || "transparent"
    border.width: cover || dashed ? 0 : lineWidth * toView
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
}
