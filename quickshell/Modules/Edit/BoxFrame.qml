import QtQuick
import qs.Common
import "EditLogic.js" as Logic

Rectangle {
    id: root

    property string fill: ""
    property color lineColor
    property real lineWidth: 0
    property real corners: 0
    property real padding: 0
    property bool cover: false
    required property real toView

    anchors.fill: parent
    // the middle of the line lies on the background's edge, as in the file
    // a cover also hides the soft edge of the one below
    anchors.margins: -(padding + lineWidth / 2) * toView - (cover ? 1 : 0)
    visible: cover || fill !== "" || lineWidth > 0
    color: cover ? AnnotationKinds.paper : fill || "transparent"
    border.width: cover ? 0 : lineWidth * toView
    border.color: lineColor
    border.pixelAligned: false
    radius: cover ? 0 : Logic.frameRadius(corners, lineWidth, width / toView - lineWidth, height / toView - lineWidth) * toView
}
