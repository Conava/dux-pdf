pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Services
import "SidebarLogic.js" as Logic

Item {
    id: root

    property PdfDocument document: null
    property int currentPage: 0
    property bool active: false

    readonly property string docId: document?.docId ?? ""
    readonly property string order: (document?.pages ?? []).map(page => page[0]).join(" ")
    readonly property var pageIndex: {
        const found = {};
        order.split(" ").forEach((id, i) => found[id] = i);
        return found;
    }

    // page is null when the entry leads nowhere
    property var items: []
    property bool loaded: false
    property bool failed: false
    property bool stale: true
    property int request: 0
    property var collapsed: ({})
    property int chosen: -1
    // whether the entries didn't all fit when they arrived, null until that is known
    property var startsClosed: null

    readonly property var shown: Logic.outlineRows(items, collapsed, -1).rows
    readonly property var expandable: {
        const found = {};
        for (const row of shown)
            found[row.index] = row.expandable;
        return found;
    }
    readonly property bool tree: items.some(item => item.level > 0)
    readonly property int marked: Logic.outlineRows(items, collapsed, Logic.currentSection(items, pageIndex, currentPage, chosen)).marked

    signal pageActivated(string page, real y)

    function load(): void {
        if (!active || !stale || docId === "")
            return;
        stale = false;
        failed = false;
        const asked = ++request;
        document.request("doc.outline", {}, answer => {
            if (asked !== root.request)
                return;
            if (!answer.ok) {
                root.failed = true;
                root.stale = true;
                return;
            }
            const moved = Logic.movedEntries(root.items, answer.items);
            const closed = Logic.keptClosed(root.collapsed, moved, answer.items, root.startsClosed === true);
            root.chosen = moved[root.chosen] ?? -1;
            root.collapsed = closed;
            root.items = answer.items;
            root.loaded = true;
            root.decide();
            root.keep();
        });
    }

    // Once per document: what the user opens and closes afterwards stays.
    function decide(): void {
        if (startsClosed !== null || items.length === 0 || list.height <= 0)
            return;
        list.forceLayout();
        startsClosed = list.contentHeight > list.height;
        if (startsClosed)
            collapsed = Logic.closedAtStart(items);
        keep();
        Qt.callLater(root.reveal);
    }

    // with the document, for as long as it is open
    function keep(): void {
        if (document && loaded)
            document.contents = {
                "items": items,
                "collapsed": collapsed,
                "chosen": chosen,
                "startsClosed": startsClosed
            };
    }

    function setOpen(index: int, open: bool): void {
        const next = Object.assign({}, collapsed);
        if (open)
            delete next[index];
        else
            next[index] = true;
        collapsed = next;
        keep();
    }

    function expand(row: int, open: bool): void {
        const index = shown[row]?.index;
        if (index === undefined)
            return;
        if (expandable[index] && open === (collapsed[index] === true)) {
            setOpen(index, open);
        } else if (!open) {
            let above = row - 1;
            while (above >= 0 && items[shown[above].index].level >= items[index].level)
                above--;
            if (above >= 0)
                list.step(above - row);
        }
    }

    function choose(index: int): void {
        const item = items[index];
        if (!item || item.page === null) {
            if (expandable[index])
                setOpen(index, collapsed[index] === true);
            return;
        }
        chosen = index;
        keep();
        pageActivated(item.page, item.y);
    }

    function reveal(): void {
        const row = shown.findIndex(entry => entry.index === marked);
        if (!active || row < 0)
            return;
        list.currentIndex = row;
        list.revealIndex(row);
    }

    onDocIdChanged: {
        request++;
        const kept = document?.contents ?? null;
        items = kept?.items ?? [];
        collapsed = kept?.collapsed ?? ({});
        chosen = kept?.chosen ?? -1;
        startsClosed = kept?.startsClosed ?? null;
        loaded = kept !== null;
        failed = false;
        stale = true;
        load();
        Qt.callLater(root.reveal);
    }
    onOrderChanged: {
        stale = true;
        load();
    }
    onActiveChanged: {
        load();
        Qt.callLater(root.reveal);
    }
    onMarkedChanged: Qt.callLater(root.reveal)
    Component.onCompleted: load()

    SidebarList {
        id: list

        anchors.fill: parent
        anchors.leftMargin: Style.spacingM
        anchors.rightMargin: Style.spacingM
        label: I18n.tr("Contents", "sidebar view")
        model: ScriptModel {
            values: root.shown.map(row => row.index)
        }
        header: Item {
            height: Style.spacingS
        }
        footer: Item {
            height: Style.spacingXL
        }

        onHeightChanged: root.decide()
        onActivated: row => root.choose(root.shown[row].index)
        onExpandRequested: (row, open) => root.expand(row, open)

        delegate: DListItem {
            id: entry

            required property int modelData
            required property int index

            readonly property var item: root.items[modelData] ?? null
            readonly property bool expandable: root.expandable[modelData] ?? false
            readonly property bool open: root.collapsed[modelData] !== true
            readonly property int number: (root.pageIndex[item?.page] ?? -1) + 1
            readonly property real indent: Math.min(item?.level ?? 0, 6) * Style.spacingL

            width: ListView.view?.width ?? 0
            implicitHeight: Math.max(Style.listItemHeight, title.implicitHeight + 2 * Style.spacingS)
            focusPolicy: Qt.NoFocus
            surfaceColor: Style.foregroundColor(Style.chipSurface, true)
            firstInGroup: index === 0
            lastInGroup: index === list.count - 1
            isSelected: modelData === root.marked
            Accessible.name: number > 0 ? I18n.tr("%2, page %1", "contents entry, %2 is its title").arg(number).arg(item?.title ?? "") : item?.title ?? ""

            onClicked: list.activate(index)

            DIconButton {
                anchors.left: parent.left
                anchors.leftMargin: Style.spacingXS + entry.indent
                anchors.verticalCenter: parent.verticalCenter
                width: root.tree ? buttonSize : 0
                buttonSize: Style.buttonHeightXS
                visible: entry.expandable
                focusPolicy: Qt.NoFocus
                iconName: entry.open ? "expand_more" : I18n.isRtl ? "chevron_left" : "chevron_right"
                iconSize: Style.iconSizeSmall
                iconColor: entry.supportingContentColor
                Accessible.name: entry.open ? I18n.tr("Collapse", "button") : I18n.tr("Expand", "button")

                onClicked: root.setOpen(entry.modelData, !entry.open)
            }

            StyledText {
                id: title

                anchors.left: parent.left
                anchors.leftMargin: (root.tree ? Style.spacingXS * 2 + Style.buttonHeightXS : Style.spacingM) + entry.indent
                anchors.right: page.left
                anchors.rightMargin: Style.spacingS
                anchors.verticalCenter: parent.verticalCenter
                text: entry.item?.title ?? ""
                maximumLineCount: 2
                font.pixelSize: Style.fontSizeMedium
                color: entry.contentColor
            }

            StyledText {
                id: page

                anchors.right: parent.right
                anchors.rightMargin: Style.spacingM
                anchors.verticalCenter: parent.verticalCenter
                text: entry.number > 0 ? entry.number : ""
                font.pixelSize: Style.fontSizeSmall
                font.features: ({
                        "tnum": 1
                    })
                color: entry.supportingContentColor
            }

            RowFocus {
                radius: entry.radius
                topLeftRadius: entry.topLeftRadius
                topRightRadius: entry.topRightRadius
                bottomLeftRadius: entry.bottomLeftRadius
                bottomRightRadius: entry.bottomRightRadius
                visible: entry.ListView.isCurrentItem && list.activeFocus
            }
        }
    }

    EmptyNote {
        visible: (root.loaded && root.items.length === 0) || root.failed
        text: root.failed ? I18n.tr("Couldn't load contents", "sidebar") : I18n.tr("No contents", "sidebar")
    }
}
