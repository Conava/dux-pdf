import qs.Common
import qs.DCommon.Settings

SettingsPage {
    SettingsCard {
        title: I18n.tr("Comments", "settings section")

        AuthorRow {
            objectName: "settings-author"
        }
    }

    SettingsCard {
        title: I18n.tr("Documents", "settings section")

        ChoiceRow {
            objectName: "settings-openIn"
            setting: "openIn"
            resettable: false
            text: I18n.tr("Open documents in", "setting, followed by a choice of New tab and New window")
            description: I18n.tr("For files opened from outside the app.", "description of a setting")
            model: [I18n.tr("New tab", "where documents open"), I18n.tr("New window", "where documents open")]
            values: ["tab", "window"]
        }
    }
}
