pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Controls
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Modules.Start
import qs.Services
import "Start/StartLogic.js" as Logic

Item {
    id: root

    // the file opened last has the card, the others the grid
    readonly property var recent: Documents.recent
    readonly property var earlier: recent.slice(1)
    readonly property real narrowWidth: 640
    readonly property bool narrow: width <= narrowWidth
    readonly property real side: narrow ? Style.spacingL : Style.spacingXL
    // the space around a preview in the grid, which its hover surface takes beyond the edges of the page
    readonly property real tilePad: Style.spacingS
    // as high as the highest preview, the card's; the backend makes none above 640
    readonly property int previewPixels: Math.min(640, Math.round(cardPreviewMax * (Window.window?.devicePixelRatio ?? Screen.devicePixelRatio)))
    // what the grid's rows aim for, and the card's preview without a grid
    readonly property real rowTarget: grid.width < 560 ? 190 : 224
    readonly property var rows: Logic.justify(earlier.map(item => Logic.shapeOf(item.shape)), grid.width, rowTarget, {
        "gap": Style.spacingS,
        "pad": tilePad,
        "beside": 160,
        "narrow": 560
    })
    // The card's preview is a fifth higher than the first row, up to cardPreviewMax. A narrow window has no room for
    // that, and just above it the extra grows with the width, so the card doesn't jump.
    readonly property real firstRow: rows[0]?.height ?? rowTarget
    readonly property real cardPreviewMax: 300
    readonly property real cardPreview: firstRow + Math.max(0, Math.min(firstRow * 0.2, cardPreviewMax - firstRow, width - narrowWidth))
    // the one entry that Tab reaches
    property int current: 0

    signal newRequested
    signal openRequested
    signal settingsRequested

    function dateText(used: string, inSentence: bool): string {
        const date = new Date(used);
        if (isNaN(date.getTime()))
            return "";
        const now = new Date();
        const days = Logic.daysAgo(date, now);
        if (days === 0)
            return inSentence ? I18n.tr("today", "when a file was opened, within a sentence") : I18n.tr("Today", "when a file was opened");
        if (days === 1)
            return inSentence ? I18n.tr("yesterday", "when a file was opened, within a sentence") : I18n.tr("Yesterday", "when a file was opened");
        return date.toLocaleDateString(Qt.locale(), date.getFullYear() === now.getFullYear() ? "d MMM" : "d MMM yyyy");
    }

    function lockedOf(item: var, read: bool): bool {
        return (item?.locked ?? false) || Previews.pictures[Previews.key(item?.path ?? "", read)]?.error === "PASSWORD";
    }

    // The page the file is at, or why it can't be shown; empty when nothing is known.
    function whereText(item: var, locked: bool): string {
        if (!(item?.exists ?? true))
            return I18n.tr("Not found", "a recent file that is gone");
        if (locked)
            return I18n.tr("Protected", "a recent file with a password");
        return item?.page && item.pages ? I18n.tr("Page %1 of %2", "the page read last").arg(item.page).arg(item.pages) : "";
    }

    function captionText(item: var, locked: bool): string {
        const where = whereText(item, locked);
        if (!(item?.exists ?? true))
            return where;
        const date = dateText(item?.used ?? "", where !== "");
        return where === "" || date === "" ? where || date : I18n.tr("%1, %2", "page or state of a file, then when it was opened").arg(where).arg(date);
    }

    // the card and the tiles, in reading order
    function entries(): var {
        const found = recent.length > 0 ? [card] : [];
        for (const row of grid.children) {
            for (const child of row.children) {
                const tile = child as FileTile;
                if (tile)
                    found.push(tile);
            }
        }
        return found;
    }

    function move(from: Entry, way: string): void {
        const all = entries();
        const rects = all.map(entry => (entry as Entry).mapToItem(column, 0, 0, (entry as Entry).width, (entry as Entry).height));
        const to = all[Logic.neighbour(rects, all.indexOf(from), way)] as Entry;
        current = all.indexOf(to);
        to.forceActiveFocus(Qt.TabFocusReason);
        const at = to.mapToItem(column, 0, 0);
        if (at.y < flick.contentY)
            flick.contentY = Math.max(0, at.y - Style.spacingS);
        else if (at.y + to.height > flick.contentY + flick.height)
            flick.contentY = at.y + to.height - flick.height + Style.spacingS;
    }

    function openMenu(entry: Entry, x: real, y: real): void {
        menu.path = entry.modelData.path;
        menu.exists = entry.exists;
        const at = entry.mapToItem(root, x, y);
        menu.openAt(at.x, at.y);
    }

    // Previews are made for what is in view, and for nothing while the page isn't shown.
    function wantPreviews(): void {
        const files = [];
        if (visible) {
            for (const [index, found] of entries().entries()) {
                const entry = found as Entry;
                const top = entry.mapToItem(column, 0, 0).y;
                const item = entry.modelData;
                if (top >= flick.contentY + flick.height || top + entry.height <= flick.contentY || !item?.exists || item.locked)
                    continue;
                files.push({
                    "path": item.path,
                    "read": index === 0
                });
            }
        }
        Previews.want(files, previewPixels);
    }

    function later(): void {
        Qt.callLater(root.wantPreviews);
    }

    onVisibleChanged: {
        if (visible)
            Documents.refreshRecent();
        later();
    }
    onRowsChanged: later()
    onRecentChanged: {
        current = Math.max(0, Math.min(current, recent.length - 1));
        later();
    }
    onPreviewPixelsChanged: later()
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

    // the surface of the tab above, which runs into the page
    Rectangle {
        anchors.fill: parent
        color: Style.foregroundColor(Style.cardSurface, true)
    }

    StyledText {
        id: heading

        anchors.left: parent.left
        anchors.leftMargin: root.side
        anchors.right: actions.left
        anchors.rightMargin: Style.spacingS
        anchors.verticalCenter: actions.verticalCenter
        visible: root.recent.length > 0
        horizontalAlignment: Text.AlignLeft
        text: I18n.tr("Recent", "heading over the files opened last")
        font.pixelSize: Style.fontSizeXLarge
        color: Style.onSurface
        elide: Text.ElideRight
        Accessible.role: Accessible.Heading
    }

    Row {
        id: actions

        anchors.right: parent.right
        anchors.rightMargin: root.side
        anchors.top: parent.top
        anchors.topMargin: Style.spacingL
        spacing: Style.spacingS

        PillButton {
            objectName: "start-new"
            visible: root.recent.length > 0
            iconOnly: root.width < 480
            iconName: "note_add"
            text: I18n.tr("New document", "action")
            onClicked: root.newRequested()
        }

        PillButton {
            objectName: "start-open"
            visible: root.recent.length > 0
            iconName: "folder_open"
            text: I18n.tr("Open", "action")
            onClicked: root.openRequested()
        }

        DIconButton {
            objectName: "start-settings"
            focusPolicy: Qt.TabFocus
            iconSize: Style.iconSize
            buttonSize: Style.buttonHeightS
            width: buttonSize
            iconName: "settings"
            tooltipText: Shortcuts.hint(I18n.tr("Settings", "action"), "settings")
            onClicked: root.settingsRequested()
        }
    }

    DFlickable {
        id: flick

        objectName: "recentList"
        x: root.side - root.tilePad
        width: root.width - x * 2
        anchors.top: actions.bottom
        anchors.topMargin: Style.spacingS
        anchors.bottom: parent.bottom
        visible: root.recent.length > 0
        clip: true
        contentWidth: width
        contentHeight: column.height + root.side
        // keeps the thumb out of the window's resize edges
        ScrollBar.vertical.bottomPadding: Style.spacingS + Style.spacingXXS
        onContentYChanged: root.later()
        onHeightChanged: root.later()

        Column {
            id: column

            width: flick.width
            // Moves nothing: the scrollbar puts its thumb beside this, 10 px clear of the window's resize edge.
            rightPadding: Style.spacingS + Style.spacingXXS + Style.scrollbarThickness + Style.scrollbarGap - flick.x
            onHeightChanged: root.later()

            Item {
                width: column.width
                height: card.height + Style.spacingXS

                ContinueCard {
                    id: card

                    x: root.tilePad
                    width: column.width - root.tilePad * 2
                    narrow: root.narrow
                    previewGoal: root.cardPreview
                    modelData: root.recent[0] ?? null
                    locked: root.lockedOf(modelData, true)
                    where: root.whereText(modelData, locked)
                    opened: root.dateText(modelData?.used ?? "", true)
                    menuOpen: menu.visible && menu.path === modelData?.path
                    activeFocusOnTab: root.current === 0
                    onActiveFocusChanged: {
                        if (activeFocus)
                            root.current = 0;
                    }
                    onMenuRequested: (x, y) => root.openMenu(card, x, y)
                    onMoveRequested: way => root.move(card, way)
                    onRemoveRequested: Documents.removeRecent(modelData.path)
                }
            }

            StyledText {
                x: root.tilePad
                width: column.width - root.tilePad * 2
                height: implicitHeight + Style.spacingM + Style.spacingXS
                visible: root.earlier.length > 0
                topPadding: Style.spacingM
                text: I18n.tr("Earlier", "heading over the other recent files")
                horizontalAlignment: Text.AlignLeft
                font.pixelSize: Style.fontSizeMedium
                font.weight: Style.fontWeightMedium
                color: Style.onSurfaceVariant
                Accessible.role: Accessible.Heading
            }

            Column {
                id: grid

                width: column.width
                spacing: Style.spacingS

                Repeater {
                    id: gridRows

                    model: root.rows.length
                    onItemAdded: root.later()

                    Row {
                        id: row

                        required property int index
                        readonly property var layout: root.rows[index] ?? null

                        width: grid.width
                        spacing: Style.spacingS

                        Repeater {
                            model: row.layout?.tiles.length ?? 0

                            FileTile {
                                id: tile

                                required property int index
                                readonly property var place: row.layout?.tiles[index] ?? null
                                // among all entries, after the card
                                readonly property int position: (place?.index ?? 0) + 1

                                modelData: root.earlier[place?.index ?? 0] ?? null
                                previewWidth: place?.width ?? 0
                                previewHeight: row.layout?.height ?? 0
                                beside: row.layout?.beside ?? false
                                rowWidth: grid.width
                                pad: root.tilePad
                                locked: root.lockedOf(modelData, false)
                                caption: root.captionText(modelData, locked)
                                menuOpen: menu.visible && menu.path === modelData?.path
                                activeFocusOnTab: root.current === position
                                onActiveFocusChanged: {
                                    if (activeFocus)
                                        root.current = position;
                                }
                                onMenuRequested: (x, y) => root.openMenu(tile, x, y)
                                onMoveRequested: way => root.move(tile, way)
                            }
                        }
                    }
                }
            }
        }
    }

    MessagePage {
        anchors.fill: parent
        visible: Documents.recentLoaded && root.recent.length === 0
        iconName: "picture_as_pdf"
        title: I18n.tr("No recent files", "start page without files")

        Row {
            anchors.horizontalCenter: parent.horizontalCenter
            spacing: Style.spacingS

            PillButton {
                iconName: "note_add"
                text: I18n.tr("New document", "action")
                onClicked: root.newRequested()
            }

            PillButton {
                filled: true
                iconName: "folder_open"
                text: I18n.tr("Open", "action")
                onClicked: root.openRequested()
            }
        }
    }

    DMenu {
        id: menu

        property string path: ""
        property bool exists: true

        parent: root

        DMenuItem {
            enabled: menu.exists
            iconName: "folder"
            text: I18n.tr("Show in folder", "action on a recent file")
            onClicked: {
                menu.close();
                Documents.showRecent(menu.path);
            }
        }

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
