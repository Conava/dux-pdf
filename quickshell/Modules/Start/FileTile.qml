pragma ComponentBehavior: Bound

import QtQuick
import qs.DCommon.Common
import qs.DCommon.Widgets

// A file in the grid: its first page, with the name and the caption below or beside it.
Entry {
    id: root

    property real previewWidth: 0
    property real previewHeight: 0
    // a lone narrow page has its caption beside it, so the row has no hole
    property bool beside: false
    property real rowWidth: 0
    property real pad: 0
    property bool locked: false
    property string caption: ""
    property bool menuOpen: false

    readonly property color titleColor: exists ? Style.onSurface : Style.onSurface_38
    readonly property color detailColor: exists ? Style.onSurfaceVariant : Style.onSurface_38

    width: beside ? rowWidth : previewWidth + pad * 2
    height: pad * 2 + (beside ? previewHeight : previewHeight + Style.spacingS + captions.height)
    radius: hovering ? Style.cornerRadiusL : Style.cornerRadiusM
    nameText: name
    Accessible.description: caption

    Preview {
        id: preview

        x: root.pad
        y: root.pad
        width: root.previewWidth
        height: root.previewHeight
        path: root.modelData?.path ?? ""
        gone: !root.exists
        locked: root.locked
    }

    Column {
        id: captions

        x: root.beside ? preview.x + preview.width + Style.spacingL : root.pad
        y: root.beside ? root.pad + Math.round((preview.height - height) / 2) : preview.y + preview.height + Style.spacingS
        width: root.width - x - root.pad

        StyledText {
            id: name

            width: parent.width
            text: root.modelData?.title ?? ""
            textFormat: Text.PlainText
            horizontalAlignment: Text.AlignLeft
            font.pixelSize: Style.fontSizeMedium
            color: root.titleColor
            elide: Text.ElideMiddle
            wrapMode: Text.NoWrap
        }

        StyledText {
            width: parent.width
            text: root.caption
            textFormat: Text.PlainText
            horizontalAlignment: Text.AlignLeft
            font.pixelSize: Style.fontSizeSmall
            font.features: ({
                    "tnum": 1
                })
            color: root.detailColor
            elide: Text.ElideRight
            wrapMode: Text.NoWrap
        }
    }

    DActionButton {
        objectName: "start-more"
        anchors.right: parent.right
        anchors.rightMargin: Style.spacingM
        anchors.top: parent.top
        anchors.topMargin: Style.spacingM
        focusPolicy: Qt.NoFocus
        buttonSize: Style.buttonHeightXS
        backgroundColor: Style.secondaryContainer
        iconColor: Style.onSecondaryContainer
        iconName: "more_vert"
        tooltipText: I18n.tr("More actions", "button of a recent file")
        visible: opacity > 0
        opacity: root.hovering || root.visualFocus || root.menuOpen ? 1 : 0
        onClicked: root.menuRequested(x, y + height)

        Behavior on opacity {
            enabled: !Style.reduceMotion
            DAnim {
                duration: Style.expressiveDurations.expressiveFastEffects
                easing.bezierCurve: Style.expressiveCurves.expressiveFastEffects
            }
        }
    }
}
