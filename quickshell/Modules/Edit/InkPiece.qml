import QtQuick
import QtQuick.Shapes

Shape {
    id: root

    property alias path: svg.path
    property alias color: line.strokeColor
    property alias fill: line.fillColor
    property real lineWidth: 1
    required property real toView

    preferredRendererType: Shape.CurveRenderer

    ShapePath {
        id: line

        scale: Qt.size(root.toView, root.toView)
        strokeWidth: root.lineWidth * root.toView
        fillColor: "transparent"
        capStyle: ShapePath.RoundCap
        joinStyle: ShapePath.RoundJoin

        PathSvg {
            id: svg
        }
    }
}
