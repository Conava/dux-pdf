pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets
import "StartLogic.js" as Logic

// The file read last: the page the user was on, and beside it the title, the progress and the button.
Entry {
    id: root

    property bool narrow: false
    // the preview's height, unless a wide page makes it lower
    property real previewGoal: 0
    property bool locked: false
    property string where: ""
    property string opened: ""
    property bool menuOpen: false

    signal removeRequested

    readonly property real pad: Style.spacingL
    readonly property real shape: Logic.shapeOf(modelData?.shape)
    // a wide page gets lower rather than take the room of the text and the button
    readonly property real fittedWidth: Math.max(0, Math.min(previewGoal * shape, width / 2, width - pad * 2 - Style.spacingL - button.implicitWidth))
    readonly property real previewWidth: Math.round(fittedWidth)
    readonly property real previewHeight: Math.round(fittedWidth / shape)
    // the taller of preview and text; the other one is centred on it
    readonly property real contentHeight: Math.max(previewHeight, details.height)
    readonly property string folderPath: AppPaths.shortenHome(modelData?.folder ?? "")
    readonly property string pathAndDate: exists && opened !== "" ? I18n.tr("%1, opened %2", "folder of a file, then when").arg(folderPath).arg(opened) : folderPath
    // a narrow card shortens the folder only, so a date that doesn't fit beside it gets its own line
    readonly property bool dateBelow: narrow && pathAndDate !== folderPath && detailMetrics.advanceWidth(pathAndDate) > folder.width
    readonly property bool hasBar: exists && !locked && (modelData?.page ?? 0) > 0
    readonly property color titleColor: exists ? Style.onSurface : Style.onSurface_38
    readonly property color detailColor: exists ? Style.onSurfaceVariant : Style.onSurface_38

    height: contentHeight + pad * 2
    radius: Style.cornerRadiusXL
    color: Style.chipSurface
    nameText: name
    Accessible.description: [opened, where].filter(text => text !== "").join(", ")

    // anchors, so the card is mirrored in right-to-left languages
    Preview {
        id: preview

        anchors.left: parent.left
        anchors.leftMargin: root.pad
        y: root.pad + Math.round((root.contentHeight - height) / 2)
        width: root.previewWidth
        height: root.previewHeight
        path: root.modelData?.path ?? ""
        read: true
        gone: !root.exists
        locked: root.locked
    }

    Column {
        id: details

        anchors.left: preview.right
        anchors.leftMargin: Style.spacingL
        anchors.right: parent.right
        anchors.rightMargin: root.pad
        y: root.pad + Math.round((root.contentHeight - height) / 2)
        spacing: Style.spacingM

        Column {
            id: heading

            width: parent.width
            spacing: Style.spacingXS

            StyledText {
                id: name

                anchors.left: parent.left
                width: parent.width - more.width - Style.spacingS
                text: root.modelData?.title ?? ""
                textFormat: Text.PlainText
                horizontalAlignment: Text.AlignLeft
                font.pixelSize: root.narrow ? Style.fontSizeLarge : Style.fontSizeXXLarge
                font.weight: root.narrow ? Style.fontWeightMedium : Style.fontWeight
                color: root.titleColor
                wrapMode: Text.Wrap
                maximumLineCount: 2
                elide: Text.ElideRight
            }

            StyledText {
                id: folder

                anchors.left: parent.left
                // a card that grew to fit its text has the folder level with the menu button
                width: parent.width - (details.y + y < more.y + more.height ? more.width + Style.spacingS : 0)
                text: root.dateBelow ? root.folderPath : root.pathAndDate
                textFormat: Text.PlainText
                horizontalAlignment: Text.AlignLeft
                font.pixelSize: Style.fontSizeSmall
                color: root.detailColor
                elide: Text.ElideMiddle
                wrapMode: Text.NoWrap
            }

            StyledText {
                anchors.left: parent.left
                visible: root.dateBelow
                text: I18n.tr("Opened %1", "when a file was opened, on its own line under its folder").arg(root.opened)
                textFormat: Text.PlainText
                font.pixelSize: Style.fontSizeSmall
                color: root.detailColor
            }

            FontMetrics {
                id: detailMetrics

                font: folder.font
            }
        }

        // the page, with the bar beside it, or below it in a narrow card
        Item {
            id: progress

            width: parent.width
            height: root.narrow && root.hasBar ? bar.y + bar.height : page.height
            visible: root.where !== ""

            StyledText {
                id: page

                anchors.left: parent.left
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
                readonly property real room: progress.width - (root.narrow ? 0 : page.width + Style.spacingM)

                anchors.left: root.narrow ? parent.left : page.right
                anchors.leftMargin: root.narrow ? 0 : Style.spacingM
                y: root.narrow ? page.height + Style.spacingS : Math.round((page.height - height) / 2)
                // the limit is only for a window across several screens
                width: Math.min(Style.spacingL * 100, room)
                height: Style.spacingXS
                visible: root.hasBar && width >= Style.spacingXL

                Rectangle {
                    id: done

                    anchors.left: parent.left
                    width: bar.share >= 1 ? bar.width : Math.max(Style.spacingXS, Math.round(bar.width * bar.share))
                    height: parent.height
                    radius: height / 2
                    color: Style.primary
                }

                Rectangle {
                    id: left

                    anchors.left: done.right
                    anchors.leftMargin: Style.spacingXS
                    anchors.right: parent.right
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
        }

        PillButton {
            id: button

            objectName: "start-continue"
            anchors.left: parent.left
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

    DActionButton {
        id: more

        objectName: "start-card-more"
        anchors.right: parent.right
        anchors.rightMargin: root.pad
        y: root.pad
        focusPolicy: Qt.TabFocus
        buttonSize: Style.buttonHeightXS
        iconSize: Style.iconSizeMedium
        iconName: "more_vert"
        tooltipText: I18n.tr("More actions", "button of a recent file")
        onClicked: root.menuRequested(x, y + height)
    }
}
