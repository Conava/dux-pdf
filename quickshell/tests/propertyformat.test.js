"use strict";

const assert = require("node:assert/strict");
const test = require("node:test");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const source = fs.readFileSync(path.join(__dirname, "../Modules/Dialogs/PropertyFormat.js"), "utf8").replace(/^\.pragma library$/m, "");
const F = vm.runInNewContext(source + "\n;({ pageSize, changed })");
const same = (got, want) => assert.deepEqual(JSON.parse(JSON.stringify(got)), want);

test("common papers have a name, upright or not", () => {
    for (const [points, name, width, height] of [[[595, 842], "A4", 210, 297], [[841.89, 595.28], "A4", 297, 210], [[612, 792], "Letter", 216, 279], [[1191, 842], "A3", 420, 297], [[400, 400], "", 141, 141]])
        same(F.pageSize(points), { name, width, height });
});

test("only what was typed counts as a change, an emptied field included", () => {
    same(F.changed({ title: "a", author: "b", subject: "" }, { title: "a", author: "", subject: "c" }), { author: "", subject: "c" });
    same(F.changed({ title: "a" }, { title: "a" }), {});
});
