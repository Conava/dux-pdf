pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Services

Singleton {
    id: root

    property var pictures: ({})
    property var watchers: ({})
    property var lists: ({})
    // the number of the last list sent for each, as the backend can get them in another order
    property var sent: ({})
    // goes on growing over a hot reload, which the backend survives
    property real lastSeq: Date.now()

    function fitKey(docId, page, rev, fit) {
        return `${docId}/${page}/${rev}/${fit}`;
    }

    function tileKey(docId, page, rev, scale, column, row) {
        return `${docId}/${page}/${rev}/${scale}/${column}/${row}`;
    }

    // Replaces everything the channel wants. pages holds {page, rev, fit?, tiles?}, most important first.
    function want(docId, channel, scale, pages) {
        const wanted = new Set();
        for (const page of pages) {
            if (page.fit)
                wanted.add(fitKey(docId, page.page, page.rev, page.fit));
            for (const tile of page.tiles || [])
                wanted.add(tileKey(docId, page.page, page.rev, scale, tile[0], tile[1]));
        }
        const id = docId + "/" + channel;
        const before = lists[id];
        if (wanted.size > 0)
            lists[id] = wanted;
        else
            delete lists[id];
        for (const key of before || []) {
            if (!isWanted(key))
                delete pictures[key];
        }
        Backend.call("view.set", {
            "docId": docId,
            "channel": channel,
            "seq": ++lastSeq,
            "replaces": sent[id] ?? 0,
            "scale": scale,
            "pages": pages
        }, null);
        sent[id] = lastSeq;
    }

    function isWanted(key) {
        for (const id in lists) {
            if (lists[id].has(key))
                return true;
        }
        return false;
    }

    function attach(key, item) {
        watchers[key] = (watchers[key] ?? []).concat(item);
        item.picture = pictures[key] ?? null;
    }

    function detach(key, item) {
        const left = (watchers[key] || []).filter(other => other !== item);
        if (left.length > 0)
            watchers[key] = left;
        else
            delete watchers[key];
    }

    Component.onCompleted: Backend.subscribe("tiles", event => {
        for (const image of event.images) {
            const key = image.fit ? fitKey(event.docId, image.page, image.rev, image.fit) : tileKey(event.docId, image.page, image.rev, image.scale, image.c, image.r);
            // announced again after the view moved on
            if (!isWanted(key))
                continue;
            pictures[key] = image;
            for (const item of watchers[key] || [])
                item.picture = image;
        }
    })
}
