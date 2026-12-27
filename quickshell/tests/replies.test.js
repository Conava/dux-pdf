"use strict";

const assert = require("node:assert/strict");
const test = require("node:test");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const source = fs.readFileSync(path.join(__dirname, "../Modules/Sidebar/SidebarLogic.js"), "utf8").replace(/^\.pragma library$/m, "");
const S = vm.runInNewContext(source + "\n;({ threads, annotationRows })");
// Arrays of another context have other prototypes, which strict comparison counts as different.
const same = (got, want, name) => assert.deepEqual(JSON.parse(JSON.stringify(got)), want, name);

const annot = (id, parent, created, rest) => Object.assign({ "id": id, "parent": parent, "created": created, "rect": [0, 0, 1, 1] }, rest);
const shape = threads => threads.map(t => [t.annot.id, t.replies.map(a => a.id), t.states.map(a => a.id)]);

test("answers to answers are listed with their comment, oldest first", () => {
    const list = [annot("a"), annot("c2", "a", "2026-01-03"), annot("b"), annot("deep", "c1", "2026-01-02"), annot("c1", "a", "2026-01-01")];
    same(shape(S.threads(list)), [["a", ["c1", "deep", "c2"], []], ["b", [], []]]);
});

test("an answer to nothing and answers in a loop stand alone", () => {
    same(shape(S.threads([annot("a", "gone"), annot("b", "c"), annot("c", "b"), annot("d", "b"), annot("e", "e")])), [["a", [], []], ["b", [], []], ["c", [], []], ["d", [], []], ["e", [], []]]);
    same(shape(S.threads([annot("x", "a"), annot("a", "gone")])), [["a", ["x"], []]]);
});

test("only the last status of each author counts, and it is no reply", () => {
    const state = (id, author, value, created) => annot(id, "a", created, { "author": author, "state": value, "stateModel": "Review" });
    const list = [annot("a"), state("s1", "Eve", "Accepted", "1"), state("s2", "Eve", "Rejected", "2"), state("s3", "Bo", "Accepted", "3"), state("s4", "Al", "Accepted", "4"), state("s5", "Al", "None", "5")];
    same(shape(S.threads(list)), [["a", [], ["s2", "s3"]]]);
});

test("the list shows the replies below their comment", () => {
    const byPage = { "p1": [annot("late", "a", "2"), annot("b", undefined, "", { "rect": [0, 50, 1, 1] }), annot("a"), annot("first", "a", "1")] };
    const rows = S.annotationRows(["p1"], byPage, false);
    same(rows.map(row => [row.key, row.root ?? "", row.first ?? "", row.last ?? ""]), [
        ["h:p1", "", "", ""],
        ["a:a", "", true, false],
        ["a:first", "a", false, false],
        ["a:late", "a", false, false],
        ["a:b", "", false, true]
    ]);
    assert.equal(rows[1].replies, 2);
});
