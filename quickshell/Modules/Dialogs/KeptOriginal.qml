import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Services

// The path of an original that writing to its file may have damaged, with a button that opens its folder.
StyledRect {
    id: root

    property string path: ""
    property string name: I18n.tr("Path of the original", "name of a field for screen readers")

    function reason(code: string): string {
        if (code === "NOSPACE")
            return I18n.tr("The disk is full, and the file is damaged now. The original is kept here:", "why a document couldn't be saved, a path follows");
        return I18n.tr("Writing failed, and the file is damaged now. The original is kept here:", "why a document couldn't be saved, a path follows");
    }

    LayoutMirroring.enabled: I18n.isRtl
    LayoutMirroring.childrenInherit: true

    width: parent?.width ?? 0
    height: Math.max(field.height, button.height + Style.spacingXS * 2)
    visible: path !== ""
    radius: Style.cornerRadiusM
    color: Style.foregroundColor(Style.chipSurface, Style.isFloatingWindow(root))
    border.color: field.getActiveFocus() ? Style.primary : Style.outlineVariant
    border.width: field.getActiveFocus() ? Style.outlineWidthFocused : Style.outlineWidth

    // It has no place for a button, so the frame is drawn around both.
    DTextEdit {
        id: field

        anchors.left: parent.left
        anchors.right: button.left
        y: Math.max(0, button.y + (button.height - height) / 2)
        height: contentHeight + topPadding + bottomPadding
        readOnly: true
        text: AppPaths.shown(root.path)
        textFormat: TextEdit.PlainText
        backgroundColor: "transparent"
        borderWidth: 0
        focusedBorderWidth: 0
        Accessible.name: root.name
    }

    DActionButton {
        id: button

        objectName: "kept-show"
        anchors.right: parent.right
        anchors.rightMargin: Style.spacingXS
        anchors.top: parent.top
        anchors.topMargin: Style.spacingXS
        focusPolicy: Qt.TabFocus
        iconName: "folder_open"
        tooltipSide: "top"
        tooltipText: I18n.tr("Open file location", "tooltip of a button that shows a file in the file manager")
        onClicked: Documents.showKept(root.path)
    }
}
