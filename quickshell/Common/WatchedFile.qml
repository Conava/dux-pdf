import QtQuick
import Quickshell
import Quickshell.Io

// The object in a JSON file. It is there from the start and follows the file, also one that comes later.
Scope {
    id: root

    required property string folder
    required property string name
    property bool found: false
    // Null without the file. While it is damaged or far too large, this stays what it was before.
    property var object: null

    // The backend refuses a larger config.json as well.
    readonly property int maxLength: 4 << 20

    function read(): void {
        file.reload();
        file.text();
    }

    function parsed(text: string): var {
        if (text.length > maxLength)
            return null;
        try {
            const data = JSON.parse(text);
            return data && typeof data === "object" && !Array.isArray(data) ? data : null;
        } catch (e) {
            return null;
        }
    }

    Component.onCompleted: read()

    FileView {
        id: file

        path: root.folder + "/" + root.name
        preload: false
        blockAllReads: true
        watchChanges: true
        printErrors: false
        onFileChanged: root.read()
        onLoaded: {
            root.object = root.parsed(text()) ?? root.object;
            root.found = true;
        }
        onLoadFailed: {
            root.object = null;
            root.found = false;
        }
    }

    // FileView misses a folder created after it started watching, so the folder is watched too.
    FileView {
        path: root.found ? "" : root.folder
        preload: false
        watchChanges: true
        printErrors: false
        onFileChanged: root.read()
    }
}
