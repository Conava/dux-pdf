pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell

Singleton {
    id: root

    property string message: ""
    property string actionLabel: ""
    property var action: null
    property bool active: false

    function show(msg, opts) {
        message = msg;
        actionLabel = opts?.actionLabel || "";
        action = typeof opts?.action === "function" ? opts.action : null;
        active = true;
        timer.interval = opts?.duration || (actionLabel !== "" ? 10000 : 4000);
        timer.restart();
    }

    function dismiss() {
        timer.stop();
        active = false;
        action = null;
    }

    function runAction() {
        const pending = action;
        dismiss();
        pending?.();
    }

    readonly property Timer _timer: Timer {
        id: timer
        onTriggered: root.dismiss()
    }
}
