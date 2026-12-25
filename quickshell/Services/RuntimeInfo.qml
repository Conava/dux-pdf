pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell

// The Qt runtime the window runs on. Without dux-qt-runtime it is plain Quickshell, which has no library path.
Singleton {
    readonly property string library: value("LIBRARY")
    readonly property string name: library !== "" ? "dux-qt-runtime" : "Quickshell"
    readonly property string version: value("VERSION") || Qt.application.version

    // The launcher sets these for the process it starts; another one may have inherited them.
    function value(field: string): string {
        return Quickshell.env("QTRUNTIME_PID") === String(Quickshell.processId) ? Quickshell.env("QTRUNTIME_" + field) || "" : "";
    }
}
