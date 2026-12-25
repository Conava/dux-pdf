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

// the widths the backend offers
function pictureWidth(width) {
    return [160, 320, 640].find(offered => offered >= width) ?? 640;
}
