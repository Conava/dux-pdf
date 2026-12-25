import QtQuick
import qs.DCommon.Common
import qs.DCommon.Widgets

DIconButton {
    id: root

    property bool selected: false

    buttonSize: Style.minimumTouchTargetSize
    width: buttonSize
    radius: Style.shapeMorph && pressed ? Style.cornerRadiusM : selected ? Style.cornerRadiusL : Style.cornerRadiusXL
    iconColor: selected ? Style.onSecondaryContainer : Style.onSurfaceVariant
    iconFilled: selected

    Accessible.checkable: true
    Accessible.checked: selected
    Accessible.onToggleAction: clicked()
}
