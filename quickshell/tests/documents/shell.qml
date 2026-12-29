import QtQuick
import Quickshell
import qs.Common
import qs.DCommon.Common
import qs.Modules
import qs.Modules.Dialogs
import qs.Modules.Edit
import qs.Modules.Forms
import qs.Modules.Pages
import qs.Modules.Search
import qs.Modules.Sidebar
import qs.Modules.View
import qs.Services

// Prints "pass NAME" or "fail NAME: ..." for documents.test.js, and "done".
ShellRoot {
    id: root

    property var questions: []
    property int restricted: 0
    property var failures: []
    // what the save questions take for the time in ms, so only a step moves it
    property real now: 0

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

    // also answers the closing, without which the file isn't opened again
    function discard(document: PdfDocument): void {
        Documents.close(document);
        for (const call of Backend.calls.filter(call => call.method === "doc.close"))
            call.callback();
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
            "cut pages that are gone for good are said to be": () => {
                const document = opened();
                const gone = {
                    "ok": false,
                    "code": "NOTFOUND"
                };
                PageEdits.clip = {
                    "docId": document.docId,
                    "pages": [
                        {
                            "id": "p9",
                            "rev": 1
                        }
                    ]
                };
                ToastService.dismiss();
                PageEdits.paste(document, "p1", null);
                Backend.answer(0, gone);
                eq("forgotten", PageEdits.clip, null);
                eq("said", [ToastService.active, ToastService.message], [true, "These pages can't be pasted any more"]);
                PageEdits.duplicate(document, ["p1"], null);
                Backend.answer(1, gone);
                eq("a duplicate is no paste", ToastService.message, "Couldn't change the pages");
                ToastService.dismiss();
            },
            "pages pasted into another document say why nothing happens": () => {
                const document = opened();
                PageEdits.clip = {
                    "docId": "another",
                    "pages": [
                        {
                            "id": "p9",
                            "rev": 1
                        }
                    ]
                };
                ToastService.dismiss();
                PageEdits.paste(document, "p1", null);
                eq("nothing is sent", methods(), []);
                eq("said", [ToastService.active, ToastService.message], [true, "Pages can only be pasted within their document"]);
                ToastService.dismiss();
                PageEdits.clip = null;
                PageEdits.paste(document, "p1", null);
                eq("an empty clipboard says nothing", ToastService.active, false);
            },
            "a picture that can't be inserted says why": () => {
                eq("a kind that isn't taken", Inserts.reason("NOTPDF"), "Only PDF, PNG, JPEG, WebP and TIFF files can be inserted");
                const document = opened();
                ToastService.dismiss();
                Inserts.add(document, [
                    {
                        "path": "/large.png",
                        "name": "large.png"
                    }
                ], "p1", false);
                Backend.answer(0, {
                    "ok": false,
                    "code": "TOOLARGE",
                    "reason": "pixels"
                });
                eq("too many pixels", ToastService.message, "This image has too many pixels");
                ToastService.dismiss();
            },
            "a mode chosen while the file is loaded again holds in the new version": () => {
                // the old document's answer comes before the new version, or after it
                for (const early of [true, false]) {
                    const document = opened({
                        "mode": "browse"
                    });
                    document.reload(false, false, () => true, null);
                    document.setMode("edit");
                    if (early)
                        Backend.answer(1, {
                            "ok": true
                        });
                    Backend.answer(0, state(1, {
                        "docId": "d2",
                        "replaces": "d1",
                        "mode": "browse"
                    }));
                    if (!early)
                        Backend.answer(1, {
                            "ok": false,
                            "code": "NOTFOUND"
                        });
                    const last = Backend.calls[Backend.calls.length - 1];
                    eq(`asked again, early ${early}`, [last.method, last.params.docId, last.params.mode], ["doc.setMode", "d2", "edit"]);
                    discard(document);
                }
            },
            "the last of several modes chosen during a reload wins": () => {
                const document = opened({
                    "mode": "browse"
                });
                document.reload(false, false, () => true, null);
                document.setMode("edit");
                document.setMode("browse");
                Backend.answer(0, state(1, {
                    "docId": "d2",
                    "replaces": "d1",
                    "mode": "browse"
                }));
                for (let i = 1; i < Backend.calls.length; i++)
                    Backend.answer(i, {
                        "ok": true
                    });
                eq("to the new one", sent("doc.setMode").filter(params => params.docId === "d2").map(params => params.mode), ["edit", "browse"]);
                discard(document);
            },
            "a switch to editing asks when the new version allows no changes": () => {
                const asked = [];
                const note = document => asked.push(document.docId);
                Documents.restrictionQuestion.connect(note);
                const document = opened({
                    "mode": "browse"
                });
                document.reload(false, false, () => true, null);
                document.setMode("edit");
                Backend.answer(1, {
                    "ok": true
                });
                Backend.answer(0, state(1, {
                    "docId": "d2",
                    "replaces": "d1",
                    "mode": "browse",
                    "canEdit": false
                }));
                Documents.restrictionQuestion.disconnect(note);
                eq("asked", asked, ["d2"]);
                eq("not switched", sent("doc.setMode").length, 1);
                discard(document);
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
            "a file whose name is no text has a tab of its own": () => {
                const odd = "file:///x/caf%E9.pdf";
                Documents.open([odd]);
                eq("title", Documents.current.title, "caf�.pdf");
                eq("asked for", sent("doc.open")[0].path, odd);
                eq("where it is", AppPaths.shortenHome(odd), "/x/caf�.pdf");
                const document = opened({
                    "path": odd,
                    "title": "caf�.pdf"
                });
                Documents.open(["/x/caf%E9.pdf"]);
                eq("the readable one beside it", [Documents.tabs.map(tab => tab.title), sent("doc.open").map(params => params.path)], [["caf�.pdf", "caf%E9.pdf"], ["/x/caf%E9.pdf"]]);
                Documents.open([odd]);
                eq("the same tab again", [Documents.current === document, Documents.tabs.length, sent("doc.open").length], [true, 2, 1]);
            },
            "saving such a file elsewhere starts in its folder": () => {
                for (const [path, folder] of [["file:///x/caf%E9.pdf", "/x"], ["file:///b%FF/a.pdf", "file:///b%FF"]]) {
                    flow.saveAs(opened({
                        "docId": path,
                        "path": path
                    }));
                    eq(path, sent("dialog.save")[0].folder, folder);
                    reply("dialog.save", {
                        "ok": false,
                        "code": "CANCELED"
                    });
                }
            },
            "half of a UTF-16 pair in a dropped name isn't taken for text": () => {
                // QML decodes it where other engines fail
                eq("address", AppPaths.fromUrl("file:///x/%ED%A0%80.pdf"), "file:///x/%ED%A0%80.pdf");
                eq("shown", AppPaths.baseName("file:///x/%ED%A0%80.pdf"), "���.pdf");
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
            "closing and quitting take the place along": () => {
                const first = opened();
                const second = opened({
                    "docId": "d2",
                    "path": "/b.pdf"
                });
                const place = {
                    "page": "p1",
                    "y": 5,
                    "zoom": 2
                };
                first.sentPlace = place;
                second.sentPlace = place;
                Documents.close(first);
                eq("closing", Backend.calls[0].params.place, place);
                Documents.quit([]);
                const of = docId => Object.assign({
                        "docId": docId
                    }, place);
                eq("quitting, also the one still closing", Backend.calls[1].place, [of("d1"), of("d2")]);
            },
            "the recent list is read again when it changes, and the latest answer counts": () => {
                const items = name => ({
                            "ok": true,
                            "items": [
                                {
                                    "path": name
                                }
                            ]
                        });
                Backend.calls = [];
                Documents.showStart();
                Backend.handlers["recent"]({});
                Documents.windowActive = false;
                Documents.windowActive = true;
                const asked = Backend.calls.map((call, index) => call.method === "recent.list" ? index : -1).filter(index => index >= 0);
                eq("on a change and on coming back to the window", asked.length, 2);
                Backend.answer(asked[1], items("/new.pdf"));
                Backend.answer(asked[0], items("/old.pdf"));
                eq("an answer that is overtaken", Documents.recent.map(item => item.path), ["/new.pdf"]);
                opened();
                Backend.handlers["recent"]({});
                eq("not while a document is in front", methods(), []);
                Documents.close(Documents.current);
            },
            "the start page has a tab while it shows, which goes back to the file read last": () => {
                const strip = () => [Documents.tabs.length, Documents.tabModel.count];
                eq("without a document", strip(), [0, 1]);
                const first = opened();
                const second = opened({
                    "docId": "d2",
                    "path": "/b.pdf"
                });
                eq("none beside a document", strip(), [2, 2]);
                Documents.activate(0);
                Documents.showStart();
                Documents.showStart();
                eq("one at most", strip(), [2, 3]);
                Documents.move(2, 0);
                eq("it stays last", Documents.tabs.map(tab => tab.docId), ["d1", "d2"]);
                Documents.move(0, 2);
                eq("and documents stay before it", Documents.tabs.map(tab => tab.docId), ["d2", "d1"]);
                Documents.tabDragged = true;
                Documents.activate(1);
                eq("kept while a tab is dragged", strip(), [2, 3]);
                Documents.tabDragged = false;
                eq("and gone after", strip(), [2, 2]);
                Documents.showStart();
                Documents.closeStart();
                eq("back to the one used last", [Documents.current === first, strip()], [true, [2, 2]]);
                Documents.showStart();
                Documents.cycle(-1);
                eq("backwards from it to the last tab", [Documents.current === first, strip()], [true, [2, 2]]);
                Documents.showStart();
                Documents.cycle(1);
                eq("forwards to the first", Documents.current === second, true);
                Documents.showStart();
                Documents.close(second);
                Documents.closeStart();
                eq("that one is gone", [Documents.current === first, strip()], [true, [1, 1]]);
                Documents.close(first);
                Documents.closeStart();
                eq("nothing to go back to", [Documents.current, strip()], [null, [0, 1]]);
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

    function box(id: string, limit: int): var {
        return {
            "id": id,
            "name": id,
            "label": "",
            "type": "text",
            "rect": [50, id === "two" ? 720 : 750, limit ? 12 : 200, 16],
            "turns": 0,
            "values": [],
            "maxLength": limit,
            "comb": 0
        };
    }

    // Two fields for one character on page 1, the first of them open, and others on page 9, too far away to be there
    // already. Every document has an id of its own, since what was filled in is remembered by it.
    function openBoxes(docId: string, others: var): var {
        const field = () => find(item => item.objectName === "field-one");
        return [() => {
                kept = {
                    "docId": docId,
                    "fields": {
                        "a1": [box("one", 1), box("two", 1)],
                        "a9": others
                    },
                    "filled": []
                };
                Documents.early = null;
                Documents.open(["/a.pdf"]);
                reply("doc.open", boxesAt(1));
            }, () => {
                readBoxes();
                return field() !== null;
            }, () => {
                field().Accessible.pressAction();
            }, () => typedIn() !== null];
    }

    function boxesAt(rev: int): var {
        return state(rev, {
            "docId": kept.docId,
            "canFill": true,
            "form": "fields",
            "pages": long(9, "a")
        });
    }

    // an answer can ask for the page after it
    function readBoxes(): void {
        for (let call; call = Backend.calls.find(call => call.method === "page.info" && !call.answered); ) {
            call.answered = true;
            call.callback({
                "ok": true,
                "links": [],
                "annots": [],
                "fields": JSON.parse(JSON.stringify(kept.fields[call.params.page] ?? []))
            });
        }
    }

    // answers what was filled in, until it is that many
    function boxesFilled(count: int): bool {
        const edit = Backend.calls.find(call => call.method === "doc.edit" && !call.answered);
        if (edit) {
            const rev = kept.filled.push([edit.params.op.id, ...edit.params.op.values]) + 1;
            Backend.handlers.doc(boxesAt(rev));
            reply("doc.edit", {
                "ok": true,
                "rev": rev
            });
        }
        return kept.filled.length === count;
    }

    function typedIn(): TextInput {
        return window.contentItem.Window.activeFocusItem as TextInput;
    }

    // into what has the keyboard, over what is selected there, as the keys do
    function typeKeys(keys: string): void {
        for (const key of keys) {
            const editor = typedIn();
            editor.remove(editor.selectionStart, editor.selectionEnd);
            editor.insert(editor.cursorPosition, key);
        }
    }

    // the pages are asked for their fields again
    function changedForm(): void {
        Backend.handlers.doc(boxesAt(1));
    }

    function pressUndo(): void {
        FormState.takesStep({
            "key": Qt.Key_Z,
            "modifiers": Qt.ControlModifier
        }, typedIn());
    }

    // the undo of what was done last, in a field on page 1 or, with a page's id, on all of it
    function boxUndone(id: string): bool {
        boxesFilled(0);
        if (!Backend.calls.some(call => call.method === "doc.undo" && !call.answered))
            return false;
        const rev = Documents.current.rev + 1;
        Backend.handlers.doc(boxesAt(rev));
        reply("doc.undo", {
            "ok": true,
            "rev": rev,
            "places": [placeOn("a1", kept.fields.a1.find(field => field.id === id)?.rect ?? null)]
        });
        return true;
    }

    function finishedEarly(docId: string, field: var, value: string): var {
        return [...openBoxes(docId, [field]), () => {
                typeKeys("12");
                readBoxes();
                typeKeys("34X");
                Documents.current.finishRequested();
            }, () => boxesFilled(3), () => {
                eq("filled in", kept.filled, [["one", "1"], ["two", "2"], [field.id, value]]);
            }];
    }

    // These run in the real window, step by step. One that returns false is tried again for a while.
    readonly property var windowTests: ({
            "the start page's tab is in front, and closes only back to a document": [() => {
                    windowLoader.active = true;
                    start();
                    reply("recovery.list", listed([]));
                }, () => window?.contentItem?.Window.window?.visible ?? false, () => {
                    const tab = () => find(item => item.title === "New tab" && item.closable !== undefined);
                    eq("alone", [tab()?.current, tab()?.closable], [true, false]);
                    window.run("close");
                    const document = opened();
                    eq("not beside a document", tab(), null);
                    Documents.showStart();
                    eq("in front, with a button", [tab()?.current, tab()?.closable], [true, true]);
                    window.run("close");
                    eq("Ctrl+W goes back", Documents.current === document, true);
                    window.run("close");
                    eq("closing the only one leaves the window on it", [Documents.tabs.length, tab()?.current, window.visible], [0, true, true]);
                }],
            "a field for one character passes the keyboard on, and nothing typed on the way to the next page is lost": [...openBoxes("b1", [box("three", 1), box("name", 0)]), () => {
                    // the pages after it aren't read yet, and then not in view yet
                    typeKeys("1234a");
                    readBoxes();
                    typeKeys("da");
                }, () => {
                    readBoxes();
                    return boxesFilled(3) && typedIn()?.text === "4ada";
                }, () => {
                    eq("filled in", kept.filled, [["one", "1"], ["two", "2"], ["three", "3"]]);
                }],
            "who leaves a field before the next page is read stays where they are": [...openBoxes("b2", [box("three", 1)]), () => {
                    typeKeys("12");
                    pagesOf().forceActiveFocus();
                    readBoxes();
                }, aWhile, () => {
                    eq("back on the pages", [typedIn() === null, pagesOf().currentPageId], [true, "a1"]);
                    find(item => item.objectName === "field-two").Accessible.pressAction();
                }, () => typedIn() !== null, () => {
                    typedIn().remove(0, 1);
                    typeKeys("3");
                    Documents.current.finishRequested();
                    readBoxes();
                }, aWhile, () => {
                    eq("after the field was finished", [typedIn() === null, pagesOf().currentPageId], [true, "a1"]);
                }],
            "a digit that Ctrl+Z took back can be typed anew at once": [...openBoxes("b5", [box("three", 1)]), () => {
                    typeKeys("1");
                    pressUndo();
                    // the answer isn't there yet
                    typeKeys("5");
                }, () => boxUndone("one"), () => {
                    readBoxes();
                    return boxesFilled(2) && typedIn() !== null;
                }, () => {
                    typeKeys("7");
                }, () => {
                    readBoxes();
                    return boxesFilled(3);
                }, () => {
                    eq("filled in", kept.filled, [["one", "1"], ["one", "5"], ["two", "7"]]);
                }],
            "an undo opens no field once the user went on elsewhere, nor when it came from elsewhere": [...openBoxes("b6", [box("three", 1)]), () => {
                    typeKeys("1");
                    pressUndo();
                    pagesOf().forceActiveFocus();
                }, () => boxUndone("one"), () => readBoxes(), aWhile, () => {
                    readBoxes();
                    eq("elsewhere", typedIn() === null, true);
                    Documents.current.undo();
                }, () => boxUndone("one"), () => readBoxes(), aWhile, () => {
                    readBoxes();
                    eq("from the toolbar", typedIn() === null, true);
                }],
            "an undo in a longer field leads back to it, and one of no text to the field that was open": [...openBoxes("b7", [box("three", 1)]), () => {
                    kept.fields.a1.push(box("name", 0));
                    changedForm();
                }, () => {
                    readBoxes();
                    return find(item => item.objectName === "field-name") !== null;
                }, () => {
                    find(item => item.objectName === "field-name").Accessible.pressAction();
                }, () => typedIn()?.text === "", () => {
                    typeKeys("Hello");
                    find(item => item.objectName === "field-one").Accessible.pressAction();
                    pressUndo();
                    kept.fields.a1[2].values = ["Hell"];
                    typeKeys("p");
                }, () => boxUndone("name"), () => {
                    readBoxes();
                    return typedIn()?.text === "Hellp";
                }, () => {
                    find(item => item.objectName === "field-one").Accessible.pressAction();
                    pressUndo();
                    typeKeys("5");
                }, () => boxUndone("a1"), () => {
                    readBoxes();
                    return boxesFilled(3);
                }, () => {
                    eq("filled in", kept.filled, [["name", "Hello"], ["name", "Hellp"], ["one", "5"]]);
                }],
            "what is typed before a field for one character shows is kept when it is finished": finishedEarly("b3", box("three", 1), "3"),
            "what is typed before a longer field shows is kept when it is finished": finishedEarly("b4", box("name", 0), "34X"),
            "a window that starts with a protected document has the cursor in the field": [() => {
                    start();
                    reply("recovery.list", listed(["/a.pdf"], true));
                    windowLoader.active = true;
                }, () => window?.contentItem?.Window.window?.visible ?? false, () => focused(field()), () => {
                    window.closeDocument(Documents.current);
                }, () => named("Cancel")?.enabled ?? false, () => {
                    named("Cancel").click();
                }, () => named("Cancel") === null && focused(field())],
            "recovered documents come back in order, one at a time, and an opened file stays in front": [() => {
                    start();
                    Documents.open(["/c.pdf", "/a.pdf"]);
                    eq("opening waits", sent("doc.open"), []);
                    reply("recovery.list", listed(["/a.pdf", "/b.pdf", "", "/e.pdf"]));
                    eq("tabs", Documents.tabs.map(tab => tab.path), ["/a.pdf", "/b.pdf", "", "/e.pdf", "/c.pdf"]);
                    eq("in front", Documents.current.path, "/c.pdf");
                    eq("opened as usual", sent("doc.open"), [
                        {
                            "path": "/c.pdf"
                        }
                    ]);
                    eq("one at a time", sent("recovery.open"), [
                        {
                            "id": "r1"
                        }
                    ]);
                    reply("doc.open", state(1, {
                        "docId": "d9",
                        "path": "/c.pdf"
                    }));
                    reply("recovery.open", recovered("/a.pdf"));
                    const [first, second, third] = Documents.tabs;
                    eq("back", [first.ready, first.dirty, first.mode, first.docId], [true, true, "edit", "/a.pdf"]);
                    eq("told", [ToastService.active, ToastService.message], [true, "Unsaved changes are back"]);
                    ToastService.dismiss();
                    reply("recovery.open", recovered("/b.pdf"));
                    eq("told once", [second.ready, ToastService.active], [true, false]);
                    reply("recovery.open", recovered("", {
                        "docId": "d3",
                        "draftLost": true
                    }));
                    eq("what is missing", [third.ready, ToastService.active, ToastService.message], [true, true, "An unfinished text or drawing couldn't be brought back"]);
                    eq("in the order of the list", sent("recovery.open").map(params => params.id), ["r1", "r2", "r3", "r4"]);
                    eq("still in front", Documents.current.path, "/c.pdf");
                }],
            "without a file to open, the first recovered document is in front": [() => {
                    start();
                    reply("recovery.list", listed(["/a.pdf", "/b.pdf"]));
                    eq("in front", Documents.current.path, "/a.pdf");
                }],
            "a backend that can't list anything opens files as before": [() => {
                    start();
                    Documents.open(["/a.pdf"]);
                    Documents.create();
                    reply("recovery.list", {
                        "error": "unknown method"
                    });
                    eq("a new one after them", [Documents.tabs.map(tab => tab.path), Documents.currentIndex, sent("doc.new").length], [["/a.pdf", ""], 1, 1]);
                    eq("opened", sent("doc.open"), [
                        {
                            "path": "/a.pdf"
                        }
                    ]);
                }],
            "after a lost connection nothing gets a second tab": [() => {
                    start();
                    reply("recovery.list", listed(["/a.pdf"]));
                    start();
                    reply("recovery.list", listed(["/a.pdf"]));
                    eq("tabs", Documents.tabs.length, 1);
                }],
            "a connection lost while documents come back fails none of them": [() => {
                    start();
                    reply("recovery.list", listed(["/a.pdf", "/b.pdf"]));
                    loseConnection();
                    eq("they wait", [Documents.tabs.map(tab => tab.stage), sent("recovery.open").length], [["loading", "loading"], 1]);
                    Backend.connected = true;
                    reply("recovery.list", listed(["/a.pdf", "/b.pdf"]));
                    reply("recovery.open", recovered("/a.pdf"));
                    reply("recovery.open", recovered("/b.pdf"));
                    eq("each once, in order", [Documents.tabs.map(tab => tab.docId), sent("recovery.open").map(params => params.id)], [["/a.pdf", "/b.pdf"], ["r1", "r1", "r2"]]);
                }],
            "a file opens only once everything closing it is done": [() => {
                    start();
                    reply("recovery.list", listed(["/a.pdf", "/a.pdf"], true));
                    for (const tab of Documents.tabs.slice())
                        Documents.close(tab);
                    Documents.open(["/a.pdf"]);
                    reply("recovery.discard", {
                        "ok": true
                    });
                    eq("one is left", sent("doc.open").length, 0);
                    reply("recovery.discard", {
                        "ok": true
                    });
                    eq("done", sent("doc.open").length, 1);
                }],
            "the password field gets the cursor from a text that is being typed": [() => {
                    start();
                    reply("recovery.list", listed(["/a.pdf"], true));
                    typeText("/b.pdf", "typed");
                }, () => Documents.activate(0), () => focused(field())],
            "a document that arrives without a tab doesn't wait for those coming back": [() => {
                    start();
                    reply("recovery.list", listed(["/a.pdf"]));
                    Documents.open(["/b.pdf"]);
                    Documents.close(Documents.current);
                    reply("doc.open", state(1, {
                        "docId": "d8",
                        "path": "/b.pdf"
                    }));
                    eq("closed", sent("doc.close").map(params => params.docId), ["d8"]);
                }],
            "a protected document asks for each password it needs": [() => {
                    start();
                    reply("recovery.list", listed(["/a.pdf"], true));
                    eq("doesn't try without", [Documents.current.stage, sent("recovery.open")], ["password", []]);
                }, () => focused(field()), () => {
                    eq("detail", page().detail, "a.pdf");
                    field().text = "wrong";
                    named("Unlock").click();
                    eq("sent", sent("recovery.open"), [
                        {
                            "id": "r1",
                            "password": "wrong"
                        }
                    ]);
                    reply("recovery.open", asks("a.pdf", true));
                    eq("wrong", [page().visible, field().isError, field().text], [true, true, "wrong"]);
                }, () => focused(field()), () => {
                    field().text = "right";
                    page().submit();
                    reply("recovery.open", asks("photo.pdf", false));
                    eq("the inserted file", [field().isError, field().text, page().detail], [false, "", "photo.pdf\nInserted into a.pdf"]);
                }, () => focused(field()), () => {
                    field().text = "other";
                    page().submit();
                    // another inserted file of the same name
                    reply("recovery.open", asks("photo.pdf", false));
                    eq("the next one", [field().isError, field().text], [false, ""]);
                    field().text = "third";
                    page().submit();
                    reply("recovery.open", recovered("/a.pdf"));
                    eq("open", [Documents.current.ready, Documents.current.dirty, page()], [true, true, null]);
                }],
            "what can't be brought back offers the file as it is": [() => {
                    start();
                    reply("recovery.list", listed(["/a.pdf", ""]));
                    reply("recovery.open", {
                        "ok": false,
                        "code": "RECOVERY"
                    });
                    reply("recovery.open", {
                        "ok": false,
                        "code": "NODOC"
                    });
                }, () => named("Open the file") !== null, () => {
                    const texts = find(item => item.title === "Couldn't bring back the changes" && item.visible);
                    eq("detail", texts?.detail, "/a.pdf\nThe file itself is as it was last saved.");
                    named("Open the file").click();
                    eq("loads it", sent("doc.open"), [
                        {
                            "path": "/a.pdf"
                        }
                    ]);
                    reply("doc.open", state(1));
                    eq("as saved", [Documents.current.ready, Documents.current.dirty], [true, false]);
                    Documents.activate(1);
                    eq("a new one has no file", [Documents.current.stage, named("Open the file"), named("Try again")], ["failed", null, null]);
                    const nameless = find(item => item.title === "Couldn't bring back the changes" && item.visible);
                    eq("nor a path", nameless?.detail, "Untitled");
                    window.closeDocument(Documents.current);
                    eq("closes without a question", Documents.tabs.length, 1);
                }],
            "changes that are only not back yet are said to be still stored": [() => {
                    start();
                    reply("recovery.list", listed(["/a.pdf", ""]));
                    reply("recovery.open", {
                        "ok": false,
                        "code": "NOSPACE"
                    });
                    reply("recovery.open", {
                        "error": "timeout"
                    });
                }, () => named("Open the file") !== null, () => {
                    const shown = () => find(item => item.title === "The changes aren't back yet" && item.visible)?.detail;
                    eq("a file", shown(), "/a.pdf\nThey are still stored and are tried again at the next start.");
                    Documents.activate(1);
                    eq("a new one", [shown(), named("Open the file")], ["Untitled\nThey are still stored and are tried again at the next start.", null]);
                    window.closeDocument(Documents.current);
                    eq("closing keeps them", [Documents.tabs.length, sent("recovery.discard")], [1, []]);
                    named("Open the file").click();
                    eq("opens the file", sent("doc.open").length, 1);
                }],
            "closing one that waits asks, and has nothing to save": [() => {
                    start();
                    reply("recovery.list", listed(["/a.pdf", "/b.pdf"]));
                    window.closeDocument(Documents.tabs[0]);
                }, () => named("Don't save")?.enabled ?? false, () => {
                    eq("buttons", [named("Save"), named("Cancel") !== null], [null, true]);
                    named("Cancel").click();
                }, () => named("Cancel") === null, () => {
                    eq("kept", Documents.tabs.length, 2);
                    window.closeDocument(Documents.tabs[0]);
                }, () => named("Don't save")?.enabled ?? false, longerThanADoubleClick, () => {
                    named("Don't save").click();
                    eq("given up", [Documents.tabs.map(tab => tab.path), sent("recovery.discard"), sent("doc.close")], [["/b.pdf"], [
                            {
                                "id": "r1"
                            }
                        ], []]);
                    eq("the next one waits for it", sent("recovery.open").length, 1);
                    Documents.open(["/a.pdf"]);
                    eq("so does the file", sent("doc.open"), []);
                    reply("recovery.discard", {
                        "ok": true
                    });
                    reply("recovery.open", {
                        "ok": false,
                        "code": "NODOC"
                    });
                    eq("then both go on", [sent("recovery.open").map(params => params.id), sent("doc.open").length], [["r1", "r2"], 1]);
                }],
            "closing the others asks about each that waits": [() => {
                    start();
                    reply("recovery.list", listed(["/a.pdf", "/b.pdf", "/c.pdf"], true));
                    window.closeOthers(Documents.tabs[2]);
                }, () => named("Don't save")?.enabled ?? false, longerThanADoubleClick, () => {
                    named("Don't save").click();
                    eq("nothing yet", [Documents.current.path, sent("recovery.discard")], ["/b.pdf", []]);
                }, () => named("Save changes to b.pdf?") !== null && (named("Don't save")?.enabled ?? false), longerThanADoubleClick, () => {
                    named("Don't save").click();
                    eq("both", [Documents.tabs.map(tab => tab.path), sent("recovery.discard").map(params => params.id)], [["/c.pdf"], ["r1", "r2"]]);
                }],
            "one that comes back while the question is open can be saved": [() => {
                    start();
                    reply("recovery.list", listed(["/a.pdf"]));
                    window.closeDocument(Documents.tabs[0]);
                }, () => named("Don't save")?.enabled ?? false, longerThanADoubleClick, () => {
                    reply("recovery.open", recovered("/a.pdf"));
                    eq("save", named("Save")?.enabled, true);
                    named("Don't save").click();
                    eq("given up", [sent("recovery.discard"), sent("doc.close").map(params => params.docId)], [[], ["/a.pdf"]]);
                }],
            "one that fails while the question is open stays, to be seen": [() => {
                    start();
                    reply("recovery.list", listed(["/a.pdf"]));
                    window.closeDocument(Documents.tabs[0]);
                }, () => named("Don't save")?.enabled ?? false, () => {
                    reply("recovery.open", {
                        "ok": false,
                        "code": "RECOVERY"
                    });
                }, () => named("Don't save") === null, () => {
                    eq("failure", [Documents.tabs.length, named("Couldn't bring back the changes") !== null], [1, true]);
                    window.closeDocument(Documents.tabs[0]);
                    eq("closes then", Documents.tabs.length, 0);
                }],
            "closing several shows the one that failed": [() => {
                    start();
                    reply("recovery.list", listed(["/a.pdf", "/b.pdf", "/c.pdf"]));
                    reply("recovery.open", recovered("/a.pdf"));
                    window.closeOthers(Documents.tabs[2]);
                }, () => named("Don't save")?.enabled ?? false, longerThanADoubleClick, () => {
                    reply("recovery.open", {
                        "ok": false,
                        "code": "RECOVERY"
                    });
                    named("Don't save")?.click();
                    eq("in front, and all stay", [Documents.current.path, Documents.tabs.length], ["/b.pdf", 3]);
                }],
            "quitting doesn't ask about those that wait": [() => {
                    start();
                    reply("recovery.list", listed(["/a.pdf", "/b.pdf"], true));
                    window.requestClose();
                }, () => Backend.calls.some(call => call.method === "quit"), () => {
                    eq("nothing given up", [Backend.calls.find(call => call.method === "quit").params, sent("recovery.discard")], [[], []]);
                    window.comeBack();
                }],
            "removing the restrictions says where the original is if the file was damaged": [() => {
                    Documents.open(["/a.pdf"]);
                    reply("doc.open", sized(1, {
                        "canEdit": false
                    }));
                    Documents.current.setMode("edit");
                }, () => named("Remove restrictions")?.enabled ?? false, () => {
                    named("Remove restrictions").click();
                    reply("doc.unlock", {
                        "ok": false,
                        "code": "NOSPACE",
                        "kept": "/state/.inplace-1.orig"
                    });
                }, () => named("Close") !== null, () => {
                    eq("path", named("/state/.inplace-1.orig") !== null, true);
                    eq("its folder", find(item => item.objectName === "kept-show" && item.visible) !== null, true);
                    eq("reason", named("The disk is full, and the file is damaged now. The original is kept here:") !== null, true);
                    eq("nothing to try again", [named("Remove restrictions") === null, named("Create copy") === null], [true, true]);
                    named("Close").click();
                }, () => named("Close") === null, () => Documents.current.setMode("edit"), () => named("Remove restrictions")?.enabled ?? false, () => {
                    eq("asked anew", named("/state/.inplace-1.orig"), null);
                    named("Cancel").click();
                }, () => named("Cancel") === null],
            "turning a page around starts an open search again, an annotation doesn't": [() => {
                    Documents.open(["/a.pdf"]);
                    reply("doc.open", sized(1, {
                        "pages": [["p1", 600, 800, 1, 0]]
                    }));
                    window.openSearch();
                    find(item => item.objectName === "searchField").text = "word";
                }, () => sent("search.start").length > 0, () => {
                    reply("search.start", {
                        "ok": true
                    });
                    Backend.handlers.doc(sized(2, {
                        "pages": [["p1", 600, 800, 2, 0]],
                        "annotPages": ["p1"]
                    }));
                }, aWhile, () => {
                    eq("an annotation", sent("search.start").length, 1);
                    Backend.handlers.doc(sized(3, {
                        "pages": [["p1", 600, 800, 3, 2]],
                        "annotPages": ["p1"]
                    }));
                }, () => sent("search.start").length > 1, () => {
                    reply("search.start", {
                        "ok": true
                    });
                    window.closeSearch();
                }],
            "the search for annotations ends with their list": [() => {
                    SessionData.sidebarView = "annots";
                    open("/a.pdf");
                }, () => sent("annots.scan").length > 0, () => {
                    window.toggleSidebar();
                    eq("closed", sent("annots.stop"), [
                        {
                            "docId": "d1",
                            "scanId": sent("annots.scan")[0].scanId
                        }
                    ]);
                    reply("annots.stop", {
                        "error": "unknown method"
                    });
                    window.toggleSidebar();
                }, () => sent("annots.scan").length > 1, () => {
                    const [first, second] = sent("annots.scan").map(params => params.scanId);
                    Backend.handlers.annots({
                        "docId": "d1",
                        "scanId": first,
                        "items": [note],
                        "done": true
                    });
                    eq("a late event", named("No annotations"), null);
                    Documents.open(["/b.pdf"]);
                    reply("doc.open", sized(1, {
                        "docId": "d2",
                        "path": "/b.pdf"
                    }));
                    eq("another document", sent("annots.stop").map(params => [params.docId, params.scanId]), [["d1", first], ["d1", second]]);
                    Backend.handlers.annots({
                        "docId": "d2",
                        "scanId": sent("annots.scan")[2]?.scanId,
                        "items": [],
                        "done": true
                    });
                    eq("listed", named("No annotations") !== null, true);
                    window.toggleSidebar();
                    window.toggleSidebar();
                    eq("a finished one stays", [sent("annots.stop").length, sent("annots.scan").length], [2, 3]);
                    SessionData.sidebarView = "thumbs";
                }],
            "a long list of annotations isn't put together anew for each part of it": [() => {
                    SessionData.sidebarView = "annots";
                    Documents.open(["/a.pdf"]);
                    reply("doc.open", sized(1, {
                        "pages": Array.from({
                            "length": 100
                        }, (_, i) => [`p${i + 1}`, 600, 800, 1])
                    }));
                }, () => sent("annots.scan").length > 0, () => {
                    const list = sidebarList();
                    let made = 0;
                    list.rowsChanged.connect(() => made++);
                    partsMade = () => made;
                    foundOn(1, "first", false);
                    eq("the start is shown at once", listedNotes(), ["first"]);
                    for (let page = 2; page <= 100; page++)
                        foundOn(page, `on ${page}`, false);
                }, () => listedNotes().length === 100, () => {
                    eq("few steps", partsMade() <= 3 ? "few" : partsMade(), "few");
                    // what is known of a page by its own answer is newer than a part of the scan before it
                    foundOn(1, "old", false);
                    Backend.handlers.doc(sized(2, {
                        "pages": Documents.current.pages,
                        "annotPages": ["p1"]
                    }));
                    for (const call of Backend.calls.filter(call => call.method === "page.info" && call.params.page === "p1" && !call.answered)) {
                        call.answered = true;
                        call.callback({
                            "ok": true,
                            "links": [],
                            "annots": [noteOn(1, "new")]
                        });
                    }
                }, () => listedNotes()[0] === "new", () => {
                    foundOn(100, "last", true);
                    eq("the end is shown at once", [listedNotes().length, listedNotes()[0], listedNotes()[99], sidebarList().done], [100, "new", "last", true]);
                    SessionData.sidebarView = "thumbs";
                }],
            "a press in the middle of a tiny text box reaches it": [() => {
                    open("/a.pdf");
                    Documents.current.setMode("edit");
                    Backend.handlers.doc(sized(1));
                    reply("doc.setMode", {
                        "ok": true
                    });
                }, () => EditState.active, () => {
                    const side = 8 * EditState.view.pixelRatio / EditState.view.pageScale;
                    EditState.choose(Object.assign({}, textBox, {
                        "rect": [50, 50, side, side],
                        "can": {
                            "comment": true,
                            "move": true,
                            "resize": true
                        }
                    }));
                }, () => find(item => item.objectName === "handle-nw") !== null, () => {
                    const frame = find(item => item.objectName === "handle-nw").parent;
                    const at = (x, y) => frame.children.filter(item => item.objectName.startsWith("handle") && item.visible && item.contains(item.mapFromItem(frame, frame.width * x, frame.height * y))).length > 0;
                    eq("middle and corners", [at(0.5, 0.5), at(0, 0), at(1, 1), at(0.1, 0.9)], [false, true, true, true]);
                    EditState.choose(null);
                }],
            "changes that can't be kept are told": [() => {
                    Backend.handlers.recovery({
                        "code": "EACCES"
                    });
                    eq("any reason", ToastService.message, "Changes can't be kept in case of a crash. Save your work.");
                    Backend.handlers.recovery({
                        "code": "NOSPACE"
                    });
                    eq("a full disk", ToastService.message, "The disk is full. Changes can't be kept in case of a crash.");
                }],
            "Cancel at the signature question takes a drawing back": [() => {
                    open("/a.pdf");
                    EditState.startStroke("p1", 100, 100);
                    EditState.growStroke(200, 200, 0);
                    EditState.finishDrawing();
                }, ...declined(), () => {
                    eq("nothing is left of it", leftOver(), [null, null, 0, 0, false]);
                }],
            "a drawing is kept when closing led to the question": [() => {
                    open("/a.pdf");
                    EditState.startStroke("p1", 100, 100);
                    EditState.growStroke(200, 200, 0);
                    EditState.endStroke();
                    window.requestClose();
                }, () => named("Save")?.enabled ?? false, () => {
                    named("Save").click();
                }, ...declined(), () => {
                    eq("still there", [EditState.unsent(Documents.current), Documents.tabs.length], [true, 1]);
                    window.stay();
                }],
            "Cancel at the signature question keeps typed text": [() => typeText("/a.pdf", "Hello"), () => {
                    EditState.finishText();
                }, ...declined(), () => EditState.typing !== null, () => {
                    eq("open again", [EditState.typedText, EditState.unsent(Documents.current)], ["Hello", true]);
                }],
            "a deleted reply comes back after Cancel, with what was typed for it": [() => {
                    open("/a.pdf");
                    const reply = Object.assign({}, note, {
                        "id": "r1",
                        "can": {
                            "comment": true,
                            "delete": true
                        }
                    });
                    EditState.card.replies.type(Documents.current, reply, true, "typed before");
                    EditState.removeReply(reply);
                }, ...declined(), () => {
                    eq("what was typed for it", EditState.card.replies.find("r1")?.text, "typed before");
                    EditState.card.replies.put("r1", null);
                }],
            "Cancel at the signature question takes a move and a deletion back": [() => {
                    open("/a.pdf");
                    EditState.choose(Object.assign({}, textBox, {
                        "can": {
                            "move": true,
                            "delete": true
                        }
                    }));
                    EditState.nudge(5, 0);
                    EditState.release();
                }, ...declined(), () => {
                    eq("moved back", leftOver(), [null, null, 0, 0, false]);
                    EditState.remove(EditState.chosen ?? Object.assign({}, textBox, {
                        "can": {
                            "delete": true
                        }
                    }));
                }, ...declined(), () => {
                    eq("not deleted, not pending", leftOver(), [null, null, 0, 0, false]);
                }],
            "a text that is being typed is handed over, each version once": [() => typeText("/a.pdf", "Hello"), () => sent("doc.draft").length > 0, () => {
                    // the timer of the product may have handed it over already, so only what is new counts
                    EditState.keepUnfinished();
                    const draft = lastDraft();
                    eq("for the document as it is", [draft.docId, draft.baseRev, draft.ops.length], ["d1", 1, 1]);
                    eq("the text", [draft.ops[0].type, draft.ops[0].annots[0].page, draft.ops[0].annots[0].text], ["annot.add", "p1", "Hello"]);
                    eq("nothing else happens", [sent("doc.edit"), EditState.typing !== null, window.contentItem.Window.activeFocusItem.text], [[], true, "Hello"]);
                    let count = sent("doc.draft").length;
                    EditState.keepUnfinished();
                    eq("once", sent("doc.draft").length, count);
                    Backend.handlers.doc(sized(2));
                    EditState.keepUnfinished();
                    eq("again on a new revision", [sent("doc.draft").length, lastDraft().baseRev], [count + 1, 2]);
                    window.contentItem.Window.activeFocusItem.text = "Hello there";
                    EditState.keepUnfinished();
                    const ops = lastDraft().ops;
                    EditState.finish();
                    eq("finishing sends the same", sent("doc.edit").map(params => params.op), ops);
                    count = sent("doc.draft").length;
                    EditState.keepUnfinished();
                    eq("not while the change is on its way", sent("doc.draft").length, count);
                    Backend.handlers.doc(sized(3));
                    reply("doc.edit", {
                        "ok": true,
                        "rev": 3,
                        "created": ["n1"]
                    });
                    kept = count;
                }, () => sent("doc.draft").length > kept, () => {
                    eq("nothing is left", lastDraft(), {
                        "docId": "d1",
                        "baseRev": 3,
                        "ops": []
                    });
                    EditState.keepUnfinished();
                    eq("said once", sent("doc.draft").length, kept + 1);
                }],
            "undo gives up a press that waits for a new text box": [() => typeText("/a.pdf", "Old"), () => {
                    EditState.finish();
                    EditState.placeBox("p1", [110, 100], null, 3);
                    eq("waits", EditState.awaited?.draft?.annot.text, "Old");
                    EditState.takeBack();
                    Backend.handlers.doc(sized(2, {
                        "annotPages": ["p1"]
                    }));
                    reply("doc.edit", {
                        "ok": true,
                        "rev": 2,
                        "created": ["t1"]
                    });
                }, () => {
                    answerPages();
                    return EditState.view.overlays.p1?.current && EditState.annotsOf("p1").length === 1;
                }, () => {
                    eq("nothing opens", EditState.typing, null);
                }],
            "a text box that is emptied has no draft": [() => {
                    open("/a.pdf");
                    EditState.retype(textBox);
                }, () => window.contentItem.Window.activeFocusItem?.text === "Old", () => {
                    window.contentItem.Window.activeFocusItem.text = "New";
                    EditState.keepUnfinished();
                    eq("changed", sent("doc.draft")[0]?.ops, [
                        {
                            "type": "annot.update",
                            "id": "t1",
                            "text": "New",
                            "rect": EditState.typedBox
                        }
                    ]);
                    window.contentItem.Window.activeFocusItem.text = "";
                    EditState.keepUnfinished();
                    eq("emptied", sent("doc.draft")[1]?.ops, []);
                }],
            "strokes and a comment are handed over as finishing sends them": [() => {
                    open("/a.pdf");
                    EditState.card.show(note, true);
                    find(item => item.objectName === "commentField").text = "Changed";
                    EditState.startStroke("p1", 10, 10);
                    EditState.growStroke(20.123, 20, 0);
                    EditState.endStroke();
                    EditState.startStroke("p1", 12, 12);
                    EditState.growStroke(22, 22, 0);
                    EditState.keepUnfinished();
                    const ops = sent("doc.draft")[0]?.ops ?? [];
                    eq("comment", ops[0], {
                        "type": "annot.update",
                        "id": "n1",
                        "text": "Changed"
                    });
                    eq("one drawing", [ops.length, ops[1]?.annots[0].strokes], [2, [[10, 10, 20.12, 20], [12, 12, 22, 22]]]);
                    eq("still being drawn", [EditState.growing !== null, EditState.drawing.strokes.length], [true, 1]);
                    EditState.finish();
                    Backend.handlers.doc(sized(2));
                    reply("doc.edit", {
                        "ok": true,
                        "rev": 2
                    });
                    eq("finishing sends the same", sent("doc.edit").map(params => params.op), ops);
                }],
            "a change that was refused is handed over for a document that isn't in front": [() => typeText("/a.pdf", "Kept"), () => {
                    EditState.finish();
                    reply("doc.edit", {
                        "ok": false,
                        "code": "EIO"
                    });
                    Documents.open(["/b.pdf"]);
                    reply("doc.open", sized(1, {
                        "docId": "d2",
                        "path": "/b.pdf"
                    }));
                }, () => EditState.document?.docId === "d2", () => {
                    EditState.keepUnfinished();
                    const draft = lastDraft();
                    eq("draft", [draft.docId, draft.ops[0]?.annots[0].text], ["d1", "Kept"]);
                    Backend.handlers.doc(sized(2, {
                        "pages": [["p2", 600, 800, 1]]
                    }));
                    EditState.keepUnfinished();
                    eq("gone with its page", lastDraft(), {
                        "docId": "d1",
                        "baseRev": 2,
                        "ops": []
                    });
                    Backend.handlers.doc(sized(3));
                    EditState.keepUnfinished();
                    eq("back with it", lastDraft().ops.length, 1);
                    Documents.close(Documents.tabs[0]);
                    const count = sent("doc.draft").length;
                    EditState.keepUnfinished();
                    eq("nothing for a closed one", sent("doc.draft").length, count);
                }],
            "the current match stays through every turn of its page and back": [() => {
                    found.document = opened({
                        "pages": [["p1", 600, 800, 1, 0]]
                    });
                    searchBar.opened = true;
                    searchBar.children.find(item => item.objectName === "searchField").text = "word";
                    searchBar.next();
                    answerSearch(0);
                    searchBar.next();
                    eq("before", searchBar.countText, "2 of 6");
                }, ...[].concat(...[2, 0, 1, 2, 3, 0, 3, 1, 0].map((turns, i) => [() => {
                            Backend.calls = [];
                            Backend.handlers.doc(state(i + 2, {
                                "pages": [["p1", ...(turns % 2 ? [800, 600] : [600, 800]), i + 2, turns]]
                            }));
                        }, () => sent("search.start").length > 0, () => {
                            answerSearch(turns);
                            eq(`turned to ${turns}`, searchBar.countText, "2 of 6");
                        }])), () => {
                    searchBar.opened = false;
                    found.document = null;
                }],
            "the annotation list says how many pages couldn't be read": [() => {
                    annotationList.document = opened();
                    annotationList.active = true;
                    const line = () => shownTexts(annotationList).filter(text => text !== "");
                    const ended = (items, failed) => {
                        annotationList.scan();
                        Backend.handlers.annots({
                            "docId": "d1",
                            "scanId": annotationList.scanId,
                            "items": items,
                            "done": true,
                            "failed": failed
                        });
                        return line();
                    };
                    eq("all read", ended([], 0), ["No annotations"]);
                    eq("one", ended([], 1), ["1 page couldn't be read"]);
                    eq("several", ended([], 3), ["3 pages couldn't be read"]);
                    const note = {
                        "page": "p1",
                        "id": "a1",
                        "kind": "note",
                        "text": "why?",
                        "author": "",
                        "rect": [0, 0, 9, 9]
                    };
                    annotationList.parent = window.contentItem;
                    ended([note], 2);
                }, () => shownTexts(annotationList).includes("why?"), () => {
                    const texts = shownTexts(annotationList);
                    eq("after the others", texts[texts.length - 1], "2 pages couldn't be read");
                    annotationList.parent = null;
                    annotationList.active = false;
                    annotationList.document = null;
                }],
            "where the original of an interrupted save is stays until it was read": [() => {
                    const tell = Backend.handlers.original;
                    const report = {
                        "id": "o1",
                        "path": "/docs/report.pdf",
                        "kept": "/state/report (original).pdf"
                    };
                    tell(report);
                    tell({
                        "id": "o2",
                        "path": "/docs/other.pdf",
                        "kept": "/state/other (original).pdf"
                    });
                    tell(report);
                }, () => named("/state/report (original).pdf") !== null && named("Close")?.enabled, () => {
                    eq("title", named("Saving report.pdf was interrupted") !== null, true);
                    eq("nothing to save", [named("Save as…"), named("Overwrite"), named("Don't save")], [null, null, null]);
                    eq("a closed window stays closed", window.asking, false);
                    eq("not read yet", sent("original.told"), []);
                    open("/a.pdf");
                    Backend.handlers.doc(sized(2));
                    window.closeDocument(Documents.current);
                }, () => named("Save changes to a.pdf?") !== null && named("Cancel")?.enabled, () => {
                    eq("the question goes first", window.asking, true);
                    named("Cancel").click();
                }, () => named("Saving report.pdf was interrupted") !== null && named("Close")?.enabled, () => {
                    named("Close").click();
                    eq("the second click on Cancel doesn't count", sent("original.told"), []);
                }, longerThanADoubleClick, () => {
                    named("Close").click();
                }, () => named("Saving other.pdf was interrupted") !== null && named("Close")?.enabled, () => {
                    named("Close").click();
                    eq("nor the second one on Close", sent("original.told"), [
                        {
                            "id": "o1"
                        }
                    ]);
                }, longerThanADoubleClick, () => {
                    named("Close").click();
                }, () => named("Close") === null, () => {
                    eq("both, once", sent("original.told").map(params => params.id), ["o1", "o2"]);
                    eq("the document is still there", Documents.tabs.length, 1);
                }],
            "all copies of a file whose saving was interrupted again are in one message": [() => Backend.handlers.original(interruptedAgain("")), () => named("Restore original")?.enabled ?? false, longerThanADoubleClick, () => {
                    const told = "A later save was interrupted too. The version before that save is kept here:";
                    const shown = () => [named(told), ...["o10", "o11", "o12"].map(id => named(`/state/${id}/report.pdf`))].map(item => item?.visible ?? false);
                    eq("shown", shown(), [true, true, true, true]);
                    Backend.handlers.original(interruptedAgain("NOTFOUND"));
                    eq("without the original", shown(), [true, false, true, true]);
                }, longerThanADoubleClick, () => {
                    named("Close").click();
                    eq("told once", sent("original.told").map(params => params.id), ["o10"]);
                    Backend.handlers.original(interrupted("o13"));
                }, () => named("/state/o13/report.pdf") !== null && (named("Restore original")?.enabled ?? false), longerThanADoubleClick, () => {
                    eq("not in the next message", named("A later save was interrupted too. The version before that save is kept here:"), null);
                    named("Close").click();
                }, () => named("Close") === null],
            "a restored original ends its message, a failure stays in it": [() => {
                    for (const id of ["o3", "o4"])
                        Backend.handlers.original(interrupted(id));
                }, () => named("Restore original")?.enabled ?? false, () => {
                    named("Restore original").click();
                    pressEnter();
                    named("Close").click();
                    eq("a click or Enter for something else doesn't count", [sent("original.restore"), sent("original.told")], [[], []]);
                    eq("such a click leaves no focus behind", focused(named("Close")), false);
                }, longerThanADoubleClick, () => {
                    const width = named("Restore original").width;
                    pressEnter();
                    pressEnter();
                    named("Restore original").click();
                    eq("the spinner has its place", named("Restore original").width, width);
                    eq("once", [sent("original.restore"), named("Restore original").enabled], [[
                            {
                                "id": "o3"
                            }
                        ], false]);
                    fail("o3", "NOSPACE", false);
                    eq("why", named("The disk is full. The original is kept here:") !== null, true);
                    eq("where it is", named("/state/o3/report.pdf") !== null, true);
                    Backend.handlers.original(interrupted("o3"));
                    eq("sent again, it stays", named("The disk is full. The original is kept here:") !== null, true);
                    named("Close").click();
                    pressEnter();
                    eq("a click as the buttons move doesn't count, nor Enter", [sent("original.told"), sent("original.restore").length], [[], 1]);
                }, longerThanADoubleClick, () => {
                    pressEnter();
                    eq("later Enter tries again", sent("original.restore").length, 2);
                    fail("o3", "NOSPACE", true);
                    eq("damaged", named("The disk is full, and the file is damaged now. The original is kept here:") !== null, true);
                }, longerThanADoubleClick, () => {
                    named("Restore original").click();
                    reply("original.restore", {
                        "ok": true,
                        "replaced": "/state/r3/report.pdf"
                    });
                    eq("toast", ToastService.message, "Original restored");
                }, () => sent("original.told").length === 1, () => {
                    eq("the replaced version is on screen", sent("original.told").map(params => params.id), ["o3"]);
                }, () => named("/state/o4/report.pdf") !== null && (named("Restore original")?.enabled ?? false), () => {
                    named("Show replaced version")?.click();
                    eq("its button is there although the next message is open", sent("original.show").map(params => params.path), ["/state/r3/report.pdf"]);
                    named("Restore original").click();
                    eq("a stray click on the next message", sent("original.restore").length, 3);
                }, longerThanADoubleClick, () => {
                    named("Restore original").click();
                    named("Close").click();
                    eq("nothing is told while it goes on", [sent("original.restore").length, sent("original.told").length], [4, 1]);
                }, () => named("Close") === null, () => {
                    fail("o4", "TIMEOUT", false);
                }, () => named("Restore original")?.enabled ?? false, () => {
                    eq("a closed one is back with the reason", named("The drive of this file doesn't answer. The original is kept here:") !== null, true);
                }, longerThanADoubleClick, () => {
                    pressEnter();
                    fail("o4", "NOTFOUND", false);
                    eq("the copy is gone", named("The original is gone. The file may be damaged.") !== null, true);
                    eq("no path", named("/state/o4/report.pdf") === null, true);
                }, longerThanADoubleClick, () => {
                    pressEnter();
                    eq("nothing to restore", [sent("original.restore").length, named("Restore original").enabled], [5, false]);
                    named("Close").click();
                    eq("told", sent("original.told").map(params => params.id), ["o3", "o4"]);
                }, () => named("Close") === null],
            "an action of a toast can't be reached in a question": [() => {
                    open("/a.pdf");
                    Backend.handlers.doc(sized(2));
                    ToastService.show("Deleted", {
                        "actionLabel": "Bring it back"
                    });
                    window.closeDocument(Documents.current);
                }, () => (named("Cancel")?.enabled ?? false) && named("Bring it back") === null, () => {
                    eq("the text is there", named("Deleted") !== null, true);
                    named("Cancel").click();
                    ToastService.dismiss();
                }, () => named("Cancel") === null],
            "a restore that outlives the connection isn't called a failure": [() => Backend.handlers.original(interrupted("o6")), () => named("Restore original")?.enabled ?? false, longerThanADoubleClick, () => {
                    ToastService.dismiss();
                    named("Restore original").click();
                    loseConnection();
                    Backend.connected = true;
                }, () => named("Close") === null, () => {
                    eq("nobody knows how it ends", [ToastService.active, sent("original.told")], [false, []]);
                    Backend.handlers.original(Object.assign(interrupted("o6"), {
                        "code": "EIO",
                        "damaged": false
                    }));
                }, () => named("Restore original")?.enabled ?? false, () => {
                    eq("why", named("The original couldn't be restored. It is kept here:") !== null, true);
                }, longerThanADoubleClick, () => named("Close").click(), () => named("Close") === null],
            "the original of a file whose name is no text is shown readable and named exactly": [() => Backend.handlers.original({
                        "id": "o7",
                        "path": "file:///docs/caf%E9.pdf",
                        "kept": "file:///st%FFate/o7/caf_.pdf"
                    }), () => named("Restore original")?.enabled ?? false, () => {
                    eq("title", named("Saving caf�.pdf was interrupted") !== null, true);
                    eq("path", named("/st�ate/o7/caf_.pdf") !== null, true);
                    const address = value => typeof value === "string" && value.includes("file:");
                    eq("no address", find(item => item.visible && [item.text, item.title, item.tooltipText, item.Accessible?.name, item.Accessible?.description].some(address)), null);
                    find(item => item.objectName === "kept-show" && item.visible).click();
                    eq("asked", sent("original.show").map(params => params.path), ["file:///st%FFate/o7/caf_.pdf"]);
                }, longerThanADoubleClick, () => named("Close").click(), () => named("Close") === null],
            "what a restore replaced can be shown, if there is something": [() => Backend.handlers.original(interrupted("o8")), () => named("Restore original")?.enabled ?? false, longerThanADoubleClick, () => {
                    named("Restore original").click();
                    reply("original.restore", {
                        "ok": true,
                        "replaced": "file:///st%FFate/r8/caf_.pdf"
                    });
                }, () => named("Show replaced version")?.enabled ?? false, () => {
                    eq("toast", ToastService.message, "Original restored");
                    named("Show replaced version").click();
                    eq("asked", sent("original.show").map(params => params.path), ["file:///st%FFate/r8/caf_.pdf"]);
                    eq("told that it was shown", sent("original.told").map(params => params.id), ["o8"]);
                    eq("used once", ToastService.active, false);
                    Backend.handlers.original(interrupted("o9"));
                }, () => named("Restore original")?.enabled ?? false, longerThanADoubleClick, () => {
                    named("Restore original").click();
                    reply("original.restore", {
                        "ok": true
                    });
                }, () => named("Original restored") !== null && named("Close") === null, () => {
                    eq("nothing was replaced", named("Show replaced version") === null, true);
                    ToastService.dismiss();
                }],
            "the folder of a kept original can be opened": [() => Backend.handlers.original(interrupted("o5")), () => named("Restore original")?.enabled ?? false, () => {
                    ToastService.dismiss();
                    const show = find(item => item.objectName === "kept-show" && item.visible);
                    show.click();
                    reply("original.show", {
                        "ok": true
                    });
                    eq("no message", ToastService.active, false);
                    show.click();
                    reply("original.show", {
                        "ok": false,
                        "code": "NOAPP"
                    });
                    eq("asked", sent("original.show").map(params => params.path), ["/state/o5/report.pdf", "/state/o5/report.pdf"]);
                    eq("nobody there", [ToastService.active, ToastService.message], [true, "Couldn't open the folder"]);
                }, longerThanADoubleClick, () => {
                    eq("still open", named("Close") !== null, true);
                    named("Close").click();
                }, () => named("Close") === null],
            "a clean document takes the new version of its file at once and stays where it was": [() => {
                    openLong(6);
                    const view = pagesOf();
                    view.zoomTo(0.5);
                    view.scrollToPage("a4", 100);
                    kept = [view.zoom, view.scrollX, view.scrollY, window.sidebarOpen];
                    window.openSearch();
                    disk("d1");
                }, () => sent("doc.reload").length > 0, () => {
                    eq("asked for", sent("doc.reload"), [
                        {
                            "docId": "d1",
                            "baseRev": 1,
                            "discard": false,
                            "repair": false
                        }
                    ]);
                    reloaded("d2", long(6, "b"));
                }, () => {
                    const view = pagesOf();
                    eq("the place", [view.zoom, view.scrollX, view.scrollY, window.sidebarOpen], kept);
                    eq("the document", [Documents.current.docId, Documents.tabs.length, view.currentPageId], ["d2", 1, "b4"]);
                    eq("the search is still open", window.searchOpen, true);
                    eq("no bar", bar(), null);
                    eq("only the old one is closed", sent("doc.close").map(params => params.docId), ["d1"]);
                }],
            "with fewer pages the last one is shown": [() => {
                    openLong(6);
                    pagesOf().scrollToPage("a6", 0);
                    disk("d1");
                }, () => sent("doc.reload").length > 0, () => {
                    reloaded("d2", long(2, "b"));
                    eq("page", pagesOf().currentPageId, "b2");
                }],
            "unsaved changes are only given up after a question": [() => {
                    openLong(2);
                    Backend.handlers.doc(state(2, {
                        "pages": long(2, "a")
                    }));
                    disk("d1");
                }, () => bar() !== null, () => {
                    eq("nothing is loaded", sent("doc.reload"), []);
                    named("Reload").click();
                }, () => named("Reload file?") !== null && named("Cancel")?.enabled, () => {
                    eq("nothing yet", sent("doc.reload"), []);
                    named("Cancel").click();
                }, () => named("Reload file?") === null, () => {
                    eq("the bar stays", bar() !== null, true);
                    named("Reload").click();
                }, () => named("Reload file?") !== null, () => {
                    find(item => item.objectName === "reload-accept").click();
                }, () => sent("doc.reload").length > 0, () => {
                    eq("given up", [sent("doc.reload")[0].discard, sent("doc.reload")[0].baseRev], [true, 2]);
                    reloaded("d2", long(2, "b"));
                    eq("clean", Documents.current.dirty, false);
                }, () => bar() === null && !window.dialogOpen],
            "a change after that answer isn't given up with it": [() => {
                    openLong(1);
                    Documents.current.reload(true, true, () => true, null);
                    reply("doc.reload", {
                        "ok": false,
                        "code": "STALE"
                    });
                    eq("asked once", sent("doc.reload").length, 1);
                    Documents.current.reload(false, true, () => true, null);
                    reply("doc.reload", {
                        "ok": false,
                        "code": "STALE"
                    });
                    eq("without giving up it may go again", sent("doc.reload").length, 3);
                }],
            "a closed bar stays away until the next change": [() => {
                    openLong(1);
                    Backend.handlers.doc(state(2, {
                        "pages": long(1, "a")
                    }));
                    disk("d1");
                }, () => bar() !== null, () => {
                    find(item => item.objectName === "changed-dismiss").click();
                }, () => bar() === null, aWhile, () => {
                    eq("still away", [bar(), sent("doc.reload").length], [null, 0]);
                    disk("d1");
                }, () => bar() !== null, () => {
                    Backend.handlers.doc(state(2, {
                        "pages": long(1, "a"),
                        "savedRev": 2,
                        "dirty": false
                    }));
                }, () => bar() === null],
            "text that is being typed is kept until the question, and then goes": [() => {
                    Documents.early = null;
                    typeText("/a.pdf", "Hello");
                }, () => disk("d1"), () => bar() !== null, () => {
                    eq("nothing is loaded", sent("doc.reload"), []);
                    named("Reload").click();
                }, () => named("Reload file?") !== null, () => {
                    find(item => item.objectName === "reload-accept").click();
                }, () => {
                    // the text went in when the question took the focus
                    if (sent("doc.edit").length > 0 && !Backend.calls.find(call => call.method === "doc.edit").answered)
                        reply("doc.edit", {
                            "ok": false,
                            "code": "EIO"
                        });
                    return sent("doc.reload").length > 0;
                }, () => {
                    reloaded("d2", long(1, "b"));
                }, () => {
                    eq("nothing is left of it", [EditState.typing, EditState.refused.length, EditState.drafts.length], [null, 0, 0]);
                }],
            "text typed while a reload runs stays in the old version": [() => {
                    openLong(1);
                    disk("d1");
                }, () => sent("doc.reload").length > 0, () => {
                    EditState.typeNew("a1", [100, 100], [100, 100]);
                }, () => window.contentItem.Window.activeFocusItem instanceof TextEdit, () => {
                    window.contentItem.Window.activeFocusItem.text = "Hello";
                }, () => sent("doc.draft").length > 0, () => {
                    window.contentItem.Window.activeFocusItem.text = "Hello again";
                    reloaded("d2", long(1, "b"));
                }, () => bar() !== null, () => {
                    eq("the text", [EditState.typing?.page, EditState.typedText], ["a1", "Hello again"]);
                    eq("the document", [Documents.current.docId, sent("doc.close").map(params => params.docId)], ["d1", ["d2"]]);
                    named("Reload").click();
                }, () => named("Reload file?") !== null],
            "text begun right before a reload is asked for stays": [() => {
                    openLong(1);
                    // after the reload is decided and before the picture of the pages is there, however fast that is
                    const flow = window.reloadQuestion;
                    const type = () => {
                        flow.starting.disconnect(type);
                        EditState.typeNew("a1", [100, 100], [100, 100]);
                    };
                    flow.starting.connect(type);
                    disk("d1");
                }, () => bar() !== null, () => {
                    eq("nothing is loaded", [EditState.typing?.page, sent("doc.reload")], ["a1", []]);
                }],
            "changes and saves don't wait for a reload, and it isn't shown over them": [() => {
                    openLong(1);
                    disk("d1");
                }, () => sent("doc.reload").length > 0, () => {
                    Documents.current.save({
                        "path": "/else.pdf"
                    }, null);
                    eq("saved", sent("doc.save").length, 1);
                    reply("doc.save", {
                        "ok": true
                    });
                    Documents.current.edit({
                        "type": "annot.add"
                    }, null);
                    eq("sent", sent("doc.edit").length, 1);
                    reloaded("d2", long(1, "b"));
                    reply("doc.edit", {
                        "ok": true
                    });
                    eq("on its way", [Documents.current.docId, sent("doc.close")[0].docId], ["d1", "d2"]);
                }, () => bar() !== null, () => {
                    named("Reload").click();
                }, () => sent("doc.reload").length > 1, () => {
                    Backend.handlers.doc(state(2, {
                        "pages": long(1, "a")
                    }));
                    reloaded("d3", long(1, "b"));
                    eq("done", [Documents.current.docId, Documents.current.dirty, sent("doc.close")[1].docId], ["d1", true, "d3"]);
                }, () => named("Reload file?") !== null],
            "what comes after the changes were given up isn't given up": [() => {
                    openLong(1);
                    Backend.handlers.doc(state(2, {
                        "pages": long(1, "a")
                    }));
                    disk("d1");
                }, () => bar() !== null, () => {
                    named("Reload").click();
                }, () => named("Reload file?") !== null, () => {
                    find(item => item.objectName === "reload-accept").click();
                }, () => sent("doc.reload").length > 0, () => {
                    EditState.typeNew("a1", [100, 100], [100, 100]);
                }, () => window.contentItem.Window.activeFocusItem instanceof TextEdit, () => {
                    window.contentItem.Window.activeFocusItem.text = "Hello";
                    reloaded("d2", long(1, "b"));
                    eq("kept", [Documents.current.docId, EditState.typedText, bar() !== null], ["d1", "Hello", true]);
                }],
            "a damaged file is only loaded when the user asks": [() => {
                    openLong(1);
                    disk("d1");
                }, () => sent("doc.reload").length > 0, () => reply("doc.reload", {
                        "ok": false,
                        "code": "REPAIR"
                    }), () => bar() !== null, () => {
                    named("Reload").click();
                }, () => sent("doc.reload").length > 1, () => {
                    eq("asked for", sent("doc.reload").map(params => params.repair), [false, true]);
                    reloaded("d2", long(1, "b"));
                    eq("loaded", [Documents.current.docId, Documents.current.diskNotice], ["d2", ""]);
                }],
            "a document that is busy is looked at when it is done": [() => {
                    openLong(1);
                    Documents.current.setMode("browse");
                    disk("d1");
                }, aWhile, () => {
                    eq("nothing yet", [bar(), sent("doc.reload").length], [null, 0]);
                    reply("doc.setMode", {
                        "ok": true
                    });
                }, () => sent("doc.reload").length > 0],
            "a tab in the background waits until it is shown": [() => {
                    openLong(1);
                    Documents.open(["/b.pdf"]);
                    reply("doc.open", state(1, {
                        "docId": "d5",
                        "path": "/b.pdf"
                    }));
                    disk("d1");
                }, aWhile, () => {
                    eq("nothing yet", [bar(), sent("doc.reload").length], [null, 0]);
                    Documents.activate(0);
                }, () => sent("doc.reload")[0]?.docId === "d1"],
            "a change during a reload is loaded after it": [() => {
                    openLong(1);
                    disk("d1");
                }, () => sent("doc.reload").length > 0, () => {
                    disk("d1");
                    reply("doc.reload", {
                        "ok": false,
                        "code": "UNREADY"
                    });
                }, () => sent("doc.reload").length > 1, () => {
                    eq("the bar isn't needed", bar(), null);
                    reloaded("d2", long(1, "b"));
                }, aWhile, () => eq("done", sent("doc.reload").length, 2)],
            "a file that isn't complete or has the same content says nothing": [() => {
                    openLong(1);
                    disk("d1");
                }, () => sent("doc.reload").length > 0, () => {
                    reply("doc.reload", {
                        "ok": false,
                        "code": "UNREADY"
                    });
                    disk("d1");
                }, () => sent("doc.reload").length > 1, () => reply("doc.reload", {
                        "ok": false,
                        "code": "SAME"
                    }), aWhile, () => {
                    eq("nothing", [bar(), ToastService.active, Documents.current.docId], [null, false, "d1"]);
                }],
            "a reload the user asked for that fails is told": [() => {
                    openLong(1);
                    disk("d1");
                }, () => sent("doc.reload").length > 0, () => reply("doc.reload", {
                        "ok": false,
                        "code": "EACCES"
                    }), () => bar() !== null, () => {
                    eq("not told by itself", ToastService.active, false);
                    named("Reload").click();
                }, () => sent("doc.reload").length > 1, () => {
                    reply("doc.reload", {
                        "ok": false,
                        "code": "UNREADY"
                    });
                    eq("told", [ToastService.message, bar() !== null], ["Couldn't reload the file", true]);
                    ToastService.dismiss();
                }],
            "a new version with a password is asked for it in the same tab": [() => {
                    openLong(1);
                    disk("d1");
                }, () => sent("doc.reload").length > 0, () => reply("doc.reload", {
                        "ok": false,
                        "code": "PASSWORD"
                    }), () => named("This file was changed by another program. The new version needs a password.") !== null, () => {
                    named("Reload").click();
                    eq("closed first", [sent("doc.close").map(params => params.docId), sent("doc.open").length], [["d1"], 1]);
                    reply("doc.close", {
                        "ok": true
                    });
                    reply("doc.open", {
                        "ok": false,
                        "code": "PASSWORD"
                    });
                }, () => page() !== null && focused(field()) && bar() === null, () => {
                    eq("one tab", Documents.tabs.length, 1);
                    Documents.current.load("secret");
                    reply("doc.open", sized(1, {
                        "docId": "d2"
                    }));
                    eq("open", [Documents.current.docId, Documents.current.stage], ["d2", "ready"]);
                }],
            "a document that comes from a reload after its tab was closed is closed": [() => {
                    openLong(1);
                    disk("d1");
                }, () => sent("doc.reload").length > 0, () => {
                    Documents.close(Documents.current);
                    reply("doc.reload", state(1, {
                        "docId": "d2",
                        "replaces": "d1"
                    }));
                    eq("closed", sent("doc.close").map(params => params.docId), ["d1", "d2"]);
                }],
            "the pages don't move while the bar comes and goes": [() => {
                    openLong(6);
                    const view = pagesOf();
                    // at fit page the pages change size with the room they have
                    view.fitMode = "width";
                    view.scrollToPage("a3", 50);
                    kept = placeInWindow();
                    Backend.handlers.doc(state(2, {
                        "pages": long(6, "a")
                    }));
                    disk("d1");
                }, () => bar() !== null, () => placeInWindow() === kept, () => {
                    find(item => item.objectName === "changed-dismiss").click();
                }, () => bar() === null && placeInWindow() === kept],
            "undo and redo go to their change when it is out of view": [() => {
                    openLong(9);
                    readAt("a5", 0);
                    stepBack("doc.undo", [placeOn("a1", [50, 600, 200, 12])]);
                }, () => inSight("a1", [50, 600, 200, 12]), () => {
                    stepBack("doc.redo", [placeOn("a6", null)]);
                }, () => atTopOf("a6"), () => {
                    // the message about a change of pages takes it back too
                    readAt("a2", 0);
                    Documents.current.undoStep(Documents.current.rev);
                    answerStep("doc.undo", [placeOn("a8", null)]);
                }, () => atTopOf("a8"), () => {
                    readAt("a3", 0);
                    stepBack("doc.undo", [placeOn("a3", [50, 700, 200, 12])]);
                }, () => inSight("a3", [50, 700, 200, 12])],
            "a step on the way to the change before goes to its own": [() => {
                    openLong(9);
                    readAt("a3", 0);
                    stepBack("doc.undo", [placeOn("a2", [50, 100, 200, 12])]);
                    undoComment([placeOn("a3", [50, 300, 200, 12])]);
                }, () => inSight("a3", [50, 300, 200, 12]), aWhile, () => {
                    eq("still in view", inSight("a3", [50, 300, 200, 12]), true);
                }],
            "a step while a key turns the page is shown as well": [() => {
                    openLong(9);
                    readAt("a3", 0);
                    changed(2);
                    find(item => item instanceof PageTravel).turn(1);
                    undoComment([placeOn("a3", [50, 100, 200, 12])]);
                }, () => inSight("a3", [50, 100, 200, 12]), aWhile, () => {
                    eq("still in view", inSight("a3", [50, 100, 200, 12]), true);
                }],
            "the view stays when a step changes something in it or nothing on the pages": [() => {
                    openLong(9);
                    readAt("a5", 100);
                    kept = pagesOf().scrollY;
                    stepBack("doc.undo", [placeOn("a5", [50, 200, 200, 12])]);
                    stepBack("doc.redo", [placeOn("a1", null), placeOn("a5", null)]);
                    stepBack("doc.undo", [placeOn("a5", null)]);
                    stepBack("doc.redo", []);
                    stepBack("doc.undo", [placeOn("gone", null)]);
                    stepBack("doc.undo", undefined);
                }, aWhile, () => {
                    eq("place", pagesOf().scrollY, kept);
                }],
            "a step that is answered in another tab moves nothing there": [() => {
                    openLong(9);
                    Documents.current.undo();
                    eq("nothing to undo yet", sent("doc.undo").length, 0);
                    changed(2);
                    Documents.current.undo();
                    Documents.open(["/b.pdf"]);
                    reply("doc.open", state(1, {
                        "docId": "d2",
                        "path": "/b.pdf",
                        "pages": long(9, "a")
                    }));
                    readAt("a5", 0);
                    kept = pagesOf().scrollY;
                    answerStep("doc.undo", [placeOn("a1", null)]);
                }, aWhile, () => {
                    eq("place", [Documents.current.docId, pagesOf().scrollY], ["d2", kept]);
                }],
            "strokes that are taken back and drawn again are shown": [() => {
                    openLong(9);
                    EditState.startStroke("a1", 100, 100);
                    EditState.growStroke(200, 200, 0);
                    EditState.endStroke();
                    readAt("a5", 0);
                    window.run("undo");
                }, () => inSight("a1", [100, 100, 100, 100]), () => {
                    readAt("a5", 0);
                    window.run("redo");
                }, () => inSight("a1", [100, 100, 100, 100]), () => {
                    EditState.takeBack();
                }],
            "the overview goes to the change, and the pages below it stay": [() => {
                    openLong(60);
                    readAt("a3", 0);
                    kept = pagesOf().scrollY;
                    window.gridOpen = true;
                }, () => cellInSight("a3"), () => {
                    stepBack("doc.undo", [placeOn("a55", null)]);
                }, () => cellInSight("a55"), () => {
                    stepBack("doc.redo", [placeOn("a1", null), placeOn("a55", null)]);
                }, aWhile, () => {
                    eq("one that can be seen is enough", cellInSight("a55"), true);
                    stepBack("doc.redo", [placeOn("a1", [50, 100, 200, 12])]);
                }, () => cellInSight("a1"), () => {
                    window.closeGrid();
                    eq("place", pagesOf().scrollY, kept);
                }],
            "a refused drawing that is given up is shown": [() => {
                    openLong(9);
                    EditState.startStroke("a1", 100, 100);
                    EditState.growStroke(200, 200, 0);
                    EditState.endStroke();
                    EditState.drawing.refused = true;
                    readAt("a5", 0);
                    window.run("undo");
                    eq("it is gone", EditState.drawing, null);
                }, () => inSight("a1", [100, 100, 100, 100])],
            "a part of a page is enough to see that it changed, a sliver isn't": [() => {
                    openLong(9);
                    readAt("a5", 500);
                    kept = pagesOf().scrollY;
                    stepBack("doc.undo", [placeOn("a5", null)]);
                }, aWhile, () => {
                    eq("a part", pagesOf().scrollY, kept);
                    readAt("a5", 750);
                    stepBack("doc.redo", [placeOn("a5", null)]);
                }, () => atTopOf("a5")],
            "a change behind the tools is brought out from under them": [() => openLong(9), () => pagesOf().bottomReserve > 0, () => {
                    const view = pagesOf();
                    readAt("a5", 0);
                    const middle = view.viewHeight - view.bottomReserve * view.pixelRatio / 2;
                    kept = [50, (middle - view.pageGap) / view.pageScale - 6, 200, 12];
                    eq("behind them at first", inSight("a5", kept), false);
                    stepBack("doc.undo", [placeOn("a5", kept)]);
                }, () => inSight("a5", kept)],
            "an answer moves no page under a stroke": staysDuring(() => {
                EditState.startStroke("a5", 100, 100);
                EditState.growStroke(200, 200, 0);
            }, () => EditState.takeBack()),
            "an answer moves no page under an annotation that is dragged": staysDuring(() => EditState.hold(Object.assign({}, note, {
                    "page": "a5"
                }), ""), () => EditState.held = null),
            "an answer moves no page under an open form field": staysDuring(() => FormState.open("a5", {
                    "id": "f1",
                    "type": "text",
                    "values": []
                }, null), () => FormState.current = null),
            "an answer moves no page under a comment that is being typed": staysDuring(() => typeInCard("commentField", "a5"), () => EditState.card.fill()),
            "an answer moves no page under a reply that is being typed": staysDuring(() => typeInCard("replyField", "a5"), () => EditState.card.replies.put("n1", null)),
            "an answer moves no page under a reply that is being changed": staysDuring(() => changeReply("a5", "Changed"), () => EditState.card.replies.put("r1", null)),
            "undo shows its change although the comment it sent keeps the keyboard": [() => {
                    openLong(9);
                    changed(2);
                    readAt("a1", 0);
                    typeInCard("commentField", "a1");
                    readAt("a5", 0);
                    Documents.current.undo();
                    eq("sent first", methods().filter(method => ["doc.edit", "doc.undo"].includes(method)), ["doc.edit"]);
                    changed(3);
                    reply("doc.edit", {
                        "ok": true,
                        "rev": 3
                    });
                    eq("the keyboard", focused(find(item => item.objectName === "commentField")), true);
                    answerStep("doc.undo", [placeOn("a1", [50, 50, 20, 20])]);
                }, () => inSight("a1", [50, 50, 20, 20])],
            "a card in which nothing was typed holds no page": [() => {
                    openLong(9);
                    readAt("a5", 0);
                    typeInCard("replyField", "a5");
                    find(item => item.objectName === "replyField").text = "";
                    eq("the keyboard", focused(find(item => item.objectName === "replyField")), true);
                    stepBack("doc.undo", [placeOn("a1", null)]);
                }, () => atTopOf("a1"), () => {
                    readAt("a5", 0);
                    changeReply("a5", "Reply");
                }, () => EditState.card.isTyping(), () => {
                    stepBack("doc.undo", [placeOn("a1", null)]);
                }, () => atTopOf("a1"), () => EditState.card.replies.put("r1", null)],
            "the Undo of a message moves no page under a text box that is being typed": [() => {
                    openLong(9);
                    changed(2);
                    readAt("a5", 0);
                    EditState.typeNew("a5", [100, 100], [100, 100]);
                }, () => window.contentItem.Window.activeFocusItem instanceof TextEdit, aWhile, () => {
                    kept = pagesOf().scrollY;
                    Documents.current.undoStep(2);
                    answerStep("doc.undo", [placeOn("a1", null)]);
                }, aWhile, () => {
                    eq("place", pagesOf().scrollY, kept);
                }],
            "an answer moves nothing in the overview while something is dragged there": [() => {
                    openLong(60);
                    window.gridOpen = true;
                }, () => cellInSight("a1"), () => {
                    overview().beginDrag("a1");
                    stepBack("doc.undo", [placeOn("a55", null)]);
                }, aWhile, () => {
                    eq("a page", cellInSight("a1"), true);
                    overview().dismiss();
                    overview().makeRoom(Qt.point(100, 100));
                    stepBack("doc.undo", [placeOn("a55", null)]);
                }, aWhile, () => {
                    eq("a file from outside", cellInSight("a2"), true);
                    overview().closeRoom();
                    stepBack("doc.undo", [placeOn("a55", null)]);
                }, () => cellInSight("a55")]
        })

    // begin comes between the key and the answer
    function staysDuring(begin: var, end: var): var {
        return [() => {
                openLong(9);
                changed(2);
                readAt("a5", 0);
                Documents.current.undo();
                begin();
            }, aWhile, () => {
                kept = pagesOf().scrollY;
                answerStep("doc.undo", [placeOn("a1", null)]);
            }, aWhile, () => {
                eq("place", pagesOf().scrollY, kept);
                end();
            }];
    }

    function typeInCard(name: string, page: string): void {
        EditState.card.show(Object.assign({}, note, {
            "page": page,
            "text": "Comment"
        }), true);
        const field = find(item => item.objectName === name);
        field.forceActiveFocus();
        field.text = "abc";
    }

    function changeReply(page: string, text: string): void {
        const comment = Object.assign({}, note, {
            "page": page,
            "text": "Comment"
        });
        const answered = Object.assign({}, comment, {
            "id": "r1",
            "parent": "n1",
            "text": "Reply"
        });
        EditState.card.show(comment, false);
        EditState.card.takeThread([comment, answered]);
        EditState.card.replies.type(Documents.current, answered, true, text);
    }

    function overview(): PageGrid {
        return find(item => item instanceof PageGrid) as PageGrid;
    }

    function placeOn(page: string, rect: var): var {
        return rect ? {
            "page": page,
            "rect": rect
        } : {
            "page": page
        };
    }

    function readAt(page: string, y: real): void {
        pagesOf().zoomTo(1);
        pagesOf().scrollToPage(page, y);
    }

    function changed(rev: int): void {
        const document = Documents.current;
        Backend.handlers.doc(state(rev, {
            "docId": document.docId,
            "path": document.path,
            "canRedo": true,
            "pages": document.pages.map(page => page.slice())
        }));
    }

    // It changes no page, so the view goes on moving.
    function undoComment(places: var): void {
        const rev = Documents.current.rev + 1;
        Documents.current.undo();
        Backend.handlers.doc(state(rev, {
            "pages": undefined
        }));
        reply("doc.undo", {
            "ok": true,
            "rev": rev,
            "places": places
        });
    }

    function answerStep(method: string, places: var): void {
        const rev = Documents.current.rev + 1;
        if (Documents.current.docId === "d1")
            changed(rev);
        reply(method, {
            "ok": true,
            "rev": rev,
            "places": places
        });
    }

    function stepBack(method: string, places: var): void {
        changed(Documents.current.rev + 1);
        if (method === "doc.undo")
            Documents.current.undo();
        else
            Documents.current.redo();
        answerStep(method, places);
    }

    function inSight(page: string, rect: var): bool {
        const view = pagesOf();
        const top = view.geometry.tops[view.indexById[page]] + rect[1] * view.pageScale;
        return top >= view.scrollY && top + rect[3] * view.pageScale <= view.scrollY + view.viewHeight - view.bottomReserve * view.pixelRatio;
    }

    function atTopOf(page: string): bool {
        const view = pagesOf();
        return view.scrollY === view.geometry.tops[view.indexById[page]] - view.pageGap;
    }

    function cellInSight(page: string): bool {
        const grid = overview();
        const cell = find(item => item.pageId === page && item.presence !== undefined);
        if (!grid || !cell)
            return false;
        const top = cell.mapToItem(grid, 0, 0).y;
        return top >= 0 && top + cell.height <= grid.height;
    }

    readonly property MainWindow window: windowLoader.item as MainWindow
    readonly property var textBox: ({
            "id": "t1",
            "page": "p1",
            "kind": "textbox",
            "rect": [50, 50, 200, 40],
            "color": "#000000",
            "fontSize": 12,
            "text": "Old",
            "can": {
                "comment": true
            }
        })
    readonly property var note: ({
            "id": "n1",
            "page": "p1",
            "kind": "note",
            "rect": [50, 50, 20, 20],
            "color": "#ffcc00",
            "text": "",
            "can": {
                "comment": true
            }
        })
    property var steps: []
    property int tries: 0
    property real since: 0
    // how long a step waits; less once one waited in vain, as the run fails then anyway
    property int limit: 180000
    property var partsMade: () => 0

    LazyLoader {
        id: windowLoader

        MainWindow {
            Component.onCompleted: saveQuestions.clock = () => root.now
        }
    }

    // a slow run must not lose a toast before a step looks at it
    Connections {
        target: ToastService._timer
        function onRunningChanged() {
            if (ToastService._timer.running)
                ToastService._timer.stop();
        }
    }

    function start(): void {
        Backend.connected = false;
        Backend.connected = true;
    }

    function loseConnection(): void {
        Backend.connected = false;
        for (const call of Backend.calls.filter(call => call.callback && !call.answered)) {
            call.answered = true;
            call.callback({
                "error": "disconnected"
            });
        }
    }

    function listed(paths: var, locked: var): var {
        return {
            "ok": true,
            "documents": paths.map((path, i) => ({
                        "id": `r${i + 1}`,
                        "path": path,
                        "title": path.slice(1),
                        "locked": locked ?? false
                    }))
        };
    }

    function recovered(path: string, extra: var): var {
        return state(3, Object.assign({
            "docId": path,
            "path": path,
            "title": path.slice(1),
            "existing": false,
            "draftLost": false
        }, extra));
    }

    function asks(name: string, wrong: bool): var {
        return {
            "ok": false,
            "code": "PASSWORD",
            "name": name,
            "wrong": wrong
        };
    }

    function sized(rev: int, extra: var): var {
        return state(rev, Object.assign({
            "pages": [["p1", 600, 800, 1]]
        }, extra));
    }

    function interrupted(id: string): var {
        return {
            "id": id,
            "path": "/docs/report.pdf",
            "kept": `/state/${id}/report.pdf`
        };
    }

    function interruptedAgain(code: string): var {
        return Object.assign(interrupted("o10"), {
            "later": ["/state/o11/report.pdf", "/state/o12/report.pdf"],
            "code": code || undefined
        });
    }

    // as a button with the focus takes it, or DDialog
    function pressEnter(): void {
        const pressed = ["Close", "Restore original"].map(named).find(button => button && focused(button));
        if (pressed) {
            pressed.click();
            return;
        }
        const dialog = find(item => item.overlayOpen === true && item.enabled);
        if (dialog?.acceptEnabled)
            dialog.accepted();
    }

    // the backend sends it again before it answers
    function fail(id: string, code: string, damaged: bool): void {
        Backend.handlers.original(Object.assign(interrupted(id), {
            "code": code,
            "damaged": damaged
        }));
        reply("original.restore", {
            "ok": false,
            "code": code
        });
    }

    // The backend asks about the signature and the user cancels.
    function declined(): var {
        return [() => sent("doc.edit").length > 0, () => {
                reply("doc.edit", {
                    "ok": false,
                    "code": "SIGNED",
                    "effect": "file"
                });
            }, () => named("Cancel")?.enabled ?? false, () => {
                named("Cancel").click();
            }, () => named("Cancel") === null];
    }

    function leftOver(): var {
        return [EditState.typing, EditState.drawing, EditState.refused.length, EditState.drafts.length, EditState.unsent(Documents.current)];
    }

    function sent(method: string): var {
        return Backend.calls.filter(call => call.method === method).map(call => call.params);
    }

    function reply(method: string, data: var): void {
        const call = Backend.calls.find(call => call.method === method && !call.answered);
        if (!call)
            throw new Error(`no ${method} to answer`);
        call.answered = true;
        call.callback?.(data);
    }

    function open(path: string): void {
        Documents.open([path]);
        reply("doc.open", sized(1, {
            "path": path
        }));
    }

    // what a step leaves for the next one
    property var kept: null

    function long(count: int, name: string): var {
        return Array.from({
            "length": count
        }, (_, i) => [`${name}${i + 1}`, 600, 800, 1, 0]);
    }

    function openLong(count: int): void {
        // a test before may have lost the connection
        Documents.early = null;
        Documents.open(["/a.pdf"]);
        reply("doc.open", state(1, {
            "pages": long(count, "a")
        }));
    }

    function disk(docId: string): void {
        Backend.handlers.disk({
            "docId": docId
        });
    }

    function reloaded(docId: string, pages: var): void {
        reply("doc.reload", state(1, {
            "docId": docId,
            "replaces": "d1",
            "pages": pages
        }));
    }

    function bar(): Item {
        return find(item => item instanceof ChangedBar && item.visible);
    }

    function pagesOf(): PageView {
        return find(item => item.objectName === "pageView") as PageView;
    }

    function placeInWindow(): real {
        const view = pagesOf();
        return Math.round(view.mapToItem(null, 0, 0).y * view.pixelRatio) + view.geometry.tops[2] - view.scrollY;
    }

    function sidebarList(): Item {
        return find(item => item instanceof AnnotationList);
    }

    function listedNotes(): var {
        return sidebarList().rows.filter(row => row.annot).map(row => row.annot.text);
    }

    function noteOn(page: int, text: string): var {
        return Object.assign({}, note, {
            "id": `n${page}`,
            "page": `p${page}`,
            "text": text
        });
    }

    function foundOn(page: int, text: string, last: bool): void {
        Backend.handlers.annots({
            "docId": "d1",
            "scanId": sent("annots.scan")[0].scanId,
            "items": [noteOn(page, text)],
            "done": last
        });
    }

    function answerPages(): void {
        for (const call of Backend.calls.filter(call => call.method === "page.info" && !call.answered)) {
            call.answered = true;
            call.callback({
                "ok": true,
                "links": [],
                "annots": [textBox]
            });
        }
    }

    function lastDraft(): var {
        const drafts = sent("doc.draft");
        return drafts[drafts.length - 1];
    }

    function typeText(path: string, text: string): void {
        open(path);
        EditState.typeNew("p1", [100, 100], [100, 100]);
        steps.unshift(() => window.contentItem.Window.activeFocusItem instanceof TextEdit, () => {
            window.contentItem.Window.activeFocusItem.text = text;
        });
    }

    function find(wanted: var): Item {
        const search = item => {
            if (wanted(item))
                return item;
            for (const child of item.children) {
                const found = search(child);
                if (found)
                    return found;
            }
            return null;
        };
        return search(window.contentItem.Window.window.contentItem);
    }

    function named(text: string): Item {
        return find(item => item.text === text && item.visible);
    }

    function page(): PasswordPage {
        return find(item => item instanceof PasswordPage && item.visible) as PasswordPage;
    }

    function field(): Item {
        return find(item => item.echoMode === TextInput.Password && item.isError !== undefined);
    }

    function focused(item: Item): bool {
        for (let at = window.contentItem.Window.activeFocusItem; at; at = at.parent) {
            if (at === item)
                return true;
        }
        return false;
    }

    // the bar and the questions of the test before fade out for a while
    function gone(): bool {
        return !window || (find(item => item instanceof ChangedBar && item.opening > 0) === null && find(item => item.embedded === false && item.active && item.visible) === null);
    }

    // a click right after a question opens doesn't count
    function longerThanADoubleClick(): void {
        now += Application.styleHints.mouseDoubleClickInterval;
    }

    // Some turns of the event loop, to see that nothing happens. A slow run can't make this fail.
    function aWhile(): bool {
        return tries > 5;
    }

    SaveFlow {
        id: flow
    }

    PageView {
        id: found

        width: 600
        height: 600
    }

    SearchBar {
        id: searchBar

        view: found
        document: found.document
    }

    AnnotationList {
        id: annotationList

        width: 300
        height: 600
    }

    // six matches in two columns, on a page of 600 by 800 that is then turned clockwise
    function answerSearch(turns: int): void {
        const turned = (x, y) => [[x, y], [800 - y, x], [600 - x, 800 - y], [y, 600 - x]][turns];
        const places = [[50, 100], [400, 100], [50, 300], [400, 300], [50, 650], [400, 650]];
        reply("search.start", {
            "ok": true
        });
        Backend.handlers.search({
            "docId": "d1",
            "searchId": searchBar.searchId,
            "items": places.map(([x, y]) => ({
                        "page": "p1",
                        "quads": [[...turned(x, y), ...turned(x + 80, y), ...turned(x, y + 12), ...turned(x + 80, y + 12)]]
                    })),
            "limited": false,
            "done": true
        });
    }

    // from top to bottom
    function shownTexts(item: Item): var {
        const texts = [];
        const collect = at => {
            if (!at.visible)
                return;
            if (at.font && at.text)
                texts.push([at.mapToItem(item, 0, 0).y, at.text]);
            at.children.forEach(collect);
        };
        collect(item);
        return texts.sort((a, b) => a[0] - b[0]).map(entry => entry[1]);
    }

    function reset(): void {
        for (const tab of Documents.tabs.slice())
            Documents.close(tab);
        for (const call of Backend.calls.filter(call => ["doc.close", "recovery.discard", "recovery.open"].includes(call.method) && !call.answered))
            call.callback?.({
                "ok": true
            });
        Backend.calls = [];
        ToastService.dismiss();
        Documents.originals = [];
        Documents.restoring = [];
        EditState.kept = ({});
        EditState.refused = [];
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
        for (const name in windowTests) {
            steps.push(() => attempt(gone));
            steps.push(...windowTests[name].map(step => () => attempt(step)));
            const end = () => report(name);
            end.ends = true;
            steps.push(end);
        }
    }

    Timer {
        id: ticks

        interval: 20
        running: true
        repeat: true
        onTriggered: {
            const step = root.steps.shift();
            if (step) {
                if (root.tries === 0)
                    root.since = Date.now();
                if (step() !== false) {
                    root.tries = 0;
                } else if (++root.tries, Date.now() - root.since < root.limit) {
                    root.steps.unshift(step);
                } else {
                    root.tries = 0;
                    root.failures.push("waited in vain");
                    root.limit = 10000;
                    // the rest of this test would only wait for more that doesn't come
                    while (root.steps.length > 0 && !root.steps[0].ends)
                        root.steps.shift();
                }
                return;
            }
            console.info("done");
            Qt.quit();
        }
    }
}
