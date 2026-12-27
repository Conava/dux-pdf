import QtQuick
import Quickshell
import qs.DCommon.Common
import qs.Modules.Dialogs
import qs.Services

// Prints "pass NAME" or "fail NAME: ..." for print.test.js, and "done".
ShellRoot {
    id: root

    property var failures: []
    property int finished: 0

    function eq(what: string, got: var, want: var): void {
        if (JSON.stringify(got) !== JSON.stringify(want))
            failures.push(`${what}: got ${JSON.stringify(got)}, want ${JSON.stringify(want)}`);
    }

    function methods(): var {
        return Backend.calls.map(call => call.method);
    }

    function opened(id: string): PdfDocument {
        Documents.open([`/${id}.pdf`]);
        Backend.answer(Backend.calls.length - 1, {
            "ok": true,
            "docId": id,
            "path": `/${id}.pdf`,
            "title": `${id}.pdf`,
            "mode": "edit",
            "rev": 1,
            "savedRev": 1,
            "dirty": false,
            "canUndo": false,
            "canRedo": false,
            "canEdit": true,
            "tilePx": 1024,
            "pages": [["p1", 1, 1, 1]]
        });
        Backend.calls = [];
        ToastService.dismiss();
        return Documents.current;
    }

    function answered(code: string): string {
        ToastService.dismiss();
        flow.start(Documents.current, "p1");
        Backend.answer(Backend.calls.length - 1, code === "" ? {
            "ok": true
        } : {
            "ok": false,
            "code": code
        });
        return ToastService.active ? ToastService.message : "";
    }

    readonly property var tests: ({
            "printing asks once, and edits don't wait for the dialog": () => {
                const document = opened("a");
                document.finishRequested.connect(() => root.finished++);
                flow.start(document, "p1");
                flow.start(document, "p1");
                eq("asked", methods(), ["doc.print"]);
                eq("what", Backend.calls[0].params, {
                    "docId": "a",
                    "baseRev": 1,
                    "title": "Print",
                    "page": "p1"
                });
                eq("typed text went in first", root.finished, 1);
                eq("not busy", [document.busy, document.saving, document.dirty], [false, false, false]);
                document.request("doc.edit", {
                    "baseRev": 1,
                    "op": {}
                });
                eq("an edit goes out", methods(), ["doc.print", "doc.edit"]);
                Backend.answer(0, {
                    "ok": true
                });
                eq("silent", ToastService.active, false);
                Backend.calls = [];
                flow.start(document, "p1");
                eq("again", methods(), ["doc.print"]);
                Backend.answer(0, {
                    "ok": true
                });
            },
            "the file being made is said until the answer": () => {
                const document = opened("b");
                flow.start(document, "p1");
                Backend.handlers.print({
                    "docId": "b",
                    "state": "preparing"
                });
                eq("preparing", flow.preparing.length, 1);
                Backend.answer(0, {
                    "ok": true
                });
                eq("over", flow.preparing.length, 0);
            },
            "each failure is said": () => {
                opened("c");
                eq("", answered(""), "");
                eq("canceled", answered("CANCELED"), "");
                eq("closed", answered("NODOC"), "");
                eq("no portal", answered("NOPORTAL"), "Printing needs the desktop portal, which isn't available");
                eq("disabled", answered("PRINTDISABLED"), "Printing is disabled on this system");
                eq("not confirmed", answered("PRINT"), "The desktop didn't confirm the print. Check the printer.");
                eq("busy", answered("BUSY"), "This document is already being printed");
                eq("no page", answered("INVALID"), "None of the chosen pages are in this document");
                eq("too many", answered("TOOMANY"), "Too many pages to print at once");
                eq("too large", answered("TOOLARGE"), "Printing this document needs too much memory");
                eq("changed", answered("REOPEN"), "Another program changed the file. Open it again to print.");
                eq("anything else", answered("DAMAGED"), "Couldn't print the document");
            },
            "a document that forbids printing gets the question about restrictions": () => {
                const document = opened("d");
                eq("no toast", answered("NOPERM"), "");
                eq("asked", [restricted.document === document, restricted.printing], [true, true]);
                eq("why", restricted.supportingText, "It doesn't allow printing. A copy without restrictions can be printed.");
            }
        })

    FloatingWindow {
        implicitWidth: 600
        implicitHeight: 400

        RestrictedDialog {
            id: restricted
        }

        PrintFlow {
            id: flow

            restricted: restricted
        }
    }

    // the window and the flow are complete by the first turn of the loop
    Timer {
        interval: 0
        running: true
        onTriggered: {
            for (const name in root.tests) {
                root.failures = [];
                try {
                    root.tests[name]();
                } catch (error) {
                    root.failures.push(`${error}\n${error.stack}`);
                }
                console.info(root.failures.length ? `fail ${name}: ${root.failures.join("; ")}` : `pass ${name}`);
            }
            console.info("done");
            Qt.quit();
        }
    }
}
