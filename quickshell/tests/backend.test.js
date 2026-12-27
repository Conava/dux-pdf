const { test } = require("node:test");
const assert = require("node:assert");
const { once } = require("node:events");
const fs = require("node:fs");
const net = require("node:net");
const os = require("node:os");
const path = require("node:path");
const { missing, start: startQs } = require("./qs");

const ui = path.join(__dirname, "..");

// Starts the interface against a server that plays the backend.
async function start(t, onConnection) {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), "dpdf-backend."));
    t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
    const tree = path.join(dir, "tree");
    fs.mkdirSync(tree);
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

    const qs = startQs(t, dir, tree, { DPDF_SOCKET: socket });
    const connects = () => Promise.race([once(server, "connection"),
        qs.closed.then(() => assert.fail("qs ended before it connected: " + qs.output()))]);
    const send = message => link.write(JSON.stringify(message) + "\n");

    // The shell makes the interface wait for hours before it gives up on the backend or on an answer. This shortens
    // that wait, and returns once a later timer has fired: what was still waiting would have ended qs before.
    let probes = 0;
    const stays = async () => {
        const n = ++probes;
        send({ event: "test", data: { patience: 100, n } });
        await qs.until(output => output.includes(`still here ${n}\n`), `probe ${n}`);
    };

    if (!link)
        await connects();
    return { ...qs, tree, shell, server, link: () => link, connects, send, stays };
}

test("the window outlives a lost connection and a reload, and ends with the backend", { skip: missing }, async t => {
    const { tree, shell, server, link, connects, stays, child, closed, output } = await start(t);
    let again = connects();
    link().destroy();
    await again;
    await stays();
    again = connects();
    fs.writeFileSync(path.join(tree, "shell.qml"), shell + "// changed\n");
    await again;
    await stays();

    server.close();
    link().destroy();
    await closed;
    assert.deepEqual([child.exitCode, child.signalCode], [0, null], output());
});

test("a quit names the last request the window got, and it stays when something was opened meanwhile", { skip: missing }, async t => {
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
    const ui = data => app.send({ event: "ui", data });
    const quitting = async () => {
        const asked = new Promise(resolve => heard = resolve);
        ui({ action: "quit" });
        await Promise.race([asked, app.closed.then(() => assert.fail("qs ended before it asked: " + app.output()))]);
        return quits.at(-1);
    };
    const shown = count => app.until(output => output.split("shown").length - 1 === count, `request ${count} was shown`);

    ui({ action: "show", n: 7 });
    await shown(1);
    let quit = await quitting();
    assert.equal(quit.params.seen, 7);

    app.send({ id: quit.id, result: { ok: false, code: "OPENED", n: 8 } });
    await shown(2);
    await app.stays();

    quit = await quitting();
    assert.equal(quit.params.seen, 8, "a request that got lost must not keep the window open for good");
});
