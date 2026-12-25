import QtQuick
import qs.DCommon.Common

// Lies inside the row, so the list doesn't clip it.
Rectangle {
    anchors.fill: parent
    color: "transparent"
    border.width: Style.focusRingWidth
    border.color: Style.focusRingColor
}
