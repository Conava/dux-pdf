pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Modules.Edit
import qs.Services

Item {
    id: root

    property bool available: true
    property bool compact: false

    readonly property bool hand: Documents.pointerTool === "hand"
    readonly property bool annotating: !hand && EditState.active && EditState.tool !== "select"
    readonly property string selectLabel: Shortcuts.hint(I18n.tr("Select", "pointer tool"), "selectTool")
    readonly property string handLabel: Shortcuts.hint(I18n.tr("Hand", "pointer tool that moves the page"), "handTool")
    readonly property real inset: Style.spacingXS

    implicitWidth: compact ? Style.buttonHeightS : pair.width + inset * 2
    implicitHeight: Style.buttonHeightS

    Accessible.ignored: !available
    Accessible.role: Accessible.Grouping
    Accessible.name: I18n.tr("Pointer", "accessible name of the choice between select and hand")

    function choose(tool: string): void {
        if (tool === "select" && EditState.active)
            EditState.pick("select");
        Documents.pointerTool = tool;
    }

    component Tool: DActionButton {
        required property string tool
        readonly property bool chosen: Documents.pointerTool === tool && !root.annotating

        focusPolicy: Qt.TabFocus
        buttonSize: Style.buttonHeightXS
        iconSize: Style.iconSizeMedium
        iconFilled: true
        iconColor: chosen ? Style.onSecondaryContainer : Style.onSurfaceVariant
        Accessible.role: Accessible.RadioButton
        Accessible.checkable: true
        Accessible.checked: chosen
        Accessible.onToggleAction: clicked()
        onClicked: root.choose(tool)
    }

    // Only this hides. The slot stays, so nothing beside it moves.
    Item {
        anchors.fill: parent
        enabled: root.available
        opacity: root.available ? 1 : 0
        visible: opacity > 0

        Behavior on opacity {
            enabled: !Style.reduceMotion
            DAnim {
                duration: Style.expressiveDurations.expressiveEffects
                easing.bezierCurve: Style.expressiveCurves.expressiveEffects
            }
        }

        Rectangle {
            anchors.fill: parent
            visible: !root.compact
            radius: Style.fullRadius(width, height)
            color: Style.surfaceContainerHighest

            Rectangle {
                x: root.inset + (root.hand !== I18n.isRtl ? handButton.width : 0)
                y: root.inset
                width: Style.buttonHeightXS
                height: width
                radius: Style.fullRadius(width, height)
                color: Style.secondaryContainer
                visible: !root.annotating

                Behavior on x {
                    enabled: !Style.reduceMotion && root.visible
                    DAnim {
                        duration: Style.expressiveDurations.expressiveFastSpatial
                        easing.bezierCurve: Style.expressiveCurves.expressiveFastSpatial
                    }
                }
            }

            Row {
                id: pair

                anchors.centerIn: parent

                Tool {
                    tool: "select"
                    iconName: "arrow_selector_tool"
                    tooltipText: root.selectLabel
                }

                Tool {
                    id: handButton

                    tool: "hand"
                    iconName: "drag_pan"
                    tooltipText: root.handLabel
                }
            }
        }

        DIconButton {
            visible: root.compact
            focusPolicy: Qt.TabFocus
            width: buttonSize
            iconSize: Style.iconSizeMedium
            iconName: root.hand ? "drag_pan" : "arrow_selector_tool"
            iconFilled: true
            tooltipText: root.hand ? root.selectLabel : root.handLabel
            onClicked: root.choose(root.hand ? "select" : "hand")
        }
    }
}
