import qs.Common
import qs.DCommon.Settings

SettingsSliderRow {
    id: root

    required property string setting
    // slider steps for each unit of the setting
    property real scaling: 1

    resetStore: OwnSettings
    resetKeys: [setting]
    value: Math.round(OwnSettings[setting] * scaling)
    onSliderValueChanged: value => OwnSettings.set(setting, value / scaling)
}
