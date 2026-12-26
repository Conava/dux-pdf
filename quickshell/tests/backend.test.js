const { test } = require("node:test");
const assert = require("node:assert");
const { spawn, spawnSync } = require("node:child_process");
const { once } = require("node:events");
const { setTimeout: sleep } = require("node:timers/promises");
const fs = require("node:fs");
const net = require("node:net");
const os = require("node:os");
const path = require("node:path");

const ui = path.join(__dirname, "..");
const missing = spawnSync("qs", ["--version"]).error ? "qs (quickshell) isn't installed" : false;

// Starts the interface against a server that plays the backend.
async function start(t, onConnection) {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), "dpdf-backend."));
    t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
    const tree = path.join(dir, "tree");
    fs.mkdirSync(tree);
    fs.mkdirSync(path.join(dir, "run"), { mode: 0o700 });
    for (const name of ["Common", "DCommon", "Services", "Widgets"])
        fs.symlinkSync(path.join(ui, name), path.join(tree, name));
    const shell = fs.readFileSync(path.join(__dirname, "backend", "shell.qml"), "utf8");
    fs.writeFileSync(path.join(tree, "shell.qml"), shell);

    let link = null;
    const socket = path.join(dir, "backend.sock");
    const server = net.createServer(connection => {
        link = connection;
        connection.on("error", () => {});
        connection.resume();
        onConnection?.(connection);
    }).listen(socket);
    t.after(() => server.close());
    await once(server, "listening");

    const env = { PATH: process.env.PATH, LANG: "C.UTF-8", HOME: dir, XDG_RUNTIME_DIR: path.join(dir, "run"), DPDF_SOCKET: socket,
        QT_QPA_PLATFORM: "offscreen", QT_QPA_PLATFORMTHEME: "none", QML_DISABLE_DISK_CACHE: "1", NO_COLOR: "1" };
    const qs = spawn("qs", ["-p", tree], { env, stdio: ["ignore", "pipe", "pipe"] });
    t.after(() => qs.kill("SIGKILL"));
    let output = "";
    qs.stdout.on("data", data => output += data);
    qs.stderr.on("data", data => output += data);
    const exited = once(qs, "exit");
    const ends = ms => Promise.race([exited.then(() => true), sleep(ms, false, { ref: false })]);
    const connects = () => once(server, "connection", { signal: AbortSignal.timeout(15000) });

    if (!link)
        await connects();
    return { tree, shell, server, link: () => link, connects, ends, exited, qs, output: () => output };
}

test("the window outlives a lost connection and a reload, and ends with the backend", { skip: missing, timeout: 60000 }, async t => {
    const { tree, shell, server, link, connects, ends, qs, output } = await start(t);
    let again = connects();
    link().destroy();
    await again;
    again = connects();
    fs.writeFileSync(path.join(tree, "shell.qml"), shell + "// changed\n");
    await again;
    assert.equal(await ends(7000), false, "it ended although the backend is there: " + output());

    server.close();
    link().destroy();
    assert.equal(await ends(15000), true, "it stays without a backend: " + output());
    assert.deepEqual([qs.exitCode, qs.signalCode], [0, null], output());
});

test("a quit names the last request the window got, and it stays when something was opened meanwhile", { skip: missing, timeout: 60000 }, async t => {
    const quits = [];
    let heard = () => {};
    const app = await start(t, connection => {
        let pending = "";
        connection.on("data", data => {
            const lines = (pending + data).split("\n");
            pending = lines.pop();
            for (const request of lines.map(line => JSON.parse(line)))
                if (request.method === "ui.quit") {
                    quits.push(request);
                    heard();
                }
        });
    });
    const send = message => app.link().write(JSON.stringify(message) + "\n");
    const ui = data => send({ event: "ui", data });
    const quitting = async () => {
        const asked = new Promise(resolve => heard = resolve);
        ui({ action: "quit" });
        await asked;
        return quits.at(-1);
    };
    const shown = () => app.output().split("shown").length - 1;
    const until = async condition => {
        while (!condition())
            await sleep(20);
    };

    ui({ action: "show", n: 7 });
    await until(() => shown() === 1);
    let quit = await quitting();
    assert.equal(quit.params.seen, 7);

    send({ id: quit.id, result: { ok: false, code: "OPENED", n: 8 } });
    await until(() => shown() === 2);
    assert.equal(await app.ends(7000), false, "it ended although the backend refused: " + app.output());

    quit = await quitting();
    assert.equal(quit.params.seen, 8, "a request that got lost must not keep the window open for good");
});
