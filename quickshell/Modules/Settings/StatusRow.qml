import qs.Common
import qs.DCommon.Common
import qs.DCommon.Settings
import qs.DCommon.Widgets

// Says whether a group that follows Dux Shell has found it.
SettingsRow {
    readonly property bool searchable: false

    leading: DIcon {
        name: SettingsData.shellFound ? "check_circle" : "info"
        filled: SettingsData.shellFound
        size: Style.iconSize
        color: SettingsData.shellFound ? Style.primary : Style.onSurfaceVariant
    }
}
