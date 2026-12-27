import QtQuick
import "EditLogic.js" as Logic

// The line of a callout and what is at its tip.
Item {
    id: root

    required property var annot
    required property var box
    property bool asDrawn: false
    property color color
    property color fill: "transparent"
    property real lineWidth: 1
    required property real toView

    InkPiece {
        path: Logic.calloutPath(root.annot, root.box, root.asDrawn)
        color: root.color
        lineWidth: root.lineWidth
        toView: root.toView
    }

    InkPiece {
        path: Logic.endingPath(root.annot, root.box)
        color: root.color
        fill: root.fill
        lineWidth: root.lineWidth
        toView: root.toView
    }
}
