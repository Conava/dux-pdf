pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Modules.Edit
import qs.Services

DMenu {
    id: root

    property PdfDocument document: null
    property bool compact: false
    property bool zoomFolded: false
    property bool gridOpen: false
    property string fitMode: ""

    readonly property bool ready: document?.ready ?? false

    signal chosen(string id)

    readonly property DMenu rotateMenu: DMenu {
        id: rotateMenu

        parent: root.parent

        Turn {
            command: "rotateLeft"
            iconName: "rotate_left"
            text: root.gridOpen ? I18n.tr("Selected pages left", "rotate") : I18n.tr("This page left", "rotate")
        }

        Turn {
            command: "rotateRight"
            iconName: "rotate_right"
            text: root.gridOpen ? I18n.tr("Selected pages right", "rotate") : I18n.tr("This page right", "rotate")
        }

        DMenuDivider {}

        Turn {
            command: "rotateAllLeft"
            iconName: "rotate_left"
            text: I18n.tr("All pages left", "rotate")
        }

        Turn {
            command: "rotateAllRight"
            iconName: "rotate_right"
            text: I18n.tr("All pages right", "rotate")
        }
    }

    component Turn: DMenuItem {
        id: turn

        required property string command

        objectName: "more-" + turn.command
        onClicked: {
            root.close();
            root.chosen(turn.command);
        }
    }

    component Action: DMenuItem {
        id: row

        required property string command

        objectName: "more-" + row.command
        shortcutText: Shortcuts.text(row.command)
        onClicked: {
            root.close();
            root.chosen(row.command);
        }
    }

    Action {
        command: "redo"
        visible: root.compact && root.ready && root.document.editing
        enabled: root.document?.canRedo ?? false
        iconName: "redo"
        text: I18n.tr("Redo", "action")
    }

    Action {
        command: "zoomIn"
        visible: root.zoomFolded && root.ready && !root.gridOpen
        iconName: "zoom_in"
        text: I18n.tr("Zoom in", "action")
    }

    Action {
        command: "zoomOut"
        visible: root.zoomFolded && root.ready && !root.gridOpen
        iconName: "zoom_out"
        text: I18n.tr("Zoom out", "action")
    }

    Action {
        command: "fitWidth"
        visible: root.zoomFolded && root.ready && !root.gridOpen
        iconName: "fit_width"
        text: I18n.tr("Fit width", "zoom choice")
        checkable: true
        // asked again at each opening, because a click on a checkable row changes it
        checked: root.visible && root.fitMode === "width"
    }

    Action {
        command: "fitPage"
        visible: root.zoomFolded && root.ready && !root.gridOpen
        iconName: "fit_page"
        text: I18n.tr("Fit page", "zoom choice")
        checkable: true
        checked: root.visible && root.fitMode === "page"
    }

    Action {
        command: "selectAll"
        visible: root.compact && root.ready && root.gridOpen
        iconName: "select_all"
        text: I18n.tr("Select all", "action")
    }

    DMenuItem {
        id: rotateRow

        objectName: "more-rotate"
        visible: root.ready && root.document.editing
        iconName: "rotate_right"
        text: I18n.tr("Rotate", "menu of ways to rotate pages")
        submenu: true
        onClicked: root.openSubmenu(rotateMenu, rotateRow)
    }

    DMenuDivider {}

    Action {
        command: "new"
        iconName: "note_add"
        text: I18n.tr("New document", "action")
    }

    Action {
        command: "open"
        iconName: "folder_open"
        text: I18n.tr("Open…", "action that asks for a file")
    }

    DMenuDivider {}

    Action {
        command: "save"
        visible: root.ready && (root.document.editing || root.document.dirty)
        enabled: root.ready && (root.document.dirty || EditState.unsent(root.document))
        iconName: "save"
        text: I18n.tr("Save", "action")
    }

    Action {
        command: "saveAs"
        visible: root.ready
        iconName: "save_as"
        text: I18n.tr("Save as…", "action that asks for a file")
    }

    Action {
        command: "print"
        visible: root.ready
        iconName: "print"
        text: I18n.tr("Print…", "action that opens the print dialog")
    }

    DMenuDivider {}

    Action {
        command: "properties"
        visible: root.ready
        iconName: "info"
        text: I18n.tr("Properties", "action")
    }

    Action {
        command: "settings"
        iconName: "settings"
        text: I18n.tr("Settings", "action")
    }
}
