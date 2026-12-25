pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Modules.View

DButton {
    id: root

    property PageView view: null
    required property PageTravel travel

    readonly property var levels: [0.5, 0.75, 1, 1.25, 1.5, 2, 4]
    readonly property int percent: Math.round((view?.zoom ?? 1) * 100)

    focusPolicy: Qt.TabFocus
    variant: "text"
    textColor: Style.onSurfaceVariant
    iconName: ""
    text: percent + "%"
    minimumWidth: Style.buttonHeightM * 1.75
    rightPadding: Style.iconSizeMedium + Style.spacingS
    Accessible.name: I18n.tr("Zoom", "button with a menu of zoom levels")
    Accessible.description: text
    onClicked: menu.openAt(width / 2 - menu.width / 2, height + Style.spacingXS)

    DIcon {
        anchors.right: parent.right
        anchors.rightMargin: Style.spacingS
        anchors.verticalCenter: parent.verticalCenter
        name: "arrow_drop_down"
        size: Style.iconSizeMedium
        color: Style.onSurfaceVariant
    }

    DMenu {
        id: menu

        parent: root

        DMenuItem {
            text: I18n.tr("Fit width", "zoom choice")
            shortcutText: Shortcuts.text("fitWidth")
            checkable: true
            checked: root.view?.fitMode === "width"
            onClicked: {
                menu.close();
                root.travel.fit("width");
            }
        }

        DMenuItem {
            text: I18n.tr("Fit page", "zoom choice")
            shortcutText: Shortcuts.text("fitPage")
            checkable: true
            checked: root.view?.fitMode === "page"
            onClicked: {
                menu.close();
                root.travel.fit("page");
            }
        }

        DMenuDivider {}

        Repeater {
            model: root.levels

            DMenuItem {
                required property real modelData

                text: modelData * 100 + "%"
                shortcutText: modelData === 1 ? Shortcuts.text("zoomFull") : ""
                checkable: true
                checked: root.view?.fitMode === "" && root.percent === modelData * 100
                onClicked: {
                    menu.close();
                    root.travel.zoomTo(modelData);
                }
            }
        }
    }
}
