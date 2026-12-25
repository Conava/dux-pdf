pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets

Row {
    id: root

    property real lineWidth: 0

    signal picked(int width)

    spacing: Style.spacingXS

    Accessible.role: Accessible.Grouping
    Accessible.name: I18n.tr("Line width", "of a drawing")

    Repeater {
        model: SessionData.lineWidths

        DActionButton {
            id: choice

            required property int modelData
            readonly property bool chosen: root.lineWidth === modelData

            objectName: "width-" + modelData
            focusPolicy: Qt.TabFocus
            circular: !chosen
            backgroundColor: chosen ? Style.secondary : "transparent"
            iconColor: chosen ? Style.surface : Style.onSurface
            tooltipText: I18n.tr("%1 pt", "line width in points").arg(modelData)
            Accessible.role: Accessible.RadioButton
            Accessible.checkable: true
            Accessible.checked: chosen
            onClicked: root.picked(modelData)

            Rectangle {
                anchors.centerIn: parent
                width: Style.iconSizeMedium
                height: choice.modelData
                radius: Style.fullRadius(width, height)
                color: choice.iconColor
            }
        }
    }
}
