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

// Tells where the entries of one list are in another. Entries have no ids, so they are known by their titles and those above.
function movedEntries(before, after) {
    const places = items => {
        const path = [];
        const found = {};
        const count = {};
        items.forEach((item, i) => {
            path.length = Math.min(path.length, item.level);
            path.push(item.title.slice(0, 100));
            const key = JSON.stringify(path);
            count[key] = (count[key] ?? 0) + 1;
            found[count[key] + key] = i;
        });
        return found;
    };
    const now = places(after);
    const moved = {};
    for (const [key, index] of Object.entries(places(before)))
        if (key in now)
            moved[index] = now[key];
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

function annotationRows(pageIds, byPage, editing) {
    const rows = [];
    for (let i = 0; i < pageIds.length; i++) {
        const list = (byPage[pageIds[i]] ?? []).filter(annot => editing || !annot.patch);
        if (list.length === 0)
            continue;
        rows.push({
            "key": "h:" + pageIds[i],
            "number": i + 1
        });
        const sorted = list.sort((a, b) => a.rect[1] - b.rect[1] || a.rect[0] - b.rect[0]);
        sorted.forEach((annot, n) => rows.push({
                "key": "a:" + annot.id,
                "annot": annot,
                "first": n === 0,
                "last": n === sorted.length - 1
            }));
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
