pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common

// No current tab means the start page.
Singleton {
    id: root

    property var tabs: []
    property PdfDocument current: null
    readonly property int currentIndex: tabs.indexOf(current)
    // rows in the order of tabs, for views that animate moves
    readonly property ListModel tabModel: ListModel {}

    property string pointerTool: "select"

    property var recent: []
    property bool recentLoaded: false

    property bool windowActive: false

    // path to what waits for the backend to have closed the file
    property var closing: ({})
    // ids of the documents being closed, whose changes the user gave up before
    readonly property var leaving: new Set()
    // {docId, path} of documents whose tab was gone when they arrived
    property var orphans: []

    // {document, effect: "file" or "copy", method, proceed(), cancel()}; exactly one of the two has to be called
    signal signatureQuestion(var request)
    signal restrictionQuestion(PdfDocument document)
    signal replaced(PdfDocument document)
    // somebody asked for a document, maybe for one that is in front already
    signal opened

    function open(paths: var): void {
        let first = null;
        for (const path of paths) {
            const known = tabs.find(tab => tab.path === path);
            const document = known ?? add(path, AppPaths.baseName(path));
            if (!known || document.stage === "failed")
                document.load("");
            first = first ?? document;
        }
        if (!first)
            return;
        current = first;
        opened();
    }

    // For files chosen in this window: one that another window has comes to the front there.
    function openHere(paths: var): void {
        const unknown = paths.filter(path => !tabs.some(tab => tab.path === path));
        if (unknown.length === 0) {
            open(paths);
            return;
        }
        Backend.call("ui.reveal", {
            "paths": unknown,
            "others": true
        }, answer => {
            const elsewhere = answer.revealed ?? [];
            if (elsewhere.length > 0)
                ToastService.show(I18n.tr("Already open in another window", "toast"));
            open(paths.filter(path => !elsewhere.includes(path)));
        });
    }

    function openWithDialog(): void {
        Backend.call("dialog.open", {
            "title": I18n.tr("Open", "title of the file dialog"),
            "kind": "pdf",
            "multiple": true
        }, answer => {
            if (answer.ok)
                openHere(answer.paths);
            else if (answer.code !== "CANCELED")
                ToastService.show(I18n.tr("Couldn't open the file dialog", "toast"));
        });
    }

    function create(): void {
        const document = add("", I18n.tr("Untitled", "name of a new document"));
        current = document;
        document.create();
        opened();
    }

    // Drops unsaved changes: the question about them comes before.
    function close(document: PdfDocument): void {
        const index = tabs.indexOf(document);
        if (index < 0)
            return;
        document.closed = true;
        document.life.over = true;
        if (document.docId)
            closeFile(document.docId, document.path);
        const left = tabs.filter(tab => tab !== document);
        if (current === document)
            current = left[Math.min(index, left.length - 1)] ?? null;
        tabModel.remove(index);
        tabs = left;
        document.destroy();
    }

    function activate(index: int): void {
        if (tabs[index])
            current = tabs[index];
    }

    function showStart(): void {
        current = null;
    }

    function cycle(step: int): void {
        if (tabs.length > 0)
            activate(currentIndex < 0 ? 0 : (currentIndex + step + tabs.length) % tabs.length);
    }

    function move(from: int, to: int): void {
        const moved = tabs.slice();
        moved.splice(to, 0, moved.splice(from, 1)[0]);
        tabModel.move(from, to, 1);
        tabs = moved;
    }

    function refreshRecent(): void {
        Backend.call("recent.list", null, answer => {
            if (answer.ok)
                recent = answer.items;
            recentLoaded = true;
        });
    }

    function removeRecent(path: string): void {
        recent = recent.filter(item => item.path !== path);
        Backend.call("recent.remove", {
            "path": path
        }, null);
    }

    function add(path: string, title: string): PdfDocument {
        const document = documentComponent.createObject(root, {
            "path": path,
            "title": title
        }) as PdfDocument;
        tabs = tabs.concat(document);
        // a row needs a role
        tabModel.append({
            "open": true
        });
        return document;
    }

    function adopt(answer: var, place: var): void {
        const document = add(answer.path, answer.title);
        document.fill(answer);
        document.place = place;
        current = document;
    }

    // Two paths can lead to one file.
    function showOpen(docId: string, newcomer: PdfDocument): bool {
        const known = tabs.find(tab => tab.docId === docId && tab !== newcomer);
        if (!known)
            return false;
        if (current === newcomer)
            current = known;
        close(newcomer);
        return true;
    }

    // callback gets nothing once life is over.
    function call(life: var, method: string, params: var, callback: var): void {
        Backend.call(method, params, callback ? raw => {
            const answer = raw.error ? {
                "ok": false,
                "code": "EIO",
                "message": raw.error
            } : raw;
            if (!life.over)
                callback(answer);
            else if (["doc.open", "doc.new", "doc.unlock"].includes(method))
                keepOrphan(answer);
        } : null);
    }

    // A file that is just being closed is opened after that, or the new tab would get the document that is about to go.
    function openFile(life: var, path: string, password: string, callback: var): void {
        const open = () => {
            if (!life.over)
                call(life, "doc.open", password ? {
                    "path": path,
                    "password": password
                } : {
                    "path": path
                }, callback);
        };
        if (closing[path])
            closing[path].push(open);
        else
            open();
    }

    function closeFile(docId: string, path: string): void {
        closing[path] = closing[path] ?? [];
        leaving.add(docId);
        Backend.call("doc.close", {
            "docId": docId,
            "discard": true
        }, () => {
            leaving.delete(docId);
            const waiting = closing[path] ?? [];
            delete closing[path];
            for (const open of waiting)
                open();
        });
    }

    // Also an answer without a document ends a wait for the ones before.
    function keepOrphan(answer: var): void {
        if (answer.ok && !answer.existing)
            orphans.push({
                "docId": answer.docId,
                "path": answer.path ?? ""
            });
        dropOrphans();
    }

    // A tab that is still loading may be about to get one of them, under this path or a link to it.
    function dropOrphans(): void {
        if (orphans.length === 0 || tabs.some(tab => tab.stage === "loading"))
            return;
        const left = orphans;
        orphans = [];
        for (const orphan of left) {
            if (!find(orphan.docId))
                closeFile(orphan.docId, orphan.path);
        }
    }

    function find(docId: string): PdfDocument {
        return tabs.find(tab => tab.docId === docId) ?? null;
    }

    function quit(dropped: var): void {
        Backend.quit([...dropped.map(document => document.docId), ...leaving]);
    }

    // After a refused quit: a hot reload leaves documents behind that have no tab any more.
    function takeBack(documents: var): void {
        for (const answer of documents) {
            const known = find(answer.docId);
            if (known)
                known.applyState(answer);
            else
                adopt(answer, null);
        }
    }

    // files from outside go to the window used last
    onWindowActiveChanged: {
        if (windowActive)
            Backend.call("ui.focused", null, null);
    }

    Component.onCompleted: {
        Backend.subscribe("doc", event => find(event.docId)?.applyEvent(event));
        Backend.subscribe("annots", event => find(event.docId)?.annotsFound(event));
        Backend.subscribe("search", event => find(event.docId)?.searchFound(event));
    }

    Component {
        id: documentComponent

        PdfDocument {}
    }
}
