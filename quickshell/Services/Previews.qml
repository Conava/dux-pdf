pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Services

// The pictures of the files on the start page. The backend makes those that were asked for last, one after the other.
Singleton {
    id: root

    // by key(), each {file, w, h} or {error}; replaced as a whole, so bindings follow
    property var pictures: ({})
    property var wanted: []
    property int height: 0
    // goes on growing over a hot reload, which the backend survives
    property real lastSeq: Date.now()

    function key(path: string, read: bool): string {
        return (read ? "1" : "0") + path;
    }

    // Replaces everything that is wanted, the most important first: files holds {path, read}. None stops the work.
    function want(files: var, pixels: int): void {
        if (JSON.stringify(files) === JSON.stringify(wanted) && pixels === height)
            return;
        wanted = files;
        height = pixels;
        send();
    }

    // Something was removed from a file for good, so no picture stays. What is in view is made anew.
    function forget(): void {
        pictures = ({});
        send();
    }

    function send(): void {
        if (Backend.connected)
            Backend.call("preview.set", {
                "seq": ++lastSeq,
                "height": height,
                "files": wanted
            }, null);
    }

    Connections {
        target: Backend
        function onConnectedChanged() {
            if (Backend.connected && root.wanted.length > 0)
                root.send();
        }
    }

    Component.onCompleted: Backend.subscribe("previews", event => {
        if (event.forgotten) {
            forget();
            return;
        }
        const next = Object.assign({}, pictures);
        next[key(event.path, event.read === true)] = event;
        pictures = next;
    })
}
