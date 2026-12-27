pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Modules.Forms
import qs.Services

Item {
    id: root

    required property var view
    required property string pageId

    readonly property color paper: "#ffffff"
    readonly property int index: view.indexById[pageId] ?? -1
    readonly property int rev: view.document?.pages[index]?.[3] ?? 0
    readonly property var geometry: view.geometry
    readonly property string currentSet: `${view.tileScale}@${rev}`
    // the current set last, before it the one shown until it is complete
    property var sets: []
    readonly property bool shown: standIn.status === Image.Ready

    function setOf(name) {
        for (let i = 0; i < tileSets.count; i++) {
            const item = tileSets.itemAt(i) as TileSet;
            if (item?.modelData === name)
                return item;
        }
        return null;
    }

    // with everything that is asked for in view
    function isDrawn() {
        const asked = view.tilesByPage[pageId];
        return standIn.failed || asked !== undefined && setOf(currentSet)?.tiles === asked && setOf(currentSet).complete;
    }

    function updateSets() {
        if (sets[sets.length - 1] === currentSet)
            return;
        const last = sets[sets.length - 1];
        const older = setOf(last)?.complete ? last : sets[0];
        sets = older && older !== currentSet ? [older, currentSet] : [currentSet];
    }

    function dropOlder() {
        if (sets.length > 1 && setOf(currentSet)?.complete)
            sets = [currentSet];
    }

    visible: index >= 0
    x: visible ? (geometry.lefts[index] - view.scrollX) / view.pixelRatio : 0
    y: visible ? (geometry.tops[index] - view.scrollY) / view.pixelRatio : 0
    width: visible ? geometry.widths[index] / view.pixelRatio : 0
    height: visible ? geometry.heights[index] / view.pixelRatio : 0

    onCurrentSetChanged: updateSets()
    Component.onCompleted: updateSets()

    // the fields take their part of the page from here, to tint it
    Item {
        id: printed

        anchors.fill: parent

        Rectangle {
            anchors.fill: parent
            color: root.paper
        }

        PageImage {
            id: standIn

            anchors.fill: parent
            key: Tiles.fitKey(root.view.document?.docId ?? "", root.pageId, root.rev, root.view.standInWidth)
        }

        Repeater {
            id: tileSets

            model: ScriptModel {
                values: root.sets
            }

            TileSet {
                anchors.fill: parent
                view: root.view
                pageId: root.pageId
                current: modelData === root.currentSet
                onCompleteChanged: Qt.callLater(root.dropOlder)
            }
        }

        StyledText {
            anchors.centerIn: parent
            width: parent.width - 2 * Style.spacingL
            visible: standIn.failed
            text: I18n.tr("Can't show this page", "shown in place of a page that can't be drawn")
            color: Style.outline
            horizontalAlignment: Text.AlignHCenter
            wrapMode: Text.Wrap
        }

        ReadOverlay {
            id: reading

            anchors.fill: parent
            view: root.view
            pageId: root.pageId
        }
    }

    FormLayer {
        anchors.fill: parent
        view: root.view
        pageId: root.pageId
        reader: reading
        picture: printed
    }

    EditOverlay {
        anchors.fill: parent
        view: root.view
        pageId: root.pageId
    }
}
