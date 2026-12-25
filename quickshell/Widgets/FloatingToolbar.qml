import QtQuick
import qs.DCommon.Common

// currentItem has to be a direct child
Item {
    id: root

    property bool compact: false
    property Item currentItem: null
    property string accessibleName: ""
    default property alias content: row.data

    readonly property bool indicatorShown: currentItem !== null && currentItem.visible

    implicitWidth: row.implicitWidth + Style.spacingS * 2
    implicitHeight: compact ? Style.buttonHeightM : Style.buttonHeightM + Style.spacingS

    Accessible.role: Accessible.ToolBar
    Accessible.name: accessibleName

    ElevationShadow {
        anchors.fill: parent
        level: Style.elevationLevel3
        targetColor: Style.isLightMode ? Style.surfaceContainerHigh : Style.surfaceContainerHighest
        targetRadius: Style.fullRadius(width, height)
    }

    // clicks between the buttons must not reach what is underneath
    MouseArea {
        anchors.fill: parent
        acceptedButtons: Qt.AllButtons
        cursorShape: Qt.ArrowCursor
    }

    Rectangle {
        id: indicator

        // set one event loop turn after showing, so it appears in place
        property bool settled: false

        visible: root.indicatorShown
        x: row.x + (root.currentItem?.x ?? 0)
        y: row.y + (root.currentItem?.y ?? 0)
        width: root.currentItem?.width ?? 0
        height: root.currentItem?.height ?? 0
        radius: Style.cornerRadiusL
        color: Style.secondaryContainer

        function settle(): void {
            settled = false;
            if (root.indicatorShown)
                Qt.callLater(() => indicator.settled = root.indicatorShown);
        }

        Component.onCompleted: settle()

        Connections {
            target: root

            function onIndicatorShownChanged() {
                indicator.settle();
            }
        }

        Behavior on x {
            enabled: indicator.settled && !Style.reduceMotion
            NumberAnimation {
                duration: Style.expressiveDurations.expressiveFastSpatial
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Style.expressiveCurves.expressiveFastSpatial
            }
        }
    }

    Row {
        id: row

        anchors.centerIn: parent
        spacing: root.compact ? 0 : Style.spacingXS
    }
}
