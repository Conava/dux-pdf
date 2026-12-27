"use strict";

const assert = require("node:assert/strict");
const test = require("node:test");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const source = fs.readFileSync(path.join(__dirname, "../Modules/Dialogs/RedactText.js"), "utf8").replace(/^\.pragma library$/m, "");
// QML strings have arg(), which node lacks
const arg = "String.prototype.arg = function (value) { return this.replace(/%1/, () => value); };\n";
const R = vm.runInNewContext(arg + source + "\n;({ suggestedName, title, lines, partlyShown })");
const tr = term => term;

const nothing = {
    pages: [{ page: "p1", picture: false }],
    fields: 0,
    results: 0,
    stays: { properties: false, contents: false, attachments: 0, layers: false, layerNames: false, scripts: false, found: [] }
};
const plain = value => JSON.parse(JSON.stringify(value));
const say = (found, numbers = { p1: 1, p2: 2, p3: 3, p4: 4, p5: 5, p6: 6 }) => plain(R.lines(found, numbers, tr).map(line => line.text));
const lines = changes => say(Object.assign({}, nothing, changes));
const staying = changes => lines({ stays: Object.assign({}, nothing.stays, changes) }).slice(1);

test("the suggested name says that it is the redacted one, once", () => {
    for (const [from, want] of [
        ["report.pdf", "report (redacted).pdf"],
        ["Report.PDF", "Report (redacted).pdf"],
        ["notes v1.2", "notes v1.2 (redacted).pdf"],
        ["report (redacted).pdf", "report (redacted).pdf"],
        ["", "Untitled (redacted).pdf"],
    ])
        assert.equal(R.suggestedName(from, "Untitled", tr), want);
});

test("the question counts the marked areas", () => {
    assert.equal(R.title(1, tr), "Remove 1 marked area?");
    assert.equal(R.title(3, tr), "Remove 3 marked areas?");
});

test("with nothing else to say there is one line", () => {
    assert.deepEqual(say(nothing, { p1: 1 }), ["This can't be undone after saving."]);
    // what a search can't reach is no news, and neither is what the word isn't in
    assert.deepEqual(staying({ properties: true, contents: true, layerNames: true, scripts: true }), []);
});

test("pages that become pictures are named, and many are counted", () => {
    const pictures = (...ids) => lines({ pages: ids.map(page => ({ page, picture: true })) })[1];
    assert.equal(pictures("p2"), "Page 2 becomes a picture.");
    assert.equal(pictures("p5", "p2"), "Pages 2 and 5 become pictures.");
    assert.equal(pictures("p1", "p2", "p3", "p4", "p5", "p6"), "6 pages become pictures.");
});

test("lost values and results that stay are said", () => {
    assert.deepEqual(lines({ fields: 1, results: 1 }).slice(1), ["1 form field loses its value.", "1 calculated result stays."]);
    assert.deepEqual(lines({ fields: 4, results: 2 }).slice(1), ["4 form fields lose their value.", "2 calculated results stay."]);
});

test("attachments and hidden layers are said not to be redacted", () => {
    assert.deepEqual(staying({ attachments: 2 }), ["Attachments aren't redacted."]);
    assert.deepEqual(staying({ layers: true }), ["Hidden layers aren't redacted."]);
    assert.deepEqual(staying({ attachments: 1, layers: true }), ["Attachments and hidden layers aren't redacted."]);
});

const many = Object.fromEntries(Array.from({ length: 80 }, (_, i) => [`p${i + 1}`, i + 1]));
const ids = (...numbers) => numbers.map(n => `p${n}`);
const also = ({ alsoOn = [], pages = [], found = [] }) => plain(R.lines(Object.assign({}, nothing, { alsoOn, stays: Object.assign({}, nothing.stays, { pages, found }) }), many, tr).filter(line => line.warning).map(line => line.text));

test("where the marked content still is takes one sentence, which is the only warning", () => {
    assert.deepEqual(also({}), []);
    assert.deepEqual(also({ pages: ids(7) }), ["The marked text is also on page 7."]);
    assert.deepEqual(also({ pages: ids(7, 3) }), ["The marked text is also on pages 3 and 7."]);
    assert.deepEqual(also({ pages: Array.from({ length: 62 }, (_, i) => `p${i + 2}`) }), ["The marked text is also on 62 other pages."]);
    assert.deepEqual(also({ pages: ids(1, 2, 3) }), ["The marked text is also on 3 pages."]);
    assert.deepEqual(also({ found: ["properties", "comments"] }), ["The marked text is also in the document properties and a comment."]);
    assert.deepEqual(also({ pages: ids(2, 3, 4), found: ["properties"] }), ["The marked text is also on 3 other pages and in the document properties."]);
    assert.deepEqual(also({ alsoOn: ids(3) }), ["The marked picture is also on page 3."]);
    assert.deepEqual(also({ alsoOn: ids(3), pages: ids(3, 9) }), ["What is marked is also on pages 3 and 9."]);
});

test("each place where the word still is has its name, and many are counted", () => {
    for (const [found, place] of [
        ["properties", "the document properties"],
        ["contents", "the table of contents"],
        ["attachments", "an attachment"],
        ["layers", "a layer name"],
        ["scripts", "a built-in program"],
        ["fields", "a form field or signature"],
        ["comments", "a comment"],
        ["links", "a link"],
        ["labels", "the page numbering"],
        ["tags", "the text for screen readers"],
        ["other", "another part of the file"],
        ["something new", "another part of the file"],
    ])
        assert.deepEqual(also({ found: [found] }), [`The marked text is also in ${place}.`], found);
    assert.deepEqual(also({ found: ["contents", "attachments", "layers", "scripts", "fields"] }),
        ["The marked text is also in the table of contents, an attachment, a layer name and 2 more places."]);
});

test("a page that shows the picture only in part is named, with what to do", () => {
    const pages = [["p1"], ["p2"], ["p3"], ["p4"]];
    const refused = list => R.partlyShown({ code: "REDACT", reason: "partlyShown", pages: list }, pages, tr);
    assert.equal(refused(ids(4)), "Page 4 has the same picture but shows only part of it. Mark it there too, or delete that page.");
    assert.equal(refused(ids(4, 2)), "Pages 2 and 4 have the same picture but show only part of it. Mark it there too, or delete those pages.");
    assert.equal(R.partlyShown({ code: "REDACT" }, pages, tr), "");
    assert.equal(R.partlyShown(undefined, pages, tr), "");
});

