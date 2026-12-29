"use strict";

const assert = require("node:assert/strict");
const test = require("node:test");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const source = fs.readFileSync(path.join(__dirname, "../Common/PageGeometry.js"), "utf8").replace(/^\.pragma library$/m, "");
const G = vm.runInNewContext(source + "\n;({ layout, visible, tilesIn, pageNear, wants, zoomAt, usualSize, fitScale, maxScale, sideways, pageStep, zoomPart, fitOf })");
// Arrays of another context have other prototypes, which strict comparison counts as different.
const same = (got, want, name) => assert.deepEqual(JSON.parse(JSON.stringify(got)), want, name);

const pages = [["a", 100, 200, 1], ["b", 300, 100, 1], ["c", 100.4, 50.2, 1]];
const at2 = G.layout(pages, 2, 10, 20, 500);

test("positions are whole device pixels and pages are centered", () => {
    same(at2.tops, [20, 430, 640]);
    same(at2.widths, [200, 600, 201]);
    same(at2.heights, [400, 200, 100]);
    same(at2.lefts, [220, 20, 219]);
    same([at2.width, at2.height], [640, 760]);
    same(G.layout(pages, 1, 10, 20, 501).lefts, [200, 100, 200], "a wider view centers");
    same(G.layout([], 2, 10, 20, 500).height, 0);
});

test("visible range for mixed page sizes", () => {
    for (const [top, bottom, want, name] of [
        [0, 100, [0, 0], "top"],
        [0, 430, [0, 0], "the next page starts right below"],
        [0, 431, [0, 1], "its first row shows"],
        [419, 420, [0, 0], "last row of a page"],
        [420, 430, [1, 0], "only the gap"],
        [425, 645, [1, 2], "two pages"],
        [-50, 5000, [0, 2], "everything"],
        [740, 900, [3, 2], "below the last page"]
    ])
        same(G.visible(at2, top, bottom), want, name);
    same(G.visible(G.layout([], 1, 10, 20, 100), 0, 100), [0, -1], "no pages");
});

test("tiles that touch the view", () => {
    const big = G.layout([["a", 2500, 3000, 1]], 1, 0, 0, 2000);
    const view = (left, top, right, bottom) => ({ left, top, right, bottom });
    same(G.tilesIn(big, 0, view(0, 0, 1024, 1024), 1024), [[0, 0]]);
    same(G.tilesIn(big, 0, view(0, 0, 1025, 1025), 1024), [[0, 0], [1, 0], [0, 1], [1, 1]]);
    same(G.tilesIn(big, 0, view(2048, 2048, 9000, 9000), 1024), [[2, 2]], "clipped to the page");
    same(G.tilesIn(big, 0, view(0, 3000, 100, 4000), 1024), [], "below the page");
});

test("wanted pictures: visible stand-ins, visible tiles, then what comes next", () => {
    const book = [];
    for (let i = 0; i < 10; i++)
        book.push(["p" + i, 100, 100, 7]);
    const l = G.layout(book, 1, 0, 0, 100);
    const list = G.wants(l, book, { left: 0, top: 350, right: 100, bottom: 450 }, 1, 1024, 320);
    same(list.slice(0, 4), [
        { page: "p3", rev: 7, fit: 320 },
        { page: "p4", rev: 7, fit: 320 },
        { page: "p3", rev: 7, tiles: [[0, 0]] },
        { page: "p4", rev: 7, tiles: [[0, 0]] }
    ]);
    const rest = list.slice(4);
    same(rest.filter(w => w.tiles).map(w => w.page), ["p5"], "tiles one screen ahead");
    same(rest.filter(w => w.fit).map(w => w.page), ["p5", "p6", "p7", "p2"], "stand-ins three screens ahead, one behind");
    const up = G.wants(l, book, { left: 0, top: 350, right: 100, bottom: 450 }, -1, 1024, 320);
    same(up.filter(w => w.tiles).map(w => w.page), ["p3", "p4", "p2"]);
});

test("zooming keeps the point under the pointer", () => {
    const before = G.layout(pages, 2, 10, 20, 500);
    const after = G.layout(pages, 6, 10, 20, 500);
    // the middle of page b is 300 below the view's top left corner
    const moved = G.zoomAt(before, after, 320 - 100, 530 - 300, 100, 300);
    assert.equal(moved.x + 100, after.lefts[1] + after.widths[1] / 2);
    assert.equal(moved.y + 300, after.tops[1] + after.heights[1] / 2);
    same(G.zoomAt(before, after, 0, 0, 320, 0), { x: after.width / 2 - 320, y: 0 }, "the top margin doesn't scale");
});

test("scales", () => {
    assert.equal(G.fitScale("width", [300, 100], 640, 100, 20), 2);
    assert.equal(G.fitScale("page", [300, 200], 640, 240, 20), 1);
    assert.equal(G.fitScale("page", [600, 100], 640, 240, 20), 1, "a wide page is limited by the width");
    assert.equal(G.maxScale(pages, 32), 32);
    assert.equal(G.maxScale([["a", 100, 14400, 1]], 32), 100000 / 14400);
    assert.equal(G.pageNear(at2, 425), 1, "in a gap the next page counts");
    assert.equal(G.pageNear(at2, 9999), 2);
});

function book() {
    const list = [];
    for (let i = 0; i < 952; i++)
        list.push(["p" + i, 432.5, 648.2, 1]);
    for (const i of [0, 400, 951])
        list[i] = [list[i][0], 595.3, 841.9, 1];
    return list;
}

test("the usual size is the one most pages have", () => {
    const portrait = [595.3, 841.9];
    const landscape = [841.9, 595.3];
    const sizes = (...list) => list.map(([width, height], i) => ["p" + i, width, height, 1]);
    same(G.usualSize(book()), [432.5, 648.2], "a few larger pages");
    same(G.usualSize(sizes(portrait, portrait, landscape, portrait)), portrait, "one landscape page");
    same(G.usualSize(sizes(landscape, portrait, portrait, landscape)), landscape, "a tie goes to the first page");
    same(G.usualSize(sizes([300, 300], [595.4, 842], [595.6, 841.4], [594.9, 842.4])), [595.4, 842], "nearly the same size counts as the same");
    same(G.usualSize([]), [1, 1], "no pages");
});

test("fit page shows exactly one page", () => {
    const pages = book();
    for (const [width, height, gap] of [[2560, 1340, 12], [2400, 1211, 18], [901, 777, 18]]) {
        const scale = G.fitScale("page", G.usualSize(pages), width, height, gap);
        const l = G.layout(pages, scale, gap, gap, width);
        for (const page of [1, 399, 500, 950]) {
            const top = l.tops[page] - gap;
            same(G.visible(l, top, top + height), [page, page], `page ${page} of ${width}x${height}`);
            assert.equal(l.heights[page], height - 2 * gap);
        }
    }
});

test("sideways only while a page that shows is wider than the view", () => {
    const l = G.layout([["a", 200, 400, 1], ["b", 1000, 400, 1], ["c", 200, 400, 1]], 1, 10, 10, 501);
    const range = top => G.sideways(l, top, top + 400, 10, 501);
    const center = Math.floor((1020 - 501) / 2);
    same(range(0), [center, center], "the wider page is below the view");
    same(range(410), [0, 1020 - 501], "up to the edges of the wide page");
    same(range(820), [center, center]);
    assert.ok(Math.abs(l.lefts[0] - center - (501 - 200) / 2) <= 0.5, "a page that fits is centered");
    let last = range(0);
    for (let top = 1; top <= 820; top++) {
        const now = range(top);
        assert.ok(Math.abs(now[0] - last[0]) <= 4 && Math.abs(now[1] - last[1]) <= 4, `no jump at ${top}`);
        last = now;
    }
    const nearly = G.layout([["a", 495, 400, 1]], 1, 10, 10, 501);
    same(G.sideways(nearly, 0, 400, 10, 501), [7, 7], "a page inside the view stays put, however thin its margin");
    const strip = G.layout([["a", 200, 400, 1], ["b", 1000, 20, 1]], 1, 10, 10, 501);
    same(G.sideways(strip, 40, 440, 10, 501), [0, 519], "a low page counts once all of it shows");
    same(G.sideways(G.layout([], 1, 10, 10, 501), 0, 400, 10, 501), [0, 0]);
});

test("a page step shows the next page whole and skips nothing", () => {
    // each fills a view of 420, but the third is taller and the last three are low
    const l = G.layout([400, 400, 1000, 400, 100, 100, 100].map((height, i) => ["p" + i, 300, height, 1]), 1, 10, 10, 500);
    const at = page => l.tops[page] - 10;
    const step = (from, direction) => G.pageStep(l, from, direction, 420, 10);
    assert.equal(step(at(0), 1), at(1));
    assert.equal(step(at(1), -1), at(0));
    assert.equal(step(at(0) + 100, 1), at(1), "from the middle of a page");
    assert.equal(step(at(1) + 100, -1), at(1), "back to the start of the page");
    assert.equal(step(at(2), 1), null, "more of a tall page is left");
    assert.equal(step(at(3), -1), null, "and the way back");
    assert.equal(step(at(3) - 100, 1), at(3));
    assert.equal(step(at(4) - 10, 1), at(6), "over low pages that were seen");
    assert.equal(step(at(6), 1), null, "the end");
    assert.equal(step(0, -1), null, "the start");
});

test("a zoom keeps places in step with the scale", () => {
    same(G.zoomPart(1, 4, 0), { zoom: 1, moved: 0 });
    same(G.zoomPart(1, 4, 0.5), { zoom: 2, moved: 1 / 3 });
    same(G.zoomPart(0.7, 1.3, 1), { zoom: 1.3, moved: 1 });
    same(G.zoomPart(2, 2, 0.25), { zoom: 2, moved: 0.25 }, "without a change of scale the time counts");
});

test("a document opens at the fit of its place, or else the one chosen last", () => {
    for (const [place, want, name] of [
        [null, "page", "without a place, the chosen one"],
        [{ "fit": "width", "zoom": 3 }, "width", "a place at fit width"],
        [{ "fit": "page", "zoom": 3 }, "page", "a place at fit page"],
        [{ "fit": "none", "zoom": 1.5 }, "", "a chosen zoom, though it is the full width"],
        [{ "fit": "", "zoom": 1.51 }, "width", "an older place about as wide as the view"],
        [{ "fit": "", "zoom": 1.2 }, "", "an older place at another zoom"],
    ])
        assert.equal(G.fitOf(place, 1.5, "page"), want, name);
    assert.equal(G.fitOf(null, 1.5, "width"), "width");
});
