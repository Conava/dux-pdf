.pragma library

// Everything here is in device pixels, so pages and tiles land on whole ones. scale is device pixels per point.

const MAX_SIDE = 100000;

// Each page starts with its id, width and height, in points.
function layout(pages, scale, gap, margin, viewWidth) {
    const count = pages.length;
    const result = {
        "scale": scale,
        "count": count,
        "tops": new Array(count),
        "lefts": new Array(count),
        "widths": new Array(count),
        "heights": new Array(count),
        "width": 0,
        "height": 0
    };
    if (count === 0)
        return result;
    let top = margin;
    let widest = 0;
    for (let i = 0; i < count; i++) {
        const width = Math.max(1, Math.round(pages[i][1] * scale));
        const height = Math.max(1, Math.round(pages[i][2] * scale));
        result.tops[i] = top;
        result.widths[i] = width;
        result.heights[i] = height;
        top += height + gap;
        widest = Math.max(widest, width);
    }
    result.width = Math.max(viewWidth, widest + 2 * margin);
    result.height = top - gap + margin;
    for (let i = 0; i < count; i++)
        result.lefts[i] = Math.floor((result.width - result.widths[i]) / 2);
    return result;
}

function firstBelow(l, y) {
    let low = 0;
    let high = l.count;
    while (low < high) {
        const middle = (low + high) >> 1;
        if (l.tops[middle] + l.heights[middle] > y)
            high = middle;
        else
            low = middle + 1;
    }
    return low;
}

function visible(l, top, bottom) {
    const first = firstBelow(l, top);
    let last = first - 1;
    while (last + 1 < l.count && l.tops[last + 1] < bottom)
        last++;
    return [first, last];
}

// A gap belongs to the page below it.
function pageNear(l, y) {
    return Math.min(firstBelow(l, y), l.count - 1);
}

function tilesIn(l, page, view, tile) {
    const left = Math.max(0, view.left - l.lefts[page]);
    const top = Math.max(0, view.top - l.tops[page]);
    const right = Math.min(l.widths[page], view.right - l.lefts[page]);
    const bottom = Math.min(l.heights[page], view.bottom - l.tops[page]);
    const found = [];
    if (right <= left || bottom <= top)
        return found;
    for (let row = Math.floor(top / tile); row * tile < bottom; row++) {
        for (let column = Math.floor(left / tile); column * tile < right; column++)
            found.push([column, row]);
    }
    return found;
}

// The most important first. direction is 1 when scrolling down, -1 when scrolling up.
function wants(l, pages, view, direction, tile, fit) {
    const list = [];
    const height = view.bottom - view.top;
    const [first, last] = visible(l, view.top, view.bottom);
    const standIn = i => list.push({
            "page": pages[i][0],
            "rev": pages[i][3],
            "fit": fit
        });
    const tiles = (i, area, known) => {
        const found = tilesIn(l, i, area, tile).filter(t => !known.some(k => k[0] === t[0] && k[1] === t[1]));
        if (found.length > 0)
            list.push({
                "page": pages[i][0],
                "rev": pages[i][3],
                "tiles": found
            });
    };
    for (let i = first; i <= last; i++)
        standIn(i);
    for (let i = first; i <= last; i++)
        tiles(i, view, []);

    const down = direction >= 0;
    const area = (from, to) => ({
                "left": view.left,
                "right": view.right,
                "top": down ? view.bottom + from * height : view.top - to * height,
                "bottom": down ? view.bottom + to * height : view.top - from * height
            });
    const next = area(0, 1);
    const [nextFirst, nextLast] = visible(l, next.top, next.bottom);
    for (let i = nextFirst; i <= nextLast; i++)
        tiles(i, next, i >= first && i <= last ? tilesIn(l, i, view, tile) : []);
    for (const [from, to] of [[0, 3], [-2, -1]]) {
        const part = area(from, to);
        const [a, b] = visible(l, part.top, part.bottom);
        for (let i = a; i <= b; i++) {
            if (i < first || i > last)
                standIn(i);
        }
    }
    return list;
}

// Outside the page the distance stays the same, since gaps don't scale.
function carry(distance, before, after) {
    if (distance <= 0)
        return distance;
    return distance >= before ? after + distance - before : distance * after / before;
}

// Keeps the page point under the pointer in place. moved gives a page's index in after when the pages changed too.
function zoomAt(before, after, x, y, pointerX, pointerY, moved) {
    const page = pageNear(before, y + pointerY);
    const now = Math.min(moved ? moved(page) : page, after.count - 1);
    if (page < 0 || now < 0)
        return {
            "x": 0,
            "y": 0
        };
    return {
        "x": carry(x + pointerX - before.lefts[page], before.widths[page], after.widths[now]) + after.lefts[now] - pointerX,
        "y": carry(y + pointerY - before.tops[page], before.heights[page], after.heights[now]) + after.tops[now] - pointerY
    };
}

function largest(pages, side) {
    let most = 0;
    for (const page of pages)
        most = Math.max(most, page[side]);
    return most;
}

// Page sizes that differ by about a point count as the same: scans and converted files are rarely exact.
const SAME_SIZE = 1;

function usualSize(pages) {
    const cells = new Map();
    for (const page of pages) {
        const across = Math.round(page[1] / SAME_SIZE);
        const down = Math.round(page[2] / SAME_SIZE);
        const key = `${across},${down}`;
        const cell = cells.get(key);
        if (cell)
            cell.count++;
        else
            cells.set(key, {
                "across": across,
                "down": down,
                "count": 1,
                "size": [page[1], page[2]]
            });
    }
    let most = 0;
    let size = [1, 1];
    for (const cell of cells.values()) {
        let count = 0;
        for (const across of [-1, 0, 1]) {
            for (const down of [-1, 0, 1])
                count += cells.get(`${cell.across + across},${cell.down + down}`)?.count ?? 0;
        }
        if (count > most) {
            most = count;
            size = cell.size;
        }
    }
    return size;
}

function fitScale(mode, size, viewWidth, viewHeight, margin) {
    const across = Math.max(1, viewWidth - 2 * margin) / Math.max(1, size[0]);
    if (mode === "width")
        return across;
    return Math.min(across, Math.max(1, viewHeight - 2 * margin) / Math.max(1, size[1]));
}

// "width", "page" or "" for a zoom. place is where a document was left, chosen the fit for one without.
function fitOf(place, widthZoom, chosen) {
    if (!place)
        return chosen;
    if (place.fit === "width" || place.fit === "page")
        return place.fit;
    // Places of older versions have only a zoom, and one as good as the full width goes on following the window.
    return place.fit !== "none" && Math.abs(place.zoom / widthZoom - 1) < 0.01 ? "width" : "";
}

// [least, most] for the left edge of the view. The range grows over a quarter of the view as a page wider than it comes
// in, so the view is back in the center when that page leaves.
function sideways(l, top, bottom, margin, viewWidth) {
    const [first, last] = visible(l, top, bottom);
    let spare = 0;
    for (let i = first; i <= last; i++) {
        const wider = l.widths[i] - viewWidth;
        if (wider <= 0)
            continue;
        const shown = Math.min(bottom, l.tops[i] + l.heights[i]) - Math.max(top, l.tops[i]);
        const enough = Math.max(1, Math.min(l.heights[i], (bottom - top) / 4));
        // the margins come in gradually too, or zooming out would end in a jump
        spare = Math.max(spare, Math.round(Math.min(wider + 2 * margin, 3 * wider) * Math.min(1, shown / enough)));
    }
    const least = Math.max(0, Math.floor((l.width - viewWidth - spare) / 2));
    return [least, least + spare];
}

// Nothing is skipped. null when no page start is near enough.
function pageStep(l, from, direction, viewHeight, gap) {
    if (direction > 0) {
        const page = visible(l, from, from + viewHeight + gap + 1)[1];
        return page >= 0 && l.tops[page] - gap > from ? l.tops[page] - gap : null;
    }
    let page = firstBelow(l, from - viewHeight);
    if (page < l.count && l.tops[page] - gap < from - viewHeight)
        page++;
    return page < l.count && l.tops[page] - gap < from ? l.tops[page] - gap : null;
}

// Places move in step with the scale, so that the pages grow around one point.
function zoomPart(from, to, share) {
    const zoom = share < 1 ? from * Math.pow(to / from, share) : to;
    return {
        "zoom": zoom,
        "moved": share >= 1 || Math.abs(to / from - 1) < 1e-6 ? share : (zoom - from) / (to - from)
    };
}

// The backend draws a page at most MAX_SIDE pixels wide or high.
function maxScale(pages, wanted) {
    return Math.min(wanted, MAX_SIDE / Math.max(1, largest(pages, 1), largest(pages, 2)));
}
