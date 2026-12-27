pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Services

// The menu of a page, in the overview and the sidebar.
DMenu {
    id: root

    property PdfDocument document: null
    property var pages: []
    // where the pages also answer to the keys
    property bool keys: false

    readonly property bool deletable: pages.length < (document?.pages.length ?? 0)

    signal chosen(string what)

    component Action: DMenuItem {
        id: row

        required property string what

        objectName: "page-" + row.what
        onClicked: {
            root.close();
            root.chosen(row.what);
        }
    }

    Action {
        what: "cut"
        enabled: root.deletable
        iconName: "content_cut"
        text: I18n.tr("Cut", "action")
        shortcutText: root.keys ? Shortcuts.text("cut") : ""
    }

    Action {
        what: "copy"
        iconName: "content_copy"
        text: I18n.tr("Copy", "action")
        shortcutText: root.keys ? Shortcuts.text("copy") : ""
    }

    Action {
        what: "paste"
        enabled: PageEdits.canPaste(root.document)
        iconName: "content_paste"
        text: I18n.tr("Paste after", "action on a page")
        shortcutText: root.keys ? Shortcuts.text("paste") : ""
    }

    Action {
        what: "duplicate"
        iconName: "control_point_duplicate"
        text: I18n.tr("Duplicate", "action")
        shortcutText: root.keys ? Shortcuts.text("duplicate") : ""
    }

    DMenuDivider {}

    Action {
        what: "blank"
        iconName: "note_add"
        text: I18n.tr("Insert blank page after", "action on a page")
    }

    Action {
        what: "image"
        iconName: "image"
        text: I18n.tr("Insert image after…", "action on a page, asks for a file")
    }

    Action {
        what: "pdf"
        iconName: "picture_as_pdf"
        text: I18n.tr("Insert from PDF after…", "action on a page, asks for a file")
    }

    DMenuDivider {}

    Action {
        what: "rotateLeft"
        iconName: "rotate_left"
        text: I18n.tr("Rotate left", "action")
    }

    Action {
        what: "rotateRight"
        iconName: "rotate_right"
        text: I18n.tr("Rotate right", "action")
    }

    DMenuDivider {}

    Action {
        what: "delete"
        enabled: root.deletable
        iconName: "delete"
        text: I18n.tr("Delete", "action")
        shortcutText: root.keys ? I18n.tr("Del", "name of the Delete key") : ""
        danger: true
    }
}
