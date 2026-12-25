pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Controls
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Services

Item {
    id: root

    readonly property real columnWidth: Style.fieldDefaultWidth * 3
    readonly property real tileWidth: Style.buttonHeightS
    readonly property real rowHeight: Style.minimumTouchTargetSize + Style.spacingXL

    signal newRequested
    signal openRequested
    signal settingsRequested

    function when(used: string): string {
        const date = new Date(used);
        if (isNaN(date.getTime()))
            return "";
        const today = new Date();
        const days = Math.round((new Date(today.getFullYear(), today.getMonth(), today.getDate()) - new Date(date.getFullYear(), date.getMonth(), date.getDate())) / 86400000);
        if (days <= 0)
            return I18n.tr("Today", "when a file was opened");
        if (days === 1)
            return I18n.tr("Yesterday", "when a file was opened");
        return date.toLocaleDateString(Qt.locale(), Locale.ShortFormat);
    }

    onVisibleChanged: {
        if (visible)
            Documents.refreshRecent();
    }
    Component.onCompleted: {
        if (visible && Backend.connected)
            Documents.refreshRecent();
    }

    Connections {
        target: Backend
        function onConnectedChanged() {
            if (Backend.connected && root.visible)
                Documents.refreshRecent();
        }
    }

    StyledText {
        id: heading

        anchors.left: list.left
        anchors.right: list.right
        anchors.rightMargin: settingsButton.width + Style.spacingM
        anchors.top: parent.top
        anchors.topMargin: Style.spacingL
        horizontalAlignment: Text.AlignLeft
        visible: list.count > 0
        text: I18n.tr("Recent", "heading over the files opened last")
        font.pixelSize: Style.fontSizeXLarge
        color: Style.onSurface
        Accessible.role: Accessible.Heading
    }

    DIconButton {
        id: settingsButton

        objectName: "start-settings"
        anchors.right: parent.right
        anchors.rightMargin: Style.spacingM
        anchors.verticalCenter: heading.verticalCenter
        focusPolicy: Qt.TabFocus
        iconSize: Style.iconSizeMedium
        width: buttonSize
        iconName: "settings"
        tooltipText: Shortcuts.hint(I18n.tr("Settings", "action"), "settings")
        onClicked: root.settingsRequested()
    }

    DListView {
        id: list

        objectName: "recentList"
        anchors.top: heading.bottom
        anchors.topMargin: Style.spacingM
        anchors.bottom: parent.bottom
        x: Math.round((root.width - width) / 2)
        // The side margins and the bar's bottom padding keep its thumb out of the window's resize edges, which are
        // Style.spacingS wide.
        width: Math.min(root.columnWidth, root.width - (Style.spacingM + Style.spacingS) * 2)
        ScrollBar.vertical.bottomPadding: Style.spacingS + Style.spacingXXS
        clip: true
        spacing: Style.groupedListGap
        bottomMargin: actions.height + Style.spacingXL * 2
        model: Documents.recent
        activeFocusOnTab: true
        currentIndex: -1

        delegate: DListItem {
            id: row

            required property int index
            required property var modelData
            // A file that is gone stays in reach, so it can be taken off the list.
            readonly property bool exists: modelData.exists ?? true
            readonly property color titleColor: exists ? contentColor : Style.onSurface_38
            readonly property color detailColor: exists ? supportingContentColor : Style.onSurface_38

            function openMenu(x: real, y: real): void {
                menu.path = modelData.path;
                const at = mapToItem(root, x, y);
                menu.openAt(at.x, at.y);
            }

            width: ListView.view.width
            implicitHeight: root.rowHeight
            firstInGroup: index === 0
            lastInGroup: index === list.count - 1
            pressFeedback: exists
            Accessible.name: modelData.title
            Accessible.description: exists ? folder.text : time.text
            onClicked: {
                if (exists)
                    Documents.openHere([modelData.path]);
            }
            onContextMenuRequested: (x, y) => openMenu(x, y)
            Keys.onPressed: event => {
                if (event.key !== Qt.Key_Menu && !(event.key === Qt.Key_F10 && event.modifiers & Qt.ShiftModifier))
                    return;
                event.accepted = true;
                openMenu(width / 2, height / 2);
            }

            Rectangle {
                id: tile

                anchors.left: parent.left
                anchors.leftMargin: Style.spacingL
                anchors.verticalCenter: parent.verticalCenter
                width: root.tileWidth
                height: Style.minimumTouchTargetSize
                radius: Style.cornerRadiusXS
                color: Style.surfaceContainerHighest

                DIcon {
                    anchors.centerIn: parent
                    name: "picture_as_pdf"
                    size: Style.iconSizeMedium
                    color: row.detailColor
                }
            }

            Column {
                anchors.left: tile.right
                anchors.leftMargin: Style.spacingL
                anchors.right: time.left
                anchors.rightMargin: Style.spacingM
                anchors.verticalCenter: parent.verticalCenter
                spacing: Style.spacingXXS

                StyledText {
                    width: parent.width
                    text: row.modelData.title
                    textFormat: Text.PlainText
                    font.pixelSize: Style.fontSizeMedium
                    color: row.titleColor
                    elide: Text.ElideMiddle
                    wrapMode: Text.NoWrap
                }

                StyledText {
                    id: folder

                    width: parent.width
                    text: AppPaths.shortenHome(row.modelData.folder)
                    textFormat: Text.PlainText
                    font.pixelSize: Style.fontSizeSmall
                    color: row.detailColor
                    elide: Text.ElideMiddle
                    wrapMode: Text.NoWrap
                }
            }

            StyledText {
                id: time

                anchors.right: parent.right
                anchors.rightMargin: Style.spacingL
                anchors.verticalCenter: parent.verticalCenter
                text: row.exists ? root.when(row.modelData.used) : I18n.tr("Not found", "a recent file that is gone")
                font.pixelSize: Style.fontSizeSmall
                color: row.detailColor
            }
        }
    }

    MessagePage {
        anchors.fill: parent
        anchors.bottomMargin: actions.height + Style.spacingXL
        visible: Documents.recentLoaded && list.count === 0
        iconName: "picture_as_pdf"
        title: I18n.tr("No recent files", "start page without files")
    }

    Row {
        id: actions

        anchors.horizontalCenter: parent.horizontalCenter
        anchors.bottom: parent.bottom
        anchors.bottomMargin: Style.spacingXL
        spacing: Style.spacingM

        DFab {
            colorRole: "secondaryContainer"
            iconName: "note_add"
            text: I18n.tr("New document", "action")
            onClicked: root.newRequested()
        }

        DFab {
            iconName: "folder_open"
            text: I18n.tr("Open", "action")
            onClicked: root.openRequested()
        }
    }

    DMenu {
        id: menu

        property string path: ""

        parent: root

        DMenuItem {
            iconName: "playlist_remove"
            text: I18n.tr("Remove from list", "action on a recent file")
            onClicked: {
                menu.close();
                Documents.removeRecent(menu.path);
            }
        }
    }
}
