const { test } = require("node:test");
const assert = require("node:assert");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const { missing, report } = require("./qs");

const ui = path.join(__dirname, "..");

test("own settings and the shell's style", { skip: missing }, async t => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), "dpdf-settings."));
    t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
    const tree = path.join(dir, "tree");
    fs.mkdirSync(path.join(tree, "Services"), { recursive: true });
    for (const name of [".cache", ".local/state", ".config/dpdf"])
        fs.mkdirSync(path.join(dir, name), { recursive: true });
    for (const name of ["Common", "DCommon", "Widgets"])
        fs.symlinkSync(path.join(ui, name), path.join(tree, name));
    for (const name of fs.readdirSync(path.join(ui, "Services")).filter(name => name !== "Backend.qml"))
        fs.symlinkSync(path.join(ui, "Services", name), path.join(tree, "Services", name));
    for (const [name, target] of [["Backend.qml", "Services/Backend.qml"], ["shell.qml", "shell.qml"]])
        fs.copyFileSync(path.join(__dirname, "ownsettings", name), path.join(tree, target));
    fs.writeFileSync(path.join(dir, ".config/dpdf/config.json"), JSON.stringify({ theme: "light", colorSource: "preset",
        preset: "blue", author: " A\nda ", radius: 500, duration: "0", future: [1] }));

    const output = await report(t, dir, tree);
    assert.doesNotMatch(output, /TypeError|ReferenceError|Unable to assign|Binding loop/);
});
