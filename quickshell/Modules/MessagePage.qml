import QtQuick
import qs.DCommon.Common
import qs.DCommon.Widgets

Item {
    id: root

    property string iconName: ""
    property string title: ""
    property string detail: ""
    property real contentWidth: Style.fieldDefaultWidth * 1.5
    default property alias controls: extra.data

    readonly property real tileSize: Style.minimumTouchTargetSize * 2

    Column {
        anchors.centerIn: parent
        width: Math.min(root.contentWidth, root.width - Style.spacingXL * 2)
        spacing: Style.spacingL

        Rectangle {
            anchors.horizontalCenter: parent.horizontalCenter
            width: root.tileSize
            height: root.tileSize
            radius: Style.cornerRadiusXL
            color: Style.secondaryContainer

            DIcon {
                anchors.centerIn: parent
                name: root.iconName
                size: Style.iconSizeLarge
                filled: true
                color: Style.onSecondaryContainer
            }
        }

        Column {
            width: parent.width
            spacing: Style.spacingS

            StyledText {
                width: parent.width
                text: root.title
                font.pixelSize: Style.fontSizeXLarge
                color: Style.onSurface
                horizontalAlignment: Text.AlignHCenter
                wrapMode: Text.Wrap
                Accessible.role: Accessible.Heading
            }

            StyledText {
                width: parent.width
                visible: text !== ""
                text: root.detail
                textFormat: Text.PlainText
                font.pixelSize: Style.fontSizeMedium
                color: Style.onSurfaceVariant
                horizontalAlignment: Text.AlignHCenter
                wrapMode: Text.WrapAtWordBoundaryOrAnywhere
            }
        }

        Column {
            id: extra

            width: parent.width
            spacing: Style.spacingL
        }
    }
}
