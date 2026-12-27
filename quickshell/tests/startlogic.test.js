"use strict";

const assert = require("node:assert/strict");
const test = require("node:test");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const source = fs.readFileSync(path.join(__dirname, "../Modules/Start/StartLogic.js"), "utf8").replace(/^\.pragma library$/m, "");
const S = vm.runInNewContext(source + "\n;({ justify, daysAgo, shapeOf, neighbour })");
// Arrays of another context have other prototypes, which strict comparison counts as different.
const same = (got, want, name) => assert.deepEqual(JSON.parse(JSON.stringify(got)), want, name);

const metrics = { gap: 8, pad: 8, beside: 160, narrow: 560 };
const widths = row => row.tiles.map(t => Math.floor(t.width));

test("a full row fills the width exactly, all at one height", () => {
    const rows = S.justify([0.7, 1.78, 0.7, 0.7, 1.4, 0.7], 1000, 224, metrics);
    assert.ok(rows.length > 1);
    const first = rows[0];
    const used = first.tiles.reduce((sum, t) => sum + t.width + 2 * metrics.pad, 0) + (first.tiles.length - 1) * metrics.gap;
    assert.ok(Math.abs(used - 1000) < 0.001, `${used}`);
    for (const row of rows)
        for (const t of row.tiles)
            assert.ok(Math.abs(t.width / row.height - [0.7, 1.78, 0.7, 0.7, 1.4, 0.7][t.index]) < 0.001, "each keeps its shape");
    same(rows.flatMap(r => r.tiles.map(t => t.index)), [0, 1, 2, 3, 4, 5], "in order, none lost");
});

test("the last row isn't stretched over the width", () => {
    const [row] = S.justify([0.7], 1000, 224, metrics);
    assert.equal(row.height, 224);
    assert.equal(row.beside, false);
});

test("a lone narrow page in a small window has its caption beside it", () => {
    const rows = S.justify([0.7, 1.78], 388, 190, metrics);
    assert.equal(rows.length, 2);
    assert.equal(rows[0].beside, true);
    assert.equal(rows[1].beside, false, "a wide one has no room beside it");
    assert.ok(rows[1].tiles[0].width <= 388 - 2 * metrics.pad);
});

test("nothing to lay out gives no rows", () => {
    same(S.justify([], 1000, 224, metrics), []);
    same(S.justify([0.7], 0, 224, metrics), []);
});

test("days are counted by the calendar", () => {
    const now = new Date(2026, 11, 27, 0, 5);
    assert.equal(S.daysAgo(new Date(2026, 11, 27, 0, 1), now), 0);
    assert.equal(S.daysAgo(new Date(2026, 11, 26, 23, 59), now), 1);
    assert.equal(S.daysAgo(new Date(2026, 11, 29), now), 0, "a date in the future is today");
    assert.equal(S.daysAgo(new Date(2026, 10, 27), now), 30);
});

test("an unknown shape is a portrait page, and a wild one is limited", () => {
    assert.ok(Math.abs(S.shapeOf(undefined) - 0.707) < 0.001);
    assert.equal(S.shapeOf(100), 4);
    assert.equal(S.shapeOf(0.001), 0.25);
    assert.equal(S.shapeOf(1.5), 1.5);
});

test("arrows move by place: up and down go to the nearest one in the next row", () => {
    // a card over two rows
    const at = [
        { x: 0, y: 0, width: 600, height: 100 },
        { x: 0, y: 120, width: 200, height: 100 },
        { x: 220, y: 120, width: 380, height: 100 },
        { x: 0, y: 240, width: 300, height: 100 },
        { x: 320, y: 240, width: 280, height: 100 }
    ];
    assert.equal(S.neighbour(at, 0, "down"), 2);
    assert.equal(S.neighbour(at, 2, "down"), 4);
    assert.equal(S.neighbour(at, 4, "up"), 2);
    assert.equal(S.neighbour(at, 1, "up"), 0);
    assert.equal(S.neighbour(at, 0, "up"), 0, "stays where there is nothing");
    assert.equal(S.neighbour(at, 1, "right"), 2);
    assert.equal(S.neighbour(at, 0, "left"), 0);
    assert.equal(S.neighbour(at, 2, "home"), 0);
    assert.equal(S.neighbour(at, 0, "end"), 4);
});
