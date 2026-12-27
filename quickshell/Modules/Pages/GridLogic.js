.pragma library

function columns(width, minimum, gap) {
    return Math.max(1, Math.floor((width + gap) / (minimum + gap)));
}

function slotAt(x, y, grid, count, mirrored) {
    const across = (x - grid.margin + grid.gap / 2) / (grid.cellWidth + grid.gap);
    const down = (y - grid.margin + grid.gap / 2) / (grid.cellHeight + grid.gap);
    const column = Math.max(0, Math.min(grid.columns - 1, Math.floor(across)));
    const row = Math.max(0, Math.min(Math.ceil(count / grid.columns) - 1, Math.floor(down)));
    return Math.min(count - 1, row * grid.columns + (mirrored ? grid.columns - 1 - column : column));
}

// at counts among the others, without ids
function regroup(order, ids, at) {
    const block = new Set(ids);
    const rest = order.filter(id => !block.has(id));
    return rest.slice(0, at).concat(ids, rest.slice(at));
}

function stepped(order, ids, step) {
    const block = new Set(ids);
    let others = 0;
    let first = -1;
    let last = 0;
    for (const id of order) {
        if (!block.has(id)) {
            others++;
            continue;
        }
        if (first < 0)
            first = others;
        last = others;
    }
    return Math.max(0, Math.min(others, (step < 0 ? first : last) + step));
}

function readRange(text, count) {
    const parts = [];
    for (const part of text.split(/[,;]/)) {
        if (part.trim() === "")
            continue;
        const match = /^\s*(\d+)\s*(?:[-\u2013]\s*(\d+)\s*)?$/.exec(part);
        const first = Number(match?.[1]);
        const last = Number(match?.[2] ?? first);
        if (!(first >= 1 && last >= first && last <= count))
            return "";
        parts.push(first === last ? `${first}` : `${first}-${last}`);
    }
    return parts.join(",");
}

// the sheet of a page at 100 %, of which the area counts for cards of any shape
const sheetWidth = 148;
const sheetHeight = 210;
const smallestPercent = 60;
const largestPercent = 300;

// Height to width of the card: the middle one of the pages', so most of them leave little of it empty.
function boxAspect(pages) {
    const shapes = pages.map(page => Math.log(page[2] / page[1])).sort((a, b) => a - b);
    if (shapes.length === 0)
        return Math.SQRT2;
    const middle = (shapes[(shapes.length - 1) >> 1] + shapes[shapes.length >> 1]) / 2;
    return Math.max(0.5, Math.min(1.8, Math.exp(middle)));
}

function boxSize(aspect, percent) {
    const side = Math.sqrt(sheetWidth * sheetHeight) * percent / 100;
    return {
        "width": side / Math.sqrt(aspect),
        "height": side * Math.sqrt(aspect)
    };
}

// One column less for a larger size and one more for a smaller one, so every step shows. grid: width, columns, gap,
// pad beside a sheet, base is the sheet's width at 100 % and widest the most a sheet may take.
function zoomedPercent(direction, percent, grid) {
    const columns = grid.columns - direction;
    if (columns < 1)
        return percent;
    const sheet = (grid.width - (columns - 1) * grid.gap) / columns - grid.pad;
    const next = Math.floor(sheet / grid.base * 100);
    if (next < smallestPercent || next > largestPercent || direction > 0 && sheet > grid.widest)
        return percent;
    return next;
}

// Returns the steps of a notch each that the wheel moved, and what is left over.
function wheelSteps(pending, delta) {
    const sum = (pending * delta < 0 ? 0 : pending) + delta;
    const steps = Math.trunc(sum / 120) || 0;
    return [steps, sum - steps * 120];
}

// the widths the backend offers
function pictureWidth(width) {
    return [160, 320, 640, 960, 1280].find(offered => offered >= width) ?? 1280;
}
