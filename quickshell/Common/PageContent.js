.pragma library

// Boxes are [x, y, width, height] and quads top left, top right, bottom left, bottom right, in points of the page.

function bounds(quads) {
    let left = Infinity;
    let top = Infinity;
    let right = -Infinity;
    let bottom = -Infinity;
    for (const quad of quads) {
        for (let i = 0; i < 8; i += 2) {
            left = Math.min(left, quad[i]);
            right = Math.max(right, quad[i]);
            top = Math.min(top, quad[i + 1]);
            bottom = Math.max(bottom, quad[i + 1]);
        }
    }
    return [left, top, right - left, bottom - top];
}

// Quads of upright lines without the strips where a line reaches into the one above, which would show darker.
function apart(quads) {
    const result = [];
    for (const quad of quads) {
        const above = result[result.length - 1];
        const upright = q => q[1] === q[3] && q[5] === q[7] && q[1] < q[5];
        const reaches = above && upright(quad) && upright(above) && quad[1] < above[5] && quad[5] > above[5] && quad[1] > above[1];
        result.push(reaches && quad[0] < above[2] && quad[2] > above[0] ? [quad[0], above[5], quad[2], above[5], quad[4], quad[5], quad[6], quad[7]] : quad);
    }
    return result;
}

function inBox(box, x, y) {
    return x >= box[0] && y >= box[1] && x <= box[0] + box[2] && y <= box[1] + box[3];
}

function inQuads(quads, x, y) {
    return quads.some(quad => inBox(bounds([quad]), x, y));
}

function onStrokes(strokes, x, y, reach) {
    for (const points of strokes) {
        for (let i = 0; i + 1 < points.length; i += 2) {
            const last = Math.max(0, i - 2);
            const dx = points[i] - points[last];
            const dy = points[i + 1] - points[last + 1];
            const length = dx * dx + dy * dy;
            const along = length > 0 ? Math.max(0, Math.min(1, ((x - points[last]) * dx + (y - points[last + 1]) * dy) / length)) : 0;
            if (Math.hypot(x - points[last] - along * dx, y - points[last + 1] - along * dy) <= reach)
                return true;
        }
    }
    return false;
}

function onAnnotation(annot, x, y) {
    if (annot.quads?.length > 0)
        return inQuads(annot.quads, x, y);
    if (annot.strokes?.length > 0) {
        const reach = (annot.width ?? 1) / 2 + 4;
        const [left, top, width, height] = annot.rect;
        return inBox([left - reach, top - reach, width + 2 * reach, height + 2 * reach], x, y) && onStrokes(annot.strokes, x, y, reach);
    }
    return inBox(annot.rect, x, y);
}

// A note goes before a link, which it would hide. Other annotations are often as large as the link below them.
function thingAt(content, x, y, editing) {
    let annot = null;
    for (const found of content.annots) {
        if ((editing || !found.patch) && onAnnotation(found, x, y))
            annot = annot?.kind === "note" && found.kind !== "note" ? annot : found;
    }
    const link = annot?.kind === "note" ? null : content.links.find(found => inBox(found.rect, x, y));
    if (link)
        return {
            "link": link
        };
    if (annot)
        return {
            "annot": annot
        };
    return inQuads(content.lines, x, y) ? {
        "text": true
    } : null;
}

// A box on a page of this size after quarter turns of the page clockwise.
function turned(box, pageWidth, pageHeight, turns) {
    let [x, y, width, height] = box;
    for (let i = 0; i < turns; i++) {
        [x, y, width, height] = [pageHeight - y - height, x, height, width];
        [pageWidth, pageHeight] = [pageHeight, pageWidth];
    }
    return [x, y, width, height];
}

function nearest(found, indexById, place) {
    let best = -1;
    let least = [Infinity, Infinity];
    for (let i = 0; i < found.length; i++) {
        const pages = Math.abs((indexById[found[i].page] ?? Infinity) - place.index);
        const [x, y] = bounds(found[i].quads);
        const points = Math.abs(x - place.x) + Math.abs(y - place.y);
        if (pages < least[0] || (pages === least[0] && points < least[1])) {
            best = i;
            least = [pages, points];
        }
    }
    return best;
}

// A login name before the host reads like the host itself.
function withoutLogin(uri) {
    return typeof uri === "string" ? uri.replace(/^(https?:\/\/)[^\/?#\\]*@/i, "$1") : uri;
}

// Letters written from right to left would change places with what stands around them, so every part is isolated in a
// line that runs from left to right.
function shownAddress(uri) {
    const [, scheme, host, rest] = /^(https?:\/\/)([^\/?#]*)(.*)$/i.exec(uri) ?? /^(mailto:)()(.*)$/i.exec(uri) ?? [null, "", "", uri];
    const isolated = (text, parts) => text.replace(parts, "\u2066$&\u2069");
    const letters = Array.from(rest);
    const short = letters.length > 160 ? letters.slice(0, 100).join("") + "\u2026" + letters.slice(-50).join("") : rest;
    return "\u200e" + scheme + isolated(host, /[^.]+/g) + isolated(short, /[^\/?#&=@]+/g);
}

// Characters that hide or turn around part of an address would show another one than the one that opens.
function openable(uri) {
    if (typeof uri !== "string" || /[\u0000-\u001f\u007f-\u009f\u061c\u200b-\u200f\u2028-\u202e\u2060-\u206f\ufeff]/.test(uri))
        return false;
    return /^(https?:\/\/[^\/?#\\\s]{1,300}([\/?#]|$)|mailto:[^\s])/i.test(uri);
}
