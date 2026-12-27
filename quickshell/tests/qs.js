// How the interface tests run qs. No machine is too slow for them: a run is only ended after minutes without progress.
const assert = require("node:assert");
const { spawn, spawnSync } = require("node:child_process");
const fs = require("node:fs");
const path = require("node:path");

const quiet = 10 * 60 * 1000;
// not the warnings a qs without the springs of dux-qt-runtime prints with every frame
const progress = / INFO|pass |fail |done/;

const missing = spawnSync("qs", ["--version"]).error ? "qs (quickshell) isn't installed" : false;

// dir is the run's private home.
function start(t, dir, tree, extra) {
    fs.mkdirSync(path.join(dir, "run"), { mode: 0o700 });
    const env = { PATH: process.env.PATH, LANG: "C.UTF-8", HOME: dir, XDG_RUNTIME_DIR: path.join(dir, "run"),
        QT_QPA_PLATFORM: "offscreen", QT_QPA_PLATFORMTHEME: "none", QML_DISABLE_DISK_CACHE: "1", NO_COLOR: "1", ...extra };
    const child = spawn("qs", ["-p", tree], { env, stdio: ["ignore", "pipe", "pipe"] });
    let output = "";
    const waiting = new Set();
    const stuck = setTimeout(() => child.kill("SIGKILL"), quiet);
    const read = data => {
        output += data;
        if (progress.test(data))
            stuck.refresh();
        for (const check of waiting)
            check();
    };
    child.stdout.setEncoding("utf8").on("data", read);
    child.stderr.setEncoding("utf8").on("data", read);
    const closed = new Promise(resolve => child.on("close", () => {
        clearTimeout(stuck);
        resolve();
        for (const check of waiting)
            check();
    }));
    t.after(() => child.kill("SIGKILL"));

    const ended = () => child.exitCode !== null || child.signalCode !== null;
    // Resolves once the output fits, and fails if qs ends first.
    const until = (fits, what) => new Promise((resolve, reject) => {
        const check = () => {
            const found = fits(output);
            if (!found && !ended())
                return;
            waiting.delete(check);
            if (found)
                resolve();
            else
                reject(new assert.AssertionError({ message: `qs ended before ${what}: ${output}` }));
        };
        waiting.add(check);
        check();
    });
    return { child, closed, until, output: () => output };
}

// Runs a shell that prints "pass NAME" or "fail NAME: ..." and "done", with a test for each line.
async function report(t, dir, tree) {
    const qs = start(t, dir, tree);
    await qs.closed;
    const output = qs.output();
    const lines = output.split("\n").map(line => line.match(/(pass|fail) (.*)$|\bdone$/)).filter(Boolean);
    assert.ok(lines.some(line => line[0] === "done"), output);
    for (const [, result, what] of lines) {
        if (result)
            await t.test(what.split(": ")[0], () => assert.equal(result, "pass", what));
    }
    return output;
}

module.exports = { missing, start, report };
