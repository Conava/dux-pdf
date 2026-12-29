pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.DCommon.Common
import qs.Modules.Forms
import qs.Services
import "EditLogic.js" as Logic

Singleton {
    id: root

    property var view: null
    readonly property PdfDocument document: view?.document ?? null
    property var card: null
    property bool active: false
    property PdfDocument edited: null
    // the id of the one annotation being edited while reading, as long as its card or text box is open
    property string only: ""

    readonly property var markupTools: ["highlight", "underline", "strikeout"]
    property string picked: "select"
    readonly property string tool: active && Documents.pointerTool === "select" ? picked : ""
    readonly property bool marking: markupTools.includes(tool)
    // text that is selected is taken at once
    readonly property bool selects: marking || tool === "redact"
    readonly property int marks: Object.values(counts ?? {}).reduce((sum, page) => sum + (page.redact ?? 0), 0)
    property string lastMarkup: "highlight"

    // ahead of the document while a change is on its way
    property var chosen: null
    property var held: null
    property real heldX: 0
    property real heldY: 0
    property var heldBox: null
    property string heldHandle: ""
    property bool heldFits: false
    property bool letting: false
    property bool nudging: false
    // what takes the pointer on a page, while its button is down
    property Item pressed: null

    // id is "" and before null for a new one, original is the text the field started with, fresh lasts until the field
    // has the focus, and place is where the cursor goes then
    property var typing: null
    property string typedText: ""
    property var typedLook: Logic.lookOf({})
    property string typedMissing: ""
    property var typedBox: [0, 0, 0, 0]
    // the height it keeps when its text needs less
    property real typedKept: 0

    readonly property var chosenBox: typing === null && chosen?.kind === "textbox" ? chosen : null
    readonly property bool boxing: tool === "textbox" || typing !== null || chosenBox !== null
    readonly property var look: typing ? typedLook : chosenBox ? Logic.lookOf(chosenBox) : nextLook
    readonly property var nextLook: {
        const color = SessionData.toolColor("textbox");
        const border = SessionData.toolOption("textbox", "border");
        return {
            "color": color,
            "fill": SessionData.toolOption("textbox", "fill"),
            "border": border === "" ? 0 : Logic.usualBorder,
            "borderColor": border || color,
            "radius": SessionData.toolOption("textbox", "rounded") ? Logic.usualRadius : 0,
            "fontSize": SessionData.toolOption("textbox", "size")
        };
    }
    property var awaited: null
    // The newest change of each text box on its way, by id. what.before is what the document has. stale: an older one
    // was refused, so this one may lack something. No state: a deletion.
    property var underway: ({})

    // What couldn't go into its document. It comes back once that document is being edited and nothing else is open,
    // and waits while its page is deleted. reading: it was made while reading, and comes back there as well.
    property var refused: []

    // strokes that become one drawing; a refused one stays on the page until another stroke sends it again
    property var drawing: null
    property var growing: null
    property var stroke: null
    // the newest first; deeper counts the steps of the document undone after them, which redo has to repeat first
    property var undone: null

    // What the backend has of changes that aren't finished, by document: {rev, ops}. A crash loses the rest.
    property var kept: ({})

    // What a page shows until its picture has the change. "ink": its lines are on the page already, "wipe": the text
    // a markup was put on.
    property var drafts: []
    property var settled: ({})
    property int lastKey: 0
    // a closed document never answers, so this starts anew with each visit
    property int sending: 0
    property int visit: 0
    // whether tabs or the window are being closed
    property bool closing: false

    // page -> kind -> number, null until the backend has looked at all pages
    property var counts: null
    property int counting: -1
    property bool outdated: false

    property var touched: []

    property string offer: ""
    property int offerRev: 0

    signal keysWanted
    signal strokeStarted
    signal strokeGrew
    signal strokeEnded
    signal strokeJoined(int key)
    signal drawingReturned
    // strokes that aren't in the document yet were taken back or drawn again
    signal strokeStepped(place: var)

    readonly property alias layout: boxLayout

    function annotsOf(page: string): var {
        const annots = view?.overlays[page]?.annots ?? [];
        const ahead = drafts.filter(draft => draft.page === page && draft.annot?.id).map(draft => draft.annot).concat(chosen ?? []).reverse();
        return annots.map(annot => {
            const newest = ahead.find(other => other.id === annot.id);
            return newest ? Object.assign({}, annot, newest) : annot;
        });
    }

    function knows(page: string): bool {
        const overlay = view?.overlays[page];
        return overlay ? overlay.known || overlay.tries >= overlay.maximumTries : false;
    }

    function sizeOf(page: string): var {
        const entry = document?.pages[view.indexById[page]];
        return entry ? [entry[1], entry[2]] : [0, 0];
    }

    function pick(name: string): void {
        finish();
        if (typing) {
            ToastService.show(missingText());
            return;
        }
        choose(null);
        card?.close();
        if (markupTools.includes(name))
            lastMarkup = name;
        Documents.pointerTool = "select";
        picked = name;
        const selection = view?.selection;
        if (!selection?.settled)
            return;
        if (selects)
            useSelection(name);
        else if (name !== "select")
            selection.clear();
    }

    function useSelection(name: string): void {
        const selection = view.selection;
        markup(name, selection.range, null);
        if (document.canEdit)
            selection.clear();
    }

    // A text with a character no font has stays open.
    function finish(): void {
        card?.commit();
        finishText();
        finishStrokes();
        release();
    }

    // What belongs to a deleted page is as deleted as the page.
    function unsent(source: PdfDocument): bool {
        return FormState.unsent(source) || (source === document && (card?.unsent ?? false)) || (card?.replies.of(source).length ?? 0) > 0 || refused.some(item => item.document === source && hasPage(source, item.page)) || (drawing?.document === source) || (growing?.document === source) || (typing?.document === source && typedText !== typing.original);
    }

    // Changes nothing here: the backend gets what finishing would send, and applies it only after a crash.
    function keepUnfinished(): void {
        const next = {};
        for (const source of Documents.tabs.filter(tab => tab.ready)) {
            const id = source.docId;
            const before = kept[id];
            // a change on its way has what was unfinished, and brings a new revision
            if (source.busy) {
                if (before)
                    next[id] = before;
                continue;
            }
            const ops = unfinished(source);
            const now = {
                "rev": source.rev,
                "ops": JSON.stringify(ops)
            };
            if (ops.length > 0)
                next[id] = now;
            else if (!before)
                continue;
            if (now.rev !== before?.rev || now.ops !== before.ops)
                source.request("doc.draft", {
                    "baseRev": source.rev,
                    "ops": ops
                }, null);
        }
        kept = next;
    }

    function unfinished(source: PdfDocument): var {
        const ops = FormState.unfinished(source);
        if (source === document && card?.unsent)
            ops.push(commentOp(card.annotation.id, card.typed));
        for (const draft of card?.replies.of(source) ?? [])
            ops.push(card.replies.op(draft));
        const texts = typing?.document === source ? [typed(typing)] : [];
        const drawings = strokesOf(source);
        for (const item of refused.filter(item => item.document === source && hasPage(source, item.page))) {
            if (item.kind === "comment")
                ops.push(commentOp(item.id, item.text));
            else if (item.kind === "text")
                texts.push(item);
            else
                drawings.push(item.drawing);
        }
        return ops.concat(texts.map(state => textChange(state)?.op).filter(Boolean), drawings.map(drawingOp));
    }

    // The stroke being drawn goes into the drawing it would join.
    function strokesOf(source: PdfDocument): var {
        const found = [drawing, growing].filter(what => what?.document === source);
        return found.length === 2 && joins(growing) ? [Object.assign({}, drawing, {
                "strokes": drawing.strokes.concat(growing.strokes)
            })] : found;
    }

    function dismiss(): bool {
        settle();
        if (held) {
            held = null;
            return true;
        }
        if (typing) {
            finishText();
            return true;
        }
        if (dropRefusedDrawing())
            return true;
        if (view?.selection.dismiss())
            return true;
        if (chosen) {
            choose(null);
            return true;
        }
        if (tool === "" || tool === "select")
            return false;
        pick("select");
        return true;
    }

    function send(source: PdfDocument, op: var, shown: var, after: var): void {
        const done = begin(source, shown, after);
        source.edit(op, done, only);
    }

    function begin(source: PdfDocument, shown: var, after: var): var {
        for (const draft of shown)
            draft.key = draft.key ?? ++lastKey;
        if (shown.length > 0)
            drafts = drafts.concat(shown);
        const now = visit;
        const closes = closing;
        undone = null;
        sending++;
        return answer => {
            if (visit === now)
                sending--;
            if (answer.ok) {
                const next = Object.assign({}, settled);
                for (const draft of shown.filter(draft => drafts.includes(draft)))
                    next[draft.key] = true;
                settled = next;
                // a page without an item has nothing to wait for
                for (const draft of shown) {
                    if (source !== document || !view.overlays[draft.page])
                        drop(draft.key);
                }
            } else {
                shown.forEach(draft => drop(draft.key));
                refresh();
                if (answer.code === "UNENCODABLE")
                    ToastService.show(I18n.tr("No font has one of the characters", "toast after a text box couldn't be saved"));
                else if (answer.code === "BUSY")
                    ToastService.show(I18n.tr("Wait until the file is saved", "toast"));
                else if (answer.code !== "CANCELED")
                    ToastService.show(I18n.tr("Couldn't make the change", "toast"));
            }
            // Cancel at the signature question takes back what one gesture made. Typed text is kept, and so is
            // everything while closing, as the tab would go right after.
            after?.(answer.code === "CANCELED" && !closes ? Object.assign({
                "declined": true
            }, answer) : answer);
            if (!answer.ok)
                Qt.callLater(bringBack);
        };
    }

    function drop(key: int): void {
        if (!drafts.some(draft => draft.key === key))
            return;
        drafts = drafts.filter(draft => draft.key !== key);
        const next = Object.assign({}, settled);
        delete next[key];
        settled = next;
    }

    function markup(kind: string, range: var, after: var): void {
        const source = document;
        const wipes = [];
        if (source.canEdit) {
            for (const page in view.overlays) {
                const quads = view.overlays[page].selected;
                if (quads.length > 0)
                    wipes.push({
                        "page": page,
                        "kind": "wipe",
                        "quads": quads
                    });
            }
        }
        const done = begin(source, wipes, after);
        source.markup(kind, range, SessionData.toolColor(kind), done);
    }

    function highlightAndComment(range: var): void {
        markup("highlight", range, answer => {
            // the event with the pages came right before
            if (answer.ok)
                card?.editFor(touched[0], answer.created[0]);
        });
    }

    function offering(): bool {
        return offer !== "" && ToastService.active && ToastService.message === offer;
    }

    function offerUndo(source: PdfDocument, message: string, rev: int): void {
        if (source !== document)
            return;
        offer = message;
        offerRev = rev;
        ToastService.show(message, {
            "actionLabel": I18n.tr("Undo", "action"),
            "action": () => {
                if (source === document)
                    source.undoStep(rev);
            }
        });
    }

    function choose(annot: var): void {
        awaited = null;
        if (chosen?.id !== annot?.id)
            release();
        chosen = annot;
        if (annot)
            keysWanted();
    }

    function refresh(): void {
        const source = document;
        const id = chosen?.id;
        if (!id || !source)
            return;
        source.request("page.info", {
            "page": chosen.page
        }, answer => {
            // a newer change is ahead of this answer, and brings another one
            if (source !== document || chosen?.id !== id || sending > 0 || held || !answer.ok)
                return;
            chosen = answer.annots.find(annot => annot.id === id) ?? null;
        });
    }

    function hold(annot: var, handle: string): void {
        settle();
        annot = chosen?.id === annot.id ? chosen : annot;
        heldFits = boxLayout.settled && Logic.textHeight(annot.rect, annot.turns ?? 0) <= boxLayout.height + 1;
        held = annot;
        heldX = 0;
        heldY = 0;
        heldBox = null;
        heldHandle = handle;
        nudging = false;
        if (only === "")
            card?.close();
    }

    function drag(dx: real, dy: real): void {
        if (!held)
            return;
        const [width, height] = sizeOf(held.page);
        if (heldHandle === "") {
            [heldX, heldY] = Logic.clampedMove(held.rect, dx, dy, width, height);
            return;
        }
        heldX = dx;
        heldY = dy;
        const turns = held.turns ?? 0;
        const least = boxLayout.ready ? boxLayout.height : Logic.textHeight(held.rect, turns);
        heldBox = Logic.resized(held.rect, heldHandle, dx, dy, Logic.leastBoxWidth, least, width, height, turns, heldFits);
    }

    // A box waits for the height its text needs at the new width.
    function letGo(): void {
        if (held && heldBox && !boxLayout.settled)
            letting = true;
        else
            release();
    }

    function settle(): void {
        if (letting)
            release();
    }

    function nudge(dx: real, dy: real): void {
        settle();
        if (!chosen?.can.move)
            return;
        if (!held) {
            hold(chosen, "");
            nudging = true;
        }
        drag(heldX + dx, heldY + dy);
    }

    function release(): void {
        letting = false;
        const before = held;
        if (!before)
            return;
        held = null;
        const after = heldBox ? Object.assign({}, before, {
            "rect": heldBox
        }) : Logic.translated(before, heldX, heldY);
        if (after.rect.every((value, i) => value === before.rect[i]))
            return;
        const op = {
            "type": "annot.update",
            "id": before.id
        };
        if (heldBox)
            op.rect = heldBox;
        else
            op.move = [heldX, heldY];
        if (chosen?.id === before.id)
            chosen = after;
        send(document, op, [
            {
                "page": before.page,
                "kind": "annot",
                "annot": after,
                "cover": before
            }
        ], null);
    }

    function editChosen(): void {
        if (chosen.kind === "textbox")
            retype(chosen);
        else if (only !== "")
            card?.show(chosen, true);
        else
            card?.editFor(chosen.page, chosen.id);
    }

    function editOnly(annot: var): void {
        if (!mayChange())
            return;
        finish();
        if (typing) {
            ToastService.show(missingText());
            return;
        }
        if (annot.kind === "textbox") {
            card?.leave();
            only = annot.id;
            retype(annot);
        } else {
            only = annot.id;
            chosen = annot;
            card?.show(annot, true);
            bringBack();
        }
    }

    function leaveOnly(): void {
        if (only === "")
            return;
        choose(null);
        only = "";
        Qt.callLater(bringBack);
    }

    function mayChange(): bool {
        if (!document.canEdit)
            Documents.restrictionQuestion(document);
        return document.canEdit;
    }

    function stepText(by: int): void {
        const before = typing?.before ?? chosenBox;
        if (boxing && (before?.can.color ?? true))
            restyle({
                "fontSize": Logic.steppedSize(look.fontSize, by)
            });
    }

    function restyle(fields: var): void {
        const next = Object.assign({}, look, fields);
        if (fields.color)
            SessionData.setToolColor("textbox", fields.color);
        if (fields.fill !== undefined)
            SessionData.setToolOption("textbox", "fill", fields.fill);
        if (fields.border !== undefined || fields.borderColor !== undefined)
            SessionData.setToolOption("textbox", "border", next.border > 0 ? next.borderColor : "");
        if (fields.radius !== undefined)
            SessionData.setToolOption("textbox", "rounded", fields.radius > 0);
        if (fields.fontSize !== undefined)
            SessionData.setToolOption("textbox", "size", fields.fontSize);
        if (typing) {
            typedLook = next;
            return;
        }
        release();
        const before = chosenBox;
        const changes = before ? Logic.changed(next, Logic.lookOf(before)) : {};
        if (Object.keys(changes).length === 0)
            return;
        chosen = Object.assign({}, before, changes);
        send(document, Object.assign({
            "type": "annot.update",
            "id": before.id
        }, changes), [
            {
                "page": before.page,
                "kind": "annot",
                "annot": chosen,
                "cover": before
            }
        ], null);
    }

    function update(annot: var, fields: var): void {
        send(document, Object.assign({
            "type": "annot.update",
            "id": annot.id
        }, fields), [], null);
    }

    function hasPage(source: PdfDocument, page: string): bool {
        return source.pages.some(entry => entry[0] === page);
    }

    function comment(annot: var, text: string): void {
        const source = document;
        const life = source.life;
        const reading = only !== "";
        send(source, commentOp(annot.id, text), [], answer => {
            if (answer.ok)
                card?.accepted(annot.id, text);
            else if (!isGone(source, annot.page, answer) && !(source === document && card?.take(annot.id, text)))
                setAsideComment(life, source, annot, text, reading);
        });
    }

    function commentOp(id: string, text: string): var {
        return {
            "type": "annot.update",
            "id": id,
            "text": text
        };
    }

    // With the page still there, undoing a page deletion can't bring it back.
    function isGone(source: PdfDocument, page: string, answer: var): bool {
        return answer.code === "NOTFOUND" && hasPage(source, page);
    }

    function setAsideComment(life: var, source: PdfDocument, annot: var, text: string, reading: bool): void {
        refused = refused.filter(item => item.kind !== "comment" || item.document !== source || item.id !== annot.id);
        setAside({
            "life": life,
            "document": source,
            "kind": "comment",
            "page": annot.page,
            "id": annot.id,
            "text": text,
            "reading": reading
        });
    }

    function reply(draft: var): void {
        const source = draft.document;
        const drafts = card.replies;
        // naming the annotation lets this through while reading
        source.edit(drafts.op(draft), begin(source, [], answer => {
            drafts.answered(draft, answer.ok);
            if (!answer.ok && isGone(source, draft.page, answer))
                drafts.put(draft.id, null);
        }), draft.id);
    }

    function removeReply(annot: var): void {
        if (!annot.can.delete || !mayChange())
            return;
        const source = document;
        const replies = card.replies;
        const before = replies.find(annot.id);
        replies.put(annot.id, null);
        source.edit({
            "type": "annot.delete",
            "ids": [annot.id]
        }, begin(source, [], answer => {
            if (answer.ok)
                offerUndo(source, I18n.tr("Reply deleted", "toast"), answer.rev);
            else if (answer.declined && before)
                replies.put(annot.id, before);
        }), annot.id);
    }

    // The caller names the annotation: a card and a text box can be open for two different ones.
    function remove(annot: var): void {
        settle();
        if (!annot?.can.delete || !mayChange())
            return;
        // what was typed goes in first, so that Undo brings it back
        if (card?.annotation?.id === annot.id) {
            card.commit();
            card.sendReply(annot.id);
        }
        let undrawable = null;
        if (typing?.id === annot.id) {
            if (typedMissing !== "")
                undrawable = typed(typing);
            else if (typedText.trim() !== "")
                finishText();
            typing = null;
        }
        if (held?.id === annot.id)
            held = null;
        if (chosen?.id === annot.id)
            chosen = null;
        discard(document, annot, undrawable, active && typing === null && undrawable === null);
        // that of a card ends when the card closes
        if (only === annot.id && annot.kind === "textbox")
            leaveOnly();
    }

    // undrawable: a typed text that couldn't be sent, or null. back: choose it again when it can't be deleted.
    function discard(source: PdfDocument, annot: var, undrawable: var, back: bool): void {
        const id = annot.id;
        const typed = underway[id]?.state;
        const change = {
            "what": {},
            "stale": false
        };
        underway[id] = change;
        const done = begin(source, [], answer => {
            if (underway[id] === change)
                delete underway[id];
            if (answer.ok) {
                forgetText(source, id);
                offerUndo(source, I18n.tr("Annotation deleted", "toast"), answer.rev);
                return;
            }
            const reopens = undrawable || typed && change.stale;
            if (reopens)
                keepText(undrawable ?? typed, change.what.before ?? undrawable?.typing.before);
            if (source === document && !chosen && (only === id || back && active && !typing && !reopens)) {
                chosen = annot;
                refresh();
            }
        });
        source.edit({
            "type": "annot.delete",
            "ids": [id]
        }, done, id);
    }

    function count(): void {
        if (!active || !document)
            return;
        if (counting === visit) {
            outdated = true;
            return;
        }
        const now = visit;
        counting = now;
        document.request("annots.count", {}, answer => {
            if (now !== visit)
                return;
            counting = -1;
            if (answer.ok)
                counts = answer.counts;
            if (outdated) {
                outdated = false;
                count();
            }
        });
    }

    function removable(kind: string, page: string): bool {
        if (!counts)
            return true;
        const pages = page === "" ? Object.values(counts) : [counts[page] ?? {}];
        return pages.some(found => kind === "" ? Object.keys(found).length > 0 : found[kind] > 0);
    }

    function removeAll(kind: string, page: string): void {
        const source = document;
        finish();
        card?.close();
        choose(null);
        const op = {
            "type": "annot.clear"
        };
        if (kind !== "")
            op.kind = kind;
        if (page !== "")
            op.page = page;
        send(source, op, [], answer => {
            if (!answer.ok)
                return;
            if (answer.removed > 0)
                offerUndo(source, AnnotationKinds.removed(kind, answer.removed), answer.rev);
            else if (!offering())
                // a second click must not cover the offer of the first
                ToastService.show(I18n.tr("Nothing to remove", "toast"));
        });
    }

    // A rectangle that is marked for redaction, from one corner to the other.
    function addArea(page: string, from: var, to: var): void {
        const [width, height] = sizeOf(page);
        const at = (value, most) => Math.round(Math.max(0, Math.min(most, value)) * 100) / 100;
        const [left, right] = [at(Math.min(from[0], to[0]), width), at(Math.max(from[0], to[0]), width)];
        const [top, bottom] = [at(Math.min(from[1], to[1]), height), at(Math.max(from[1], to[1]), height)];
        if (right - left < 1 || bottom - top < 1)
            return;
        send(document, {
            "type": "annot.add",
            "annots": [
                {
                    "page": page,
                    "kind": "redact",
                    "quads": [[left, top, right, top, left, bottom, right, bottom]]
                }
            ]
        }, [], null);
    }

    function addNote(page: string, x: real, y: real): void {
        const [width, height] = sizeOf(page);
        const annot = {
            "page": page,
            "kind": "note",
            "rect": Logic.noteAt(x, y, Logic.noteSide, width, height),
            "color": SessionData.toolColor("note"),
            "text": ""
        };
        send(document, {
            "type": "annot.add",
            "annots": [annot]
        }, [
            {
                "page": page,
                "kind": "annot",
                "annot": annot
            }
        ], answer => {
            if (answer.ok)
                card?.editFor(page, answer.created[0]);
        });
    }

    function startStroke(page: string, x: real, y: real): void {
        const color = SessionData.toolColor("draw");
        const width = SessionData.toolWidth("draw");
        if (drawing && (drawing.page !== page || drawing.color !== color || drawing.width !== width))
            finishDrawing();
        pause.stop();
        undone = null;
        stroke = [x, y];
        growing = {
            "key": ++lastKey,
            "document": document,
            "life": document.life,
            "page": page,
            "strokes": [stroke],
            "points": 1,
            "color": color,
            "width": width,
            "refused": false
        };
        strokeStarted();
    }

    function growStroke(x: real, y: real, least: real): void {
        const last = stroke?.length ?? 0;
        if (last === 0 || growing.points >= Logic.mostPoints || Math.hypot(x - stroke[last - 2], y - stroke[last - 1]) < least)
            return;
        stroke.push(x, y);
        growing.points++;
        strokeGrew();
    }

    function endStroke(): void {
        const ended = growing;
        if (!ended)
            return;
        strokeEnded();
        growing = null;
        stroke = null;
        if (joins(ended)) {
            drawing.strokes.push(ended.strokes[0]);
            drawing.points += ended.points;
            drawing.refused = false;
            strokeJoined(ended.key);
        } else {
            sendDrawing();
            drawing = ended;
        }
        pause.restart();
    }

    function joins(ended: var): bool {
        return drawing !== null && drawing.points + ended.points <= Logic.mostPoints && Logic.belongs(drawing.strokes, ended.strokes[0]);
    }

    function takeBack(): bool {
        // the box a press waits for may be what goes
        awaited = null;
        endStroke();
        const last = drawing;
        if (dropRefusedDrawing()) {
            tellStrokes(last.page, last.strokes);
            return true;
        }
        if (!drawing) {
            if (undone && document.canUndo)
                undone.deeper++;
            return false;
        }
        const page = drawing.page;
        const taken = drawing.strokes.pop();
        drawing.points -= taken.length / 2;
        if (!undone)
            undone = {
                "drawing": drawing,
                "strokes": [],
                "deeper": 0
            };
        undone.strokes.push(taken);
        if (drawing.strokes.length > 0) {
            drawingReturned();
            pause.restart();
        } else {
            pause.stop();
            drawing = null;
        }
        tellStrokes(page, [taken]);
        return true;
    }

    function tellStrokes(page: string, strokes: var): void {
        const [left, top, right, bottom] = Logic.extent(strokes);
        strokeStepped({
            "page": page,
            "rect": [left, top, right - left, bottom - top]
        });
    }

    function putBack(): bool {
        if (!undone)
            return false;
        if (undone.deeper > 0) {
            undone.deeper--;
            return false;
        }
        if (drawing !== undone.drawing) {
            // a refused one that came back meanwhile
            if (drawing)
                setAsideDrawing(drawing);
            drawing = undone.drawing;
        }
        const stroke = undone.strokes.pop();
        drawing.strokes.push(stroke);
        drawing.points += stroke.length / 2;
        if (undone.strokes.length === 0)
            undone = null;
        drawingReturned();
        pause.restart();
        tellStrokes(drawing.page, [stroke]);
        return true;
    }

    function finishDrawing(): void {
        endStroke();
        sendDrawing();
    }

    function finishStrokes(): void {
        endStroke();
        if (!drawing?.refused)
            sendDrawing();
    }

    function sendDrawing(): void {
        pause.stop();
        const done = drawing;
        if (!done)
            return;
        // Taken over by the draft in the same step, or its lines would go for a moment.
        const draft = {
            "key": done.key,
            "page": done.page,
            "kind": "ink"
        };
        if (!done.life.over)
            send(done.document, drawingOp(done), [draft], answer => {
                if (!answer.ok && !answer.declined)
                    setAsideDrawing(done);
            });
        drawing = null;
    }

    function drawingOp(what: var): var {
        return {
            "type": "annot.add",
            "annots": [
                {
                    "page": what.page,
                    "kind": "ink",
                    "strokes": what.strokes.map(points => points.map(value => Math.round(value * 100) / 100)),
                    "color": what.color,
                    "width": what.width,
                    "text": ""
                }
            ]
        };
    }

    function setAsideDrawing(what: var): void {
        what.refused = true;
        setAside({
            "life": what.life,
            "document": what.document,
            "page": what.page,
            "id": "",
            "kind": "drawing",
            "drawing": what
        });
    }

    function dropRefusedDrawing(): bool {
        if (!drawing?.refused)
            return false;
        drawing = null;
        return true;
    }

    function setAside(item: var): void {
        if (item.kind === "text")
            forgetText(item.document, item.id);
        refused = refused.concat(item);
    }

    function forgetText(source: PdfDocument, id: string): void {
        if (id !== "")
            refused = refused.filter(item => item.kind !== "text" || item.document !== source || item.id !== id);
    }

    function refusedText(id: string): var {
        return refused.find(item => item.kind === "text" && item.document === document && item.id === id) ?? null;
    }

    // before is what the document has. In a box that is open again, what is typed there is the newer version.
    function keepText(state: var, before: var): void {
        if (before && typing?.id === state.id && typing.document === state.document) {
            typing = Object.assign({}, typing, {
                "before": before,
                "original": before.text
            });
            return;
        }
        if (before) {
            state.typing.before = before;
            state.typing.original = before.text;
        }
        setAside(state);
        Qt.callLater(bringBack);
    }

    function bringBack(): void {
        refused = refused.filter(item => !item.life.over);
        const editing = document?.editing ?? false;
        if (!document || editing && !active || held)
            return;
        // onto the card that is open already
        refused = refused.filter(item => item.kind !== "comment" || item.document !== document || !card?.take(item.id, item.text));
        const next = refused.find(item => item.document === document && (editing || item.reading) && hasPage(document, item.page) && (item.kind === "drawing" ? !drawing : !typing && !card?.opened));
        if (!next)
            return;
        // a comment stays here until its card is open
        if (next.kind === "comment") {
            if (editing)
                card?.editFor(next.page, next.id);
            else
                resume(next);
            return;
        }
        if (next.kind === "drawing") {
            refused = refused.filter(item => item !== next);
            drawing = next.drawing;
            drawingReturned();
        } else {
            if (!editing)
                only = next.id;
            reopen(next);
        }
        Qt.callLater(bringBack);
    }

    function reopen(item: var): void {
        refused = refused.filter(other => other !== item);
        item.typing.fresh = true;
        startTyping(item.typing, item);
    }

    function resume(item: var): void {
        const source = document;
        source.request("page.info", {
            "page": item.page
        }, answer => {
            const annot = answer.ok ? answer.annots.find(annot => annot.id === item.id) : null;
            if (annot && source === document && !source.editing && refused.includes(item) && !typing && !card?.opened)
                editOnly(annot);
        });
    }

    function staysReading(source: PdfDocument): bool {
        return !source.editing && (source === document && only !== "" || refused.some(item => item.document === source && item.reading));
    }

    function dropPlaceless(pages: var): void {
        const source = document;
        const waiting = refused.filter(item => item.document === source && item.id !== "" && pages.includes(item.page));
        const answered = Object.values(card?.replies.entries ?? {}).filter(entry => entry.document === source && pages.includes(entry.page));
        for (const page of new Set(waiting.concat(answered).map(item => item.page))) {
            source.request("page.info", {
                "page": page
            }, answer => {
                if (answer.ok && card?.replies.forget(source, page, answer.annots.map(annot => annot.id)))
                    ToastService.show(I18n.tr("The annotation for an unsaved text is gone", "toast"));
                const gone = !answer.ok ? [] : refused.filter(item => item.document === source && item.page === page && item.id !== "" && !answer.annots.some(annot => annot.id === item.id));
                if (gone.length === 0)
                    return;
                refused = refused.filter(item => !gone.includes(item));
                ToastService.show(I18n.tr("The annotation for an unsaved text is gone", "toast"));
            });
        }
    }

    function setAsideTyping(): void {
        const what = typing;
        if (!what)
            return;
        setAside(typed(what));
        typing = null;
        if (typedMissing !== "")
            ToastService.show(missingText());
    }

    function typeNew(page: string, from: var, to: var): void {
        const [width, height] = sizeOf(page);
        const size = nextLook.fontSize;
        const measured = boxLayout.ready && boxLayout.settled && boxLayout.fontSize === size;
        const line = measured ? boxLayout.height : size * 1.4;
        const box = Logic.boxFor(from, to, Logic.usualBoxWidth, Logic.leastBoxWidth, line, width, height);
        startTyping({
            "document": document,
            "life": document.life,
            "page": page,
            "id": "",
            "before": null
        }, {
            "text": "",
            "look": nextLook,
            "box": box,
            "kept": box[3] > line ? box[3] : 0
        });
    }

    function retype(annot: var, place: var): void {
        if (annot.kind !== "textbox" || !annot.can.comment)
            return;
        release();
        annot = chosen?.id === annot.id ? chosen : annot;
        card?.close();
        chosen = null;
        const waiting = refusedText(annot.id);
        if (waiting) {
            reopen(waiting);
            return;
        }
        startTyping({
            "document": document,
            "life": document.life,
            "page": annot.page,
            "id": annot.id,
            "before": annot,
            "place": place
        }, {
            "text": annot.text,
            "look": Logic.lookOf(annot),
            "box": annot.rect,
            "kept": Logic.textHeight(annot.rect, annot.turns ?? 0)
        });
    }

    function startTyping(what: var, state: var): void {
        what.fresh = true;
        awaited = null;
        typedText = state.text;
        typedLook = state.look;
        typedBox = state.box;
        typedKept = state.kept;
        typedMissing = "";
        typing = what;
    }

    function typed(what: var): var {
        return {
            "life": what.life,
            "document": what.document,
            "page": what.page,
            "id": what.id,
            "kind": "text",
            "typing": what,
            "text": typedText,
            "look": typedLook,
            "box": typedBox,
            "kept": typedKept,
            "reading": only !== ""
        };
    }

    function finishText(): void {
        const what = typing;
        if (!what || typedMissing !== "")
            return;
        const state = typed(what);
        typing = null;
        keysWanted();
        if (!what.life.over)
            sendText(what, state);
        leaveOnly();
    }

    function isRewritten(state: var): bool {
        const what = state.typing;
        return !what.before || state.text !== (what.original ?? state.text);
    }

    // one that was blank already can have a new look
    function isEmptied(state: var): bool {
        return state.text.trim() === "" && isRewritten(state);
    }

    // null when there is nothing to change, or nothing left to keep
    function textChange(state: var): var {
        if (isEmptied(state))
            return null;
        const what = state.typing;
        const before = what.before;
        const rewritten = isRewritten(state);
        // an untouched box of another app stays as it is
        const changes = before ? Logic.changed(state.look, Logic.lookOf(before)) : Object.assign({}, state.look);
        if (rewritten)
            changes.text = state.text;
        // the box on screen already has the height for a new size
        if (rewritten || what.reshaped || changes.fontSize !== undefined)
            changes.rect = state.box;
        if (Object.keys(changes).length === 0)
            return null;
        const annot = Object.assign({
            "page": what.page,
            "kind": "textbox",
            "fontSize": state.look.fontSize
        }, before, changes);
        return {
            "changes": changes,
            "annot": annot,
            "op": before ? Object.assign({
                "type": "annot.update",
                "id": what.id
            }, changes) : {
                "type": "annot.add",
                "annots": [annot]
            }
        };
    }

    function sendText(what: var, state: var): void {
        const before = what.before;
        if (before && isEmptied(state)) {
            discard(what.document, before, null, false);
            return;
        }
        const next = textChange(state);
        if (!next)
            return;
        const annot = next.annot;
        const change = {
            "what": what,
            "state": state,
            "stale": false
        };
        if (before)
            underway[what.id] = change;
        send(what.document, next.op, [
            {
                "page": what.page,
                "kind": "annot",
                "annot": annot,
                "cover": before
            }
        ], answer => {
            const newest = underway[what.id];
            if (newest === change)
                delete underway[what.id];
            if (answer.ok) {
                // for openAwaited, before the page has read it
                annot.id = answer.created?.[0] ?? annot.id;
                forgetText(what.document, what.id);
                // made on top of a refused one, it may lack what that one had
                const now = Object.assign({}, what.before, next.changes);
                if (change.stale && (now.text !== state.text || Object.keys(Logic.changed(state.look, Logic.lookOf(now))).length > 0))
                    keepText(state, now);
            } else if (isGone(what.document, what.page, answer)) {
                return;
            } else if (before && newest !== change) {
                newest.stale = true;
                newest.what.before = what.before;
            } else {
                keepText(state, what.before);
            }
        });
    }

    // On a box still on its way into the document the press opens it as soon as possible, and on a page that wasn't
    // read yet it waits for that.
    function placeBox(page: string, place: var, to: var, reach: real): void {
        const known = annotsOf(page).map(annot => annot.id);
        const draft = to ? null : drafts.find(draft => draft.page === page && draft.annot?.kind === "textbox" && !known.includes(draft.annot.id) && Logic.hit([draft.annot], place[0], place[1], reach) !== null) ?? null;
        if (!draft && knows(page)) {
            typeNew(page, place, to ?? place);
            return;
        }
        view.overlays[page]?.read();
        awaited = {
            "page": page,
            "place": place,
            "draft": draft,
            "to": to,
            "reach": reach
        };
    }

    function openAwaited(): void {
        const press = awaited;
        const page = view?.overlays[press?.page];
        if (press && !page)
            awaited = null;
        if (!press || !page?.current)
            return;
        const annots = annotsOf(press.page).filter(annot => annot.kind === "textbox");
        if (press.draft) {
            const annot = annots.find(annot => annot.id === press.draft.annot.id);
            if (annot)
                retype(annot, press.place);
            else if (!drafts.includes(press.draft))
                awaited = null;
            return;
        }
        awaited = null;
        const [x, y] = press.place;
        const found = Logic.hit(annots, x, y, press.reach);
        if (!found)
            typeNew(press.page, press.place, press.to ?? press.place);
        else if (!press.to && found.can.comment && Logic.onText(found, x, y, press.reach / 2))
            retype(found, press.place);
        else
            choose(found);
    }

    function missingText(): string {
        // the character itself shows as an empty box
        const code = (typedMissing.codePointAt(0) ?? 0).toString(16).toUpperCase().padStart(4, "0");
        return I18n.tr("No font has %1", "a text box with a character that can't be drawn").arg(`${typedMissing} (U+${code})`);
    }

    onTypingChanged: {
        if (!typing)
            Qt.callLater(bringBack);
    }
    onDraftsChanged: openAwaited()
    onChosenChanged: {
        if (only !== "" && chosen)
            card?.follow(chosen);
    }
    onDrawingChanged: {
        if (!drawing)
            Qt.callLater(bringBack);
    }
    onToolChanged: {
        if (active && tool === "") {
            finish();
            picked = "select";
        }
    }
    onActiveChanged: {
        if (active) {
            edited = document;
            only = "";
            takeBox();
            count();
            Qt.callLater(bringBack);
            return;
        }
        if (document?.editing)
            finish();
        else if (document && document === edited && unsent(document))
            // it only comes back in edit mode
            ToastService.show(I18n.tr("Couldn't make the change", "toast"));
        leave();
    }
    onDocumentChanged: {
        finishText();
        finishStrokes();
        leave();
        if (document?.editing)
            edited = document;
        startVisit();
        count();
        Qt.callLater(bringBack);
    }

    function startVisit(): void {
        // its Undo is for the document before
        if (offering())
            ToastService.dismiss();
        offer = "";
        drafts = [];
        settled = {};
        visit++;
        sending = 0;
        counts = null;
        outdated = false;
    }

    function leave(): void {
        card?.leave();
        setAsideTyping();
        for (const left of [drawing, growing]) {
            if (left)
                setAsideDrawing(left);
        }
        drawing = null;
        growing = null;
        stroke = null;
        undone = null;
        held = null;
        chosen = null;
        awaited = null;
        picked = "select";
        only = "";
    }

    // The document has the new version of its file, so nothing of the old one goes into it.
    function forget(source: PdfDocument): void {
        FormState.forget(source);
        const tool = picked;
        if (source === document) {
            leave();
            picked = tool;
            startVisit();
        }
        refused = refused.filter(item => item.document !== source);
        card?.replies.drop(source);
    }

    function takeBox(): void {
        const annot = card?.opened ? card.annotation : null;
        if (annot?.kind !== "textbox")
            return;
        card.leave();
        choose(annot);
    }

    Timer {
        id: pause

        interval: Logic.strokePause
        onTriggered: root.finishDrawing()
    }

    Timer {
        // once more after the last change is finished or given up, so the backend forgets it
        running: root.typing !== null || Object.keys(root.kept).length > 0 || Documents.tabs.some(root.unsent)
        // so that the backend can refuse a reload
        interval: Documents.tabs.some(tab => tab.reloading) ? Timing.debounceShort : Timing.holdMedium
        repeat: true
        onTriggered: root.keepUnfinished()
    }

    // without a text box an empty one, to have the main font and its line height at hand
    TextLayout {
        id: boxLayout

        readonly property var box: root.chosen?.kind === "textbox" ? root.chosen : null

        // loading the fonts can wait until there is a text box
        wanted: root.active && (box !== null || root.tool === "textbox") || root.only !== "" && root.typing !== null
        text: box?.text ?? ""
        fontSize: box ? box.fontSize || Logic.usualFontSize : root.nextLook.fontSize
        // heldBox stays after the box was let go
        width: box ? Logic.lineWidth((root.held ? root.heldBox : null) ?? box.rect, box.turns ?? 0) : Logic.usualBoxWidth
        // the text wraps differently now
        onAnswered: {
            if (root.held && root.heldHandle !== "")
                root.drag(root.heldX, root.heldY);
            if (root.letting && boxLayout.settled)
                root.release();
        }
    }

    Connections {
        target: root.view
        function onContentRead() {
            root.openAwaited();
        }
    }

    Connections {
        target: root.document
        function onFinishRequested() {
            root.finish();
        }
        function onAnnotationsChanged(pages) {
            root.touched = pages;
            root.dropPlaceless(pages);
            if (pages.includes(root.chosen?.page))
                root.refresh();
        }
        function onPagesChanged() {
            const source = root.document;
            if (root.card?.opened && !root.hasPage(source, root.card.annotation.page))
                root.card.leave();
            if (root.typing && !root.hasPage(source, root.typing.page))
                root.setAsideTyping();
            if (root.drawing && !root.hasPage(source, root.drawing.page)) {
                root.setAsideDrawing(root.drawing);
                root.drawing = null;
            }
            Qt.callLater(root.bringBack);
        }
        function onRevChanged() {
            root.count();
            // its Undo would take back something else now
            if (root.offer !== "" && root.document.rev !== root.offerRev) {
                if (root.offering())
                    ToastService.dismiss();
                root.offer = "";
            }
        }
    }

    Connections {
        target: root.card
        function onOpenedChanged() {
            const annot = root.card.annotation;
            if (root.card.opened) {
                if (root.active)
                    root.chosen = annot;
                else if (root.only !== annot.id)
                    root.finishText();
                root.bringBack();
                return;
            }
            if (root.only === annot.id)
                root.leaveOnly();
            else if (root.active && !root.held && root.chosen?.id === annot.id)
                root.choose(null);
            Qt.callLater(root.bringBack);
        }
        function onEditRequested() {
            root.editOnly(root.card.annotation);
        }
        function onDeleteRequested() {
            root.remove(root.card.annotation);
        }
        function onColorPicked(color) {
            root.update(root.card.annotation, {
                "color": color
            });
        }
        function onWidthPicked(width) {
            root.update(root.card.annotation, {
                "width": width
            });
        }
        function onBoxActivated(annot) {
            root.finishText();
            if (!root.typing)
                root.choose(annot);
        }
        function onReplySubmitted(draft) {
            root.reply(draft);
        }
        function onReplyRemoved(reply) {
            root.removeReply(reply);
        }
        function onSubmitted(text) {
            root.comment(root.card.annotation, text);
        }
        function onAbandoned(text) {
            const annot = root.card.annotation;
            root.setAsideComment(root.document.life, root.document, annot, text, root.only !== "");
            root.dropPlaceless([annot.page]);
        }
    }
}
