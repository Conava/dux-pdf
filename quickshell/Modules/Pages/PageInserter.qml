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
        // tells the menu that it opens above the button
        menu.anchorItem = anchor;
        menu.openAt(Math.max(Style.spacingS, Math.min(at.x, width - menu.width - Style.spacingS)), at.y - menu.implicitHeight - Style.spacingXS);
    }

    // without after, the new pages go to place()
    function blank(after: var): void {
        Inserts.add(document, [
            {
                "path": "",
                "name": ""
            }
        ], after ?? place(), false);
    }

    function image(after: var): void {
        Inserts.pick(document, I18n.tr("Insert image", "title of the file dialog"), "image", after ?? place());
    }

    function pdf(after: var): void {
        Inserts.pick(document, I18n.tr("Pages from PDF", "title of the dialog that inserts pages"), "pdf", after ?? place());
    }

    function attend(): void {
        if (!document)
            return;
        Inserts.attendant = root;
        Qt.callLater(root.showQuestion);
    }

    function showQuestion(): void {
        if (question && Inserts.attendant === root)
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
        if (Inserts.attendant === root)
            Inserts.attendant = null;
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
                root.blank(undefined);
            }
        }

        DMenuItem {
            objectName: "insert-image"
            iconName: "image"
            text: I18n.tr("Image…", "what to insert, asks for a file")
            onClicked: {
                menu.close();
                root.image(undefined);
            }
        }

        DMenuItem {
            objectName: "insert-pdf"
            iconName: "picture_as_pdf"
            text: I18n.tr("Pages from PDF…", "what to insert, asks for a file")
            onClicked: {
                menu.close();
                root.pdf(undefined);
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
