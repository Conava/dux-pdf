const { test } = require("node:test");
const assert = require("node:assert");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const { missing, start } = require("./qs");

const ui = path.join(__dirname, "..");

async function stored(t, before, other, printed) {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), "dpdf-session."));
    t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
    const tree = path.join(dir, "tree");
    const file = path.join(dir, "state", "dpdf", "session.json");
    fs.mkdirSync(path.dirname(file), { recursive: true });
    fs.mkdirSync(tree);
    for (const name of ["Common", "DCommon", "Services", "Widgets"])
        fs.symlinkSync(path.join(ui, name), path.join(tree, name));
    fs.copyFileSync(path.join(__dirname, "sessiondata", "shell.qml"), path.join(tree, "shell.qml"));

    fs.writeFileSync(file, JSON.stringify(before));
    const qs = start(t, dir, tree, { XDG_STATE_HOME: path.join(dir, "state"), OTHER: JSON.stringify(other) });
    await qs.closed;
    assert.match(qs.output(), printed, qs.output());
    return JSON.parse(fs.readFileSync(file, "utf8"));
}

test("a window leaves alone what another one stored", { skip: missing }, async t => {
    const other = { windowWidth: 1500, sidebarWidth: 350, sidebarView: "toc", future: [1],
        tools: { draw: { color: "#222222", width: 6 }, note: { color: "#333333" } } };
    const { future, windowWidth, windowHeight, sidebarWidth, sidebarView, tools } = await stored(t,
        { sidebarWidth: 300, tools: { draw: { color: "#222222", width: 4 } } }, other, /start 300 #222222/);
    assert.deepStrictEqual({ future, windowWidth, windowHeight, sidebarWidth, sidebarView },
        { future: [1], windowWidth: 900, windowHeight: 700, sidebarWidth: 350, sidebarView: "toc" });
    assert.deepStrictEqual([tools.draw, tools.note], [{ color: "#111111", width: 6 }, { color: "#333333" }]);
});

test("the text size of new text boxes is kept", { skip: missing }, async t => {
    const { tools } = await stored(t, { tools: { textbox: { size: 24 } } }, { tools: { textbox: {} } }, /start 264/);
    assert.equal(tools.textbox.size, 24);
});

test("a damaged option of a text box keeps its default", { skip: missing }, async t => {
    const { tools } = await stored(t, { tools: { textbox: { color: "#e5484d", fill: "red", border: "#4C8DFF", rounded: false, size: 200 } } },
        { tools: { textbox: {} } }, /start 264/);
    assert.deepStrictEqual(tools.textbox, { color: "#e5484d", fill: "", border: "#4c8dff", rounded: false, size: 12 });
});

test("the size of the page previews is kept within its limits", { skip: missing }, async t => {
    for (const [saved, want] of [[160, 160], [9000, 300], [1, 60], ["big", 100]])
        await stored(t, { pageGridSize: saved }, {}, new RegExp(`start \\d+ \\S* ${want}\\b`));
});
