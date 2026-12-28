.pragma library

// the widths the backend makes thumbnails in
function fitWidth(width, pixelRatio) {
    return Math.round(width * pixelRatio) <= 160 ? 160 : 320;
}

// The entry the user chose stays current while its page is in view.
function currentSection(items, pageIndex, currentPage, chosen) {
    if (chosen >= 0 && pageIndex[items[chosen]?.page] === currentPage)
        return chosen;
    let found = -1;
    let at = -1;
    for (let i = 0; i < items.length; i++) {
        const page = pageIndex[items[i].page];
        if (page !== undefined && page <= currentPage && page >= at) {
            found = i;
            at = page;
        }
    }
    return found;
}

// Tells where the entries of one list are in another. Entries have no ids, so they are known by their titles and those
// above, and by where they lead. A file read again may have new page ids, so what is left goes by titles and order.
function movedEntries(before, after) {
    const keys = items => {
        const path = [];
        return items.map(item => {
            path.length = Math.min(path.length, item.level);
            path.push(item.title.slice(0, 100));
            const titles = JSON.stringify(path);
            return {
                "exact": JSON.stringify([titles, item.page, item.y]),
                "titles": titles
            };
        });
    };
    const from = keys(before);
    const to = keys(after);
    const moved = {};
    const taken = {};
    for (const kind of ["exact", "titles"]) {
        const free = new Map();
        to.forEach((key, i) => {
            if (taken[i])
                return;
            if (!free.has(key[kind]))
                free.set(key[kind], []);
            free.get(key[kind]).push(i);
        });
        from.forEach((key, i) => {
            const at = i in moved ? undefined : free.get(key[kind])?.shift();
            if (at !== undefined) {
                moved[i] = at;
                taken[at] = true;
            }
        });
    }
    return moved;
}

// Everything closed, but a single title at the top is opened, or the list would be one line.
function closedAtStart(items) {
    const closed = {};
    for (let i = 0; i + 1 < items.length; i++) {
        if (items[i + 1].level > items[i].level)
            closed[i] = true;
    }
    if (items.filter(item => item.level === 0).length === 1)
        delete closed[0];
    return closed;
}

// The closed entries after the list was read again. moved is from movedEntries.
function keptClosed(collapsed, moved, after, startsClosed) {
    const closed = startsClosed ? closedAtStart(after) : {};
    for (const [from, to] of Object.entries(moved)) {
        if (collapsed[from])
            closed[to] = true;
        else
            delete closed[to];
    }
    return closed;
}

function outlineRows(items, collapsed, current) {
    const rows = [];
    let marked = -1;
    // the level of the closed entry whose contents are being skipped
    let hidden = Infinity;
    for (let i = 0; i < items.length; i++) {
        const level = items[i].level;
        if (level <= hidden) {
            hidden = Infinity;
            const expandable = i + 1 < items.length && items[i + 1].level > level;
            rows.push({
                "index": i,
                "expandable": expandable
            });
            if (expandable && collapsed[i])
                hidden = level;
        }
        if (i === current)
            marked = rows[rows.length - 1].index;
    }
    return {
        "rows": rows,
        "marked": marked
    };
}

// A status of "None" or "Unmarked" takes back what was given before.
const noStatus = ["None", "Unmarked"];

// The comments of one page, each with its replies oldest first and the status of each author. A reply to a reply is
// listed with the comment too; one that leads to nothing, or in a loop, stands alone.
function threads(annots) {
    const byId = {};
    for (const annot of annots)
        byId[annot.id] = annot;
    const rootOf = annot => {
        let at = annot;
        const seen = new Set();
        while (at.parent && byId[at.parent]) {
            if (seen.has(at.id))
                return annot;
            seen.add(at.id);
            at = byId[at.parent];
        }
        return at;
    };
    const found = {};
    const list = [];
    const answers = [];
    for (const annot of annots) {
        const root = rootOf(annot);
        if (root === annot) {
            found[annot.id] = {
                "annot": annot,
                "replies": [],
                "states": []
            };
            list.push(found[annot.id]);
        } else {
            answers.push([root.id, annot]);
        }
    }
    const age = annot => annot.created || annot.modified || "";
    answers.sort((a, b) => age(a[1]) < age(b[1]) ? -1 : age(a[1]) > age(b[1]) ? 1 : 0);
    const states = {};
    for (const [root, annot] of answers) {
        if (!annot.state)
            found[root]?.replies.push(annot);
        else
            states[JSON.stringify([root, annot.author, annot.stateModel])] = [root, annot];
    }
    for (const [root, annot] of Object.values(states)) {
        if (!noStatus.includes(annot.state))
            found[root]?.states.push(annot);
    }
    return list;
}

function annotationRows(pageIds, byPage, editing) {
    const rows = [];
    for (let i = 0; i < pageIds.length; i++) {
        const list = threads((byPage[pageIds[i]] ?? []).filter(annot => editing || !annot.patch));
        if (list.length === 0)
            continue;
        rows.push({
            "key": "h:" + pageIds[i],
            "number": i + 1
        });
        list.sort((a, b) => a.annot.rect[1] - b.annot.rect[1] || a.annot.rect[0] - b.annot.rect[0]);
        const from = rows.length;
        for (const thread of list) {
            rows.push({
                "key": "a:" + thread.annot.id,
                "annot": thread.annot,
                "replies": thread.replies.length,
                "states": thread.states
            });
            for (const reply of thread.replies)
                rows.push({
                    "key": "a:" + reply.id,
                    "annot": reply,
                    "root": thread.annot.id
                });
        }
        rows.slice(from).forEach((row, n, all) => {
            row.first = n === 0;
            row.last = n === all.length - 1;
        });
    }
    return rows;
}

function pageChanges(known, pageIds) {
    const present = {};
    const added = [];
    for (const id of pageIds) {
        present[id] = true;
        if (!known[id])
            added.push(id);
    }
    return {
        "added": added,
        "removed": Object.keys(known).filter(id => !present[id])
    };
}

// A point inside each end, so that no text beside the quads is picked.
function textSpan(page, quads) {
    if (!quads || quads.length === 0)
        return null;
    const inside = (quad, end) => {
        const left = [(quad[0] + quad[4]) / 2, (quad[1] + quad[5]) / 2];
        const right = [(quad[2] + quad[6]) / 2, (quad[3] + quad[7]) / 2];
        const [from, to] = end ? [right, left] : [left, right];
        const length = Math.hypot(to[0] - from[0], to[1] - from[1]) || 1;
        const step = Math.min(1, length / 2) / length;
        return {
            "page": page,
            "x": from[0] + (to[0] - from[0]) * step,
            "y": from[1] + (to[1] - from[1]) * step
        };
    };
    return {
        "from": inside(quads[0], false),
        "to": inside(quads[quads.length - 1], true)
    };
}
