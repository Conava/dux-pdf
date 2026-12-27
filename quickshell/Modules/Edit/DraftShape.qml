pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Shapes
import qs.Common
import "EditLogic.js" as Logic

// As a cover it hides the one still in the page's picture by drawing the same shape in the color of the paper.
Item {
    id: root

    required property var annot
    property bool cover: false
    property string family: ""
    required property real toView
    // how far a drag moved it, which the tip of a callout doesn't follow
    property real movedX: 0
    property real movedY: 0

    readonly property color ink: cover ? AnnotationKinds.paper : annot.color || AnnotationKinds.ink
    // hides the soft edge of the line below as well
    readonly property real extra: cover ? 2 / toView : 0

    Loader {
        active: root.annot.kind === "ink"
        sourceComponent: Item {
            Repeater {
                model: Logic.pieces(root.annot.strokes ?? [])

                InkPiece {
                    required property var modelData

                    path: modelData
                    color: root.ink
                    lineWidth: (root.annot.width ?? 1) + root.extra
                    toView: root.toView
                }
            }
        }
    }

    Loader {
        x: root.annot.rect[0] * root.toView
        y: root.annot.rect[1] * root.toView
        active: root.annot.kind === "note"
        sourceComponent: Shape {
            id: bubble

            readonly property real unit: Math.min(root.annot.rect[2], root.annot.rect[3]) / Logic.noteSide * root.toView
            readonly property color writing: root.cover ? root.ink : AnnotationKinds.on(root.ink)

            preferredRendererType: Shape.CurveRenderer

            ShapePath {
                scale: Qt.size(bubble.unit, bubble.unit)
                strokeWidth: bubble.unit * (root.cover ? 2 : 1)
                strokeColor: root.cover ? root.ink : Qt.rgba(root.ink.r * 0.6, root.ink.g * 0.6, root.ink.b * 0.6, 1)
                fillColor: root.ink

                PathSvg {
                    path: "M0.5 19.5V4.5A4 4 0 0 1 4.5 0.5H15.5A4 4 0 0 1 19.5 4.5V15.5A4 4 0 0 1 15.5 19.5Z"
                }
            }

            ShapePath {
                scale: Qt.size(bubble.unit, bubble.unit)
                strokeWidth: bubble.unit * 1.5
                strokeColor: bubble.writing
                fillColor: "transparent"
                capStyle: ShapePath.RoundCap

                PathSvg {
                    path: "M5 6H15M5 10H15M5 14H11"
                }
            }
        }
    }

    Loader {
        x: -root.movedX * root.toView
        y: -root.movedY * root.toView
        active: (root.annot.callout ?? []).length > 0
        sourceComponent: Callout {
            readonly property var rect: root.annot.rect

            annot: root.annot
            box: [rect[0] + root.movedX, rect[1] + root.movedY, rect[2], rect[3]]
            asDrawn: root.cover
            color: root.cover ? root.ink : root.annot.borderColor
            fill: root.cover ? root.ink : root.annot.endingFill || "transparent"
            lineWidth: (root.annot.border || 1) + root.extra
            toView: root.toView
        }
    }

    Loader {
        x: root.annot.rect[0] * root.toView
        y: root.annot.rect[1] * root.toView
        width: root.annot.rect[2] * root.toView
        height: root.annot.rect[3] * root.toView
        active: root.annot.kind === "textbox"
        sourceComponent: root.cover ? blank : writing
    }

    component Frame: BoxFrame {
        readonly property var look: Logic.lookOf(root.annot)

        fill: look.fill
        lineColor: look.borderColor ?? "transparent"
        lineWidth: look.border
        corners: look.radius
        dash: root.annot.dash ?? []
        cloud: root.annot.cloud ?? 0
        padding: Logic.frameReach(root.annot) > 0 ? root.annot.padding ?? Logic.boxPadding : 0
        toView: root.toView
    }

    Component {
        id: blank

        Item {
            Frame {
                cover: true
            }
        }
    }

    Component {
        id: writing

        Item {
            id: box

            Frame {}

            BoxText {
                areaWidth: box.width
                areaHeight: box.height
                turns: root.annot.turns ?? 0
                text: root.annot.text
                fontSize: root.annot.fontSize || Logic.usualFontSize
                family: root.family
                ink: root.ink
                toView: root.toView
            }
        }
    }
}
