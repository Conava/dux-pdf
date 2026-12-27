pragma ComponentBehavior: Bound

import QtQuick

// Lines of text with a part blacked out, which the icon font has no glyph for.
// Drawn on the font's 24 unit grid, in its stroke width.
Item {
    id: root

    property color color
    property real size: 20
    readonly property real unit: size / 24

    implicitWidth: size
    implicitHeight: size

    Repeater {
        model: [[3, 4, 18, 2], [3, 11, 4, 2], [9, 8.5, 12, 7], [3, 18, 13, 2]]

        Rectangle {
            required property var modelData

            x: modelData[0] * root.unit
            y: modelData[1] * root.unit
            width: modelData[2] * root.unit
            height: modelData[3] * root.unit
            radius: Math.min(height / 2, 1.5 * root.unit)
            color: root.color
            antialiasing: true
        }
    }
}
