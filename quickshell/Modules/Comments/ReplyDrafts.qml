import QtQml
import qs.Services

// What is typed as a reply, or into a reply that is being edited, stays here until the document has it.
QtObject {
    id: root

    // By the id of the comment that is answered, or of the reply that is edited. Ids are unique in the process.
    // {document, life, page, id, edit, original, text, sent}
    property var entries: ({})

    function find(id: string): var {
        return entries[id] ?? null;
    }

    function put(id: string, entry: var): void {
        const next = Object.assign({}, entries);
        if (entry)
            next[id] = entry;
        else
            delete next[id];
        entries = next;
    }

    function type(document: PdfDocument, annot: var, edit: bool, text: string): void {
        const before = find(annot.id);
        if (!edit && text === "" && !before?.sent) {
            put(annot.id, null);
            return;
        }
        put(annot.id, {
            "document": document,
            "life": document.life,
            "page": annot.page,
            "id": annot.id,
            "edit": edit,
            "original": edit ? before?.original ?? annot.text : "",
            "text": text,
            "sent": before?.sent ?? null
        });
    }

    // A comment that is gone takes what was typed for it along.
    function forget(document: PdfDocument, page: string, present: var): bool {
        const gone = Object.values(entries).filter(entry => entry.document === document && entry.page === page && !present.includes(entry.id));
        for (const entry of gone)
            put(entry.id, null);
        return gone.length > 0;
    }

    function sendable(entry: var): bool {
        return !entry.life.over && entry.text.trim() !== "" && (!entry.edit || entry.text !== entry.original) && entry.document.pages.some(page => page[0] === entry.page);
    }

    // What a restricted document can't take doesn't count as unsaved.
    function of(document: PdfDocument): var {
        return Object.values(entries).filter(entry => entry.document === document && document.canEdit && sendable(entry));
    }

    function op(entry: var): var {
        return entry.edit ? {
            "type": "annot.update",
            "id": entry.id,
            "text": entry.text
        } : {
            "type": "annot.add",
            "annots": [
                {
                    "page": entry.page,
                    "kind": "note",
                    "parent": entry.id,
                    "text": entry.text
                }
            ]
        };
    }

    // null when there is nothing to send, or it is on its way
    function send(id: string): var {
        const entry = find(id);
        if (!entry || !sendable(entry) || entry.sent === entry.text)
            return null;
        const sending = Object.assign({}, entry, {
            "sent": entry.text
        });
        put(id, sending);
        return sending;
    }

    // What was typed while it was on its way stays.
    function answered(sent: var, ok: bool): void {
        const entry = find(sent.id);
        if (!entry)
            return;
        if (ok && entry.text === sent.text)
            put(sent.id, null);
        else
            put(sent.id, Object.assign({}, entry, {
                "sent": null,
                "original": ok && entry.edit ? sent.text : entry.original
            }));
    }

    function drop(document: PdfDocument): void {
        for (const entry of Object.values(entries).filter(entry => entry.document === document))
            put(entry.id, null);
    }
}
