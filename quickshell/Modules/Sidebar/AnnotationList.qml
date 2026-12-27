pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Services
import qs.Widgets
import "SidebarLogic.js" as Logic

Item {
    id: root

    property PdfDocument document: null
    property bool active: false

    readonly property string docId: document?.docId ?? ""
    // The pages are a new list after every edit. As text it only changes with their order, and the rows with it.
    readonly property string orderText: (document?.pages ?? []).map(page => page[0]).join("\n")
    readonly property var order: orderText === "" ? [] : orderText.split("\n")
    // above this many changed pages one scan is cheaper than asking for each
    readonly property int rescanAbove: 20
    readonly property real badgeTint: 0.45
    // in points, more than a line of usual text
    readonly property real lineHeight: 24

    property var byPage: ({})
    // what was found since byPage was set, which rebuilds every row
    property var fresh: ({})
    // null before the first scan
    property var known: null
    property var changed: ({})
    // the last request for each page, so a late answer doesn't win
    property var asked: ({})
    property int lastRequest: 0
    property int scanId: 0
    // the document of a scan that isn't over
    property PdfDocument scanned: null
    property bool done: false
    property bool failed: false
    property int unread: 0
    property string chosen: ""
    property var quotes: ({})

    readonly property string unreadText: unread === 0 ? "" : unread === 1 ? I18n.tr("1 page couldn't be read", "sidebar") : I18n.tr("%1 pages couldn't be read", "sidebar").arg(unread)
    readonly property var rows: Logic.annotationRows(order, byPage, document?.editing ?? false)
    readonly property var rowsByKey: {
        const found = {};
        for (const row of rows)
            found[row.key] = row;
        return found;
    }

    signal annotationActivated(string page, string id)

    function reset(): void {
        clear();
        known = null;
        changed = ({});
        asked = ({});
        quotes = ({});
        chosen = "";
        done = false;
        failed = false;
        unread = 0;
        // answers and events still on their way don't count
        scanId++;
    }

    function clear(): void {
        gathering.stop();
        fresh = ({});
        byPage = ({});
    }

    function take(pages: var): void {
        Object.assign(fresh, pages);
        if (!gathering.running)
            show();
    }

    function show(): void {
        byPage = Object.assign({}, byPage, fresh);
        fresh = ({});
        gathering.restart();
    }

    function update(): void {
        if (!active || docId === "")
            return;
        if (known === null) {
            scan();
            return;
        }
        const pages = Object.keys(changed);
        if (pages.length > rescanAbove) {
            scan();
            return;
        }
        changed = ({});
        for (const page of pages)
            read(page);
    }

    function stop(): void {
        if (!scanned)
            return;
        if (!scanned.closed)
            scanned.request("annots.stop", {
                "scanId": scanId
            }, null);
        scanned = null;
        known = null;
        scanId++;
    }

    function scan(): void {
        const id = ++scanId;
        scanned = document;
        const seen = {};
        for (const page of order)
            seen[page] = true;
        known = seen;
        changed = ({});
        asked = ({});
        done = false;
        failed = false;
        unread = 0;
        clear();
        document.request("annots.scan", {
            "scanId": id
        }, answer => {
            if (id === root.scanId && !answer.ok) {
                root.failed = true;
                root.known = null;
                root.scanned = null;
            }
        });
    }

    function read(page: string): void {
        const number = ++lastRequest;
        asked[page] = number;
        const id = scanId;
        document.request("page.info", {
            "page": page
        }, answer => {
            if (answer.ok && id === root.scanId && root.asked[page] === number)
                root.take({
                    [page]: answer.annots
                });
        });
    }

    function found(event: var): void {
        if (event.scanId !== scanId)
            return;
        const batch = {};
        for (const annot of event.items)
            (batch[annot.page] = batch[annot.page] ?? []).push(annot);
        done = event.done;
        if (done) {
            Object.assign(fresh, batch);
            show();
            unread = event.failed ?? 0;
            scanned = null;
        } else {
            take(batch);
        }
    }

    function quoteKey(annot: var): string {
        return `${annot.id} ${annot.quads?.[0]} ${annot.quads?.length}`;
    }

    function fetchQuote(annot: var): void {
        const key = quoteKey(annot);
        // a drawn rectangle of several lines has no one text
        const lines = ["highlight", "underline", "strikeout"].includes(annot.kind) || annot.kind === "redact" && annot.quads.every(quad => quad[5] - quad[1] <= lineHeight);
        const span = lines ? Logic.textSpan(annot.page, annot.quads) : null;
        if (!active || !span || quotes[key] !== undefined)
            return;
        quotes[key] = "";
        document.request("text.copy", {
            "from": span.from,
            "to": span.to,
            "unit": "char"
        }, answer => {
            if (!answer.ok)
                return;
            const next = Object.assign({}, root.quotes);
            next[key] = answer.text.slice(0, 300).replace(/\s+/g, " ").trim();
            root.quotes = next;
        });
    }

    onDocIdChanged: {
        stop();
        reset();
        update();
    }
    onActiveChanged: active ? update() : stop()
    // Pages that come back through undo or an insert aren't announced as changed.
    onOrderChanged: {
        if (known === null)
            return;
        const changes = Logic.pageChanges(known, order);
        for (const page of changes.removed) {
            delete known[page];
            delete changed[page];
            delete asked[page];
        }
        for (const page of changes.added) {
            known[page] = true;
            changed[page] = true;
        }
        update();
    }
    Component.onCompleted: update()

    Timer {
        id: gathering

        interval: Timing.settle
        onTriggered: {
            if (Object.keys(root.fresh).length > 0)
                root.show();
        }
    }

    Connections {
        target: root.document
        function onAnnotsFound(event) {
            root.found(event);
        }
        function onAnnotationsChanged(pages) {
            if (root.known === null)
                return;
            for (const page of pages)
                root.changed[page] = true;
            root.update();
        }
    }

    SidebarList {
        id: list

        anchors.fill: parent
        anchors.leftMargin: Style.spacingM
        anchors.rightMargin: Style.spacingM
        label: I18n.tr("Annotations", "sidebar view")
        selectable: index => root.rows[index]?.annot !== undefined
        model: ScriptModel {
            values: root.rows.map(row => row.key)
        }
        header: Item {
            height: Style.spacingXS
        }
        footer: Item {
            width: list.width
            height: Style.spacingXL + (note.visible ? note.height + Style.spacingXL : 0)

            EmptyNote {
                id: note

                visible: root.unreadText !== "" && root.rows.length > 0
                text: root.unreadText
            }
        }

        onActivated: index => {
            const annot = root.rows[index].annot;
            root.chosen = annot.id;
            root.annotationActivated(annot.page, annot.id);
        }

        delegate: Item {
            id: row

            required property string modelData
            required property int index

            readonly property var entry: root.rowsByKey[modelData] ?? null
            readonly property var annot: entry?.annot ?? null

            width: ListView.view?.width ?? 0
            height: (content.item as Item)?.implicitHeight ?? 0

            Loader {
                id: content

                width: parent.width
                sourceComponent: row.annot ? card : heading
            }

            Component {
                id: heading

                Item {
                    implicitHeight: text.implicitHeight + (row.index === 0 ? Style.spacingS : Style.spacingL + Style.spacingS)

                    StyledText {
                        id: text

                        anchors.left: parent.left
                        anchors.leftMargin: Style.spacingM
                        anchors.bottom: parent.bottom
                        anchors.bottomMargin: Style.spacingXS
                        text: I18n.tr("Page %1", "sidebar heading").arg(row.entry?.number ?? "")
                        font.pixelSize: Style.fontSizeMedium
                        font.weight: Style.fontWeightMedium
                        color: Style.onSurfaceVariant
                        Accessible.role: Accessible.Heading
                        Accessible.name: this.text
                    }
                }
            }

            Component {
                id: card

                DListItem {
                    id: item

                    objectName: reply ? "replyRow" : ""

                    readonly property var annot: row.annot
                    readonly property bool reply: row.entry?.root !== undefined
                    readonly property int replies: row.entry?.replies ?? 0
                    readonly property var statuses: row.entry?.states ?? []
                    // where the texts of a comment start, so replies line up below it
                    readonly property real indent: 2 * Style.spacingM + Style.buttonHeightXS
                    readonly property string key: root.quoteKey(annot)
                    readonly property string quote: root.quotes[key] ?? ""
                    readonly property string comment: annot.text.trim()
                    readonly property bool redaction: annot.kind === "redact"
                    readonly property string main: quote || comment || (redaction ? I18n.tr("Area", "a rectangle marked for redaction") : AnnotationKinds.title(annot))
                    readonly property string signed: annot.author ? I18n.tr("%1, %2", "annotation kind and author").arg(AnnotationKinds.title(annot)).arg(annot.author) : AnnotationKinds.title(annot)
                    // two replies are seen below, from three on they are counted
                    readonly property string footer: replies > 2 ? I18n.tr("%1, %2 replies", "annotation kind and author, number of replies").arg(signed).arg(replies) : signed
                    readonly property color mark: annot.color || Style.secondaryContainer

                    implicitHeight: reply ? answer.implicitHeight + 2 * Style.spacingS : texts.implicitHeight + 2 * Style.spacingM
                    focusPolicy: Qt.NoFocus
                    surfaceColor: Style.foregroundColor(Style.chipSurface, true)
                    firstInGroup: row.entry?.first ?? true
                    lastInGroup: row.entry?.last ?? true
                    isSelected: annot.id === root.chosen
                    Accessible.name: reply ? `${annot.author}, ${comment}` : `${main}, ${footer}`

                    onClicked: list.activate(row.index)
                    onKeyChanged: {
                        if (!reply)
                            root.fetchQuote(annot);
                    }
                    Component.onCompleted: {
                        if (!reply)
                            root.fetchQuote(annot);
                    }

                    Connections {
                        target: root
                        function onActiveChanged() {
                            if (!item.reply)
                                root.fetchQuote(item.annot);
                        }
                    }

                    Rectangle {
                        id: badge

                        visible: !item.reply
                        anchors.left: parent.left
                        anchors.leftMargin: Style.spacingM
                        anchors.top: parent.top
                        anchors.topMargin: Style.spacingM
                        width: Style.buttonHeightXS
                        height: width
                        radius: Style.fullRadius(width, height)
                        color: Qt.tint(Style.surface, Style.withAlpha(item.mark, root.badgeTint))

                        DIcon {
                            anchors.centerIn: parent
                            name: AnnotationKinds.icon(item.annot.kind)
                            size: Style.iconSizeSmall
                            color: Style.surfaceText

                            RedactIcon {
                                visible: item.annot.kind === "redact"
                                size: Style.iconSizeSmall
                                color: Style.surfaceText
                            }
                        }
                    }

                    Column {
                        id: texts

                        visible: !item.reply
                        anchors.left: badge.right
                        anchors.leftMargin: Style.spacingM
                        anchors.right: parent.right
                        anchors.rightMargin: Style.spacingM
                        anchors.top: parent.top
                        anchors.topMargin: Style.spacingM

                        StyledText {
                            width: parent.width
                            text: item.main
                            maximumLineCount: 2
                            wrapMode: Text.Wrap
                            font.pixelSize: Style.fontSizeMedium
                            color: item.contentColor
                        }

                        StyledText {
                            width: parent.width
                            visible: text !== "" && text !== item.main
                            text: item.comment
                            maximumLineCount: 2
                            wrapMode: Text.Wrap
                            font.pixelSize: Style.fontSizeSmall
                            color: item.supportingContentColor
                        }

                        StyledText {
                            width: parent.width
                            text: item.footer
                            maximumLineCount: 1
                            wrapMode: Text.NoWrap
                            elide: Text.ElideRight
                            font.pixelSize: Style.fontSizeSmall
                            color: item.supportingContentColor
                        }

                        Repeater {
                            model: item.statuses

                            StyledText {
                                required property var modelData

                                width: texts.width
                                text: AnnotationKinds.status(modelData)
                                textFormat: Text.PlainText
                                maximumLineCount: 1
                                wrapMode: Text.NoWrap
                                elide: Text.ElideRight
                                font.pixelSize: Style.fontSizeSmall
                                color: item.supportingContentColor
                            }
                        }
                    }

                    Column {
                        id: answer

                        visible: item.reply
                        anchors.left: parent.left
                        anchors.leftMargin: item.indent
                        anchors.right: parent.right
                        anchors.rightMargin: Style.spacingM
                        anchors.top: parent.top
                        anchors.topMargin: Style.spacingS

                        StyledText {
                            width: parent.width
                            text: item.annot.author
                            textFormat: Text.PlainText
                            maximumLineCount: 1
                            wrapMode: Text.NoWrap
                            elide: Text.ElideRight
                            font.pixelSize: Style.fontSizeSmall
                            font.weight: Style.fontWeightMedium
                            color: item.contentColor
                        }

                        StyledText {
                            width: parent.width
                            text: item.comment
                            textFormat: Text.PlainText
                            maximumLineCount: 2
                            wrapMode: Text.Wrap
                            elide: Text.ElideRight
                            font.pixelSize: Style.fontSizeSmall
                            color: item.supportingContentColor
                        }
                    }
                }
            }

            RowFocus {
                readonly property DListItem shape: content.item as DListItem

                radius: shape?.radius ?? 0
                topLeftRadius: shape?.topLeftRadius ?? 0
                topRightRadius: shape?.topRightRadius ?? 0
                bottomLeftRadius: shape?.bottomLeftRadius ?? 0
                bottomRightRadius: shape?.bottomRightRadius ?? 0
                visible: shape !== null && row.ListView.isCurrentItem && list.activeFocus
            }
        }
    }

    EmptyNote {
        visible: (root.done && root.rows.length === 0) || root.failed
        text: root.failed ? I18n.tr("Couldn't load annotations", "sidebar") : root.unreadText || I18n.tr("No annotations", "sidebar")
    }
}
