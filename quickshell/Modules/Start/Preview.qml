pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Shapes
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Services

// One page of a file that isn't open, or what stands in for it. The size of the item never depends on the picture.
Item {
    id: root

    property string path: ""
    property bool read: false
    property bool gone: false
    property bool locked: false

    readonly property var picture: gone || locked ? null : (Previews.pictures[Previews.key(path, read)] ?? null)
    readonly property bool shown: image.status === Image.Ready && image.opacity === 1
    // document content, the same in both themes
    readonly property color paper: "#ffffff"

    ElevationShadow {
        anchors.fill: sheet
        visible: !root.gone && !root.shown
        level: Style.elevationLevel1
        targetColor: Style.surfaceContainerHighest
        targetRadius: Style.cornerRadiusXS
    }

    Item {
        id: sheet

        anchors.fill: parent
    }

    Rectangle {
        anchors.fill: parent
        visible: !root.gone && !root.shown
        radius: Style.cornerRadiusXS
        color: Style.surfaceContainerHighest
    }

    Shape {
        anchors.fill: parent
        visible: root.gone
        preferredRendererType: Shape.CurveRenderer

        ShapePath {
            strokeColor: Style.outline
            strokeWidth: Style.outlineWidth
            strokeStyle: ShapePath.DashLine
            dashPattern: [Style.spacingXS, Style.spacingXXS]
            fillColor: "transparent"

            PathRectangle {
                x: Style.outlineWidth / 2
                y: Style.outlineWidth / 2
                width: root.width - Style.outlineWidth
                height: root.height - Style.outlineWidth
                radius: Style.cornerRadiusXS
            }
        }
    }

    DIcon {
        anchors.centerIn: parent
        visible: !root.shown
        name: root.gone ? "broken_image" : (root.locked ? "lock" : "picture_as_pdf")
        filled: true
        size: Math.min(Style.minimumTouchTargetSize, Math.round(root.width * 0.4))
        color: root.gone ? Style.onSurface_38 : Style.onSurfaceVariant
    }

    ElevationShadow {
        anchors.fill: page
        visible: page.visible
        opacity: image.opacity
        level: Style.elevationLevel1
        targetColor: root.paper
        targetRadius: Style.cornerRadiusXS
    }

    Rectangle {
        id: page

        anchors.centerIn: parent
        width: image.paintedWidth
        height: image.paintedHeight
        visible: image.status === Image.Ready
        opacity: image.opacity
        radius: Style.cornerRadiusXXS
        color: root.paper
    }

    Image {
        id: image

        anchors.fill: parent
        source: root.picture?.file ? "file://" + root.picture.file : ""
        fillMode: Image.PreserveAspectFit
        asynchronous: true
        cache: false
        retainWhileLoading: true
        smooth: true
        mipmap: true
        opacity: status === Image.Ready ? 1 : 0

        Behavior on opacity {
            enabled: !Style.reduceMotion
            DAnim {
                duration: Style.expressiveDurations.expressiveEffects
                easing.bezierCurve: Style.expressiveCurves.expressiveEffects
            }
        }
    }
}
