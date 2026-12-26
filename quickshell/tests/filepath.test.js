"use strict";

const assert = require("node:assert/strict");
const test = require("node:test");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const source = fs.readFileSync(path.join(__dirname, "../Common/FilePath.js"), "utf8").replace(/^\.pragma library$/m, "");
const P = vm.runInNewContext(source + "\n;({ fromUrl, shown, baseName, folderOf })");

test("a dropped file becomes the text the backend uses for it", () => {
    for (const [url, want] of [
        // as Qt writes them; the backend's own test has the same spellings
        ["file:///x/ä b%2541%23%3F.pdf", "/x/ä b%41#?.pdf"],
        ["file:///x/caf%25E9.pdf", "/x/caf%E9.pdf"],
        ["file:///x/caf%E9.pdf", "file:///x/caf%E9.pdf"],
        ["file:///x/caf%E9 é%2541%23.pdf", "file:///x/caf%E9%20%C3%A9%2541%23.pdf"],
        ["file:///b%FF/a;b.pdf", "file:///b%FF/a%3Bb.pdf"],
        // Qt leaves this one escaped when the other program escaped it
        ["file:///b%FF/a%3Bb.pdf", "file:///b%FF/a%3Bb.pdf"],
        ["file:///x/caf%e9%0a%5B😀%5D%7e.pdf", "file:///x/caf%E9%0A%5B%F0%9F%98%80%5D~.pdf"],
        ["file:///x/%FF!$&'()*+,-.:=@_~\"<>[]^`{|}.pdf", "file:///x/%FF!$&'()*+,-.:=@_~%22%3C%3E%5B%5D%5E%60%7B%7C%7D.pdf"],
        // half of a UTF-16 pair, which is no UTF-8
        ["file:///x/%ED%A0%80.pdf", "file:///x/%ED%A0%80.pdf"],
        ["file:///x/caf�.pdf", "/x/caf�.pdf"]
    ])
        assert.equal(P.fromUrl(url), want, url);
});

test("what names no file here, or not exactly one, is nothing", () => {
    for (const url of ["", "/x/a.pdf", "https://example.org/a.pdf", "file://server/a.pdf", "file://", "file:///tmp/a#b.pdf", "file:///tmp/a?b.pdf", "file:///tmp/a#", "file:///tmp/a?", "file:///x/caf%E9#b.pdf", "file:///a%00.pdf", "file:///%FF%00.pdf", "file:///%zz.pdf", "file:///%FF%.pdf", "file:///x/a%2Fb.pdf", "file:///x/%FF%2fb.pdf", "file://user@/a.pdf"])
        assert.equal(P.fromUrl(url), "", url);
});

test("a path is shown with one � for each byte that is no text, and a readable one as it is", () => {
    for (const [text, shown, name, folder] of [
        ["/x/caf%E9.pdf", "/x/caf%E9.pdf", "caf%E9.pdf", "/x"],
        ["/x/ä b%41#?.pdf", "/x/ä b%41#?.pdf", "ä b%41#?.pdf", "/x"],
        ["/a.pdf", "/a.pdf", "a.pdf", "/"],
        ["file:///x/caf%E9.pdf", "/x/caf�.pdf", "caf�.pdf", "/x"],
        ["file:///x%20%C3%A4%2541/caf%E9%20%C3%A9%2541%23.pdf", "/x ä%41/caf� é%41#.pdf", "caf� é%41#.pdf", "/x ä%41"],
        ["file:///b%FF/a%3Bb.pdf", "/b�/a;b.pdf", "a;b.pdf", "file:///b%FF"],
        ["file:///b%FF/c%20d/a.pdf", "/b�/c d/a.pdf", "a.pdf", "file:///b%FF/c%20d"],
        ["file:///caf%E9.pdf", "/caf�.pdf", "caf�.pdf", "/"],
        // a cut off character, a surrogate and one that is too long: the backend counts bytes too
        ["file:///x/%E2%82A%F0%9F%98%80%F0%9F.pdf", "/x/��A😀��.pdf", "��A😀��.pdf", "/x"],
        ["file:///x/%ED%A0%80%C3%A4%C0%80", "/x/���ä��", "���ä��", "/x"],
        ["", "", "", "/"]
    ]) {
        assert.equal(P.shown(text), shown, text);
        assert.equal(P.baseName(text), name, `name of ${text}`);
        assert.equal(P.folderOf(text), folder, `folder of ${text}`);
    }
});
