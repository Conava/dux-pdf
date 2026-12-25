pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets

Row {
    id: root

    property string color: ""
    property string kind: ""
    property var colors: AnnotationKinds.colorsFor(kind)

    signal picked(string color)

    spacing: colors.length > 6 ? Style.spacingXXS : Style.spacingXS

    Accessible.role: Accessible.Grouping
    Accessible.name: I18n.tr("Color", "annotation color")

    Repeater {
        model: root.colors

        DActionButton {
            id: swatch

            required property var modelData
            readonly property bool none: modelData.color === ""
            readonly property bool chosen: root.color.toLowerCase() === modelData.color

            objectName: "color-" + modelData.color
            focusPolicy: Qt.TabFocus
            circular: !chosen
            backgroundColor: !none ? modelData.color : chosen ? Style.secondaryContainer : "transparent"
            border.width: Style.outlineWidth
            border.color: Style.outline
            iconName: chosen && !none ? "check" : ""
            iconSize: Style.iconSizeSmall
            iconColor: none ? Style.onSurfaceVariant : AnnotationKinds.on(modelData.color)
            tooltipText: modelData.name
            Accessible.role: Accessible.RadioButton
            Accessible.checkable: true
            Accessible.checked: chosen
            onClicked: root.picked(modelData.color)

            Rectangle {
                anchors.centerIn: parent
                visible: swatch.none
                width: Style.iconSize
                height: 1.5
                radius: height / 2
                rotation: -45
                color: swatch.iconColor
            }
        }
    }
}
