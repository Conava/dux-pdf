const { test } = require("node:test");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const { missing, report } = require("./qs");

const ui = path.join(__dirname, "..");

test("tabs and their edit queue", { skip: missing }, async t => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), "dpdf-documents."));
    t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
    const tree = path.join(dir, "tree");
    fs.mkdirSync(path.join(tree, "Services"), { recursive: true });
    for (const name of ["Common", "DCommon", "Modules", "Widgets"])
        fs.symlinkSync(path.join(ui, name), path.join(tree, name));
    for (const name of fs.readdirSync(path.join(ui, "Services")))
        fs.symlinkSync(path.join(ui, "Services", name), path.join(tree, "Services", name));
    fs.rmSync(path.join(tree, "Services", "Backend.qml"));
    fs.copyFileSync(path.join(__dirname, "documents", "Backend.qml"), path.join(tree, "Services", "Backend.qml"));
    fs.copyFileSync(path.join(__dirname, "documents", "shell.qml"), path.join(tree, "shell.qml"));

    await report(t, dir, tree);
});
