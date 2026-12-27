const { test } = require("node:test");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const qs = require("./qs.js");

const ui = path.join(__dirname, "..");

// The answers a real backend only gives to files or moments a run of the app can't be sure to reach.
test("redacting with a fake backend", { skip: qs.missing }, async t => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), "dpdf-redactflow."));
    t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
    const tree = path.join(dir, "tree");
    fs.mkdirSync(path.join(tree, "Services"), { recursive: true });
    for (const name of ["Common", "DCommon", "Modules", "Widgets"])
        fs.symlinkSync(path.join(ui, name), path.join(tree, name));
    for (const name of fs.readdirSync(path.join(ui, "Services")))
        fs.symlinkSync(path.join(ui, "Services", name), path.join(tree, "Services", name));
    fs.rmSync(path.join(tree, "Services", "Backend.qml"));
    fs.copyFileSync(path.join(__dirname, "documents", "Backend.qml"), path.join(tree, "Services", "Backend.qml"));
    fs.copyFileSync(path.join(__dirname, "redactflow", "shell.qml"), path.join(tree, "shell.qml"));

    await qs.report(t, dir, tree);
});
