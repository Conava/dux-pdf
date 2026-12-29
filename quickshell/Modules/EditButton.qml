import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets

DButton {
    id: root

    property bool on: false
    property bool compact: false

    readonly property real wideWidth: Style.minimumTouchTargetSize * 2

    focusPolicy: Qt.TabFocus
    minimumWidth: compact ? buttonHeight : wideWidth
    horizontalPadding: compact ? 0 : Style.spacingM
    iconName: "edit"
    text: compact ? "" : I18n.tr("Edit", "button that switches to edit mode")
    variant: on ? "filled" : "tonal"
    shape: on ? "square" : "round"
    backgroundColor: on ? Style.primary : Style.secondaryContainer
    textColor: on ? Style.onPrimary : Style.onSecondaryContainer
    tooltipText: Shortcuts.hint(I18n.tr("Edit", "button that switches to edit mode"), "edit")

    Accessible.name: I18n.tr("Edit", "button that switches to edit mode")
    Accessible.checkable: true
    Accessible.checked: on
    Accessible.onToggleAction: clicked()

    Behavior on backgroundColor {
        enabled: !Style.reduceMotion
        DColorAnim {
            duration: Style.expressiveDurations.expressiveEffects
        }
    }
}
