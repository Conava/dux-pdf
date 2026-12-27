pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common

// DC.Host.cache. SessionData keeps the sidebar's width, the rest is not saved.
Singleton {
    id: root

    property var fileBrowserSettings: ({})
    property var sidebarWidths: stored()

    function stored(): var {
        return {
            "window": SessionData.sidebarWidth
        };
    }

    function saveCache(): void {
        SessionData.sidebarWidth = sidebarWidths.window ?? SessionData.defaultSidebarWidth;
        // the splitter's assignment ended the binding
        sidebarWidths = Qt.binding(root.stored);
    }
}
