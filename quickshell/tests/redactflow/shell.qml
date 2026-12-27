import QtQuick
import Quickshell
import qs.DCommon.Common
import qs.Modules.Dialogs
import qs.Modules.Search
import qs.Services

// Prints "pass NAME" or "fail NAME: ..." for redactflow.test.js, and "done".
ShellRoot {
    id: root

    property var failures: []
    property var names: []
    property var steps: []

    function eq(what: string, got: var, want: var): void {
        if (JSON.stringify(got) !== JSON.stringify(want))
            failures.push(`${what}: got ${JSON.stringify(got)}, want ${JSON.stringify(want)}`);
    }

    function sent(method: string): var {
        return Backend.calls.filter(call => call.method === method);
    }

    function reply(method: string, data: var): void {
        const all = sent(method);
        all[all.length - 1].callback(data);
    }

    function opened(id: string): PdfDocument {
        flow.cancel();
        flow.close();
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
            "pages": [["p1", 1, 1, 1], ["p2", 1, 1, 1]]
        });
        Backend.calls = [];
        ToastService.dismiss();
        return Documents.current;
    }

    function changed(document: PdfDocument, rev: int): void {
        document.applyEvent({
            "mode": "edit",
            "rev": rev,
            "savedRev": 1,
            "dirty": true,
            "canUndo": true,
            "canRedo": false
        });
    }

    // for a step that waits for a message; the end only stops a test that would fail anyway
    property real patience: 0
    function toasted(message: string): bool {
        patience = patience || Date.now() + 10000;
        if (ToastService.message !== message && Date.now() < patience)
            return false;
        patience = 0;
        return true;
    }

    function savingRedacted(id: string): void {
        const document = opened(id);
        changed(document, 2);
        document.needsName = true;
        document.save({
            "path": `/${id} (redacted).pdf`
        });
    }

    // a redacted save that can be ended after others were started
    function saveOf(id: string): var {
        savingRedacted(id);
        const document = Documents.current;
        const answer = sent("doc.save")[0].callback;
        return {
            "fail": () => answer({
                    "ok": false,
                    "code": "REDACT"
                }),
            "cancel": () => answer({
                    "ok": false,
                    "code": "CANCELED"
                }),
            "close": () => Documents.close(document)
        };
    }

    function shownProgress(): var {
        return ToastService.active ? [ToastService.message, ToastService.progress] : [];
    }

    function checkedPage(id: string, done: int): void {
        Backend.handlers.redact({
            "docId": id,
            "step": "check",
            "done": done,
            "pages": 2
        });
    }

    function step(id: string, name: string, pages: int): void {
        Backend.handlers.redact({
            "docId": id,
            "step": name,
            "done": 0,
            "pages": pages
        });
    }

    // as after an edit: the pages look as at rev
    function redacted(document: PdfDocument, rev: int, needsName: bool): void {
        document.applyEvent({
            "mode": "edit",
            "rev": rev,
            "savedRev": 1,
            "dirty": true,
            "needsName": needsName,
            "canUndo": true,
            "canRedo": false,
            "pages": [["p1", 1, 1, rev], ["p2", 1, 1, 1]]
        });
    }

    function checked(rev: int, extra: var): var {
        return Object.assign({
            "ok": true,
            "rev": rev,
            "pages": [
                {
                    "page": "p1",
                    "picture": false
                }
            ],
            "fields": 0,
            "results": 0,
            "stays": {
                "properties": false,
                "contents": false,
                "attachments": 0,
                "layers": false,
                "layerNames": false,
                "scripts": false,
                "found": []
            }
        }, extra);
    }

    function counted(marks: int): var {
        return {
            "ok": true,
            "counts": {
                "p1": {
                    "redact": marks
                }
            }
        };
    }

    // each step runs in a turn of its own, after what the one before it put off
    readonly property var tests: ({
            "the check says which page it is at, and canceling it drops the late answer": [() => {
                    const document = opened("a");
                    flow.start(document);
                    eq("not at once", ToastService.active, false);
                }, () => toasted("Checking…"), () => {
                    eq("toast", [ToastService.message, ToastService.actionLabel], ["Checking…", "Cancel"]);
                    eq("asked", sent("redact.check").length, 1);
                    Backend.handlers.redact({
                        "docId": "a",
                        "step": "check",
                        "done": 0,
                        "pages": 2
                    });
                    eq("toast", [ToastService.message, ToastService.progress], ["Checking page 1 of 2", 0]);
                    Backend.handlers.redact({
                        "docId": "other",
                        "step": "check",
                        "done": 1,
                        "pages": 9
                    });
                    eq("another document's check", ToastService.message, "Checking page 1 of 2");
                    ToastService.runAction();
                    eq("told to stop", sent("redact.stop").map(call => call.params), [
                        {
                            "docId": "a"
                        }
                    ]);
                    reply("redact.check", checked(1, {}));
                }, () => {
                    eq("no question", [flow.visible, flow.checking, ToastService.active, sent("annots.count").length], [false, false, false, 0]);
                }],
            "a change on its way when the answer comes means checking again": [() => {
                    const document = opened("b");
                    flow.start(document);
                }, () => {
                    Documents.current.enqueue({
                        "method": "doc.undo",
                        "params": {}
                    });
                    reply("redact.check", checked(1, {}));
                    reply("annots.count", counted(2));
                }, () => {
                    eq("no question yet", [flow.visible, sent("redact.check").length], [false, 1]);
                    changed(Documents.current, 2);
                    reply("doc.undo", {
                        "ok": true
                    });
                }, () => {
                    eq("checked anew", sent("redact.check").length, 2);
                    reply("redact.check", checked(2, {}));
                    reply("annots.count", counted(1));
                }, () => {
                    eq("question", [flow.visible, flow.title], [true, "Remove 1 marked area?"]);
                }],
            "an answer that is out of date means checking again": [() => {
                    flow.start(opened("c"));
                }, () => {
                    reply("redact.check", {
                        "ok": false,
                        "code": "STALE"
                    });
                }, () => {
                    eq("asked again", [sent("redact.check").length, flow.visible], [2, false]);
                }],
            "an apply that is out of date at once checks again, although the question is still fading": [() => {
                    flow.start(opened("j"));
                }, () => {
                    reply("redact.check", checked(1, {}));
                    reply("annots.count", counted(1));
                }, () => {
                    flow.apply();
                    reply("doc.edit", {
                        "ok": false,
                        "code": "STALE"
                    });
                }, () => {
                    eq("asked again", sent("redact.check").length, 2);
                }],
            "a new check is announced over another message, also after a save said how far it was": [() => {
                    const document = opened("m");
                    document.needsName = true;
                    changed(document, 2);
                    document.needsName = true;
                    document.save({
                        "path": "/y.pdf"
                    });
                    Backend.handlers.redact({
                        "docId": "m",
                        "step": "check",
                        "done": 0,
                        "pages": 1
                    });
                    reply("doc.save", {
                        "ok": true
                    });
                    ToastService.show("Saved");
                    flow.start(document);
                }, () => toasted("Checking…"), () => {
                    eq("toast", ToastService.message, "Checking…");
                }],
            "a check that is over at once announces nothing": [() => {
                    flow.start(opened("p"));
                }, () => {
                    reply("redact.check", checked(1, {}));
                    reply("annots.count", counted(1));
                    eq("toast", [flow.visible, ToastService.active], [true, false]);
                }],
            "saving a redacted document says so before the pages are checked": [() => {
                    const document = opened("q");
                    changed(document, 2);
                    document.needsName = true;
                    document.save({
                        "path": "/x.pdf"
                    });
                }, () => toasted("Saving…"), () => {
                    eq("notice", ToastService.message, "Saving…");
                    Backend.handlers.redact({
                        "docId": "q",
                        "step": "check",
                        "done": 0,
                        "pages": 3
                    });
                    eq("how far replaces it", ToastService.message, "Checking page 1 of 3");
                    reply("doc.save", {
                        "ok": true
                    });
                }],
            "a filled field and a calculated total are both named": [() => {
                    flow.start(opened("d"));
                }, () => {
                    reply("redact.check", checked(1, {
                        "fields": 1,
                        "results": 1
                    }));
                    reply("annots.count", counted(1));
                }, () => {
                    eq("said", flow.said.map(line => line.text).slice(1), ["1 form field loses its value.", "1 calculated result stays."]);
                }],
            "a file that can't be redacted says why, and offers only to close": [() => {
                    flow.start(opened("e"));
                }, () => {
                    reply("redact.check", {
                        "ok": false,
                        "code": "REDACT"
                    });
                }, () => {
                    eq("why", [flow.title, flow.supportingText], ["Couldn't redact", "What is marked can't be removed for certain. Nothing was changed."]);
                    flow.close();
                }, () => !flow.visible, () => {
                    flow.start(opened("f"));
                }, () => {
                    reply("redact.check", {
                        "ok": false,
                        "code": "TOOLARGE"
                    });
                }, () => {
                    eq("why", flow.supportingText, "This file is too large to remove something from it for certain. Nothing was changed.");
                    flow.close();
                }, () => !flow.visible, () => {
                    flow.start(opened("g"));
                }, () => {
                    reply("redact.check", {
                        "ok": false,
                        "code": "DAMAGED"
                    });
                }, () => {
                    eq("why", [flow.visible, flow.supportingText], [true, "The document couldn't be checked. Nothing was changed."]);
                }],
            "a picture that another page shows in part is refused with that page's number": [() => {
                    flow.start(opened("n"));
                }, () => {
                    reply("redact.check", {
                        "ok": false,
                        "code": "REDACT",
                        "reason": "partlyShown",
                        "pages": ["p2"],
                        "page": "p2"
                    });
                }, () => {
                    eq("why", flow.supportingText, "Page 2 has the same picture but shows only part of it. Mark it there too, or delete that page. Nothing was changed.");
                    const document = Documents.current;
                    eq("save", saving.reason({
                        "code": "REDACT",
                        "document": document,
                        "refused": {
                            "reason": "partlyShown",
                            "pages": ["p2"]
                        }
                    }), "Page 2 has the same picture but shows only part of it. Mark it there too, or delete that page. Nothing was saved.");
                    printing.report(document, {
                        "ok": false,
                        "code": "REDACT",
                        "reason": "partlyShown",
                        "pages": ["p2"]
                    });
                    eq("print", ToastService.message, "Couldn't print. Page 2 has the same picture but shows only part of it. Mark it there too, or delete that page.");
                }],
            "a save that fails says that nothing was saved": [() => {
                    const document = opened("h");
                    document.needsName = true;
                    eq("redact", saving.reason({
                        "code": "REDACT",
                        "document": document
                    }), "What was redacted can't be removed for certain, so nothing was saved.");
                    eq("too large", saving.reason({
                        "code": "TOOLARGE",
                        "document": document
                    }), "The file is too large to remove something from it for certain. Nothing was saved.");
                }],
            "no toast stays after a redacted save that fails, is canceled or whose tab is closed": [() => {
                    savingRedacted("r");
                }, () => toasted("Saving…"), () => {
                    reply("doc.save", {
                        "ok": false,
                        "code": "CANCELED"
                    });
                    eq("canceled before any page", ToastService.active, false);
                    savingRedacted("s");
                    checkedPage("s", 0);
                    reply("doc.save", {
                        "ok": false,
                        "code": "REDACT"
                    });
                    eq("failed between pages", ToastService.active, false);
                    savingRedacted("t");
                    checkedPage("t", 0);
                    checkedPage("t", 1);
                    reply("doc.save", {
                        "ok": false,
                        "code": "CANCELED"
                    });
                    eq("canceled after the last page", ToastService.active, false);
                    savingRedacted("u");
                    checkedPage("u", 0);
                    Documents.close(Documents.current);
                    eq("tab closed", ToastService.active, false);
                    savingRedacted("v");
                    checkedPage("v", 0);
                    ToastService.show("Something else");
                    reply("doc.save", {
                        "ok": false,
                        "code": "CANCELED"
                    });
                    eq("another message stays", ToastService.message, "Something else");
                }],
            "a redacted save that ends leaves the progress of the one that still runs": [() => {
                    while (Documents.tabs.length > 0)
                        Documents.close(Documents.tabs[0]);
                    let n = 0;
                    for (const end of ["fail", "cancel", "close"]) {
                        for (const first of [true, false]) {
                            const what = `${end}, the ${first ? "first" : "second"} ends`;
                            const ids = [`two${n++}`, `two${n++}`];
                            const saves = ids.map(id => saveOf(id));
                            const gone = first ? 0 : 1;
                            const left = 1 - gone;
                            checkedPage(ids[left], 1);
                            checkedPage(ids[gone], 0);
                            saves[gone][end]();
                            eq(what, shownProgress(), ["Checking page 2 of 2", 0.5]);
                            saves[left][end]();
                            eq(`${what}, then the other`, shownProgress(), []);
                        }
                    }
                }],
            "a redacted save that ends leaves another one's progress on screen": [() => {
                    const saves = [saveOf("on0"), saveOf("on1")];
                    checkedPage("on0", 0);
                    checkedPage("on1", 1);
                    saves[0].fail();
                    eq("still its own", shownProgress(), ["Checking page 2 of 2", 0.5]);
                    saves[1].cancel();
                    eq("over", shownProgress(), []);
                }],
            "a redacted save that has not said how far it is shows that it is saving": [() => {
                    const saves = [saveOf("no0"), saveOf("no1")];
                    checkedPage("no1", 1);
                    saves[1].fail();
                    eq("the other one", shownProgress(), ["Saving…", -1]);
                    saves[0].cancel();
                    eq("over", shownProgress(), []);
                }],
            "the finished file is given up when the question is closed, not when it is applied": [() => {
                    flow.start(opened("w"));
                }, () => {
                    reply("redact.check", checked(1, {}));
                    reply("annots.count", counted(1));
                }, () => {
                    flow.rejected();
                }, () => !flow.visible, () => {
                    eq("closed", sent("redact.stop").map(call => call.params.docId), ["w"]);
                    flow.start(opened("x"));
                }, () => {
                    reply("redact.check", checked(1, {}));
                    reply("annots.count", counted(1));
                }, () => {
                    Documents.close(Documents.current);
                }, () => !flow.visible, () => {
                    eq("tab closed", sent("redact.stop").map(call => call.params.docId), ["x"]);
                    flow.start(opened("y"));
                }, () => {
                    reply("redact.check", checked(1, {}));
                    reply("annots.count", counted(1));
                }, () => {
                    flow.apply();
                }, () => !flow.visible, () => {
                    eq("applied", sent("redact.stop").length, 0);
                }],
            "only the proof of more than one page is counted, in a check and in a save": [() => {
                    flow.start(opened("z"));
                }, () => toasted("Checking…"), () => {
                    step("z", "remove", 2);
                    eq("removing", ToastService.message, "Checking…");
                    step("z", "check", 1);
                    eq("one page", ToastService.message, "Checking…");
                    step("z", "check", 2);
                    eq("two pages", ToastService.message, "Checking page 1 of 2");
                    step("z", "write", 2);
                    eq("the steps start again", [ToastService.message, ToastService.actionLabel], ["Checking…", "Cancel"]);
                    flow.cancel();
                    savingRedacted("y2");
                    step("y2", "remove", 2);
                    step("y2", "check", 1);
                    eq("nothing before the notice", ToastService.active, false);
                }, () => toasted("Saving…"), () => {
                    step("y2", "check", 2);
                    eq("save, two pages", ToastService.message, "Checking page 1 of 2");
                    step("y2", "remove", 2);
                    eq("save starts again", ToastService.message, "Saving…");
                    reply("doc.save", {
                        "ok": false,
                        "code": "CANCELED"
                    });
                    eq("over", ToastService.active, false);
                }],
            "undo while the redacted file is saved says to wait": [() => {
                    const document = opened("i");
                    changed(document, 2);
                    document.needsName = true;
                    document.save({
                        "path": "/x.pdf"
                    });
                    Backend.handlers.redact({
                        "docId": "i",
                        "step": "check",
                        "done": 0,
                        "pages": 3
                    });
                    eq("how far the save is", ToastService.message, "Checking page 1 of 3");
                    document.undo();
                    reply("doc.undo", {
                        "ok": false,
                        "code": "BUSY"
                    });
                    eq("toast", ToastService.message, "Wait until the file is saved");
                    Backend.handlers.redact({
                        "docId": "i",
                        "step": "check",
                        "done": 1,
                        "pages": 3
                    });
                    eq("progress leaves the other message", ToastService.message, "Wait until the file is saved");
                    ToastService.dismiss();
                    Backend.handlers.redact({
                        "docId": "i",
                        "step": "check",
                        "done": 2,
                        "pages": 3
                    });
                    eq("and goes on after it", ToastService.message, "Checking page 3 of 3");
                }],
            "an open search starts again when a redaction is applied or taken back": [() => {
                    const document = opened("k");
                    searching.opened = true;
                    searching.children.find(item => item.objectName === "searchField").text = "word";
                    searching.next();
                }, () => sent("search.start").length === 1, () => {
                    reply("search.start", {
                        "ok": true
                    });
                    redacted(Documents.current, 2, false);
                }, () => {
                    eq("a change on a page alone", sent("search.start").length, 1);
                    redacted(Documents.current, 3, true);
                }, () => {
                    eq("applied", sent("search.start").length, 2);
                    reply("search.start", {
                        "ok": true
                    });
                    redacted(Documents.current, 4, true);
                }, () => {
                    eq("a second redaction", sent("search.start").length, 3);
                    reply("search.start", {
                        "ok": true
                    });
                    redacted(Documents.current, 1, false);
                }, () => {
                    eq("taken back", sent("search.start").length, 4);
                    searching.opened = false;
                }],
            "previews that were forgotten are dropped and asked for again": [() => {
                    Backend.connected = true;
                    Previews.want([
                        {
                            "path": "/a.pdf",
                            "read": false
                        }
                    ], 100);
                    Backend.handlers.previews({
                        "path": "/a.pdf",
                        "file": "/run/preview-1.ppm",
                        "w": 1,
                        "h": 1
                    });
                    const before = sent("preview.set").length;
                    Backend.handlers.previews({
                        "forgotten": true
                    });
                    eq("pictures", Previews.pictures, {});
                    eq("asked again", [sent("preview.set").length - before, sent("preview.set").pop().params.files.length], [1, 1]);
                }]
        })

    QtObject {
        id: viewStub

        property var matches: ({})
        property var indexById: ({
                "p1": 0,
                "p2": 1
            })
        property string currentPageId: "p1"
        property int currentPage: 0

        function showMatch(match: var): void {
        }
    }

    FloatingWindow {
        implicitWidth: 600
        implicitHeight: 400

        RedactDialog {
            id: flow

            document: Documents.current
        }

        SaveFlow {
            id: saving
        }

        PrintFlow {
            id: printing
        }

        SearchBar {
            id: searching

            document: Documents.current
            view: viewStub
        }
    }

    Timer {
        id: turns

        interval: 1
        running: true
        repeat: true
        onTriggered: {
            if (root.steps.length === 0) {
                if (root.names.length === 0 && root.failures !== null) {
                    root.names = Object.keys(root.tests);
                    root.failures = null;
                } else if (root.failures !== null) {
                    const name = root.names.shift();
                    console.info(root.failures.length ? `fail ${name}: ${root.failures.join("; ")}` : `pass ${name}`);
                }
                if (root.names.length === 0) {
                    console.info("done");
                    turns.stop();
                    Qt.quit();
                    return;
                }
                root.failures = [];
                // the question of the test before may still be fading
                root.steps = [() => {
                        flow.cancel();
                        flow.close();
                    }, () => !flow.visible].concat(root.tests[root.names[0]]);
            }
            try {
                // false: this step waits for something
                const step = root.steps.shift();
                if (step() === false)
                    root.steps.unshift(step);
            } catch (error) {
                root.failures.push(`${error}\n${error.stack}`);
                root.steps = [];
            }
        }
    }
}
