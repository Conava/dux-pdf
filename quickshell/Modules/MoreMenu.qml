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
    property bool gridOpen: false

    readonly property bool ready: document?.ready ?? false

    signal chosen(string id)

    component Action: DMenuItem {
        id: row

        required property string command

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
        visible: root.compact && root.ready && !root.gridOpen
        iconName: "zoom_in"
        text: I18n.tr("Zoom in", "action")
    }

    Action {
        command: "zoomOut"
        visible: root.compact && root.ready && !root.gridOpen
        iconName: "zoom_out"
        text: I18n.tr("Zoom out", "action")
    }

    Action {
        command: "fitWidth"
        visible: root.compact && root.ready && !root.gridOpen
        iconName: "fit_width"
        text: I18n.tr("Fit width", "zoom choice")
    }

    Action {
        command: "selectAll"
        visible: root.compact && root.ready && root.gridOpen
        iconName: "select_all"
        text: I18n.tr("Select all", "action")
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
