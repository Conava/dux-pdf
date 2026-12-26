"use strict";

const assert = require("node:assert/strict");
const test = require("node:test");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const source = fs.readFileSync(path.join(__dirname, "../Common/PageContent.js"), "utf8").replace(/^\.pragma library$/m, "");
const C = vm.runInNewContext(source + "\n;({ thingAt, openable, withoutLogin, shownAddress, nearest })");

test("only web and mail addresses that show what they open are offered", () => {
    for (const [uri, want] of [
        ["https://example.org/page?a=b c#d", true],
        ["HTTP://example.org", true],
        ["mailto:someone@example.org", true],
        ["file:///etc/hostname", false],
        ["javascript:alert(1)", false],
        ["ftp://example.org", false],
        [" https://example.org", false],
        ["https:///etc/hostname", false],
        ["https://example.org\\@other.example", false],
        ["https://example.org/\u202egro.elpmaxe", false],
        ["https://" + "a".repeat(400) + "@other.example/", false],
        ["https://example.org/\nfile:///etc/hostname", false],
        [undefined, false],
    ])
        assert.equal(C.openable(uri), want, String(uri).slice(0, 60));
});

test("what lies under the pointer", () => {
    const quad = [10, 10, 110, 10, 10, 30, 110, 30];
    const content = {
        lines: [quad, [10, 200, 110, 200, 10, 220, 110, 220]],
        links: [{ rect: [50, 10, 60, 20], uri: "https://example.org" }],
        annots: [
            { id: "note", kind: "note", rect: [100, 5, 20, 20] },
            { id: "mark", kind: "highlight", rect: [10, 10, 100, 20], quads: [quad] },
            { id: "ink", kind: "ink", rect: [0, 100, 200, 60], width: 2, strokes: [[0, 100, 200, 160]] },
        ],
    };
    for (const [x, y, want, name] of [
        [20, 20, "mark", "a highlight over text"],
        [60, 20, "link", "a link under a highlight"],
        [105, 20, "note", "a note over a link and a highlight"],
        [100, 130, "ink", "on a stroke"],
        [100, 155, null, "in the box of a drawing, away from its stroke"],
        [20, 210, "text", "text"],
        [300, 300, null, "nothing"],
    ]) {
        const found = C.thingAt(content, x, y);
        assert.equal(found && (found.annot?.id ?? (found.link ? "link" : "text")), want, name);
    }
});

test("a patch is only there while editing", () => {
    const patch = { id: "patch", kind: "other", rect: [0, 0, 50, 50], patch: true };
    const content = { lines: [[10, 10, 40, 10, 10, 20, 40, 20]], links: [], annots: [patch] };
    assert.equal(C.thingAt(content, 5, 5, false), null);
    assert.equal(C.thingAt(content, 15, 15, false).text, true, "the text below can be reached");
    assert.equal(C.thingAt(content, 15, 15, true).annot.id, "patch");
});

test("an address reads with its real host first", () => {
    const visible = uri => C.shownAddress(uri).replace(/[\u2066\u2069\u200e]/g, "");
    // every part between isolates, in a line that starts from the left
    assert.equal(C.shownAddress("https://\u05d0.\u05e7\u05d5\u05dd/8.8.8.8/login"), "\u200ehttps://\u2066\u05d0\u2069.\u2066\u05e7\u05d5\u05dd\u2069/\u20668.8.8.8\u2069/\u2066login\u2069");
    for (const uri of ["https://example.org", "http://example.org:80/a?b#c", "mailto:someone@example.org"])
        assert.equal(visible(uri), uri);
    const host = "a.".repeat(120) + "example.org";
    const long = visible(`https://${host}/${"x".repeat(5000)}end`);
    assert.ok(long.startsWith(`https://${host}/xxx`) && long.endsWith("xend") && long.length < 500, "only the rest is shortened");
    for (const [uri, want] of [
        ["https://bank.example@other.example/a@b", "https://other.example/a@b"],
        ["https://a:b@c@other.example", "https://other.example"],
        ["https://example.org/@name", "https://example.org/@name"],
        ["mailto:someone@example.org", "mailto:someone@example.org"],
    ])
        assert.equal(C.withoutLogin(uri), want);
});

test("a drawing is only looked at when the pointer is at its box", () => {
    const strokes = [[0, 0, 100, 0]];
    const at = (rect, x, y) => C.thingAt({ lines: [], links: [], annots: [{ id: "a", kind: "ink", rect, width: 2, strokes }] }, x, y) !== null;
    assert.equal(at([0, 0, 100, 0], 50, 4), true, "within reach");
    assert.equal(at([200, 0, 100, 10], 50, 0), false, "away from the box");
});

test("the match closest to a place", () => {
    const box = (page, y) => ({ page, quads: [[0, y, 10, y, 0, y + 10, 10, y + 10]] });
    const found = [box("b", 10), box("b", 300), box("c", 5), box("a", 50)];
    const index = { a: 0, b: 1, c: 2 };
    assert.equal(C.nearest(found, index, { index: 1, x: 0, y: 290 }), 1);
    assert.equal(C.nearest(found, index, { index: 2, x: 0, y: 290 }), 2, "the page counts first");
    assert.equal(C.nearest([], index, { index: 0, x: 0, y: 0 }), -1);
});
