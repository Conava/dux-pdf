pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Modules.Pages
import qs.Modules.View
import qs.Services
import "SidebarLogic.js" as Logic

Item {
    id: root

    property PdfDocument document: null
    property int currentPage: 0
    property bool active: false

    readonly property var pages: document?.pages ?? []
    readonly property string docId: document?.docId ?? ""
    readonly property real thumbWidth: 128
    readonly property real thumbMaxHeight: 2 * thumbWidth
    // document content, the same in both themes
    readonly property color paper: "#ffffff"
    readonly property int fit: Logic.fitWidth(thumbWidth, Window.window?.devicePixelRatio ?? Screen.devicePixelRatio)

    property string wantedDocument: ""
    property string lastWants: ""

    signal pageActivated(string page)

    // the page the menu acts on
    property string menuPage: ""
    // Only what was inserted here has its questions asked here, the others wait for the overview.
    property PdfDocument inserting: null

    // Browsing changes nothing, so it has no menu.
    function openPageMenu(page: string, at: point): void {
        if (!(document?.editing ?? false))
            return;
        menuPage = page;
        pageMenu.openAt(at.x, at.y);
    }

    function openPageMenuByKeys(): void {
        const row = list.currentItem;
        const page = pages[list.currentIndex];
        if (row && page)
            openPageMenu(page[0], row.mapToItem(root, row.width / 2, row.height / 2));
    }

    // shows new pages once they are rows
    function revealPage(page: string): void {
        const index = pages.findIndex(entry => entry[0] === page);
        if (index >= 0)
            list.revealIndex(index);
    }

    function act(what: string): void {
        const chosen = [menuPage];
        const reveal = ids => Qt.callLater(root.revealPage, ids[0]);
        switch (what) {
        case "cut":
            PageEdits.cut(document, chosen);
            break;
        case "copy":
            PageEdits.copy(document, chosen);
            break;
        case "paste":
            PageEdits.paste(document, menuPage, reveal);
            break;
        case "duplicate":
            PageEdits.duplicate(document, chosen, reveal);
            break;
        case "blank":
            inserting = document;
            inserter.blank(menuPage);
            break;
        case "image":
            inserting = document;
            inserter.image(menuPage);
            break;
        case "pdf":
            inserting = document;
            inserter.pdf(menuPage);
            break;
        case "rotateLeft":
            PageEdits.rotate(document, chosen, 270);
            break;
        case "rotateRight":
            PageEdits.rotate(document, chosen, 90);
            break;
        case "delete":
            PageEdits.remove(document, chosen, false);
            break;
        }
    }

    function refresh(): void {
        const asking = active && docId !== "" && list.height > 0;
        if (wantedDocument && (!asking || wantedDocument !== docId)) {
            Tiles.want(wantedDocument, "sidebar", 1, []);
            wantedDocument = "";
            lastWants = "";
        }
        if (!asking)
            return;
        // Not row.visible: while the panel starts to slide in it is still invisible, and nothing would ask again.
        const rows = list.contentItem.children.filter(row => row.pageId !== undefined && row.index >= 0);
        rows.sort((a, b) => a.y - b.y);
        const seen = rows.filter(row => row.y + row.height > list.contentY && row.y < list.contentY + list.height);
        const near = rows.filter(row => !seen.includes(row));
        const wanted = seen.concat(near).map(row => ({
                    "page": row.pageId,
                    "rev": row.rev,
                    "fit": root.fit
                }));
        const wants = JSON.stringify(wanted);
        if (wants === lastWants)
            return;
        lastWants = wants;
        wantedDocument = docId;
        Tiles.want(docId, "sidebar", 1, wanted);
    }

    function later(): void {
        Qt.callLater(root.refresh);
    }

    function showCurrent(): void {
        if (!active || currentPage < 0 || currentPage >= list.count)
            return;
        list.currentIndex = currentPage;
        list.revealIndex(currentPage);
        later();
    }

    onActiveChanged: {
        refresh();
        Qt.callLater(root.showCurrent);
    }
    onDocIdChanged: {
        list.positionViewAtBeginning();
        refresh();
        Qt.callLater(root.showCurrent);
    }
    onFitChanged: later()
    onCurrentPageChanged: showCurrent()
    Component.onCompleted: Qt.callLater(root.showCurrent)
    Component.onDestruction: {
        if (wantedDocument)
            Tiles.want(wantedDocument, "sidebar", 1, []);
    }

    SidebarList {
        id: list

        anchors.fill: parent
        anchors.leftMargin: Style.spacingM
        anchors.rightMargin: Style.spacingM
        label: I18n.tr("Pages", "sidebar view")
        spacing: Style.spacingL
        model: ScriptModel {
            values: root.pages.map(page => page[0])
        }
        header: Item {
            height: Style.spacingS
        }
        footer: Item {
            height: Style.spacingXL
        }

        onContentYChanged: root.later()
        onHeightChanged: {
            root.later();
            Qt.callLater(root.showCurrent);
        }
        onCountChanged: root.later()
        onActivated: index => root.pageActivated(root.pages[index][0])
        Keys.onPressed: event => {
            if (event.key === Qt.Key_Menu || event.key === Qt.Key_F10 && event.modifiers === Qt.ShiftModifier) {
                root.openPageMenuByKeys();
                event.accepted = true;
            }
        }

        delegate: Item {
            id: row

            required property string modelData
            required property int index

            readonly property string pageId: modelData
            readonly property var page: root.pages[index] ?? null
            readonly property int rev: page?.[3] ?? 0
            readonly property bool current: index === root.currentPage
            readonly property real aspect: page ? page[2] / page[1] : 1
            readonly property real imageWidth: Math.round(Math.min(root.thumbWidth, root.thumbMaxHeight / aspect))
            readonly property real imageHeight: Math.round(imageWidth * aspect)

            width: ListView.view?.width ?? 0
            height: card.height
            Accessible.role: Accessible.ListItem
            Accessible.name: I18n.tr("Page %1", "sidebar thumbnail").arg(index + 1)
            Accessible.selectable: true
            Accessible.selected: current
            Accessible.onPressAction: list.activate(index)

            onRevChanged: root.later()
            onPageIdChanged: root.later()
            Component.onCompleted: root.later()

            Rectangle {
                id: card

                anchors.horizontalCenter: parent.horizontalCenter
                width: root.thumbWidth + 2 * Style.spacingS
                height: row.imageHeight + number.height + 3 * Style.spacingS
                radius: Style.cornerRadiusM
                color: row.current ? Style.selectedContainer : "transparent"

                StateLayer {
                    cornerRadius: card.radius
                    stateColor: row.current ? Style.onSelectedContainer : Style.onSurface
                    onClicked: list.activate(row.index)
                }

                TapHandler {
                    acceptedButtons: Qt.RightButton
                    gesturePolicy: TapHandler.WithinBounds
                    onTapped: eventPoint => root.openPageMenu(row.pageId, card.mapToItem(root, eventPoint.position.x, eventPoint.position.y))
                }

                ElevationShadow {
                    anchors.fill: paperRect
                    level: Style.elevationLevel1
                    targetColor: root.paper
                    targetRadius: Style.cornerRadiusXXS
                }

                Rectangle {
                    id: paperRect

                    anchors.top: parent.top
                    anchors.topMargin: Style.spacingS
                    anchors.horizontalCenter: parent.horizontalCenter
                    width: row.imageWidth
                    height: row.imageHeight
                    color: root.paper

                    PageImage {
                        anchors.fill: parent
                        key: Tiles.fitKey(root.docId, row.pageId, row.rev, root.fit)
                    }
                }

                StyledText {
                    id: number

                    anchors.top: paperRect.bottom
                    anchors.topMargin: Style.spacingS
                    anchors.horizontalCenter: parent.horizontalCenter
                    text: row.index + 1
                    font.pixelSize: Style.fontSizeSmall
                    font.features: ({
                            "tnum": 1
                        })
                    color: row.current ? Style.onSelectedContainer : Style.onSurfaceVariant
                }

                RowFocus {
                    radius: card.radius
                    visible: row.ListView.isCurrentItem && list.activeFocus
                }
            }
        }
    }

    PageInserter {
        id: inserter

        anchors.fill: parent
        document: root.active && root.inserting === root.document && root.document?.editing ? root.document : null
        place: () => root.pages[root.currentPage]?.[0] ?? null
    }

    Connections {
        target: Inserts
        function onFinished(document, pages) {
            if (document !== root.inserting)
                return;
            root.inserting = null;
            if (pages.length > 0)
                Qt.callLater(root.revealPage, pages[0]);
        }
    }

    PageMenu {
        id: pageMenu

        document: root.document
        pages: [root.menuPage]
        onChosen: what => root.act(what)
    }
}
