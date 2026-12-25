"use strict";

const assert = require("node:assert/strict");
const test = require("node:test");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const source = fs.readFileSync(path.join(__dirname, "../Modules/Pages/GridLogic.js"), "utf8").replace(/^\.pragma library$/m, "");
const G = vm.runInNewContext(source + "\n;({ columns, slotAt, regroup, stepped, readRange })");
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
