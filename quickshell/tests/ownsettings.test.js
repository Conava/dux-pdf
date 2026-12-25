const { test } = require("node:test");
const assert = require("node:assert");
const { spawnSync } = require("node:child_process");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");

const ui = path.join(__dirname, "..");
const missing = spawnSync("qs", ["--version"]).error ? "qs (quickshell) isn't installed" : false;

test("own settings and the shell's style", { skip: missing }, async t => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), "dpdf-settings."));
    t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
    const tree = path.join(dir, "tree");
    fs.mkdirSync(path.join(tree, "Services"), { recursive: true });
    fs.mkdirSync(path.join(dir, "run"), { mode: 0o700 });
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

    const env = { PATH: process.env.PATH, LANG: "C.UTF-8", HOME: dir, XDG_RUNTIME_DIR: path.join(dir, "run"),
        QT_QPA_PLATFORM: "offscreen", QT_QPA_PLATFORMTHEME: "none", QML_DISABLE_DISK_CACHE: "1", NO_COLOR: "1" };
    const run = spawnSync("qs", ["-p", tree], { env, encoding: "utf8", timeout: 60000 });
    const output = run.stdout + run.stderr;
    const lines = output.split("\n").map(line => line.match(/(pass|fail) (.*)$|\bdone$/)).filter(Boolean);
    assert.ok(lines.some(line => line[0] === "done"), output);
    for (const [, result, what] of lines) {
        if (result)
            await t.test(what.split(": ")[0], () => assert.equal(result, "pass", what));
    }
    assert.doesNotMatch(output, /TypeError|ReferenceError|Unable to assign|Binding loop/);
});
