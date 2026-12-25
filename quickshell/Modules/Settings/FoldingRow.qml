import QtQuick
import qs.DCommon.Common
import qs.DCommon.Settings

// Holds one settings row that comes and goes with another setting.
Item {
    id: root

    property bool shown: false
    // why it is hidden and which choice brings it back, for whoever searches for it
    property string reason: ""

    readonly property Item row: children[0] ?? null
    // SettingsGroup asks for it. A hidden row counts too, so the buttons of the others stay in place when it appears.
    readonly property bool foldsAlone: (row as SettingsButtonGroupRow)?.foldsAlone ?? false
    property real unfolded: shown ? 1 : 0

    height: Math.round((row?.height ?? 0) * unfolded)
    opacity: unfolded
    clip: unfolded < 1

    Behavior on unfolded {
        enabled: !Style.reduceMotion
        DAnim {
            duration: Style.expressiveDurations.normal
            easing.bezierCurve: Style.expressiveCurves.emphasizedDecel
        }
    }

    Binding {
        target: root.row
        property: "visible"
        value: root.unfolded > 0
    }

    // SettingsGroup sets this item's own width only while it has a height
    Binding {
        target: root.row
        property: "width"
        value: root.parent?.width ?? 0
    }
}
