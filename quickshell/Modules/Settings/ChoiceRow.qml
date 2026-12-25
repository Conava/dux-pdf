import qs.Common
import qs.DCommon.Settings

SettingsButtonGroupRow {
    id: root

    required property string setting
    property bool resettable: true

    resetStore: OwnSettings
    resetKeys: resettable ? [setting] : []
    // a check mark would change the width of the buttons with every choice
    checkEnabled: false
    keywords: model.join(" ")
    value: OwnSettings[setting]
    onValueSelected: value => OwnSettings.set(setting, value)
}
