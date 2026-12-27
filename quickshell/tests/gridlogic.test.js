"use strict";

const assert = require("node:assert/strict");
const test = require("node:test");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const source = fs.readFileSync(path.join(__dirname, "../Modules/Pages/GridLogic.js"), "utf8").replace(/^\.pragma library$/m, "");
const G = vm.runInNewContext(source + "\n;({ columns, slotAt, regroup, stepped, readRange, boxAspect, boxSize, zoomedPercent, wheelSteps, pictureWidth })");
// Arrays of another context have other prototypes, which strict comparison counts as different.
const same = (got, want, name) => assert.deepEqual(JSON.parse(JSON.stringify(got)), want, name);

test("as many columns as fit, at least one", () => {
    for (const [width, want] of [[100, 1], [184, 1], [379, 1], [380, 2], [1232, 6]])
        assert.equal(G.columns(width, 184, 12), want, `${width} wide`);
});

test("the slot under a point is always one that exists", () => {
    const grid = {
        "margin": 24,
        "gap": 12,
        "columns": 3,
        "cellWidth": 100,
        "cellHeight": 200
    };
    for (const [x, y, want] of [[30, 30, 0], [150, 30, 1], [250, 230, 5], [900, -50, 2], [-50, 900, 6], [900, 900, 7]])
        assert.equal(G.slotAt(x, y, grid, 8, false), want, `${x}, ${y}`);
    assert.equal(G.slotAt(30, 30, grid, 8, true), 2, "right to left");
});

test("a scattered selection moves as one block", () => {
    const order = ["a", "b", "c", "d", "e"];
    same(G.regroup(order, ["b", "d"], 0), ["b", "d", "a", "c", "e"]);
    same(G.regroup(order, ["b", "d"], 2), ["a", "c", "b", "d", "e"]);
    same(G.regroup(order, ["b", "d"], 9), ["a", "c", "e", "b", "d"]);
});

test("keyboard moves stop at the ends", () => {
    const order = ["a", "b", "c", "d", "e"];
    for (const [ids, step, want] of [
        [["c"], 1, 3],
        [["c"], -1, 1],
        [["a"], -1, 0],
        [["e"], 3, 4],
        [["b", "c"], 1, 2],
        [["b", "d"], -1, 0],
        [["b", "d"], 1, 3]
    ])
        assert.equal(G.stepped(order, ids, step), want, `${ids} by ${step}`);
});

test("a typed page range is checked before it is sent", () => {
    for (const [text, want] of [
        ["1-3,5", "1-3,5"],
        [" 2 - 4 , 7,", "2-4,7"],
        ["1–3; 5", "1-3,5"],
        ["8", "8"],
        ["0", ""],
        ["9", ""],
        ["4-2", ""],
        ["1,,2", "1,2"],
        ["1 2", ""],
        ["1-", ""],
        ["a", ""],
        ["1-2-3", ""],
        ["", ""],
        [",", ""]
    ])
        assert.equal(G.readRange(text, 8), want, JSON.stringify(text));
});

const pages = sizes => sizes.map(([width, height], i) => ["p" + i, width, height, 1]);
const near = (got, want) => assert.ok(Math.abs(got - want) < 0.01, `${got} is not ${want}`);

test("the card takes the shape of most pages of the document", () => {
    for (const [sizes, want] of [
        [[[595, 842]], 842 / 595],
        [[[960, 540], [960, 540], [595, 842]], 540 / 960],
        // as many of one as of the other: between the two
        [[[100, 200], [200, 100]], 1],
        [[[10, 1000]], 1.8],
        [[[1000, 10]], 0.5],
        [[], Math.SQRT2]
    ])
        near(G.boxAspect(pages(sizes)), want);
});

test("cards of every shape take about the same room", () => {
    for (const aspect of [0.5625, 1, 1.414]) {
        const box = G.boxSize(aspect, 100);
        near(box.height / box.width, aspect);
        near(box.width * box.height, 148 * 210);
    }
    near(G.boxSize(1, 200).width, 2 * G.boxSize(1, 100).width);
});

test("a zoom step takes one column away or adds one", () => {
    const grid = { "width": 1200, "columns": 6, "gap": 12, "pad": 32, "base": 148, "widest": 1000 };
    for (const [direction, columns] of [[1, 5], [-1, 7]]) {
        const percent = G.zoomedPercent(direction, 100, grid);
        assert.equal(G.columns(grid.width, grid.base * percent / 100 + grid.pad, grid.gap), columns, `${percent} %`);
    }
});

test("zooming stops at the smallest and the largest size", () => {
    const grid = { "width": 1200, "columns": 1, "gap": 12, "pad": 32, "base": 148, "widest": 1000 };
    assert.equal(G.zoomedPercent(1, 250, grid), 250, "one column is the largest");
    assert.equal(G.zoomedPercent(-1, 60, Object.assign({}, grid, { "columns": 12 })), 60, "too small to read");
    assert.equal(G.zoomedPercent(1, 100, Object.assign({}, grid, { "columns": 4, "widest": 200 })), 100, "the view isn't high enough");
});

test("small wheel moves add up to a step", () => {
    let pending = 0;
    const steps = [];
    for (const delta of [40, 40, 39, 1, -60, -60, 240, -30, 30]) {
        let step;
        [step, pending] = G.wheelSteps(pending, delta);
        steps.push(step);
    }
    assert.deepEqual(steps, [0, 0, 0, 1, 0, -1, 2, 0, 0]);
});

test("pictures are asked for at the next width the backend offers", () => {
    for (const [width, want] of [[100, 160], [161, 320], [641, 960], [1000, 1280], [4000, 1280]])
        assert.equal(G.pictureWidth(width), want, `${width}`);
});
