import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Services

MessagePage {
    id: root

    property PdfDocument document: null

    readonly property string code: document?.errorCode ?? ""
    readonly property bool worthRetrying: !["NOTPDF", "DAMAGED", "TOOLARGE", "TOOMANY"].includes(code)

    iconName: code === "NOTFOUND" ? "search_off" : "error"
    title: {
        switch (code) {
        case "NOTFOUND":
            return I18n.tr("File not found", "title when a document can't be opened");
        case "EACCES":
            return I18n.tr("No permission to open this file", "title when a document can't be opened");
        case "NOTPDF":
            return I18n.tr("Not a PDF file", "title when a document can't be opened");
        case "DAMAGED":
            return I18n.tr("This file is damaged", "title when a document can't be opened");
        case "TOOLARGE":
            return I18n.tr("This file is larger than 2 GB", "title when a document can't be opened");
        case "TOOMANY":
            return I18n.tr("This file has more than 20,000 pages", "title when a document can't be opened");
        }
        return I18n.tr("Couldn't open this file", "title when a document can't be opened");
    }
    detail: document?.path ? AppPaths.shortenHome(document.path) : (document?.title ?? "")

    DButton {
        anchors.horizontalCenter: parent.horizontalCenter
        visible: root.worthRetrying && root.document?.path !== ""
        variant: "tonal"
        text: I18n.tr("Try again", "button that opens a file again")
        onClicked: root.document.load("")
    }
}
