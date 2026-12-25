pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets
import "../../DCommon/Common/StockTheme.js" as StockTheme

Grid {
    id: root

    readonly property var palettes: [["purple", I18n.tr("Purple", "color palette name")], ["blue", I18n.tr("Blue", "color palette name")], ["green", I18n.tr("Green", "color palette name")], ["orange", I18n.tr("Orange", "color palette name")], ["red", I18n.tr("Red", "color palette name")], ["cyan", I18n.tr("Cyan", "color palette name")], ["pink", I18n.tr("Pink", "color palette name")], ["amber", I18n.tr("Amber", "color palette name")], ["coral", I18n.tr("Coral", "color palette name")], ["monochrome", I18n.tr("Monochrome", "color palette name")]]
    readonly property var names: palettes.map(palette => palette[1])
    readonly property int current: palettes.findIndex(palette => palette[0] === OwnSettings.preset)
    readonly property string currentName: names[current]
    readonly property real cell: Style.minimumTouchTargetSize

    function step(by: int): void {
        const next = (current + by + palettes.length) % palettes.length;
        OwnSettings.set("preset", palettes[next][0]);
        (swatches.itemAt(next) as FocusScope)?.forceActiveFocus(Qt.TabFocusReason);
    }

    columns: width < cell * palettes.length * 1.1 ? palettes.length / 2 : palettes.length
    columnSpacing: Math.max(0, Math.floor((width - cell * columns) / (columns - 1)))
    rowSpacing: Style.spacingXS

    Accessible.role: Accessible.Grouping
    Accessible.name: I18n.tr("Preset", "setting, a color palette")

    Keys.onLeftPressed: step(I18n.isRtl ? 1 : -1)
    Keys.onRightPressed: step(I18n.isRtl ? -1 : 1)
    Keys.onUpPressed: step(-1)
    Keys.onDownPressed: step(1)

    Repeater {
        id: swatches

        model: root.palettes

        FocusScope {
            id: swatch

            required property var modelData
            required property int index
            readonly property bool chosen: index === root.current
            readonly property var colors: StockTheme.getPreset(modelData[0], Style.isLightMode)

            width: root.cell
            height: root.cell

            DActionButton {
                objectName: "settings-preset-" + swatch.modelData[0]
                anchors.centerIn: parent
                focus: true
                // one stop for the Tab key, the arrows lead on from there
                focusPolicy: swatch.chosen ? Qt.StrongFocus : Qt.ClickFocus
                buttonSize: Style.buttonHeightS
                circular: !swatch.chosen
                backgroundColor: swatch.colors.primary
                border.width: Style.outlineWidth
                border.color: Style.outlineVariant
                iconName: swatch.chosen ? "check" : ""
                iconColor: swatch.colors.primaryText
                tooltipText: swatch.modelData[1]
                Accessible.role: Accessible.RadioButton
                Accessible.checkable: true
                Accessible.checked: swatch.chosen
                onClicked: OwnSettings.set("preset", swatch.modelData[0])
            }
        }
    }
}
