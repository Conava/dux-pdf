pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets
import "StartLogic.js" as Logic

// The file read last: the page the user was on, and beside it a text column of exactly the preview's height.
Entry {
    id: root

    property bool narrow: false
    property bool locked: false
    property string where: ""
    property string opened: ""
    property bool menuOpen: false

    signal removeRequested

    readonly property real pad: Style.spacingL
    readonly property real shape: Logic.shapeOf(modelData?.shape)
    // the preview fits into this
    readonly property real maxPreviewWidth: narrow ? Style.spacingL * 8 : Style.spacingL * 16
    readonly property real maxPreviewHeight: narrow ? Style.spacingL * 8 : Style.minimumTouchTargetSize * 3
    readonly property real previewWidth: Math.min(maxPreviewWidth, maxPreviewHeight * shape)
    readonly property real previewHeight: previewWidth / shape
    // a wide page leaves a narrow window no room for the page row beside it
    readonly property bool below: narrow && shape > 1
    readonly property real textLeft: pad + Math.round(previewWidth) + Style.spacingL
    readonly property real bottomEdge: pad + Math.round(previewHeight)
    readonly property bool hasBar: exists && !locked && (modelData?.page ?? 0) > 0
    readonly property color titleColor: exists ? Style.onSurface : Style.onSurface_38
    readonly property color detailColor: exists ? Style.onSurfaceVariant : Style.onSurface_38
    // the space around the glyph of the menu button, so that its dots end on the padding
    readonly property real dotsRight: (more.width - more.iconSize * 2 / 12) / 2
    readonly property real dotsTop: (more.height - more.iconSize * 2 / 3) / 2

    height: (narrow ? button.y + button.height : bottomEdge) + pad
    radius: Style.cornerRadiusXL
    color: Style.cardSurface
    nameText: name
    Accessible.description: [opened, where].filter(text => text !== "").join(", ")

    Preview {
        x: root.pad
        y: root.pad
        width: Math.round(root.previewWidth)
        height: Math.round(root.previewHeight)
        path: root.modelData?.path ?? ""
        read: true
        gone: !root.exists
        locked: root.locked
    }

    TextMetrics {
        id: capital

        font: name.font
        text: "H"
    }

    StyledText {
        id: name

        x: root.textLeft
        // its capital letters begin where the preview does
        y: root.pad - Math.round(baselineOffset + capital.tightBoundingRect.y)
        width: root.width - x - root.pad - Style.spacingXL
        text: root.modelData?.title ?? ""
        textFormat: Text.PlainText
        horizontalAlignment: Text.AlignLeft
        font.pixelSize: root.narrow ? Style.fontSizeLarge : Style.fontSizeXLarge
        font.weight: root.narrow ? Style.fontWeightMedium : Style.fontWeight
        color: root.titleColor
        wrapMode: Text.Wrap
        maximumLineCount: 2
        elide: Text.ElideRight
    }

    StyledText {
        id: folder

        x: root.textLeft
        y: name.y + name.height + Style.spacingS
        width: root.width - x - root.pad
        text: {
            const path = AppPaths.shortenHome(root.modelData?.folder ?? "");
            return root.exists && root.opened !== "" ? I18n.tr("%1, opened %2", "folder of a file, then when").arg(path).arg(root.opened) : path;
        }
        textFormat: Text.PlainText
        horizontalAlignment: Text.AlignLeft
        font.pixelSize: Style.fontSizeSmall
        color: root.detailColor
        elide: Text.ElideMiddle
        wrapMode: Text.NoWrap
    }

    DActionButton {
        id: more

        objectName: "start-card-more"
        x: root.width - root.pad - width + root.dotsRight
        y: root.pad - root.dotsTop
        focusPolicy: Qt.TabFocus
        buttonSize: Style.buttonHeightXS
        iconSize: Style.iconSizeMedium
        iconName: "more_vert"
        tooltipText: I18n.tr("More actions", "button of a recent file")
        onClicked: root.menuRequested(x, y + height)
    }

    StyledText {
        id: page

        x: root.below ? root.pad : root.textLeft
        // Narrow, it stands on the preview's lower edge or below it, else beside the button.
        y: root.below ? root.bottomEdge + Style.spacingS + Math.round((Style.spacingXL - height) / 2) : (root.narrow ? root.bottomEdge - Math.round(baselineOffset) : button.y + Math.round((button.height - height) / 2))
        text: root.where
        textFormat: Text.PlainText
        font.pixelSize: Style.fontSizeSmall
        font.features: ({
                "tnum": 1
            })
        color: root.detailColor
    }

    Item {
        id: bar

        readonly property real share: root.hasBar ? root.modelData.page / root.modelData.pages : 0
        readonly property real room: (root.narrow ? root.width - root.pad : button.x - Style.spacingL) - x

        x: page.x + page.width + Style.spacingM
        y: page.y + Math.round((page.height - height) / 2)
        width: Math.min(Style.spacingL * 10, room)
        height: Style.spacingXS
        visible: root.hasBar && width >= Style.spacingXL

        Rectangle {
            id: done

            width: bar.share >= 1 ? bar.width : Math.max(Style.spacingXS, Math.round(bar.width * bar.share))
            height: parent.height
            radius: height / 2
            color: Style.primary
        }

        Rectangle {
            id: left

            x: done.width + Style.spacingXS
            width: Math.max(0, bar.width - x)
            height: parent.height
            visible: width > 0
            radius: height / 2
            color: Style.secondaryContainer

            Rectangle {
                anchors.right: parent.right
                width: Math.min(parent.width, parent.height)
                height: parent.height
                radius: height / 2
                color: Style.primary
            }
        }
    }

    PillButton {
        id: button

        objectName: "start-continue"
        x: root.width - root.pad - width
        y: root.below ? root.bottomEdge + Style.spacingS + Style.spacingXL + Style.spacingL : (root.narrow ? root.bottomEdge + Style.spacingL : root.bottomEdge - height)
        filled: root.exists
        text: {
            if (!root.exists)
                return I18n.tr("Remove from list", "action on a recent file");
            return root.locked ? I18n.tr("Open", "action") : I18n.tr("Continue reading", "button for the file read last");
        }
        onClicked: {
            if (root.exists)
                root.clicked();
            else
                root.removeRequested();
        }
    }
}
