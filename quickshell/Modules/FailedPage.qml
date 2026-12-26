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
    readonly property bool recovering: code === "RECOVERY" || code === "LATER"

    iconName: code === "NOTFOUND" ? "search_off" : "error"
    title: {
        switch (code) {
        case "RECOVERY":
            return I18n.tr("Couldn't bring back the changes", "title when unsaved changes are lost after a crash");
        case "LATER":
            return I18n.tr("The changes aren't back yet", "title when unsaved changes can't be read after a crash, but are still stored");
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
    detail: {
        const name = document?.path ? AppPaths.shortenHome(document.path) : (document?.title ?? "");
        if (code === "LATER")
            return name + "\n" + I18n.tr("They are still stored and are tried again at the next start.", "about unsaved changes that couldn't be read after a crash");
        if (code === "RECOVERY" && document?.path)
            return name + "\n" + I18n.tr("The file itself is as it was last saved.", "when unsaved changes are lost after a crash");
        return name;
    }

    DButton {
        anchors.horizontalCenter: parent.horizontalCenter
        visible: root.worthRetrying && root.document?.path !== ""
        variant: "tonal"
        text: root.recovering ? I18n.tr("Open the file", "button that opens the file without the unsaved changes") : I18n.tr("Try again", "button that opens a file again")
        onClicked: root.document.load("")
    }
}
