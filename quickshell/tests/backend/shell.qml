import QtQuick
import Quickshell
import qs.Services

ShellRoot {
    // singletons are made when something needs them
    readonly property bool connected: Backend.connected

    Component.onCompleted: {
        Backend.patience = 3600000;
        Backend.subscribe("test", data => {
            Backend.patience = data.patience;
            probe.n = data.n;
            probe.interval = 4 * data.patience;
            probe.restart();
        });
    }

    Timer {
        id: probe

        property int n: 0

        onTriggered: console.info(`still here ${n}`)
    }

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
