"use strict";

const assert = require("node:assert/strict");
const test = require("node:test");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const source = fs.readFileSync(path.join(__dirname, "../Modules/Sidebar/SidebarLogic.js"), "utf8").replace(/^\.pragma library$/m, "");
const S = vm.runInNewContext(source + "\n;({ fitWidth, currentSection, outlineRows, movedEntries, closedAtStart, keptClosed, annotationRows, textSpan })");
// Arrays of another context have other prototypes, which strict comparison counts as different.
const same = (got, want, name) => assert.deepEqual(JSON.parse(JSON.stringify(got)), want, name);

const item = (level, page) => ({ "title": "t", "level": level, "page": page, "y": 0 });
// 0 a, 1 a.1, 2 a.1.i, 3 b (deleted page), 4 c
const outline = [item(0, "p1"), item(1, "p2"), item(2, "p3"), item(0, null), item(0, "p5")];
const index = { "p1": 0, "p2": 1, "p3": 2, "p4": 3, "p5": 4 };

test("thumbnails are drawn at 160 or 320 pixels by their width on the screen", () => {
    same([S.fitWidth(128, 1), S.fitWidth(128, 1.25), S.fitWidth(128, 1.5), S.fitWidth(128, 2)], [160, 160, 320, 320]);
});

test("the current section is the last one that starts on the page in view or before it", () => {
    for (const [page, chosen, want, name] of [
        [0, -1, 0, "first"],
        [2, -1, 2, "deepest"],
        [3, -1, 2, "a page without an entry keeps the one before"],
        [4, -1, 4, "last"],
        [2, 1, 2, "a choice on another page doesn't count"],
        [1, 1, 1, "the chosen entry while its page is in view"]
    ])
        assert.equal(S.currentSection(outline, index, page, chosen), want, name);
    assert.equal(S.currentSection([item(0, "p3")], index, 0, -1), -1, "nothing before the first");
});

test("collapsed entries hide what is below them", () => {
    const all = S.outlineRows(outline, {}, 2);
    same(all.rows.map(r => r.index), [0, 1, 2, 3, 4]);
    same(all.rows.map(r => r.expandable), [true, true, false, false, false]);
    assert.equal(all.marked, 2);
    const closed = S.outlineRows(outline, { "0": true }, 2);
    same(closed.rows.map(r => r.index), [0, 3, 4]);
    assert.equal(closed.marked, 0, "a hidden current entry marks its visible parent");
    same(S.outlineRows(outline, { "1": true }, -1).rows.map(r => r.index), [0, 1, 3, 4]);
});

test("collapsed entries stay collapsed when entries above them come or go", () => {
    const entry = (level, title) => ({ "title": title, "level": level, "page": null, "y": 0 });
    const before = [entry(0, "a"), entry(1, "Summary"), entry(0, "b"), entry(1, "Summary"), entry(0, "c")];
    const without = before.slice(2);
    same(S.movedEntries(before, without), { "2": 0, "3": 1, "4": 2 });
    same(S.movedEntries(without, before), { "0": 2, "1": 3, "2": 4 });
    same(S.movedEntries(before, []), {});
});

test("of entries with the same title and parents, each keeps its own state when one of them comes or goes", () => {
    const entry = (level, page, y = 0) => ({ "title": level ? "Summary" : "Part", "level": level, "page": page, "y": y });
    const two = [entry(0, "p1"), entry(1, "p1"), entry(1, "p2"), entry(1, "p2", 300)];
    same(S.movedEntries(two, [two[0], two[2], two[3]]), { "0": 0, "2": 1, "3": 2 }, "the first one goes");
    same(S.movedEntries([two[0], two[2]], two), { "0": 0, "1": 2 }, "one comes before");
    same(S.movedEntries(two, [two[0], two[3], two[1]]), { "0": 0, "3": 1, "1": 2 }, "they change places");
    const reread = two.map(item => Object.assign({}, item, { "page": "new " + item.page }));
    same(S.movedEntries(two, reread), { "0": 0, "1": 1, "2": 2, "3": 3 }, "with new page ids the order counts");
});

test("a long list starts closed, but a single title stays open", () => {
    const at = level => ({ "title": "t", "level": level, "page": null, "y": 0 });
    same(S.closedAtStart([at(0), at(1), at(2), at(0), at(0), at(1)]), { "0": true, "1": true, "4": true });
    same(S.closedAtStart([at(0), at(1), at(2), at(2), at(1), at(1), at(2)]), { "1": true, "5": true }, "only a title at the top");
    same(S.closedAtStart([at(0), at(0)]), {});
    same(S.closedAtStart([]), {});
});

test("what is open or closed stays so when the entries are read again, and new ones follow the first choice", () => {
    const entry = (level, title) => ({ "title": title, "level": level, "page": null, "y": 0 });
    const before = [entry(0, "a"), entry(1, "a.1"), entry(0, "b"), entry(1, "b.1")];
    const after = [entry(0, "new"), entry(1, "new.1"), ...before];
    // a was opened by the user, b is closed
    const moved = S.movedEntries(before, after);
    same(S.keptClosed({ "2": true }, moved, after, true), { "0": true, "4": true });
    same(S.keptClosed({ "2": true }, moved, after, false), { "4": true });
});

test("annotations are grouped by page in page order, top to bottom", () => {
    const at = (id, y) => ({ "id": id, "rect": [10, y, 5, 5] });
    const byPage = { "b": [at("low", 300), at("high", 20)], "a": [at("only", 5)], "gone": [at("x", 1)], "empty": [] };
    const rows = S.annotationRows(["c", "a", "empty", "b"], byPage);
    same(rows.map(r => r.key), ["h:a", "a:only", "h:b", "a:high", "a:low"]);
    same(rows.filter(r => r.annot).map(r => [r.first, r.last]), [[true, true], [true, false], [false, true]]);
    same([rows[0].number, rows[2].number], [2, 4], "page numbers count all pages");
});

test("patches are only listed while editing", () => {
    const byPage = { "a": [{ "id": "patch", "patch": true, "rect": [0, 0, 5, 5] }, { "id": "shape", "rect": [0, 9, 5, 5] }],
        "b": [{ "id": "alone", "patch": true, "rect": [0, 0, 5, 5] }] };
    const reading = S.annotationRows(["a", "b"], byPage, false);
    same(reading.map(r => r.key), ["h:a", "a:shape"], "a page with nothing else has no heading");
    same([reading[1].first, reading[1].last], [true, true]);
    same(S.annotationRows(["a", "b"], byPage, true).map(r => r.key), ["h:a", "a:patch", "a:shape", "h:b", "a:alone"]);
});

test("a marked passage is copied from just inside its first to just inside its last quad", () => {
    const span = S.textSpan("p", [[10, 20, 50, 20, 10, 30, 50, 30], [5, 40, 25, 40, 5, 50, 25, 50]]);
    same(span.from, { "page": "p", "x": 11, "y": 25 });
    same(span.to, { "page": "p", "x": 24, "y": 45 });
    // text turned a quarter clockwise reads downwards
    const turned = S.textSpan("p", [[30, 10, 30, 50, 20, 10, 20, 50]]);
    same(turned.from, { "page": "p", "x": 25, "y": 11 });
    same(turned.to, { "page": "p", "x": 25, "y": 49 });
    assert.equal(S.textSpan("p", []), null);
});
