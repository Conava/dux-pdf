const { test } = require("node:test");
const assert = require("node:assert");
const { spawnSync } = require("node:child_process");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");

const ui = path.join(__dirname, "..");
const missing = spawnSync("qs", ["--version"]).error ? "qs (quickshell) isn't installed" : false;

function stored(t, before, other, start) {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), "dpdf-session."));
    t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
    const tree = path.join(dir, "tree");
    const file = path.join(dir, "state", "dpdf", "session.json");
    fs.mkdirSync(path.dirname(file), { recursive: true });
    fs.mkdirSync(tree);
    fs.mkdirSync(path.join(dir, "run"), { mode: 0o700 });
    for (const name of ["Common", "DCommon", "Services", "Widgets"])
        fs.symlinkSync(path.join(ui, name), path.join(tree, name));
    fs.copyFileSync(path.join(__dirname, "sessiondata", "shell.qml"), path.join(tree, "shell.qml"));

    fs.writeFileSync(file, JSON.stringify(before));
    const env = { PATH: process.env.PATH, LANG: "C.UTF-8", HOME: dir, XDG_RUNTIME_DIR: path.join(dir, "run"),
        XDG_STATE_HOME: path.join(dir, "state"), OTHER: JSON.stringify(other),
        QT_QPA_PLATFORM: "offscreen", QT_QPA_PLATFORMTHEME: "none", QML_DISABLE_DISK_CACHE: "1", NO_COLOR: "1" };
    const run = spawnSync("qs", ["-p", tree], { env, encoding: "utf8", timeout: 30000 });
    const output = run.stdout + run.stderr;
    assert.match(output, start, output);
    return JSON.parse(fs.readFileSync(file, "utf8"));
}

test("a window leaves alone what another one stored", { skip: missing }, t => {
    const other = { windowWidth: 1500, sidebarWidth: 350, sidebarView: "toc", future: [1],
        tools: { draw: { color: "#222222", width: 6 }, note: { color: "#333333" } } };
    const { future, windowWidth, windowHeight, sidebarWidth, sidebarView, tools } = stored(t,
        { sidebarWidth: 300, tools: { draw: { color: "#222222", width: 4 } } }, other, /start 300 #222222/);
    assert.deepStrictEqual({ future, windowWidth, windowHeight, sidebarWidth, sidebarView },
        { future: [1], windowWidth: 900, windowHeight: 700, sidebarWidth: 350, sidebarView: "toc" });
    assert.deepStrictEqual([tools.draw, tools.note], [{ color: "#111111", width: 6 }, { color: "#333333" }]);
});

test("the text size of new text boxes is kept", { skip: missing }, t => {
    const { tools } = stored(t, { tools: { textbox: { size: 24 } } }, { tools: { textbox: {} } }, /start 264/);
    assert.equal(tools.textbox.size, 24);
});

test("a damaged option of a text box keeps its default", { skip: missing }, t => {
    const { tools } = stored(t, { tools: { textbox: { color: "#e5484d", fill: "red", border: "#4C8DFF", rounded: false, size: 200 } } },
        { tools: { textbox: {} } }, /start 264/);
    assert.deepStrictEqual(tools.textbox, { color: "#e5484d", fill: "", border: "#4c8dff", rounded: false, size: 12 });
});

test("the size of the page previews is kept within its limits", { skip: missing }, t => {
    for (const [saved, want] of [[160, 160], [9000, 300], [1, 60], ["big", 100]])
        stored(t, { pageGridSize: saved }, {}, new RegExp(`start \\d+ \\S* ${want}\\b`));
});
