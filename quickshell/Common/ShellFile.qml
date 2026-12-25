import QtQuick
import Quickshell

// A file the shell writes, in its "dms" folder or, before 2.0, "DankMaterialShell".
Scope {
    id: root

    required property string baseDir
    required property string name

    readonly property var object: current.found ? current.object : legacy.object

    WatchedFile {
        id: current

        folder: root.baseDir + "/dms"
        name: root.name
    }

    WatchedFile {
        id: legacy

        folder: root.baseDir + "/DankMaterialShell"
        name: root.name
    }
}
