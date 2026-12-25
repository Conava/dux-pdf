import qs.Common
import qs.DCommon.Settings

SettingsToggleRow {
    id: root

    required property string setting

    resetStore: OwnSettings
    resetKeys: [setting]
    checked: OwnSettings[setting]
    onToggled: checked => OwnSettings.set(setting, checked)
}
