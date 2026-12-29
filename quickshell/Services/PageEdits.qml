pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services

// What the menus and keys do with whole pages. The clipboard holds which pages of a document were cut or copied and
// which look they had then, the backend still has them.
Singleton {
    id: root

    // {docId, pages: [{id, rev}]}; comment text isn't part of a rev, so a paste has the newest
    property var clip: null

    property PdfDocument removing: null
    property PdfDocument offering: null
    property string offer: ""

    function canPaste(document: PdfDocument): bool {
        return clip !== null && clip.docId === document?.docId;
    }

    // in the order of the document
    function looks(document: PdfDocument, ids: var): var {
        const wanted = new Set(ids);
        return document.pages.filter(page => wanted.has(page[0])).map(page => ({
                    "id": page[0],
                    "rev": page[3]
                }));
    }

    function copy(document: PdfDocument, ids: var): void {
        const pages = looks(document, ids);
        if (pages.length > 0)
            clip = {
                "docId": document.docId,
                "pages": pages
            };
    }

    function cut(document: PdfDocument, ids: var): void {
        if (ids.length < document.pages.length)
            copy(document, ids);
        remove(document, ids, true);
    }

    // done gets the ids of the new pages
    function paste(document: PdfDocument, after: var, done: var): void {
        if (canPaste(document))
            insert(document, after, clip.pages, done);
        else if (clip !== null)
            ToastService.show(I18n.tr("Pages can only be pasted within their document", "why pasting isn't possible"));
    }

    function duplicate(document: PdfDocument, ids: var, done: var): void {
        const pages = looks(document, ids);
        if (pages.length > 0)
            insert(document, pages[pages.length - 1].id, pages, done);
    }

    function insert(document: PdfDocument, after: var, pages: var, done: var): void {
        document.edit({
            "type": "pages.insert",
            "after": after,
            "from": {
                "kind": "pages",
                "pages": pages
            }
        }, answer => {
            // what the clipboard names is gone for good
            if (answer.code === "NOTFOUND" && pages === clip?.pages) {
                clip = null;
                ToastService.show(I18n.tr("These pages can't be pasted any more", "toast"));
            } else {
                report(answer);
            }
            if (answer.ok)
                done?.(answer.created);
        });
    }

    function rotate(document: PdfDocument, ids: var, by: int): void {
        if (ids.length > 0)
            document.edit({
                "type": "pages.rotate",
                "pages": ids,
                "by": by
            }, answer => report(answer));
    }

    function remove(document: PdfDocument, ids: var, cutting: bool): void {
        if (ids.length === 0 || removing === document)
            return;
        if (ids.length >= document.pages.length) {
            ToastService.show(I18n.tr("Can't delete every page", "why deleting isn't possible"));
            return;
        }
        removing = document;
        document.edit({
            "type": "pages.delete",
            "pages": ids
        }, answer => {
            removing = null;
            if (!answer.ok) {
                report(answer);
                return;
            }
            const step = document.rev;
            const one = ids.length === 1;
            offering = document;
            offer = cutting ? one ? I18n.tr("1 page cut", "toast") : I18n.tr("%1 pages cut", "toast").arg(ids.length) : one ? I18n.tr("1 page deleted", "toast") : I18n.tr("%1 pages deleted", "toast").arg(ids.length);
            ToastService.show(offer, {
                "actionLabel": I18n.tr("Undo", "action"),
                "action": () => document.undoStep(step)
            });
        });
    }

    // the offer to undo goes with the next change
    function withdraw(): void {
        if (offer !== "" && ToastService.active && ToastService.message === offer)
            ToastService.dismiss();
        offer = "";
        offering = null;
    }

    function report(answer: var): void {
        if (!answer.ok && answer.code !== "CANCELED")
            ToastService.show(answer.code === "LASTPAGE" ? I18n.tr("Can't delete every page", "why deleting isn't possible") : I18n.tr("Couldn't change the pages", "toast"));
    }

    Connections {
        target: root.offering
        function onRevChanged() {
            root.withdraw();
        }
    }
}
