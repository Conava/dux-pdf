import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets

// Says that the file has a newer version than the one that is shown.
Rectangle {
    id: root

    property bool shown: false
    // the new version needs a password
    property bool locked: false
    property bool reloadEnabled: true
    // the height it takes from what lies beside it
    readonly property real reserve: shown ? implicitHeight : 0

    property real opening: shown ? 1 : 0

    signal reloadRequested
    signal dismissed

    implicitHeight: Math.max(Style.minimumTouchTargetSize, message.implicitHeight + 2 * Style.spacingS)
    height: implicitHeight
    color: Style.secondaryContainer
    opacity: opening
    visible: opening > 0
    enabled: shown
    Accessible.role: Accessible.AlertMessage
    Accessible.name: message.text

    Behavior on opening {
        enabled: !Style.reduceMotion
        DAnim {
            duration: Style.expressiveDurations.expressiveEffects
            easing.bezierCurve: Style.expressiveCurves.expressiveEffects
        }
    }

    // nothing below takes a click meant for the bar
    TapHandler {}

    DIcon {
        id: icon

        anchors.left: parent.left
        anchors.leftMargin: Style.spacingL
        anchors.verticalCenter: parent.verticalCenter
        name: "info"
        size: Style.iconSizeMedium
        color: Style.onSecondaryContainer
    }

    StyledText {
        id: message

        anchors.left: icon.right
        anchors.leftMargin: Style.spacingM
        anchors.right: reload.left
        anchors.rightMargin: Style.spacingS
        anchors.verticalCenter: parent.verticalCenter
        text: root.locked ? I18n.tr("This file was changed by another program. The new version needs a password.", "bar above the pages") : I18n.tr("This file was changed by another program.", "bar above the pages")
        color: Style.onSecondaryContainer
        font.pixelSize: Style.fontSizeMedium
        wrapMode: Text.Wrap
        horizontalAlignment: Text.AlignLeft
    }

    DButton {
        id: reload

        objectName: "changed-reload"
        anchors.right: dismiss.left
        anchors.rightMargin: Style.spacingXS
        anchors.verticalCenter: parent.verticalCenter
        variant: "text"
        enabled: root.reloadEnabled
        text: I18n.tr("Reload", "button that opens the new version of a file")
        textColor: Style.onSecondaryContainer
        onClicked: root.reloadRequested()
    }

    DActionButton {
        id: dismiss

        objectName: "changed-dismiss"
        anchors.right: parent.right
        anchors.rightMargin: Style.spacingS
        anchors.verticalCenter: parent.verticalCenter
        buttonSize: Style.buttonHeightS
        iconName: "close"
        iconColor: Style.onSecondaryContainer
        tooltipText: I18n.tr("Dismiss", "tooltip")
        onClicked: root.dismissed()
    }
}
