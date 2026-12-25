.pragma library

const papers = [["A3", 297, 420], ["A4", 210, 297], ["A5", 148, 210], ["A6", 105, 148], ["Letter", 215.9, 279.4], ["Legal", 215.9, 355.6], ["Tabloid", 279.4, 431.8]];
const tolerance = 1;

function pageSize(points) {
    const [width, height] = points.map(length => length * 25.4 / 72);
    const short = Math.min(width, height);
    const long = Math.max(width, height);
    const paper = papers.find(entry => Math.abs(entry[1] - short) <= tolerance && Math.abs(entry[2] - long) <= tolerance);
    return {
        "name": paper ? paper[0] : "",
        "width": Math.round(width),
        "height": Math.round(height)
    };
}

function changed(before, now) {
    const result = {};
    for (const key in now) {
        if (now[key] !== before[key])
            result[key] = now[key];
    }
    return result;
}
