.pragma library

// Rows of previews that keep their shapes and share one height, as wide as the space. shapes are width by height.
// metrics: gap between tiles, pad around each preview, and the room a caption needs beside a lone narrow one in a
// window narrower than narrow.
function justify(shapes, width, target, metrics) {
    if (!(width > 0))
        return [];
    const heightFor = (count, sum) => (width - (count - 1) * metrics.gap - count * 2 * metrics.pad) / sum;
    const rows = [];
    let row = [];
    let sum = 0;
    shapes.forEach((shape, index) => {
        if (row.length && heightFor(row.length + 1, sum + shape) < target * 0.86) {
            rows.push({
                "row": row,
                "sum": sum
            });
            row = [];
            sum = 0;
        }
        row.push(index);
        sum += shape;
    });
    if (row.length)
        rows.push({
            "row": row,
            "sum": sum,
            "last": true
        });
    return rows.map(r => {
        const full = heightFor(r.row.length, r.sum);
        const height = Math.min(full, r.last ? target : target * 1.2);
        const beside = r.row.length === 1 && width < metrics.narrow && width - height * shapes[r.row[0]] - 2 * metrics.pad >= metrics.beside;
        return {
            "height": height,
            "beside": beside,
            "tiles": r.row.map(index => ({
                        "index": index,
                        "width": height * shapes[index]
                    }))
        };
    });
}

function daysAgo(date, now) {
    const day = d => Date.UTC(d.getFullYear(), d.getMonth(), d.getDate());
    return Math.max(0, Math.round((day(now) - day(date)) / 86400000));
}

function shapeOf(shape) {
    return shape > 0 ? Math.max(0.25, Math.min(4, shape)) : 0.707;
}

// The entry the arrow leads to from the one at index; rects are those of all entries in reading order.
function neighbour(rects, index, way) {
    switch (way) {
    case "home":
        return 0;
    case "end":
        return rects.length - 1;
    case "left":
        return Math.max(0, index - 1);
    case "right":
        return Math.min(rects.length - 1, index + 1);
    }
    const from = rects[index];
    const down = way === "down";
    const middle = from.x + from.width / 2;
    const beyond = rects.map((r, i) => i).filter(i => down ? rects[i].y >= from.y + from.height : rects[i].y + rects[i].height <= from.y);
    if (!beyond.length)
        return index;
    const tops = beyond.map(i => rects[i].y);
    const near = down ? Math.min(...tops) : Math.max(...tops);
    const distance = i => Math.abs(rects[i].x + rects[i].width / 2 - middle);
    return beyond.filter(i => Math.abs(rects[i].y - near) < 4).sort((a, b) => distance(a) - distance(b))[0];
}
