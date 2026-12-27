pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.DCommon.Common
import qs.Modules.Edit
import "EditLogic.js" as Logic

Item {
    id: root

    required property string pageId
    required property bool current
    required property real toView
    required property color selectionColor

    readonly property var drafts: EditState.drafts.filter(draft => draft.page === pageId)
    readonly property var held: EditState.held?.page === pageId ? EditState.held : null
    readonly property string family: EditState.layout.family

    property int laid: 0
    property string tail: ""

    function lay(drawing: var, path: string): void {
        lines.append({
            "key": drawing.key,
            "path": path,
            "lineColor": drawing.color,
            "lineWidth": drawing.width
        });
    }

    function loose(): var {
        const all = EditState.refused.filter(item => item.kind === "drawing" && item.document === EditState.document).map(item => item.drawing);
        return all.concat(EditState.drawing ?? []).filter(drawing => drawing.page === pageId);
    }

    function layAll(): void {
        const all = loose();
        for (let i = lines.count - 1; i >= 0; i--) {
            if (all.some(drawing => drawing.key === lines.get(i).key))
                lines.remove(i);
        }
        for (const drawing of all) {
            for (const path of Logic.pieces(drawing.strokes))
                lay(drawing, path);
        }
    }

    function sweepLines(): void {
        const all = loose();
        for (let i = lines.count - 1; i >= 0; i--) {
            const key = lines.get(i).key;
            if (EditState.growing?.key !== key && !all.some(drawing => drawing.key === key) && !drafts.some(draft => draft.key === key))
                lines.remove(i);
        }
    }

    onDraftsChanged: tidying.restart()
    Component.onCompleted: layAll()

    ListModel {
        id: lines
    }

    // Once all changes of this step are made. Unlike Qt.callLater it ends with the page.
    Timer {
        id: tidying

        interval: 0
        onTriggered: root.sweepLines()
    }

    Connections {
        target: EditState
        function onDrawingChanged() {
            tidying.restart();
        }
        function onRefusedChanged() {
            tidying.restart();
        }
        function onDrawingReturned() {
            root.layAll();
        }
        function onStrokeJoined(key) {
            for (let i = lines.count - 1; i >= 0; i--) {
                if (lines.get(i).key === key)
                    lines.setProperty(i, "key", EditState.drawing.key);
            }
        }
    }

    Connections {
        target: EditState
        enabled: EditState.growing?.page === root.pageId
        function onStrokeStarted() {
            root.laid = 0;
            root.tail = Logic.strokePath(EditState.stroke, 0, 0);
        }
        function onStrokeGrew() {
            const last = EditState.stroke.length / 2 - 1;
            // the end of a line still bends with the next point
            if (last - root.laid > Logic.pieceLength) {
                root.lay(EditState.growing, Logic.strokePath(EditState.stroke, root.laid, last - 2));
                root.laid = last - 2;
            }
            root.tail = Logic.strokePath(EditState.stroke, root.laid, last);
        }
        function onStrokeEnded() {
            root.lay(EditState.growing, root.tail);
            root.tail = "";
        }
    }

    component Wipe: Item {
        id: wipe

        required property var quads
        property real remaining: 1

        signal gone

        function start(): void {
            if (Style.reduceMotion)
                gone();
            else
                sweep.start();
        }

        Repeater {
            model: wipe.quads

            Item {
                required property var modelData
                readonly property real reach: Math.hypot(modelData[2] - modelData[0], modelData[3] - modelData[1]) * root.toView

                x: modelData[0] * root.toView
                y: modelData[1] * root.toView
                width: reach
                height: Math.hypot(modelData[4] - modelData[0], modelData[5] - modelData[1]) * root.toView
                rotation: Math.atan2(modelData[3] - modelData[1], modelData[2] - modelData[0]) * 180 / Math.PI
                transformOrigin: Item.TopLeft

                Rectangle {
                    anchors.right: parent.right
                    width: parent.width * wipe.remaining
                    height: parent.height
                    color: root.selectionColor
                }
            }
        }

        DAnim {
            id: sweep

            target: wipe
            property: "remaining"
            to: 0
            duration: Style.expressiveDurations.normal
            easing.bezierCurve: Style.expressiveCurves.emphasizedDecel
            onFinished: wipe.gone()
        }
    }

    Repeater {
        model: ScriptModel {
            values: root.drafts
        }

        Item {
            id: draft

            required property var modelData
            readonly property bool over: root.current && EditState.settled[modelData.key] === true

            function leave(): void {
                if (!over)
                    return;
                if (wipe.item)
                    (wipe.item as Wipe).start();
                else
                    EditState.drop(modelData.key);
            }

            onOverChanged: Qt.callLater(leave)

            Loader {
                active: draft.modelData.kind === "annot" && (draft.modelData.cover ?? null) !== null
                sourceComponent: DraftShape {
                    annot: draft.modelData.cover
                    cover: true
                    toView: root.toView
                }
            }

            Loader {
                active: draft.modelData.kind === "annot"
                sourceComponent: DraftShape {
                    annot: draft.modelData.annot
                    family: root.family
                    toView: root.toView
                }
            }

            Loader {
                id: wipe

                active: draft.modelData.kind === "wipe"
                sourceComponent: Wipe {
                    quads: draft.modelData.quads
                    onGone: EditState.drop(draft.modelData.key)
                }
            }
        }
    }

    Repeater {
        model: lines

        InkPiece {
            required path
            required property string lineColor
            required lineWidth

            color: lineColor
            toView: root.toView
        }
    }

    InkPiece {
        visible: root.tail !== ""
        path: root.tail
        color: EditState.growing?.color ?? "transparent"
        lineWidth: EditState.growing?.width ?? 1
        toView: root.toView
    }

    Loader {
        active: root.held !== null
        sourceComponent: Item {
            DraftShape {
                annot: root.held
                cover: true
                toView: root.toView
            }

            DraftShape {
                x: movedX * root.toView
                y: movedY * root.toView
                movedX: EditState.heldBox ? 0 : EditState.heldX
                movedY: EditState.heldBox ? 0 : EditState.heldY
                annot: EditState.heldBox ? Object.assign({}, root.held, {
                    "rect": EditState.heldBox
                }) : root.held
                family: root.family
                toView: root.toView
            }
        }
    }
}
