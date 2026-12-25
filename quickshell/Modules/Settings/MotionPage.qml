import qs.Common
import qs.DCommon.Common
import qs.DCommon.Settings

SettingsPage {
    id: root

    readonly property bool custom: OwnSettings.motion === "custom"
    readonly property string reason: SettingsData.shellFound ? I18n.tr("Set by Dux Shell. Choose Custom to set it here.", "why a setting is hidden") : I18n.tr("Dux Shell not found, using the defaults. Choose Custom to set it here.", "why a setting is hidden")

    SettingsCard {
        title: I18n.tr("Animations", "settings section")

        ChoiceRow {
            objectName: "settings-motion"
            setting: "motion"
            text: I18n.tr("Motion", "setting")
            model: [I18n.tr("Auto", "setting choice, follows Dux Shell or the system"), I18n.tr("Custom", "setting choice")]
            values: ["auto", "custom"]
        }

        FoldingRow {
            shown: !root.custom

            StatusRow {
                objectName: "settings-motion-status"
                title: SettingsData.shellFound ? I18n.tr("Using Dux Shell motion", "state of a setting") : I18n.tr("Dux Shell not found, using the defaults", "state of a setting")
            }
        }

        FoldingRow {
            shown: root.custom
            reason: root.reason

            SwitchRow {
                objectName: "settings-reduceMotion"
                setting: "reduceMotion"
                text: I18n.tr("Reduce motion", "setting")
            }
        }

        FoldingRow {
            shown: root.custom && OwnSettings.reduceMotion

            SettingsRow {
                objectName: "settings-motion-disabled"
                minHeight: SettingsMetrics.rowMinHeight
                subtitle: I18n.tr("Disabled while Reduce motion is on", "why the settings below can't be changed")
            }
        }

        FoldingRow {
            shown: root.custom
            reason: root.reason

            SettingsDropdownRow {
                objectName: "settings-duration"
                enabled: !OwnSettings.reduceMotion
                dropdownWidth: Style.fontSizeMedium * 10
                text: I18n.tr("Duration", "setting, how long animations take")
                keywords: options.join(" ") + " " + I18n.tr("speed", "settings search keywords, space separated")
                options: [I18n.tr("Off", "duration of animations"), I18n.tr("Shorter", "duration of animations"), I18n.tr("Short", "duration of animations"), I18n.tr("Medium", "duration of animations"), I18n.tr("Long", "duration of animations")]
                optionValues: ["-1", "0", "1", "2", "3"]
                currentValue: String(OwnSettings.duration)
                resetStore: OwnSettings
                resetKeys: ["duration"]
                onValueChanged: value => OwnSettings.set("duration", Number(value))
            }
        }

        FoldingRow {
            shown: root.custom
            reason: root.reason

            ChoiceRow {
                objectName: "settings-spring"
                setting: "spring"
                enabled: !OwnSettings.reduceMotion
                text: I18n.tr("Spring", "setting, how much animations bounce")
                model: [I18n.tr("Smooth", "spring of animations"), I18n.tr("Balanced", "spring of animations"), I18n.tr("Playful", "spring of animations")]
                values: [0, 1, 2]
            }
        }

        FoldingRow {
            shown: root.custom
            reason: root.reason

            SwitchRow {
                objectName: "settings-ripple"
                setting: "ripple"
                enabled: !OwnSettings.reduceMotion
                text: I18n.tr("Ripple effects", "setting")
            }
        }
    }
}
