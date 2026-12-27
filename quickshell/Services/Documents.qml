pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services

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
    property int recentAsked: 0

    property bool windowActive: false

    // path to {running, waiting}: how many tabs of the file are being closed, and what to do after the last one
    property var closing: ({})
    // ids of the documents being closed, whose changes the user gave up before
    readonly property var leaving: new Map()
    // {docId, path} of documents whose tab was gone when they arrived
    property var orphans: []
    // {kind, id, path, kept} of files whose saving a crash cut off, until the user has read where the original is. They
    // are questions of SaveFlow. After a try to put one back that failed they also have {code, damaged}. later has the
    // paths of further copies, if there are any.
    property var originals: []
    // ids of those that are being put back into their files
    property var restoring: []

    readonly property bool connected: Backend.connected
    property PdfDocument lastUsed: null
    // while a tab is being dragged no row goes, which would end the drag
    property bool tabDragged: false
    // what to do once it is known what a crash left behind, null while nothing asks for that
    property var early: null
    // {life, params, callback} of documents to bring back, one after the other
    property var recoveries: []
    property bool recovering: false
    property bool toldRecovered: false

    // {document, effect: "file" or "copy", method, proceed(), cancel()}; exactly one of the two has to be called
    signal signatureQuestion(var request)
    signal restrictionQuestion(PdfDocument document)
    signal replaced(PdfDocument document)
    // Before and after a document takes the new version of its file. answer is that of the backend.
    signal reloading(PdfDocument document, var answer)
    signal reloaded(PdfDocument document)
    // somebody asked for a document, maybe for one that is in front already
    signal opened

    function open(paths: var): void {
        if (early) {
            early.push(() => open(paths));
            return;
        }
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
        if (early) {
            early.push(create);
            return;
        }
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
        if (document.recovery)
            closeFile(document.path, "recovery.discard", {
                "id": document.recovery
            });
        else if (document.docId)
            closeDocument(document.docId, document.path, document.sentPlace);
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

    // The start page has a tab exactly while no document is in front.
    function showStart(): void {
        current = null;
    }

    function closeStart(): void {
        if (tabs.length > 0)
            current = tabs.includes(lastUsed) ? lastUsed : tabs[tabs.length - 1];
    }

    // The rows are all alike: one per document and one for the start page, which tabs after the last.
    function syncStart(): void {
        const rows = tabs.length + (current ? 0 : 1);
        while (tabModel.count < rows)
            tabModel.append({
                "open": true
            });
        if (tabModel.count > rows && !tabDragged)
            tabModel.remove(rows, tabModel.count - rows);
    }

    function cycle(step: int): void {
        if (tabs.length > 0)
            activate(currentIndex < 0 ? (step > 0 ? 0 : tabs.length - 1) : (currentIndex + step + tabs.length) % tabs.length);
    }

    function move(from: int, to: int): void {
        if (from >= tabs.length)
            return;
        to = Math.min(to, tabs.length - 1);
        const moved = tabs.slice();
        moved.splice(to, 0, moved.splice(from, 1)[0]);
        tabModel.move(from, to, 1);
        tabs = moved;
    }

    function refreshRecent(): void {
        const asked = ++recentAsked;
        Backend.call("recent.list", null, answer => {
            // answers can overtake each other
            if (asked !== recentAsked)
                return;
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

    function showRecent(path: string): void {
        Backend.call("recent.show", {
            "path": path
        }, answer => {
            if (!answer.ok)
                ToastService.show(I18n.tr("Couldn't open the folder", "toast"));
        });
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
            else if (["doc.open", "doc.new", "doc.unlock", "doc.reload"].includes(method))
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
            closing[path].waiting.push(open);
        else
            open();
    }

    function closeDocument(docId: string, path: string, place: var): void {
        leaving.set(docId, place);
        const params = {
            "docId": docId,
            "discard": true
        };
        if (place)
            params.place = place;
        closeFile(path, "doc.close", params);
    }

    function closeFile(path: string, method: string, params: var): void {
        const file = closing[path] ?? {
            "running": 0,
            "waiting": []
        };
        file.running++;
        closing[path] = file;
        Backend.call(method, params, () => {
            leaving.delete(params.docId);
            if (--file.running > 0)
                return;
            delete closing[path];
            for (const open of file.waiting)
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

    // Again after a lost connection, when some of them may have a tab already.
    function listRecoverable(): void {
        early = early ?? [];
        Backend.call("recovery.list", null, answer => {
            const listed = (answer.documents ?? []).filter(entry => !tabs.some(tab => tab.recovery === entry.id));
            const found = listed.map(entry => {
                const document = add(entry.path, entry.title || I18n.tr("Untitled", "name of a new document"));
                document.recovery = entry.id;
                if (entry.locked)
                    document.stage = "password";
                else
                    document.load("");
                return document;
            });
            const held = early ?? [];
            early = null;
            for (const run of held)
                run();
            current = current ?? found[0] ?? null;
            recoverNext();
        });
    }

    function recover(life: var, id: string, password: string, callback: var): void {
        recoveries.push({
            "life": life,
            "params": password ? {
                "id": id,
                "password": password
            } : {
                "id": id
            },
            "callback": callback
        });
        recoverNext();
    }

    function recoverNext(): void {
        recoveries = recoveries.filter(entry => !entry.life.over);
        if (recovering || !Backend.connected || recoveries.length === 0)
            return;
        const next = recoveries.shift();
        recovering = true;
        Backend.call("recovery.open", next.params, answer => {
            recovering = false;
            // goes again once the connection is back
            if (!Backend.connected) {
                recoveries.unshift(next);
                return;
            }
            if (!next.life.over)
                next.callback(answer);
            recoverNext();
        });
    }

    // The backend sends all of them again after a lost connection, and one that couldn't be put back.
    function addOriginal(original: var): void {
        const added = Object.assign({
            "kind": "interrupted"
        }, original);
        if (original.code)
            restoring = restoring.filter(id => id !== original.id);
        if (!originals.some(known => known.id === original.id))
            originals = [...originals, added];
        else if (original.code)
            originals = originals.map(known => known.id === original.id ? added : known);
    }

    // One that is being put back isn't told: if that fails, the backend sends it again.
    function dropOriginal(id: string): void {
        originals = originals.filter(original => original.id !== id);
        if (!restoring.includes(id))
            Backend.call("original.told", {
                "id": id
            }, null);
    }

    function restoreOriginal(id: string): void {
        if (restoring.includes(id))
            return;
        restoring = [...restoring, id];
        Backend.call("original.restore", {
            "id": id
        }, answer => {
            // it was sent again
            if (!restoring.includes(id))
                return;
            // After a lost connection nobody knows how it ends. If it fails, it is sent again.
            restoring = restoring.filter(other => other !== id);
            originals = originals.filter(original => original.id !== id);
            if (answer.ok)
                ToastService.show(I18n.tr("Original restored", "toast"), answer.replaced ? {
                    "actionLabel": I18n.tr("Show replaced version", "button that shows a file in the file manager"),
                    "action": () => showKept(answer.replaced),
                    // until then the backend keeps that copy for good
                    "seen": () => Backend.call("original.told", {
                            "id": id
                        }, null)
                } : null);
        });
    }

    function showKept(path: string): void {
        Backend.call("original.show", {
            "path": path
        }, answer => {
            if (!answer.ok)
                ToastService.show(I18n.tr("Couldn't open the folder", "toast"));
        });
    }

    function tellRecovered(draftLost: bool): void {
        if (draftLost)
            ToastService.show(I18n.tr("An unfinished text or drawing couldn't be brought back", "toast after a crash"));
        else if (!toldRecovered)
            ToastService.show(I18n.tr("Unsaved changes are back", "toast after a crash"));
        toldRecovered = true;
    }

    // A tab that is still loading may be about to get one of them, under this path or a link to it. One that comes
    // back after a crash always gets a document of its own.
    function dropOrphans(): void {
        if (orphans.length === 0 || tabs.some(tab => tab.stage === "loading" && !tab.recovery))
            return;
        const left = orphans;
        orphans = [];
        for (const orphan of left) {
            if (!find(orphan.docId))
                closeDocument(orphan.docId, orphan.path);
        }
    }

    function find(docId: string): PdfDocument {
        return tabs.find(tab => tab.docId === docId) ?? null;
    }

    function quit(dropped: var): void {
        const places = [...leaving, ...tabs.map(tab => [tab.docId, tab.sentPlace])].filter(([docId, place]) => place).map(([docId, place]) => Object.assign({
                "docId": docId
            }, place));
        Backend.quit([...dropped.map(document => document.docId), ...leaving.keys()], places);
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

    onTabDraggedChanged: syncStart()
    onCurrentChanged: {
        if (current)
            lastUsed = current;
        syncStart();
    }
    onConnectedChanged: {
        if (connected)
            listRecoverable();
    }
    // files from outside go to the window used last
    onWindowActiveChanged: {
        if (!windowActive)
            return;
        Backend.call("ui.focused", null, null);
        // other windows share the recent files and may have changed them
        if (!current)
            refreshRecent();
    }

    Component.onCompleted: {
        syncStart();
        Backend.subscribe("doc", event => find(event.docId)?.applyEvent(event));
        Backend.subscribe("disk", event => {
            const document = find(event.docId);
            if (document)
                document.diskChanges++;
        });
        Backend.subscribe("annots", event => find(event.docId)?.annotsFound(event));
        Backend.subscribe("search", event => find(event.docId)?.searchFound(event));
        Backend.subscribe("original", addOriginal);
        Backend.subscribe("recent", () => {
            if (!current)
                refreshRecent();
        });
        Backend.subscribe("recovery", event => ToastService.show(event.code === "NOSPACE" ? I18n.tr("The disk is full. Changes can't be kept in case of a crash.", "toast") : I18n.tr("Changes can't be kept in case of a crash. Save your work.", "toast")));
    }

    Component {
        id: documentComponent

        PdfDocument {}
    }
}
