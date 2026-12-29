import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.Modules.Edit
import qs.Services
import "RedactText.js" as RedactText

// Prints a document through the desktop's dialog, and says what went wrong.
Item {
    id: root

    objectName: "print-flow"

    property RestrictedDialog restricted: null

    // documents whose print isn't answered yet, and those of them whose file is being made
    property var asked: []
    property var preparing: []

    function start(document: PdfDocument, page: string): void {
        // a second dialog would only be refused
        if (!document || asked.includes(document))
            return;
        asked = [...asked, document];
        document.sendToPrinter(I18n.tr("Print", "title of the print dialog"), page, answer => {
            asked = asked.filter(other => other !== document);
            preparing = preparing.filter(other => other !== document);
            report(document, answer);
            // not before, where the desktop's print dialog would lie over the message
            if (answer.ok)
                warnOfMarks(document);
        });
        // it isn't sent, so it can't be on the paper
        if (EditState.typing?.document === document && EditState.typedMissing !== "")
            ToastService.show(EditState.missingText());
    }

    function warnOfMarks(document: PdfDocument): void {
        document.request("annots.count", null, counted => {
            if (counted.ok && Documents.current === document && Object.values(counted.counts).some(page => page.redact > 0))
                ToastService.show(I18n.tr("Marked text isn't removed until Apply.", "toast when printing with redaction marks left"));
        });
    }

    function report(document: PdfDocument, answer: var): void {
        if (answer.ok || answer.code === "CANCELED" || answer.code === "NODOC")
            return;
        if (answer.code === "NOPERM") {
            restricted.openFor(document, true);
            return;
        }
        const why = RedactText.partlyShown(answer, document.pages, I18n.tr);
        ToastService.show(why === "" ? message(answer.code) : I18n.tr("Couldn't print.", "toast, then why") + " " + why);
    }

    function message(code: string): string {
        switch (code) {
        case "NOPORTAL":
            return I18n.tr("Printing needs the desktop portal, which isn't available", "toast");
        case "PRINTDISABLED":
            return I18n.tr("Printing is disabled on this system", "toast");
        case "PRINT":
            return I18n.tr("The desktop didn't confirm the print. Check the printer.", "toast");
        case "BUSY":
            return I18n.tr("This document is already being printed", "toast");
        case "INVALID":
            return I18n.tr("None of the chosen pages are in this document", "toast");
        case "TOOMANY":
            return I18n.tr("Too many pages to print at once", "toast");
        case "TOOLARGE":
            return I18n.tr("Printing this document needs too much memory", "toast");
        case "REDACT":
            return I18n.tr("Couldn't print. What was redacted can't be removed for certain.", "toast");
        case "REOPEN":
            return I18n.tr("Another program changed the file. Open it again to print.", "toast");
        }
        return I18n.tr("Couldn't print the document", "toast");
    }

    Component.onCompleted: Backend.subscribe("print", event => {
        const document = asked.find(other => other?.docId === event.docId);
        if (document && !preparing.includes(document))
            preparing = [...preparing, document];
    })

    SavingNotice {
        // a closed tab gets no answer
        active: root.preparing.some(document => Documents.tabs.includes(document))
        text: I18n.tr("Preparing to print…", "toast while a file is made for the printer")
    }
}
