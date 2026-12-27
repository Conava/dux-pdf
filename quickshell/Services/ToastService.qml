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
    // how far what the message is about got, from 0 to 1, or -1
    property real progress: -1
    property var seen: null

    function show(msg, opts) {
        message = msg;
        actionLabel = opts?.actionLabel || "";
        action = typeof opts?.action === "function" ? opts.action : null;
        seen = typeof opts?.seen === "function" ? opts.seen : null;
        progress = opts?.progress ?? -1;
        active = true;
        timer.interval = opts?.duration || (actionLabel !== "" ? 10000 : 4000);
        timer.restart();
    }

    function dismiss() {
        timer.stop();
        active = false;
        action = null;
        seen = null;
    }

    // A toast with its button is on screen.
    function actionShown() {
        const pending = seen;
        seen = null;
        pending?.();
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
