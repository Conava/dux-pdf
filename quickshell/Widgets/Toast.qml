import QtQuick
import qs.DCommon.Common
import qs.DCommon.Widgets

Item {
    id: root

    property string message: ""
    property string actionLabel: ""
    property bool shown: false
    property real progress: -1
    property real maximumWidth: parent ? parent.width - Style.spacingL * 2 : implicitWidth

    signal actionTriggered
    signal actionShown

    readonly property bool offering: shown && actionLabel !== ""
    // later, when all of a new message is in place
    function offer(): void {
        Qt.callLater(() => {
            if (root.offering)
                root.actionShown();
        });
    }

    onOfferingChanged: offer()
    onMessageChanged: offer()

    readonly property real endPadding: action.visible ? Style.spacingS : Style.spacingL
    readonly property real actionSpace: action.visible ? action.width + content.spacing : 0

    implicitWidth: Math.ceil(label.implicitWidth) + actionSpace + Style.spacingL + endPadding
    implicitHeight: Math.max(Style.minimumTouchTargetSize, label.implicitHeight + Style.spacingM * 2)
    width: Math.min(implicitWidth, maximumWidth)
    height: implicitHeight
    opacity: shown ? 1 : 0
    visible: opacity > 0

    Accessible.role: Accessible.AlertMessage
    Accessible.name: message

    transform: Translate {
        y: root.shown ? 0 : Style.spacingL

        Behavior on y {
            enabled: !Style.reduceMotion
            NumberAnimation {
                duration: Style.expressiveDurations.expressiveFastSpatial
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Style.expressiveCurves.expressiveFastSpatial
            }
        }
    }

    Behavior on opacity {
        enabled: !Style.reduceMotion
        NumberAnimation {
            duration: Style.expressiveDurations.expressiveFastEffects
            easing.type: Easing.BezierSpline
            easing.bezierCurve: Style.expressiveCurves.expressiveFastEffects
        }
    }

    ElevationShadow {
        anchors.fill: parent
        level: Style.elevationLevel3
        targetColor: Style.inverseSurface
        targetRadius: Style.cornerRadiusXS
    }

    DLinearProgress {
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        anchors.leftMargin: Style.spacingL
        anchors.rightMargin: Style.spacingL
        anchors.bottomMargin: Style.spacingXS
        visible: root.progress >= 0
        value: root.progress
        color: Style.theme?.inversePrimary ?? Style.inverseOnSurface
        trackColor: Style.withAlpha(Style.inverseOnSurface, 0.2)
        showStopIndicator: false
    }

    Row {
        id: content

        anchors.left: parent.left
        anchors.leftMargin: Style.spacingL
        height: parent.height
        spacing: Style.spacingM

        StyledText {
            id: label

            anchors.verticalCenter: parent.verticalCenter
            width: root.width - root.actionSpace - Style.spacingL - root.endPadding
            text: root.message
            textFormat: Text.PlainText
            font.pixelSize: Style.fontSizeMedium
            color: Style.inverseOnSurface
            wrapMode: Text.Wrap
            maximumLineCount: 2
            elide: Text.ElideRight
        }

        DButton {
            id: action

            anchors.verticalCenter: parent.verticalCenter
            visible: root.actionLabel !== ""
            text: root.actionLabel
            buttonHeight: Style.buttonHeightXS
            backgroundColor: "transparent"
            textColor: Style.theme?.inversePrimary ?? Style.inverseOnSurface
            focusPolicy: Qt.NoFocus
            onClicked: root.actionTriggered()
        }
    }
}
