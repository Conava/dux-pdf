import qs.Common
import qs.DCommon.Common
import qs.DCommon.Settings
import qs.DCommon.Widgets

SettingsPage {
    id: root

    readonly property string fontReason: I18n.tr("Set by Dux Shell. Choose System or Built-in to set it here.", "why a setting is hidden")

    SettingsCard {
        title: I18n.tr("Theme", "settings section")

        ChoiceRow {
            objectName: "settings-theme"
            setting: "theme"
            text: I18n.tr("Theme", "setting")
            model: [I18n.tr("Auto", "setting choice, follows Dux Shell or the system"), I18n.tr("Light", "theme"), I18n.tr("Dark", "theme")]
            values: ["auto", "light", "dark"]
        }

        ChoiceRow {
            objectName: "settings-colorSource"
            setting: "colorSource"
            text: I18n.tr("Color source", "setting")
            model: [I18n.tr("Auto", "setting choice, follows Dux Shell or the system"), I18n.tr("Preset", "setting choice, one of the ready-made color palettes")]
            values: ["auto", "preset"]
        }

        FoldingRow {
            shown: OwnSettings.colorSource === "auto"

            StatusRow {
                objectName: "settings-colorSource-status"
                title: SettingsData.shellFound ? I18n.tr("Using Dux Shell colors", "state of a setting") : I18n.tr("Dux Shell not found, using %1", "state of a setting, %1 is the name of a color palette").arg(palettes.currentName)
            }
        }

        FoldingRow {
            shown: !SettingsData.colorsFromShell
            reason: I18n.tr("Set by Dux Shell. Choose Preset to set it here.", "why a setting is hidden")

            SettingsRow {
                objectName: "settings-preset"
                title: I18n.tr("Preset", "setting, a color palette")
                subtitle: OwnSettings.colorSource === "auto" ? I18n.tr("Fallback for Auto", "description of the color palette used without Dux Shell") : ""
                keywords: palettes.names.join(" ") + " " + I18n.tr("color palette", "settings search keywords, space separated")
                minHeight: 0
                trailingBadge: palettes.currentName
                resetStore: OwnSettings
                resetKeys: ["preset"]

                body: PaletteSwatches {
                    id: palettes

                    width: parent?.width ?? 0
                }
            }
        }
    }

    SettingsCard {
        title: I18n.tr("Fonts", "settings section")

        ChoiceRow {
            objectName: "settings-font"
            setting: "font"
            text: I18n.tr("Interface font", "setting")
            description: I18n.tr("Auto follows Dux Shell fonts", "description of a setting")
            model: [I18n.tr("Auto", "setting choice, follows Dux Shell or the system"), I18n.tr("System", "interface font"), I18n.tr("Built-in", "interface font")]
            values: ["auto", "system", "builtin"]
        }

        FoldingRow {
            shown: !SettingsData.fontFromShell
            reason: root.fontReason

            NumberRow {
                objectName: "settings-fontWeight"
                setting: "fontWeight"
                text: I18n.tr("Font weight", "setting")
                minimum: 100
                maximum: 900
                step: 100
            }
        }

        FoldingRow {
            shown: !SettingsData.fontFromShell
            reason: root.fontReason

            NumberRow {
                objectName: "settings-fontScale"
                setting: "fontScale"
                scaling: 100
                text: I18n.tr("Font scale", "setting")
                minimum: 75
                maximum: 150
                unit: "%"
            }
        }
    }

    SettingsCard {
        title: I18n.tr("Shape", "settings section")

        ChoiceRow {
            objectName: "settings-corners"
            setting: "corners"
            text: I18n.tr("Corner rounding", "setting")
            model: [I18n.tr("Auto", "setting choice, follows Dux Shell or the system"), I18n.tr("Custom", "setting choice")]
            values: ["auto", "custom"]
        }

        FoldingRow {
            shown: OwnSettings.corners === "auto"

            StatusRow {
                objectName: "settings-corners-status"
                title: SettingsData.shellFound ? I18n.tr("Using Dux Shell corner rounding", "state of a setting") : I18n.tr("Dux Shell not found, using the default", "state of a setting")
            }
        }

        FoldingRow {
            shown: OwnSettings.corners === "custom"
            reason: SettingsData.shellFound ? I18n.tr("Set by Dux Shell. Choose Custom to set it here.", "why a setting is hidden") : I18n.tr("Dux Shell not found, using the defaults. Choose Custom to set it here.", "why a setting is hidden")

            NumberRow {
                objectName: "settings-radius"
                setting: "radius"
                text: I18n.tr("Radius", "setting, how round corners are")
                description: I18n.tr("50 is the Material default", "description of the corner radius")
                minimum: 0
                maximum: 100
            }
        }
    }
}
