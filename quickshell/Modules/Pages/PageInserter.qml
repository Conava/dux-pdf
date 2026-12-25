pragma ComponentBehavior: Bound

import QtQuick
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Services

Item {
    id: root

    property PdfDocument document: null
    property var place: () => null

    readonly property var question: Inserts.current(document)?.question ?? null
    readonly property bool working: Inserts.current(document) !== null && question === null
    property bool busy: false

    function openMenu(anchor: Item): void {
        const at = anchor.mapToItem(root, 0, 0);
        menu.openAt(Math.max(Style.spacingS, Math.min(at.x, width - menu.width - Style.spacingS)), at.y - menu.implicitHeight - Style.spacingXS);
    }

    function blank(): void {
        Inserts.add(document, [
            {
                "path": "",
                "name": ""
            }
        ], place(), false);
    }

    function attend(): void {
        Inserts.attended = document;
        Qt.callLater(root.showQuestion);
    }

    function showQuestion(): void {
        if (question)
            dialog.ask(question);
    }

    onQuestionChanged: Qt.callLater(root.showQuestion)
    onDocumentChanged: attend()
    onWorkingChanged: {
        if (!working)
            busy = false;
    }
    Component.onCompleted: attend()
    Component.onDestruction: {
        if (Inserts.attended === document)
            Inserts.attended = null;
    }

    Timer {
        interval: Timing.settle
        running: root.working
        onTriggered: root.busy = root.working
    }

    DMenu {
        id: menu

        DMenuItem {
            objectName: "insert-blank"
            iconName: "note_add"
            text: I18n.tr("Blank page", "what to insert")
            onClicked: {
                menu.close();
                root.blank();
            }
        }

        DMenuItem {
            objectName: "insert-image"
            iconName: "image"
            text: I18n.tr("Image…", "what to insert, asks for a file")
            onClicked: {
                menu.close();
                Inserts.pick(root.document, I18n.tr("Insert image", "title of the file dialog"), "image", root.place());
            }
        }

        DMenuItem {
            objectName: "insert-pdf"
            iconName: "picture_as_pdf"
            text: I18n.tr("Pages from PDF…", "what to insert, asks for a file")
            onClicked: {
                menu.close();
                Inserts.pick(root.document, I18n.tr("Pages from PDF", "title of the dialog that inserts pages"), "pdf", root.place());
            }
        }
    }

    InsertDialog {
        id: dialog

        onUnlocked: password => Inserts.unlock(Inserts.current(root.document), password)
        onChosen: range => Inserts.choosePages(Inserts.current(root.document), range)
        onCanceled: Inserts.skip(Inserts.current(root.document))
    }
}
