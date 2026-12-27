import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Services

OverlayDialog {
    id: root

    property PdfDocument document: null
    property bool working: false
    // asked for by printing, not by editing
    property bool printing: false
    // the answer of a failure that left the file damaged
    property var damage: null

    function openFor(document: PdfDocument, printing: bool): void {
        if (visible)
            return;
        root.document = document;
        root.printing = printing;
        working = false;
        damage = null;
        open();
    }

    function removeRestrictions(): void {
        unlock("same", {}, answer => {
            switch (answer.code) {
            case "EACCES":
                return I18n.tr("No permission to change this file", "toast");
            case "CHANGED":
                return I18n.tr("Another window or program changed this file", "toast");
            }
            return I18n.tr("Couldn't remove the restrictions", "toast");
        });
    }

    function createCopy(options: var): void {
        const asked = document;
        unlock("copy", options, answer => {
            if (answer.code === "EACCES" && !options.path) {
                working = true;
                picker.pick(asked, copyName(asked.title), picker.documentsFolder, (path, exists) => {
                    working = false;
                    if (exists)
                        ToastService.show(I18n.tr("A file with this name already exists", "toast"));
                    else if (path !== "" && opened)
                        createCopy({
                            "path": path
                        });
                });
                return "";
            }
            switch (answer.code) {
            case "EACCES":
                return I18n.tr("No permission to write there", "toast");
            case "INVALID":
                return I18n.tr("The file is already open", "toast");
            }
            return I18n.tr("Couldn't create a copy", "toast");
        });
    }

    function unlock(as: string, options: var, failed: var): void {
        if (working || !document)
            return;
        working = true;
        document.unlock(as, options, answer => {
            working = false;
            if (answer.ok) {
                close();
                return;
            }
            if (answer.code === "CANCELED")
                return;
            if (answer.kept) {
                damage = answer;
                return;
            }
            if (answer.code === "TOOLARGE") {
                // neither way can work
                close();
                ToastService.show(I18n.tr("Removing the restrictions needs too much memory", "toast"));
                return;
            }
            const message = answer.code === "NOSPACE" ? I18n.tr("The disk is full", "toast") : failed(answer);
            if (message !== "")
                ToastService.show(message);
        });
    }

    function copyName(name: string): string {
        return I18n.tr("%1 (copy)", "file name of a copy").arg(name.replace(/\.pdf$/i, "")) + ".pdf";
    }

    title: damage ? I18n.tr("Couldn't remove the restrictions", "toast") : I18n.tr("This document is restricted", "title of a question")
    supportingText: damage ? kept.reason(damage.code) : printing ? I18n.tr("It doesn't allow printing. A copy without restrictions can be printed.", "question about a restricted document") : I18n.tr("It doesn't allow changes. A copy without restrictions can be edited right away.", "question about a restricted document")
    covered: document !== null && document.signatureWaiters !== null
    closeEnabled: !working
    acceptEnabled: !working && !damage
    onAccepted: createCopy({})
    onRejected: close()
    onDocumentChanged: {
        if (!document && visible)
            close();
    }

    readonly property SavePicker _picker: SavePicker {
        id: picker
    }

    readonly property SavingNotice _notice: SavingNotice {
        active: root.working && !root.covered && picker.document === null
    }

    KeptOriginal {
        id: kept

        objectName: "restricted-kept"
        path: root.damage?.kept ?? ""
    }

    actions: [
        DButton {
            variant: "text"
            enabled: !root.working
            text: root.damage ? I18n.tr("Close", "button") : I18n.tr("Cancel", "button")
            onClicked: root.rejected()
        },
        DButton {
            objectName: "restricted-remove"
            visible: !root.damage
            variant: "text"
            enabled: !root.working
            text: I18n.tr("Remove restrictions", "button")
            onClicked: root.removeRestrictions()
        },
        DButton {
            objectName: "restricted-copy"
            visible: !root.damage
            enabled: !root.working
            text: I18n.tr("Create copy", "button")
            onClicked: root.createCopy({})
        }
    ]
}
