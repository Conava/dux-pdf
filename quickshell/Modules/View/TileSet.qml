pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Services

// An older set keeps the tiles it has and stretches them to the page until the current one is complete.
Item {
    id: root

    required property var view
    required property string pageId
    // "scale@revision"
    required property string modelData
    required property bool current

    readonly property real scaleDrawn: Number(modelData.split("@")[0])
    readonly property int rev: Number(modelData.split("@")[1])
    readonly property real stretch: view.geometry.scale / scaleDrawn / view.pixelRatio
    readonly property var needed: current ? view.tilesByPage[pageId] ?? [] : null
    property var tiles: []
    property int missing: 0
    readonly property bool complete: missing === 0

    function count() {
        let n = 0;
        for (let i = 0; i < images.count; i++) {
            if (!((images.itemAt(i) as PageImage)?.settled))
                n++;
        }
        missing = n;
    }

    onNeededChanged: {
        if (needed)
            tiles = needed;
    }

    Repeater {
        id: images

        model: ScriptModel {
            values: root.tiles
        }

        onItemAdded: root.count()
        onItemRemoved: Qt.callLater(root.count)

        PageImage {
            required property string modelData
            readonly property var cell: modelData.split(",")
            // root is null for a moment while the set is destroyed.
            readonly property int side: root?.view.document?.tilePx ?? 1024

            key: root ? Tiles.tileKey(root.view.document?.docId ?? "", root.pageId, root.rev, root.scaleDrawn, cell[0], cell[1]) : ""
            x: cell[0] * side * root.stretch
            y: cell[1] * side * root.stretch
            width: sourceSize.width * root.stretch
            height: sourceSize.height * root.stretch
            onSettledChanged: root.count()
        }
    }
}
