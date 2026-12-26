import QtQuick
import Quickshell
import qs.Services

ShellRoot {
    // singletons are made when something needs them
    readonly property bool connected: Backend.connected

    Connections {
        target: Backend
        function onShowRequested() {
            console.info("shown");
        }
        function onQuitRequested() {
            Backend.quit([]);
        }
    }
}
