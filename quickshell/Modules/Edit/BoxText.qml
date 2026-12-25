pragma ComponentBehavior: Bound

import QtQuick
import qs.DCommon.Common
import qs.DCommon.Widgets

// Laid out large and scaled down: fonts only come in whole pixels, so lines would break elsewhere at every zoom.
Item {
    id: root

    property alias text: edit.text
    property alias input: edit
    property bool editable: false
    property string family: ""
    property real fontSize: 12
    property color ink
    required property real toView
    // quarter turns; the area is that of the box as the page shows it
    property int turns: 0
    property real areaWidth: 0
    property real areaHeight: 0

    x: (areaWidth - width) / 2
    y: (areaHeight - height) / 2
    width: turns % 2 ? areaHeight : areaWidth
    height: turns % 2 ? areaWidth : areaHeight
    rotation: 90 * turns

    readonly property real enlargement: 8
    readonly property real perPoint: edit.font.pixelSize / fontSize
    readonly property real textHeight: edit.contentHeight / perPoint

    TextEdit {
        id: edit

        width: root.width / root.toView * root.perPoint
        scale: root.toView / root.perPoint
        transformOrigin: Item.TopLeft
        enabled: root.editable
        readOnly: !root.editable
        selectByMouse: true
        textFormat: TextEdit.PlainText
        wrapMode: TextEdit.Wrap
        font.family: root.family || Style.fontFamily
        font.pixelSize: Math.max(1, Math.round(root.fontSize * root.enlargement))
        font.hintingPreference: Font.PreferNoHinting
        color: root.ink
        selectionColor: Style.withAlpha(root.ink, 0.3)
        selectedTextColor: root.ink

        cursorDelegate: DTextCursor {
            readonly property int at: edit.cursorPosition

            width: 2 / edit.scale
            color: root.ink
            shown: edit.cursorVisible
            onAtChanged: resetBlink()
        }
    }
}
