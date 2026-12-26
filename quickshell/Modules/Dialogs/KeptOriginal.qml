import QtQuick
import qs.DCommon.Common
import qs.DCommon.Widgets

// The path of the original, after writing to a file damaged it and it couldn't be put back.
DTextEdit {
    function reason(code: string): string {
        if (code === "NOSPACE")
            return I18n.tr("The disk is full, and the file is damaged now. The original is kept here:", "why a document couldn't be saved, a path follows");
        return I18n.tr("Writing failed, and the file is damaged now. The original is kept here:", "why a document couldn't be saved, a path follows");
    }

    width: parent?.width ?? 0
    height: contentHeight + topPadding + bottomPadding
    visible: text !== ""
    readOnly: true
    textFormat: TextEdit.PlainText
    cornerRadius: Style.cornerRadiusM
    Accessible.name: I18n.tr("Path of the original", "name of a field for screen readers")
}
