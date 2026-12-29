"use strict";

const assert = require("node:assert/strict");
const test = require("node:test");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const read = file => fs.readFileSync(path.join(__dirname, file), "utf8").replace(/^\.pragma library$/gm, "");
const F = vm.runInNewContext(read("../Modules/Forms/FormLogic.js") + "\n;({ takesInput, stops, step, edge, sibling, toggled, limited, lineText, filled, sameValues, acts, tint, holdsOne, textAt })");
const plain = value => JSON.parse(JSON.stringify(value));

const field = (id, type, more) => Object.assign({ id, type, name: id, values: [], on: "", readOnly: false, keepsOne: false, maxLength: 0 }, more);
const page = [
    field("a", "text"),
    field("locked", "text", { readOnly: true }),
    field("car", "radio", { name: "way", on: "car" }),
    field("train", "radio", { name: "way", on: "train", values: ["train"] }),
    field("plane", "radio", { name: "way", on: "plane", values: ["train"] }),
    field("send", "button"),
    field("sign", "signature"),
    field("b", "checkbox", { on: "Yes" })
];
const ids = fields => plain(fields.map(f => f.id));

test("Tab goes over what can be filled in, and stops once in a group of radio buttons, at the chosen one", () => {
    assert.deepEqual(ids(F.stops(page)), ["a", "train", "b"]);
    assert.deepEqual(ids(F.stops([field("x", "radio", { name: "w", on: "x" }), field("y", "radio", { name: "w", on: "y" })])), ["x"]);
});

test("the next and the previous field, and none past the end of a page", () => {
    const next = (id, by) => F.step(page, id, by)?.id ?? null;
    assert.equal(next("a", 1), "train");
    assert.equal(next("train", 1), "b");
    assert.equal(next("b", 1), null);
    assert.equal(next("b", -1), "train");
    assert.equal(next("a", -1), null);
    // from a button that the arrows reached, the group counts as one
    assert.equal(next("plane", 1), "b");
    assert.equal(next("plane", -1), "a");
    assert.equal(F.edge(page, 1).id, "a");
    assert.equal(F.edge(page, -1).id, "b");
    assert.equal(F.edge([page[1]], 1), null);
});

test("arrows move within a radio group and go around", () => {
    assert.equal(F.sibling(page, "train", 1).id, "plane");
    assert.equal(F.sibling(page, "plane", 1).id, "car");
    assert.equal(F.sibling(page, "car", -1).id, "plane");
    assert.equal(F.sibling(page, "a", 1), null);
});

test("a click ticks and clears, and a group that keeps one stays chosen", () => {
    assert.deepEqual(plain(F.toggled(field("c", "checkbox", { on: "Yes" }), [])), ["Yes"]);
    assert.deepEqual(plain(F.toggled(field("c", "checkbox", { on: "Yes" }), ["Yes"])), []);
    assert.deepEqual(plain(F.toggled(page[2], ["train"])), ["car"]);
    assert.deepEqual(plain(F.toggled(page[2], ["car"])), []);
    assert.deepEqual(plain(F.toggled(Object.assign({}, page[2], { keepsOne: true }), ["car"])), ["car"]);
});

test("the limit counts characters and not UTF-16 units, and cuts what was just typed", () => {
    assert.deepEqual(plain(F.limited("abc", 3, 3)), ["abc", 3]);
    assert.deepEqual(plain(F.limited("abcd", 4, 3)), ["abc", 3]);
    assert.deepEqual(plain(F.limited("aXbc", 2, 3)), ["abc", 1]);
    assert.deepEqual(plain(F.limited("\u{1F600}\u{1F600}\u{1F600}", 6, 3)), ["\u{1F600}\u{1F600}\u{1F600}", 6]);
    assert.deepEqual(plain(F.limited("\u{1F600}\u{1F600}a\u{1F600}", 7, 3)), ["\u{1F600}\u{1F600}a", 5]);
    assert.deepEqual(plain(F.limited("abcd", 4, 0)), ["abcd", 4]);
});

test("an empty text is no value, and line breaks only stay in a field of several lines", () => {
    assert.deepEqual(plain(F.filled("")), []);
    assert.deepEqual(plain(F.filled("a\nb")), ["a\nb"]);
    assert.equal(F.lineText("a\u2028b\u2029c\r\nd"), "a\nb\nc\nd");
    assert.equal(F.sameValues(["a", "b"], ["b", "a"]), true);
    assert.equal(F.sameValues([], [""]), false);
});

test("a click acts on a field that takes input where filling in is allowed, and on a button that does something", () => {
    assert.equal(F.acts(field("a", "text"), true), true);
    assert.equal(F.acts(field("a", "text"), false), false);
    assert.equal(F.acts(field("a", "text", { readOnly: true }), true), false);
    assert.equal(F.acts(field("b", "button", { readOnly: true, press: "" }), true), false);
    for (const press of ["saveAs", "print", "reset"])
        assert.equal(F.acts(field("b", "button", { readOnly: true, press }), true), true);
    // the backend says nothing of a reset where the file allows none
    assert.equal(F.acts(field("b", "button", { readOnly: true, press: "print" }), false), true);
});

test("the fields are tinted with the paler color, and with the stronger one where the paler wouldn't show on white", () => {
    const color = (r, g, b) => ({ r, g, b });
    const strong = color(0.1, 0.1, 0.1);
    for (const pale of [color(0.66, 0.78, 0.98), color(0.82, 0.74, 1), color(0.9, 0.77, 0.4)])
        assert.equal(F.tint(pale, strong), pale);
    for (const pale of [color(1, 1, 1), color(0.95, 0.95, 0.95), color(0.98, 0.95, 0.8)])
        assert.equal(F.tint(pale, strong), strong);
});

test("only a text field for exactly one character goes on by itself", () => {
    assert.equal(F.holdsOne(field("a", "text", { maxLength: 1 })), true);
    // a field with boxes says its number
    assert.equal(F.holdsOne(field("a", "text", { comb: 1 })), true);
    for (const more of [{}, { maxLength: 2 }, { comb: 6, maxLength: 6 }, { maxLength: 1, multiline: true }])
        assert.equal(F.holdsOne(field("a", "text", more)), false);
    assert.equal(F.holdsOne(field("a", "dropdown", { maxLength: 1, editable: true })), false);
});

test("an undo leads back to the text field that it changed, to the first of several", () => {
    const box = (id, x, more) => field(id, "text", Object.assign({ maxLength: 1, rect: [x, 50, 12, 16] }, more));
    const fields = [box("sum", 0), box("a", 10), box("b", 22), box("long", 40, { maxLength: 0 }), box("own", 80, { type: "dropdown", editable: true }),
        box("locked", 60, { readOnly: true }), box("tick", 70, { type: "checkbox" }), box("choice", 90, { type: "dropdown" })];
    const at = (...all) => F.textAt(fields, all.map(x => ({ page: "p", rect: [x, 50, 12, 16] })))?.id ?? null;
    assert.equal(at(22.01), "b");
    assert.equal(at(40), "long");
    assert.equal(at(80), "own");
    // what is calculated from it comes behind it
    assert.equal(at(70, 40, 0), "long");
    for (const other of [30, 60, 70, 90])
        assert.equal(at(other), null);
});
