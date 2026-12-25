import QtQuick
import Quickshell
import qs.Modules.Dialogs
import qs.Services

// Prints "pass NAME" or "fail NAME: ..." for documents.test.js, and "done".
ShellRoot {
    id: root

    property var questions: []
    property int restricted: 0
    property var failures: []

    function eq(what: string, got: var, want: var): void {
        if (JSON.stringify(got) !== JSON.stringify(want))
            failures.push(`${what}: got ${JSON.stringify(got)}, want ${JSON.stringify(want)}`);
    }

    function state(rev: int, extra: var): var {
        return Object.assign({
            "ok": true,
            "docId": "d1",
            "path": "/a.pdf",
            "title": "a.pdf",
            "mode": "edit",
            "rev": rev,
            "savedRev": 1,
            "dirty": rev !== 1,
            "canUndo": rev > 1,
            "canRedo": false,
            "canEdit": true,
            "tilePx": 1024,
            "pages": [["p1", 1, 1, 1]]
        }, extra);
    }

    function methods(): var {
        return Backend.calls.map(call => call.method);
    }

    function opened(extra: var): PdfDocument {
        const data = state(1, extra);
        Documents.open([data.path]);
        Backend.answer(Backend.calls.length - 1, data);
        Backend.calls = [];
        return Documents.current;
    }

    readonly property var tests: ({
            "inserted pages that lose their password say so": () => {
                const open = opened({
                    "encrypted": true,
                    "protected": false
                });
                const file = {
                    "protected": true
                };
                eq("into one that opens without", Inserts.lostProtection(file, open) !== "", true);
                const closed = opened({
                    "docId": "d2",
                    "path": "/b.pdf",
                    "encrypted": true,
                    "protected": true
                });
                eq("into one with a password", Inserts.lostProtection(file, closed), "");
            },
            "a file name is shown as it is": () => {
                const failed = name => ({
                            "name": name,
                            "code": "DAMAGED"
                        });
                const message = Inserts.failures({
                    "several": true,
                    "failed": [failed("50%1 off %2.pdf"), failed("b"), failed("c")]
                });
                eq("message", message, "Couldn't insert 50%1 off %2.pdf and 2 more");
            },
            "edits go one at a time, each on the revision before it": () => {
                const document = opened();
                const got = [];
                document.edit({
                    "type": "x"
                }, answer => got.push(answer.rev));
                document.edit({
                    "type": "y"
                }, null);
                document.undo();
                eq("sent", methods(), ["doc.edit"]);
                Backend.handlers.doc(state(2));
                Backend.answer(0, {
                    "ok": true,
                    "rev": 2
                });
                eq("answered", got, [2]);
                eq("next", [Backend.calls[1].params.baseRev, Backend.calls[1].params.op.type], [2, "y"]);
                Backend.answer(1, {
                    "ok": true
                });
                eq("undo", methods()[2], "doc.undo");
                Backend.handlers.doc(state(1));
                Backend.answer(2, {
                    "ok": true
                });
                document.undo();
                eq("nothing to undo", Backend.calls.length, 3);
            },
            "a stale edit goes again once": () => {
                const document = opened();
                const got = [];
                document.edit({
                    "type": "x"
                }, answer => got.push(answer.code));
                Backend.handlers.doc(state(7));
                Backend.answer(0, {
                    "ok": false,
                    "code": "STALE"
                });
                eq("again", [Backend.calls.length, Backend.calls[1].params.baseRev], [2, 7]);
                Backend.answer(1, {
                    "ok": false,
                    "code": "STALE"
                });
                eq("once", [Backend.calls.length, got], [2, ["STALE"]]);
            },
            "a signature is asked about once, and the answer decides": () => {
                const document = opened();
                const got = [];
                for (const type of ["no", "yes"])
                    document.edit({
                        "type": type
                    }, answer => got.push(answer.code ?? "changed"));
                Backend.answer(0, {
                    "ok": false,
                    "code": "SIGNED",
                    "effect": "file"
                });
                eq("the queue waits", [questions.length, Backend.calls.length], [1, 1]);
                questions[0].cancel();
                eq("no", got, ["CANCELED"]);
                Backend.answer(1, {
                    "ok": false,
                    "code": "SIGNED",
                    "effect": "file"
                });
                questions[1].proceed();
                eq("yes", [Backend.calls[2].params.confirmSigned, Backend.calls[2].params.op.type], [true, "yes"]);
                Backend.answer(2, {
                    "ok": true
                });
                eq("changed", got, ["CANCELED", "changed"]);
            },
            "typed text goes in before undo, redo, the mode, saving and unlocking": () => {
                const document = opened();
                document.finishRequested.connect(() => document.edit({
                        "type": "typed"
                    }, null));
                const calls = {
                    "doc.undo": () => document.undo(),
                    "doc.redo": () => document.redo(),
                    "doc.setMode": () => document.setMode("browse"),
                    "doc.save": () => document.save(null, null),
                    "doc.unlock": () => document.unlock("copy", {}, null)
                };
                for (const method in calls) {
                    Backend.calls = [];
                    calls[method]();
                    Backend.handlers.doc(state(2, {
                        "canRedo": true
                    }));
                    Backend.answer(0, {
                        "ok": true
                    });
                    eq(method, methods(), ["doc.edit", method]);
                    Backend.answer(1, {
                        "ok": false,
                        "code": "EIO"
                    });
                }
            },
            "saving lasts until the last save is answered and holds up no edit": () => {
                const document = opened();
                const got = [];
                document.save({}, () => got.push("first"));
                document.save({
                    "path": "/b.pdf"
                }, () => got.push("second"));
                document.edit({
                    "type": "x"
                }, null);
                eq("sent", methods(), ["doc.save", "doc.save", "doc.edit"]);
                Backend.answer(0, {
                    "ok": true
                });
                eq("one left", document.saving, true);
                Backend.answer(1, {
                    "ok": false,
                    "code": "NOSPACE"
                });
                eq("none left", [document.saving, got], [false, ["first", "second"]]);
            },
            "a failed save says where the original is if the file was damaged": () => {
                const document = opened();
                const told = answer => {
                    Backend.calls = [];
                    flow.store(document, {}, null);
                    Backend.answer(0, Object.assign({
                        "ok": false
                    }, answer));
                    const question = flow.questions[0];
                    flow.drop(question);
                    return [flow.reason(question), question.kept];
                };
                const path = "/state/backup/file.orig";
                eq("a full disk", told({
                    "code": "NOSPACE",
                    "kept": path
                }), ["The disk is full, and the file is damaged now. The original is kept here:", path]);
                eq("anything else", told({
                    "code": "EIO",
                    "kept": path
                }), ["Writing failed, and the file is damaged now. The original is kept here:", path]);
                eq("a file that is as it was", told({
                    "code": "NOSPACE"
                }), ["The disk is full.", ""]);
            },
            "a callback that throws stops nothing": () => {
                const document = opened();
                for (const type of ["x", "y", "z"])
                    document.edit({
                        "type": type
                    }, () => {
                        throw new Error("thrown on purpose");
                    });
                for (let i = 0; i < 3; i++)
                    Backend.answer(i, {
                        "ok": true
                    });
                eq("sent", Backend.calls.map(call => call.params.op.type), ["x", "y", "z"]);
                eq("free", document.busy, false);
            },
            "a restricted document leads to its question": () => {
                const document = opened({
                    "canEdit": false
                });
                document.setMode("edit");
                document.markup("highlight", {}, "#ffffff", null);
                eq("asked", [restricted, Backend.calls.length], [2, 0]);
            },
            "a file under a second path goes to the tab that has it": () => {
                const document = opened();
                Documents.open(["/link.pdf"]);
                Backend.answer(0, state(1, {
                    "existing": true
                }));
                eq("tabs", [Documents.tabs.length, Documents.current === document, Documents.tabModel.count, methods()], [1, true, 1, ["doc.open"]]);
            },
            "a file that is open in another window gets no tab": () => {
                Documents.openHere(["/a.pdf"]);
                eq("asked first", [Backend.calls[0].method, Backend.calls[0].params, Documents.tabs.length], ["ui.reveal",
                    {
                        "paths": ["/a.pdf"],
                        "others": true
                    },
                    0]);
                Backend.answer(0, {
                    "ok": true,
                    "revealed": ["/a.pdf"]
                });
                eq("start page", [Documents.tabs.length, Documents.current, Backend.calls.length], [0, null, 1]);
            },
            "of several files those that nobody has get tabs in order": () => {
                const document = opened();
                Documents.openHere(["/b.pdf", "/c.pdf", "/d.pdf"]);
                Backend.answer(0, {
                    "ok": true,
                    "revealed": ["/c.pdf"]
                });
                eq("tabs", [Documents.tabs.map(tab => tab.path), Documents.current.path], [["/a.pdf", "/b.pdf", "/d.pdf"], "/b.pdf"]);
                Documents.openHere(["/a.pdf"]);
                eq("an own one comes forward at once", [Documents.current === document, methods()], [true, ["ui.reveal", "doc.open", "doc.open"]]);
            },
            "without an answer a file opens here": () => {
                Documents.openHere(["/a.pdf"]);
                Backend.answer(0, {
                    "error": "disconnected"
                });
                eq("tabs", Documents.tabs.length, 1);
            },
            "a changed document without a tab gets one instead of being lost": () => {
                const document = opened();
                Documents.takeBack([state(2), state(2, {
                        "docId": "d2",
                        "path": "",
                        "title": ""
                    })]);
                eq("tabs", Documents.tabs.map(tab => tab.docId), ["d1", "d2"]);
                eq("in front", [Documents.current === document, Documents.current.dirty], [false, true]);
                eq("the other knows its changes too", document.dirty, true);
            },
            "quitting gives up what a tab being closed gave up": () => {
                const first = opened();
                const second = opened({
                    "docId": "d2",
                    "path": "/b.pdf"
                });
                Documents.close(first);
                Documents.quit([second]);
                eq("while it closes", Backend.calls[1].params, ["d2", "d1"]);
            },
            "but nothing once that tab is gone": () => {
                Documents.close(opened());
                Backend.answer(0, {
                    "ok": true
                });
                Documents.quit([]);
                eq("nothing", Backend.calls[Backend.calls.length - 1].params, []);
            },
            "unlocking in place keeps the tab, a copy gets its own": () => {
                const document = opened();
                document.place = {
                    "page": 0,
                    "y": 5,
                    "zoom": 2,
                    "fit": ""
                };
                document.unlock("same", {}, null);
                Backend.answer(0, state(1, {
                    "docId": "d2",
                    "replaces": "d1"
                }));
                eq("same", [document.docId, document.place.y, Documents.tabs.length], ["d2", 5, 1]);
                document.unlock("copy", {}, null);
                Backend.answer(1, state(1, {
                    "docId": "d3",
                    "path": "/copy.pdf"
                }));
                eq("copy", [Documents.tabs.length, Documents.current.docId, Documents.current.place.y], [2, "d3", 5]);
            }
        })

    // Each of these goes on after the closed documents are really gone.
    readonly property var lateTests: ({
            "an answer after closing reaches nobody": [() => {
                    const document = opened();
                    const got = [];
                    document.edit({}, () => got.push("edit"));
                    document.save({}, () => got.push("save"));
                    document.request("page.info", {}, () => got.push("request"));
                    Documents.close(document);
                    return got;
                }, got => {
                    const late = Backend.calls.filter(call => call.method !== "doc.close");
                    for (const call of late)
                        call.callback({
                            "ok": false,
                            "code": "SIGNED"
                        });
                    eq("got", [late.length, got, questions.length], [2, [], 0]);
                }],
            "a document that arrives after its tab was closed is closed": [() => {
                    Documents.open(["/a.pdf"]);
                    Documents.close(Documents.current);
                    Documents.create();
                    Documents.close(Documents.current);
                    const restrictedOne = opened({
                        "docId": "d5",
                        "path": "/c.pdf"
                    });
                    Backend.calls = [];
                    restrictedOne.unlock("copy", {}, null);
                    Documents.close(restrictedOne);
                    Documents.open(["/a.pdf"]);
                    Documents.close(Documents.current);
                    Documents.create();
                    Documents.close(Documents.current);
                }, () => {
                    const [unlock, close, open, create] = Backend.calls.slice();
                    eq("before", [methods()], [["doc.unlock", "doc.close", "doc.open", "doc.new"]]);
                    unlock.callback(state(1, {
                        "docId": "d6",
                        "path": "/copy.pdf"
                    }));
                    open.callback(state(1));
                    create.callback(state(1, {
                        "docId": "d7",
                        "path": ""
                    }));
                    eq("closed", Backend.calls.slice(4).map(call => [call.method, call.params.docId, call.params.discard]), [["doc.close", "d6", true], ["doc.close", "d1", true], ["doc.close", "d7", true]]);
                }],
            "unless a new tab for the same file has it": [() => {
                    Documents.open(["/a.pdf"]);
                    Documents.close(Documents.current);
                    Documents.open(["/link.pdf"]);
                }, () => {
                    const second = Documents.current;
                    Backend.answer(0, state(1));
                    Backend.answer(1, state(1, {
                        "existing": true
                    }));
                    eq("kept", [second.stage, second.docId, methods()], ["ready", "d1", ["doc.open", "doc.open"]]);
                }],
            "nor is it left open when the tab it waited for goes too": [() => {
                    Documents.open(["/a.pdf"]);
                    Documents.close(Documents.current);
                    Documents.open(["/b.pdf"]);
                }, () => {
                    Backend.answer(0, state(1));
                    eq("waits", methods(), ["doc.open", "doc.open"]);
                    Documents.close(Documents.current);
                    Backend.answer(1, {
                        "ok": false,
                        "code": "NOTFOUND"
                    });
                    eq("closed", [methods()[2], Backend.calls[2]?.params.docId], ["doc.close", "d1"]);
                }],
            "a file isn't opened again before it is closed": [() => {
                    const document = opened();
                    Documents.close(document);
                    Documents.open(["/a.pdf", "/b.pdf"]);
                }, () => {
                    eq("waits", [methods(), Backend.calls[1]?.params.path], [["doc.close", "doc.open"], "/b.pdf"]);
                    Backend.answer(0, {
                        "ok": true
                    });
                    eq("opens", [methods()[2], Backend.calls[2]?.params.path], ["doc.open", "/a.pdf"]);
                }],
            "a tab closed while it waits opens nothing": [() => {
                    Documents.close(opened());
                    Documents.open(["/a.pdf"]);
                    Documents.close(Documents.current);
                }, () => {
                    Backend.answer(0, {
                        "ok": true
                    });
                    eq("sent", methods(), ["doc.close"]);
                }]
        })
    property var steps: []

    SaveFlow {
        id: flow
    }

    function reset(): void {
        for (const tab of Documents.tabs.slice())
            Documents.close(tab);
        for (const call of Backend.calls.filter(call => call.method === "doc.close"))
            call.callback?.({
                "ok": true
            });
        Backend.calls = [];
        questions = [];
        restricted = 0;
        failures = [];
    }

    function attempt(run: var): var {
        try {
            return run();
        } catch (error) {
            failures.push(String(error));
            return null;
        }
    }

    function report(name: string): void {
        if (failures.length > 0)
            console.info(`fail ${name}: ${failures.join("; ")}`);
        else
            console.info(`pass ${name}`);
        reset();
    }

    Component.onCompleted: {
        Documents.signatureQuestion.connect(request => questions.push(request));
        Documents.restrictionQuestion.connect(() => restricted++);
        for (const name in tests)
            steps.push(() => {
                attempt(tests[name]);
                report(name);
            });
        for (const name in lateTests) {
            let kept = null;
            steps.push(() => kept = attempt(lateTests[name][0]));
            steps.push(() => {
                attempt(() => lateTests[name][1](kept));
                report(name);
            });
        }
    }

    Timer {
        interval: 20
        running: true
        repeat: true
        onTriggered: {
            const step = root.steps.shift();
            if (step) {
                step();
                return;
            }
            console.info("done");
            Qt.quit();
        }
    }
}
