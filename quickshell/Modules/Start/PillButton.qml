import QtQuick
import qs.DCommon.Common
import qs.DCommon.Widgets

// A button with a label, flat, in the height of an icon button.
StyledButton {
    id: root

    property string iconName: ""
    property bool filled: false
    property bool iconOnly: false
    readonly property color contentColor: filled ? Style.onPrimary : Style.onSecondaryContainer

    implicitHeight: Style.buttonHeightS
    implicitWidth: iconOnly ? Style.buttonHeightS : content.implicitWidth + Style.spacingL * 2
    radius: Style.cornerRadiusFull
    color: filled ? Style.primary : Style.secondaryContainer
    Accessible.name: text

    StateLayer {
        control: root
        stateColor: root.contentColor
        cornerRadius: root.height / 2
        tooltipText: root.iconOnly ? root.text : null
    }

    FocusRing {
        visible: root.visualFocus
    }

    Row {
        id: content

        anchors.centerIn: parent
        spacing: Style.spacingS

        DIcon {
            anchors.verticalCenter: parent.verticalCenter
            visible: root.iconName !== ""
            name: root.iconName
            size: Style.iconSizeMedium
            color: root.contentColor
        }

        StyledText {
            anchors.verticalCenter: parent.verticalCenter
            visible: !root.iconOnly
            text: root.text
            font.pixelSize: Style.fontSizeMedium
            font.weight: Style.fontWeightMedium
            color: root.contentColor
        }
    }
}
