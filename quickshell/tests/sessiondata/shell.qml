import QtQuick
import Quickshell
import Quickshell.Io
import qs.Common

ShellRoot {
    FileView {
        id: other

        path: AppPaths.sessionFile
        blockWrites: true
    }

    Timer {
        interval: 50
        running: true
        onTriggered: {
            console.info(`start ${SessionData.sidebarWidth} ${SessionData.toolColor("draw")} ${SessionData.pageGridSize}`);
            other.setText(Quickshell.env("OTHER"));
            SessionData.windowWidth = 900;
            SessionData.setToolColor("draw", "#111111");
            SessionData.flush();
            SessionData.windowHeight = 700;
            SessionData.flush();
            Qt.quit();
        }
    }
}
