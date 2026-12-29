pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services

// Everything about the document comes from the backend's answers and "doc" events and is never changed here.
QtObject {
    id: root

    // "loading", "password", "failed" or "ready"; the fields below hold once it is ready
    property string stage: "loading"
    property string errorCode: ""
    property bool passwordWrong: false
    property bool unlocking: false
    // the name of the file the password is for, empty for the document itself
    property string passwordName: ""
    // what the backend calls the unsaved changes a crash left behind, empty once they are back or can't be
    property string recovery: ""

    property string docId: ""
    property string path: ""
    property string title: ""
    property string mode: "browse"
    property int rev: 0
    property int savedRev: 0
    property bool dirty: false
    // something was redacted, so saving asks for a name
    property bool needsName: false
    // for the current mode, so browse mode allows only what it may take back
    property bool canUndo: false
    property bool canRedo: false
    property bool canEdit: false
    // also true for a file that forbids everything but filling in
    property bool canFill: false
    // "", "fields" or "xfaOnly"; "" also while it is being read
    property string form: ""
    property bool calculates: false
    property bool formNoticeSeen: false
    property string editBlock: ""
    property bool needsPassword: false
    property int tilePx: 1024
    // [id, width, height, rev, quarter turns] each, the size in points as displayed
    property var pages: []
    // what the sidebar's contents list has read and what is open in it
    property var contents: null

    property int saves: 0
    readonly property bool saving: saves > 0
    property var place: null
    // the place as the backend stores it, sent again with what ends the document
    property var sentPlace: null
    property bool closed: false

    // how often the file got other content, and how many of these were dealt with
    property int diskChanges: 0
    property int diskSeen: 0
    // what the window says about it: nothing, "changed", or "locked" when the new version also needs a password
    property string diskNotice: ""

    // Answers can outlive this object, and nothing of it can be read by then.
    readonly property var life: ({
            "over": false
        })

    readonly property var log: Log.scoped("document")
    readonly property bool ready: stage === "ready"
    readonly property bool editing: mode === "edit"

    property var queue: []
    property bool busy: false
    // changes don't wait for it, since the drive may not answer
    property bool reloading: false
    // the last mode chosen meanwhile, which only the old version may have heard of
    property var switched: null
    // null while no question about the signature is open
    property var signatureWaiters: null

    signal annotationsChanged(var pages)
    signal propertiesChanged
    // After an undo or redo: where it changed something, a list of { page, rect }. Without a rect that is the whole page.
    signal stepped(places: var)
    // the fields of the pages can be asked for now
    signal formRead
    // Whoever holds text that is still being typed hands it over now. Comes before anything that must include it.
    signal finishRequested
    signal annotsFound(var event)
    signal searchFound(var event)
    signal copyRequested
    signal selectAllRequested

    // For everything that changes nothing. No answer comes after the document was closed.
    function request(method: string, params: var, callback: var): void {
        Documents.call(life, method, Object.assign({
            "docId": docId
        }, params), callback);
    }

    function load(password: string): void {
        stage = "loading";
        unlocking = password !== "";
        passwordWrong = false;
        const callback = answer => finishLoading(answer, password !== "");
        if (recovery)
            Documents.recover(life, recovery, password, callback);
        else
            Documents.openFile(life, path, password, callback);
    }

    function create(): void {
        Documents.call(life, "doc.new", null, answer => finishLoading(answer, false));
    }

    function finishLoading(answer: var, triedPassword: bool): void {
        unlocking = false;
        const recovered = recovery !== "";
        if (answer.ok) {
            if (answer.existing && Documents.showOpen(answer.docId, root))
                return;
            recovery = "";
            fill(answer);
            if (recovered)
                Documents.tellRecovered(answer.draftLost ?? false);
        } else if (answer.code === "PASSWORD") {
            passwordWrong = answer.wrong ?? triedPassword;
            passwordName = answer.name ?? "";
            stage = "password";
        } else {
            // for any other reason the changes are still stored, and the next start tries again
            errorCode = !recovered ? answer.code : ["RECOVERY", "NODOC"].includes(answer.code) ? "RECOVERY" : "LATER";
            recovery = "";
            stage = "failed";
        }
        Documents.dropOrphans();
    }

    function fill(answer: var): void {
        stage = "loading";
        take(answer);
        const position = answer.position;
        const page = position ? pages.findIndex(entry => entry[0] === position.page) : -1;
        if (page >= 0)
            place = {
                "page": page,
                "y": position.y,
                "zoom": position.zoom,
                "fit": position.fit ?? ""
            };
        stage = "ready";
    }

    function take(answer: var): void {
        docId = answer.docId;
        needsPassword = answer.protected ?? false;
        canEdit = answer.canEdit ?? false;
        canFill = answer.canFill ?? false;
        editBlock = answer.editBlock ?? "";
        tilePx = answer.tilePx;
        pages = answer.pages;
        applyState(answer);
        settleDisk();
    }

    function settleDisk(): void {
        diskSeen = diskChanges;
        diskNotice = "";
    }

    function applyState(data: var): void {
        if (data.pages)
            pages = data.pages;
        path = data.path ?? path;
        title = data.title ?? title;
        mode = data.mode;
        savedRev = data.savedRev;
        rev = data.rev;
        dirty = data.dirty;
        form = data.form ?? "";
        calculates = data.calculates ?? false;
        needsName = data.needsName === true;
        canUndo = data.canUndo;
        canRedo = data.canRedo;
    }

    function applyEvent(data: var): void {
        // saved over the changed file, or somewhere else
        if (data.savedRev !== savedRev || data.path !== path)
            settleDisk();
        // the form was read, or pages of one came in: an event of its own with the same revision
        const read = data.form === "fields" && data.rev === rev;
        applyState(data);
        if (read)
            formRead();
        if (data.annotPages?.length > 0)
            annotationsChanged(data.annotPages);
        if (data.metaChanged)
            propertiesChanged();
    }

    // code is CANCELED when the user said no. only: the one annotation op changes, without it reading allows no op.
    function edit(op: var, callback: var, only: var): void {
        enqueue({
            "method": "doc.edit",
            "params": {
                "op": op,
                "only": only ?? ""
            },
            "callback": callback
        });
    }

    function markup(kind: string, selection: var, color: string, callback: var): void {
        if (!canEdit) {
            Documents.restrictionQuestion(root);
            callback?.(canceled());
            return;
        }
        enqueue({
            "method": "text.markup",
            "params": {
                "kind": kind,
                "from": selection.from,
                "to": selection.to,
                "unit": selection.unit,
                "color": color
            },
            "callback": callback
        });
    }

    function undo(): void {
        finishRequested();
        enqueue({
            "method": "doc.undo",
            "allowed": () => canUndo,
            "callback": tellStep
        });
    }

    // Does nothing once another change came after the step. Text still being typed stays open.
    function undoStep(step: int): void {
        enqueue({
            "method": "doc.undo",
            "allowed": () => canUndo && rev === step,
            "callback": tellStep
        });
    }

    function redo(): void {
        finishRequested();
        enqueue({
            "method": "doc.redo",
            "allowed": () => canRedo,
            "callback": tellStep
        });
    }

    // the event with the change came before the answer
    function tellStep(answer: var): void {
        if (answer.places?.length > 0)
            stepped(answer.places);
    }

    function maySwitch(mode: string): bool {
        if (mode !== "edit" || canEdit)
            return true;
        Documents.restrictionQuestion(root);
        return false;
    }

    function setMode(mode: string): void {
        if (!maySwitch(mode))
            return;
        finishRequested();
        enqueue({
            "method": "doc.setMode",
            "params": {
                "mode": mode
            },
            "allowed": () => maySwitch(mode)
        });
    }

    // Edits made before the call are in the file, later ones don't wait for it.
    function save(options: var, callback: var): void {
        finishRequested();
        enqueue({
            "method": "doc.save",
            "params": options ?? {},
            "detached": true,
            "callback": answer => {
                // a redacted document goes on as the new file, at the same place
                if (answer.ok && answer.replaces === docId) {
                    Previews.forget();
                    Documents.reloading(root, answer);
                    take(answer);
                    Documents.reloaded(root);
                }
                callback?.(answer);
            }
        });
    }

    // Prints the document with the edits made before the call. page is the id of the one looked at. Edits don't
    // wait for the dialog.
    function sendToPrinter(title: string, page: string, callback: var): void {
        finishRequested();
        enqueue({
            "method": "doc.print",
            "params": {
                "title": title,
                "page": page
            },
            "aside": true,
            "callback": callback
        });
    }

    // as: "copy" or "same". A copy opens in a tab of its own at the same place, "same" stays in this one.
    function unlock(as: string, options: var, callback: var): void {
        finishRequested();
        enqueue({
            "method": "doc.unlock",
            "params": Object.assign({
                "as": as
            }, options),
            "callback": answer => {
                if (answer.ok && answer.replaces === docId) {
                    const at = place;
                    fill(answer);
                    place = at;
                    Documents.replaced(root);
                } else if (answer.ok) {
                    Documents.adopt(answer, place);
                }
                callback?.(answer);
            }
        });
    }

    // Opens the file again in this tab. Without discard it is refused while there are unsaved changes. Both versions
    // are open when the answer comes, and may then says if the new one is taken. So nothing gets between.
    function reload(discard: bool, repair: bool, may: var, callback: var): void {
        enqueue({
            "method": "doc.reload",
            "beside": true,
            "params": {
                "discard": discard,
                "repair": repair
            },
            // what the user gave up doesn't include a change that came after
            "once": discard,
            "callback": answer => {
                if (answer.ok && !may()) {
                    Documents.closeDocument(answer.docId, answer.path);
                    answer = {
                        "ok": false,
                        "code": "UNSAVED"
                    };
                } else if (answer.ok) {
                    Documents.closeDocument(docId, path);
                    Documents.reloading(root, answer);
                    take(answer);
                    if (switched)
                        queue.unshift(switched);
                    Documents.reloaded(root);
                }
                callback?.(answer);
            }
        });
    }

    // For a new version with a password: the tab asks for it, as for a file that is opened.
    function reopen(): void {
        Documents.closeDocument(docId, path);
        load("");
        docId = "";
        dirty = false;
        settleDisk();
    }

    function enqueue(entry: var): void {
        queue.push(entry);
        sendNext();
    }

    function sendNext(): void {
        while (!busy && !life.over && queue.length > 0) {
            const entry = queue.shift();
            if (entry.allowed && !entry.allowed())
                continue;
            if (entry.detached)
                saves++;
            else if (entry.beside)
                reloading = true;
            else if (!entry.aside)
                busy = true;
            if (entry.beside)
                switched = null;
            else if (reloading && entry.method === "doc.setMode")
                switched = entry;
            send(entry, false, false);
        }
    }

    function send(entry: var, confirmed: bool, again: bool): void {
        const params = Object.assign({
            "docId": docId,
            "baseRev": rev
        }, entry.params);
        if (confirmed)
            params.confirmSigned = true;
        Documents.call(life, entry.method, params, answer => {
            if (answer.code === "SIGNED" && !confirmed) {
                askAboutSignature(entry, answer);
                return;
            }
            // Something else changed the document in between. Its event came first, so the revision is right now.
            if (answer.code === "STALE" && !again && !entry.once) {
                send(entry, confirmed, true);
                return;
            }
            finish(entry, answer);
        });
    }

    function finish(entry: var, answer: var): void {
        if (entry.detached)
            saves--;
        else if (entry.beside)
            reloading = false;
        else if (!entry.aside)
            busy = false;
        // an edit says so itself
        if (answer.code === "BUSY" && ["doc.undo", "doc.redo", "doc.setMode"].includes(entry.method))
            ToastService.show(I18n.tr("Wait until the file is saved", "toast"));
        try {
            entry.callback?.(answer);
        } catch (error) {
            log.error(`${entry.method}: ${error}\n${error.stack}`);
        }
        sendNext();
    }

    function askAboutSignature(entry: var, answer: var): void {
        const waiter = agreed => agreed ? send(entry, true, false) : finish(entry, canceled());
        if (signatureWaiters) {
            signatureWaiters.push(waiter);
            return;
        }
        signatureWaiters = [waiter];
        const life = root.life;
        const settle = agreed => {
            if (life.over)
                return;
            const waiters = signatureWaiters ?? [];
            signatureWaiters = null;
            for (const settled of waiters)
                settled(agreed);
        };
        Documents.signatureQuestion({
            "document": root,
            "effect": answer.effect ?? "file",
            "method": entry.method,
            "proceed": () => settle(true),
            "cancel": () => settle(false)
        });
    }

    function canceled(): var {
        return {
            "ok": false,
            "code": "CANCELED"
        };
    }
}
