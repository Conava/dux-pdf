.pragma library
.import "../../Common/PageContent.js" as Content

// Lengths are points of the page. Boxes are [x, y, width, height], strokes flat lists of x and y.

// TextBoxPadding in the backend's doc/annot.go
const boxPadding = 4;

function grown(box, by) {
    return [box[0] - by, box[1] - by, box[2] + 2 * by, box[3] + 2 * by];
}

function onShape(annot, x, y, reach) {
    if (!Content.inBox(grown(annot.rect, reach), x, y))
        return false;
    if (annot.quads?.length > 0)
        return annot.quads.some(quad => Content.inBox(grown(Content.bounds([quad]), reach), x, y));
    if (annot.strokes?.length > 0)
        return Content.onStrokes(annot.strokes, x, y, (annot.width ?? 1) / 2 + reach);
    return true;
}

function frameReach(annot) {
    return annot.kind === "textbox" && (annot.fill || annot.border > 0) ? (annot.padding ?? boxPadding) + (annot.border ?? 0) / 2 : 0;
}

// Callouts and clouds are drawn as appearance/callout.go of the backend does.

// the middle of the side that faces a point, null inside of the box
function facingSide(px, py, [x, y, width, height]) {
    const [away, sideX, sideY] = [
        [x - px, x, y + height / 2],
        [px - x - width, x + width, y + height / 2],
        [y - py, x + width / 2, y],
        [py - y - height, x + width / 2, y + height]
    ].reduce((most, side) => side[0] > most[0] ? side : most);
    return away > 0 ? [sideX, sideY] : null;
}

const rounded = value => Math.round(value * 1000) / 1000;

// The tip, the knee if the box leaves it one, and the end; and what is drawn at the tip, along the line and across it.
function calloutParts(annot, box) {
    const [tipX, tipY, ...knee] = annot.callout ?? [];
    const frame = grown(box, annot.padding ?? boxPadding);
    let end = annot.callout?.length ? facingSide(tipX, tipY, frame) : null;
    if (!end)
        return null;
    const points = [[tipX, tipY]];
    const bent = knee.length ? facingSide(knee[0], knee[1], frame) : null;
    // as leastPart in callout.go
    if (bent && Math.hypot(knee[0] - tipX, knee[1] - tipY) > 0.5 && Math.hypot(knee[0] - bent[0], knee[1] - bent[1]) > 0.5) {
        points.push(knee);
        end = bent;
    }
    points.push(end);
    const [dx, dy] = [points[1][0] - tipX, points[1][1] - tipY];
    const length = Math.hypot(dx, dy);
    if (length === 0)
        return null;
    const size = Math.min(6 * (annot.border || 1), length / 2);
    const [ux, uy] = [dx / length, dy / length];
    const at = (along, across) => [rounded(tipX + ux * along + uy * across), rounded(tipY + uy * along - ux * across)];
    return Object.assign(ending(annot.ending, size), {
        "points": points,
        "at": at
    });
}

// Each part is a point, or the three of a curve. short is how much of the line it takes.
function ending(name, size) {
    const half = size / 2;
    const shape = (parts, closed, short) => ({
                "parts": parts,
                "closed": closed,
                "short": short
            });
    switch (name) {
    case "Square":
        return shape([[-half, -half], [half, -half], [half, half], [-half, half]], true, half);
    case "Circle":
        {
            const h = half * 0.5523;
            return shape([[half, 0], [half, h, h, half, 0, half], [-h, half, -half, h, -half, 0], [-half, -h, -h, -half, 0, -half], [h, -half, half, -h, half, 0]], true, half);
        }
    case "Diamond":
        return shape([[half, 0], [0, half], [-half, 0], [0, -half]], true, half);
    case "OpenArrow":
        return shape([[size, half], [0, 0], [size, -half]], false, 0);
    case "ClosedArrow":
        return shape([[size, half], [0, 0], [size, -half]], true, size);
    case "Butt":
        return shape([[0, -half], [0, half]], false, 0);
    case "ROpenArrow":
        return shape([[0, half], [size, 0], [0, -half]], false, 0);
    case "RClosedArrow":
        return shape([[0, half], [size, 0], [0, -half]], true, size);
    case "Slash":
        {
            const [x, y] = [half / 2, half * Math.sqrt(3) / 2];
            return shape([[-x, -y], [x, y]], false, 0);
        }
    }
    return shape([], false, 0);
}

// The line of a callout, from its tip over the knee to the side that faces it. asDrawn adds the one another app drew.
function calloutPath(annot, box, asDrawn) {
    const drawn = asDrawn && annot.drawn ? "M" + annot.drawn.join(" ") : "";
    const callout = calloutParts(annot, box);
    if (!callout)
        return drawn;
    const [first, ...rest] = callout.points;
    const start = callout.short ? callout.at(callout.short, 0) : first;
    return drawn + "M" + start.join(" ") + rest.map(point => "L" + point.join(" ")).join("");
}

function endingPath(annot, box) {
    const callout = calloutParts(annot, box);
    if (!callout || callout.parts.length === 0)
        return "";
    const path = callout.parts.map((part, i) => {
        const points = [];
        for (let j = 0; j < part.length; j += 2)
            points.push(callout.at(part[j], part[j + 1]).join(" "));
        return (i === 0 ? "M" : points.length > 1 ? "C" : "L") + points.join(" ");
    }).join("");
    return path + (callout.closed ? "Z" : "");
}

// Arcs that bulge out of the box.
function cloudPath([x, y, width, height], intensity, line) {
    const chord = 4 + 5 * Math.min(intensity, 2) + line;
    const corners = [[x, y + height], [x + width, y + height], [x + width, y], [x, y]];
    let path = "M" + corners[0].map(rounded).join(" ");
    corners.forEach(([fromX, fromY], i) => {
        const [toX, toY] = corners[(i + 1) % 4];
        const [dx, dy] = [toX - fromX, toY - fromY];
        const length = Math.hypot(dx, dy);
        const arcs = Math.max(Math.min(Math.round(length / chord), 200), 1);
        const [outX, outY] = [-dy * 0.4 * 4 / 3 / arcs, dx * 0.4 * 4 / 3 / arcs];
        for (let n = 0; n < arcs; n++) {
            const [x0, y0] = [fromX + dx * n / arcs, fromY + dy * n / arcs];
            const [x1, y1] = [fromX + dx * (n + 1) / arcs, fromY + dy * (n + 1) / arcs];
            path += "C" + [x0 + outX, y0 + outY, x1 + outX, y1 + outY, x1, y1].map(rounded).join(" ");
        }
    });
    return path + "Z";
}

const usualFontSize = 12;
// in points, the ends are the smallest and largest one that can be set
const textSizes = [6, 8, 9, 10, 11, 12, 14, 16, 18, 24, 30, 36, 48, 60, 72, 96];

function lookOf(annot) {
    return {
        "color": annot.color,
        "fill": annot.fill ?? "",
        "border": annot.border ?? 0,
        "borderColor": annot.borderColor || annot.color,
        "radius": annot.radius ?? 0,
        "fontSize": annot.fontSize || usualFontSize
    };
}

function changed(look, from) {
    const fields = {};
    for (const key in look) {
        if (look[key] !== from[key])
            fields[key] = look[key];
    }
    return fields;
}

function onText(annot, x, y, edge) {
    return Content.inBox(grown(annot.rect, frameReach(annot) - Math.min(edge, annot.rect[2] / 4, annot.rect[3] / 4)), x, y);
}

// The radius of a text box is that of the middle of its line.
function frameRadius(radius, lineWidth, width, height) {
    return radius > 0 ? Math.min(radius, width / 2, height / 2) + lineWidth / 2 : 0;
}

// Notes go first, as they do for a click while reading.
function hit(annots, x, y, reach) {
    let found = null;
    for (const annot of annots) {
        if ((found?.kind !== "note" || annot.kind === "note") && onShape(annot, x, y, reach + frameReach(annot)))
            found = annot;
    }
    return found;
}

function clamp(value, low, high) {
    return Math.max(low, Math.min(high, value));
}

function clampedMove(box, dx, dy, pageWidth, pageHeight) {
    return [box[2] > pageWidth ? dx : clamp(dx, -box[0], pageWidth - box[2] - box[0]), box[3] > pageHeight ? dy : clamp(dy, -box[1], pageHeight - box[3] - box[1])];
}

// Clockwise. The size is that of the page before.
function turnedBox(box, turns, pageWidth, pageHeight) {
    for (let i = 0; i < turns; i++) {
        box = [pageHeight - box[1] - box[3], box[0], box[3], box[2]];
        [pageWidth, pageHeight] = [pageHeight, pageWidth];
    }
    return box;
}

// The box on the page turned back so that its text is upright. Its width is that of the lines then.
function uprightBox(box, turns, pageWidth, pageHeight) {
    return turnedBox(box, (4 - turns) % 4, pageWidth, pageHeight);
}

function lineWidth(box, turns) {
    return turns % 2 ? box[3] : box[2];
}

function textHeight(box, turns) {
    return turns % 2 ? box[2] : box[3];
}

// A side that was off the page stays there. The same rule as growTo in the backend's doc/annot.go.
function fitted(box, height, turns, pageWidth, pageHeight) {
    const [wide, high] = turns % 2 ? [pageHeight, pageWidth] : [pageWidth, pageHeight];
    const [x, y, width, before] = uprightBox(box, turns, pageWidth, pageHeight);
    const top = Math.max(Math.min(0, y), Math.min(y, Math.max(high, y + before) - height));
    return turnedBox([x, top, width, height], turns, wide, high);
}

// The least sizes go by the text, which can lie turned. fits: only as high as the text unless its height is dragged.
function resized(box, handle, dx, dy, minWidth, minHeight, pageWidth, pageHeight, turns = 0, fits = false) {
    if (turns > 0) {
        const [wide, high] = turns % 2 ? [pageHeight, pageWidth] : [pageWidth, pageHeight];
        const edges = [...handle].map(edge => "nesw"["nesw".indexOf(edge) + 4 - turns & 3]).join("");
        const [x, y] = [[dx, dy], [dy, -dx], [-dx, -dy], [-dy, dx]][turns];
        return turnedBox(resized(uprightBox(box, turns, pageWidth, pageHeight), edges, x, y, minWidth, minHeight, wide, high, 0, fits), turns, wide, high);
    }
    if (fits && !/[ns]/.test(handle))
        box = [box[0], box[1], box[2], 0];
    let [left, top, right, bottom] = [box[0], box[1], box[0] + box[2], box[1] + box[3]];
    if (handle.includes("w"))
        left = Math.min(right - minWidth, Math.max(Math.min(0, left), left + dx));
    if (handle.includes("e"))
        right = Math.max(left + minWidth, Math.min(Math.max(pageWidth, right), right + dx));
    if (handle.includes("n"))
        top = Math.min(bottom - minHeight, Math.max(Math.min(0, top), top + dy));
    else
        bottom = Math.max(top + minHeight, Math.min(Math.max(pageHeight, bottom), bottom + (handle.includes("s") ? dy : 0)));
    const lowest = Math.max(pageHeight, box[1] + box[3]) - (bottom - top);
    return [left, Math.max(Math.min(0, box[1]), Math.min(top, lowest)), right - left, bottom - top];
}

function boxFor(from, to, usualWidth, minWidth, lineHeight, pageWidth, pageHeight) {
    const drawn = Math.abs(to[0] - from[0]) >= minWidth;
    const width = Math.min(pageWidth, drawn ? Math.abs(to[0] - from[0]) : usualWidth);
    const height = Math.min(pageHeight, drawn ? Math.max(lineHeight, Math.abs(to[1] - from[1])) : lineHeight);
    const left = drawn ? Math.min(from[0], to[0]) : from[0];
    const top = drawn ? Math.min(from[1], to[1]) : from[1] - lineHeight / 2;
    return [clamp(left, 0, pageWidth - width), clamp(top, 0, pageHeight - height), width, height];
}

function noteAt(x, y, side, pageWidth, pageHeight) {
    return [clamp(x - side / 2, 0, pageWidth - side), clamp(y - side / 2, 0, pageHeight - side), side, side];
}

function translated(annot, dx, dy) {
    return Object.assign({}, annot, {
        "rect": [annot.rect[0] + dx, annot.rect[1] + dy, annot.rect[2], annot.rect[3]],
        "strokes": annot.strokes?.map(points => points.map((value, i) => value + (i % 2 ? dy : dx)))
    });
}

function short(value) {
    return Math.round(value * 100) / 100;
}

// the direction of the curve at a point, from the one before to the one after, none at corners
function lean(points, i, reach) {
    const last = points.length / 2 - 1;
    const before = Math.max(0, i - 1) * 2;
    const after = Math.min(last, i + 1) * 2;
    const inX = points[i * 2] - points[before];
    const inY = points[i * 2 + 1] - points[before + 1];
    const outX = points[after] - points[i * 2];
    const outY = points[after + 1] - points[i * 2 + 1];
    const corner = i > 0 && i < last && inX * outX + inY * outY < 0.5 * Math.hypot(inX, inY) * Math.hypot(outX, outY);
    const length = Math.hypot(inX + outX, inY + outY);
    return corner || length === 0 ? [0, 0] : [(inX + outX) * reach / length, (inY + outY) * reach / length];
}

// Has to be the curve the backend draws ("curve" in appearance/shapes.go), or a drawing changes shape when it is done.
function strokePath(points, from, to) {
    const parts = [`M${short(points[from * 2])} ${short(points[from * 2 + 1])}`];
    if (from === to)
        parts.push(`L${short(points[from * 2])} ${short(points[from * 2 + 1])}`);
    for (let i = from; i < to; i++) {
        const [x1, y1, x2, y2] = points.slice(i * 2, i * 2 + 4);
        const third = Math.hypot(x2 - x1, y2 - y1) / 3;
        const [startX, startY] = lean(points, i, third);
        const [endX, endY] = lean(points, i + 1, third);
        parts.push("C" + [x1 + startX, y1 + startY, x2 - endX, y2 - endY, x2, y2].map(short).join(" "));
    }
    return parts.join("");
}

const smallThing = 20;
const pairReach = 60;
const mostReach = 50;

function extent(strokes) {
    let [left, top, right, bottom] = [Infinity, Infinity, -Infinity, -Infinity];
    for (const points of strokes) {
        for (let i = 0; i < points.length; i += 2) {
            left = Math.min(left, points[i]);
            right = Math.max(right, points[i]);
            top = Math.min(top, points[i + 1]);
            bottom = Math.max(bottom, points[i + 1]);
        }
    }
    return [left, top, right, bottom];
}

// Whether a stroke belongs to the drawing. To the side, small shapes such as two eyes reach further than words do. Up
// and down, a single mark must not reach the next row, while two eyes reach the mouth below them.
function belongs(strokes, stroke) {
    const [left, top, right, bottom] = extent(strokes);
    const [newLeft, newTop, newRight, newBottom] = extent([stroke]);
    const longer = Math.max(right - left, bottom - top);
    const shorter = Math.min(right - left, bottom - top);
    const beside = longer <= smallThing ? pairReach : clamp(0.5 * shorter, 24, mostReach);
    const below = clamp(longer * (strokes.length > 1 ? 0.9 : 0.6), 10, mostReach);
    return Math.hypot(Math.max(0, newLeft - right, left - newRight) / beside, Math.max(0, newTop - bottom, top - newBottom) / below) <= 1;
}

const strokePause = 3000;

const noteSide = 20;

// The next usual size up or down, or size itself when there is none that way.
function steppedSize(size, by) {
    // the QML engine has no findLast
    const found = by > 0 ? textSizes.find(other => other > size) : textSizes.filter(other => other < size).pop();
    return found ?? size;
}

// What a typed size stands for, 0 when it is none.
function textSize(typed) {
    const size = Number(typed.trim().replace(",", "."));
    return size >= textSizes[0] && size <= textSizes[textSizes.length - 1] ? size : 0;
}
const usualBorder = 1;
const usualRadius = 4;
// only the last piece of a growing line is drawn anew
const pieceLength = 48;

function pieces(strokes) {
    const paths = [];
    for (const points of strokes) {
        const last = points.length / 2 - 1;
        let from = 0;
        do {
            const to = Math.min(last, from + pieceLength);
            paths.push(strokePath(points, from, to));
            from = to;
        } while (from < last);
    }
    return paths;
}

const usualBoxWidth = 160;
const leastBoxWidth = 24;
// maxPoints and maxTextBoxRunes in the backend's doc/decode.go
const mostPoints = 20000;
const mostCharacters = 10000;
