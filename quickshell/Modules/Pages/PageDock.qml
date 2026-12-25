import QtQuick
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Widgets

Item {
    id: root

    property bool compact: false
    property int selected: 0
    property int count: 0
    property bool busy: false
    readonly property bool everyPage: selected > 0 && selected === count
    readonly property alias insertButton: insertFab

    readonly property real gap: compact ? Style.spacingS : Style.spacingM
    readonly property real rise: Style.spacingXL
    property int shownCount: 0

    signal cleared
    signal rotated(int by)
    signal removed
    signal insertRequested

    function mirrored(x: real, itemWidth: real): real {
        return I18n.isRtl ? width - itemWidth - x : x;
    }

    component Action: DIconButton {
        anchors.verticalCenter: parent.verticalCenter
        buttonSize: Style.minimumTouchTargetSize
        width: buttonSize
        focusPolicy: Qt.TabFocus
        tooltipSide: "top"
    }

    height: compact ? bar.implicitHeight + gap + insertFab.height : bar.implicitHeight

    onSelectedChanged: {
        if (selected > 0)
            shownCount = selected;
    }

    FloatingToolbar {
        id: bar

        property real shown: root.selected > 0 ? 1 : 0

        x: root.mirrored(Math.round((parent.width - width - (root.compact ? 0 : root.gap + insertFab.width)) / 2), width)
        y: (1 - shown) * root.rise
        width: implicitWidth
        height: implicitHeight
        compact: root.compact
        enabled: root.selected > 0
        visible: shown > 0
        opacity: Math.max(0, Math.min(1, shown))
        accessibleName: I18n.tr("Selected pages", "accessible name of the actions for the selection")

        Behavior on shown {
            enabled: !Style.reduceMotion
            DAnim {
                duration: root.selected > 0 ? Style.expressiveDurations.expressiveFastSpatial : Style.expressiveDurations.expressiveEffects
                easing.bezierCurve: root.selected > 0 ? Style.expressiveCurves.expressiveFastSpatial : Style.expressiveCurves.emphasizedAccel
            }
        }

        Action {
            iconName: "close"
            tooltipText: I18n.tr("Clear the selection", "tooltip")
            onClicked: root.cleared()
        }

        Column {
            anchors.verticalCenter: parent.verticalCenter
            leftPadding: Style.spacingS
            rightPadding: Style.spacingS

            StyledText {
                text: I18n.tr("%1 selected", "number of selected pages").arg(root.shownCount)
                font.pixelSize: Style.fontSizeMedium
                font.weight: Style.fontWeightMedium
                font.features: ({
                        "tnum": 1
                    })
                color: Style.onSurface
            }

            StyledText {
                visible: root.everyPage
                text: I18n.tr("Can't delete every page", "why deleting isn't possible")
                font.pixelSize: Style.fontSizeSmall
                color: Style.onSurfaceVariant
            }
        }

        Action {
            objectName: "pages-rotate-left"
            iconName: "rotate_left"
            tooltipText: I18n.tr("Rotate left", "action")
            onClicked: root.rotated(270)
        }

        Action {
            objectName: "pages-rotate-right"
            iconName: "rotate_right"
            tooltipText: I18n.tr("Rotate right", "action")
            onClicked: root.rotated(90)
        }

        Action {
            objectName: "pages-delete"
            enabled: !root.everyPage
            iconName: "delete"
            iconColor: enabled ? Style.error : Style.onSurface_38
            tooltipText: I18n.tr("Delete", "action")
            onClicked: root.removed()
        }
    }

    DFab {
        id: insertFab

        property real beside: root.selected > 0 ? bar.implicitWidth + root.gap : 0

        objectName: "pages-insert"
        x: root.mirrored(root.compact ? parent.width - width : Math.round((parent.width - width + beside) / 2), width)
        y: root.height - height
        height: Style.buttonHeightM + Style.spacingS
        radius: Style.cornerRadiusLIncreased
        focusPolicy: Qt.TabFocus
        busy: root.busy
        iconName: "add"
        text: I18n.tr("Insert", "button that adds pages")
        onClicked: root.insertRequested()

        Behavior on beside {
            enabled: !Style.reduceMotion
            DAnim {
                duration: Style.expressiveDurations.expressiveFastSpatial
                easing.bezierCurve: Style.expressiveCurves.expressiveFastSpatial
            }
        }
    }
}
