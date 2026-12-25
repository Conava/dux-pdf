pragma Singleton

import QtQuick
import Quickshell
import Quickshell.Io

// Keeps each settings.set until answer() stores it as the real one does, or refuses it.
Singleton {
    id: root

    property bool connected: true
    property var sent: []
    property var waiting: []

    function call(method: string, params: var, callback: var): void {
        if (method === "settings.get") {
            callback({
                "ok": true,
                "authorDefault": "Account"
            });
            return;
        }
        if (!connected) {
            callback({
                "error": "not connected to the backend"
            });
            return;
        }
        sent.push(params);
        waiting.push({
            "params": params,
            "callback": callback
        });
    }

    function answer(ok: bool): void {
        const {
            params,
            callback
        } = waiting.shift();
        if (ok) {
            config.reload();
            config.setText(JSON.stringify(Object.assign(JSON.parse(config.text() || "{}"), params)));
        }
        callback({
            "ok": ok
        });
    }

    // as the real one does for a single value it can't store
    function refuse(setting: string): void {
        waiting.shift().callback({
            "ok": false,
            "code": "INVALID",
            "setting": setting
        });
    }

    function subscribe(): void {
    }

    FileView {
        id: config

        path: Quickshell.env("HOME") + "/.config/dpdf/config.json"
        preload: false
        blockAllReads: true
        blockWrites: true
        printErrors: false
    }
}
