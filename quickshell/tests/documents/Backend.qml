pragma Singleton

import QtQuick
import Quickshell

Singleton {
    property bool connected: true
    property var calls: []
    property var handlers: ({})

    signal showRequested
    signal openRequested(paths: var, newDocument: bool)
    signal quitRequested
    signal quitRefused(documents: var)

    function call(method: string, params: var, callback: var): void {
        calls.push({
            "method": method,
            "params": params ?? {},
            "callback": callback
        });
    }

    function answer(index: int, data: var): void {
        calls[index].callback?.(data);
    }

    function subscribe(topic: string, handler: var): void {
        handlers[topic] = handler;
    }

    function quit(discard: var): void {
        calls.push({
            "method": "quit",
            "params": discard
        });
    }
}
