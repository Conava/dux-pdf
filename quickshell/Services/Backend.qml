pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import Quickshell.Io
import qs.DCommon.Common

Singleton {
    id: root

    readonly property string socketPath: Quickshell.env("DPDF_SOCKET")
    readonly property bool connected: socket.linkUp
    property string version: ""
    // how long it waits for a backend or an answer before it goes, longer in tests
    property int patience: 5000

    property var pendingCalls: ({})
    property var topicHandlers: ({})
    property int lastCallId: 0
    // number of the last request to show the window
    property alias seen: kept.seen

    signal showRequested
    signal openRequested(paths: var, newDocument: bool)
    signal quitRequested
    // each document as doc.open answers it
    signal quitRefused(documents: var)

    // The backend keeps counting through a hot reload, so the number has to survive one.
    PersistentProperties {
        id: kept

        reloadableId: "backend"
        property int seen: 0
    }

    function call(method, params, callback) {
        if (!connected) {
            callback?.({
                "error": "not connected to the backend"
            });
            return;
        }
        const request = {
            "method": method
        };
        if (params)
            request.params = params;
        if (callback) {
            request.id = ++lastCallId;
            pendingCalls[request.id] = callback;
        }
        socket.send(request);
    }

    function subscribe(topic, handler) {
        const handlers = topicHandlers[topic] || [];
        handlers.push(handler);
        topicHandlers[topic] = handlers;
        if (connected && handlers.length === 1)
            call("subscribe", {
                "topics": [topic]
            }, null);
    }

    // discard has the ids of the documents whose changes the user gives up.
    function quit(discard, places) {
        if (!connected) {
            Qt.quit();
            return;
        }
        call("ui.quit", {
            "confirmed": true,
            "discard": discard,
            "places": places ?? [],
            "seen": seen
        }, answer => {
            leaving.stop();
            if (answer.error)
                Qt.quit();
            else if (answer.code === "OPENED") {
                // the number counts even if its request never arrived, or the window could not close any more
                seen = answer.n;
                showRequested();
            } else if (!answer.ok)
                quitRefused(answer.documents);
        });
        leaving.start();
    }

    // The window is out of sight by now, so without an answer the process has to go by itself.
    Timer {
        id: leaving

        interval: root.patience
        onTriggered: Qt.quit()
    }

    // The socket is that of one process. Dialing again takes under a second while that is alive.
    Timer {
        running: root.socketPath !== "" && !root.connected
        interval: root.patience
        onTriggered: Qt.quit()
    }

    function handleLine(line) {
        if (!line)
            return;
        let message;
        try {
            message = JSON.parse(line);
        } catch (e) {
            Log.scoped("backend").warn("sent a line that is not JSON:", line.substring(0, 200));
            return;
        }
        if (message.event) {
            for (const handler of topicHandlers[message.event] || [])
                handler(message.data || {});
            return;
        }
        const callback = pendingCalls[message.id];
        if (!callback)
            return;
        delete pendingCalls[message.id];
        callback(message.error ? {
            "error": message.error
        } : message.result || {});
    }

    function failPendingCalls() {
        const callbacks = pendingCalls;
        pendingCalls = ({});
        for (const id in callbacks)
            callbacks[id]({
                "error": "disconnected from the backend"
            });
    }

    Component.onCompleted: {
        subscribe("ui", data => {
            if (data.n)
                root.seen = data.n;
            switch (data.action) {
            case "show":
                root.showRequested();
                return;
            case "open":
                root.showRequested();
                root.openRequested(data.paths, data.new);
                return;
            case "quit":
                root.quitRequested();
            }
        });
        socket.connected = socketPath !== "";
    }

    DSocket {
        id: socket

        path: root.socketPath
        connected: false

        parser: SplitParser {
            onRead: line => root.handleLine(line)
        }

        onConnectionStateChanged: {
            if (!linkUp) {
                root.failPendingCalls();
                return;
            }
            root.call("subscribe", {
                "topics": Object.keys(root.topicHandlers)
            }, null);
            root.call("version", null, info => root.version = info.version || "");
        }
    }
}
