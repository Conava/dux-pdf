pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Modules.View
import qs.Services
import "../../Common/PageContent.js" as Content

Item {
    id: root

    property PdfDocument document: null
    property PageView view: null
    property bool opened: false

    readonly property var log: Log.scoped("search")
    readonly property var pages: document?.pages ?? []
    readonly property string query: field.text.trim()

    property int searchId: 0
    property bool asking: false
    property bool pending: false
    property bool running: false
    property PdfDocument searched: null
    // from the page the search started on to the end, then from the start of the document
    property var found: []
    property int total: 0
    // how many of them come before the wrap
    property int ahead: 0
    property string fromPage: ""
    property bool done: false
    property bool limited: false
    property int current: -1
    property bool jumps: false
    // {page, index, box}: where the current match was before the search started again, page as it was then
    property var place: null
    property var searchedPages: []
    // pagesKey() at the start of the search
    property string searchedKey: ""

    // only known once the search has wrapped
    readonly property int position: current < ahead ? total - ahead + current : current - ahead
    readonly property string countText: {
        if (query === "" || (total === 0 && !done))
            return "";
        if (total === 0)
            return I18n.tr("No results", "search");
        const all = limited ? total + "+" : String(total);
        return done && current >= 0 ? I18n.tr("%1 of %2", "position of a match and number of matches").arg(position + 1).arg(all) : all;
    }

    signal closeRequested

    function open(): void {
        field.forceActiveFocus();
        field.selectAll();
    }

    function next(): void {
        step(1);
    }

    function previous(): void {
        step(-1);
    }

    function step(by: int): void {
        if (typing.running) {
            typing.stop();
            start(true);
            return;
        }
        if (total > 0)
            choose(current < 0 ? (by > 0 ? 0 : total - 1) : (current + by + total) % total);
    }

    function choose(index: int): void {
        current = index;
        view.showMatch(found[index]);
    }

    // jump: for new words, else the search only starts again and stays where it was
    function start(jump: bool): void {
        forget();
        if (jump)
            place = null;
        jumps = jump;
        searchedPages = pages;
        searchedKey = pagesKey();
        fromPage = view?.currentPageId ?? "";
        send();
    }

    // One request at a time: the backend works on them side by side, so an older one could end up the last.
    function send(): void {
        if (asking) {
            pending = true;
            return;
        }
        pending = false;
        const wanted = opened && query !== "";
        if (!document || (!wanted && !running))
            return;
        const source = document;
        asking = true;
        running = wanted;
        source.request(wanted ? "search.start" : "search.stop", wanted ? {
            "query": query,
            "searchId": searchId,
            "fromPage": fromPage
        } : null, answer => {
            if (source !== document) {
                source.request("search.stop", null, null);
                return;
            }
            asking = false;
            if (!answer.ok)
                log.warn(answer.code, answer.message);
            if (pending)
                send();
        });
    }

    function followPages(): void {
        if (opened && pagesKey() !== searchedKey)
            start(false);
    }

    // What the matches depend on. A redaction takes text off a page, so once there is one, how a page looks counts too.
    function pagesKey(): string {
        const redacted = document?.needsName ?? false;
        return pages.map(page => [page[0], page[1], page[2], page[4], redacted ? page[3] : ""].join()).join(";");
    }

    function forget(): void {
        const match = found[current];
        if (match && view)
            place = {
                "page": searchedPages.find(page => page[0] === match.page),
                "index": view.indexById[match.page] ?? view.currentPage,
                "box": Content.bounds(match.quads)
            };
        searchId++;
        found = [];
        total = 0;
        ahead = 0;
        done = false;
        limited = false;
        current = -1;
        if (!view)
            return;
        view.matches = {};
        view.showMatch(null);
    }

    // The page may have been turned since.
    function placeNow(): var {
        if (!place.page)
            return {
                "index": place.index,
                "x": place.box[0],
                "y": place.box[1]
            };
        const [id, width, height, , rotation] = place.page;
        const page = pages[view.indexById[id]];
        const turns = page ? (page[4] - rotation + 4) % 4 : 0;
        const [x, y] = Content.turned(place.box, width, height, turns);
        return {
            "index": place.index,
            "x": x,
            "y": y
        };
    }

    function take(event: var): void {
        if (event.searchId !== searchId)
            return;
        const first = view.indexById[fromPage] ?? 0;
        const marks = Object.assign({}, view.matches);
        const fresh = {};
        for (const item of event.items) {
            found.push(item);
            if (view.indexById[item.page] >= first)
                ahead++;
            fresh[item.page] = (fresh[item.page] ?? []).concat(item.quads);
        }
        for (const page in fresh)
            marks[page] = (marks[page] ?? []).concat(fresh[page]);
        view.matches = marks;
        total = found.length;
        limited = event.limited;
        done = event.done;
        if (jumps && total > 0) {
            jumps = false;
            choose(0);
        } else if (done && place && current < 0 && total > 0) {
            current = Content.nearest(found, view.indexById, placeNow());
            view.currentMatch = found[current];
        }
    }

    onDocumentChanged: {
        if (running && !asking && searched && !searched.closed)
            searched.request("search.stop", null, null);
        searched = document;
        asking = false;
        running = false;
        current = -1;
        place = null;
        start(false);
    }
    onOpenedChanged: {
        typing.stop();
        start(false);
    }
    // Matches are places on pages. An annotation on a page doesn't move its text.
    onPagesChanged: Qt.callLater(followPages)

    Connections {
        target: root.document
        function onSearchFound(event) {
            root.take(event);
        }
    }

    Timer {
        id: typing

        interval: Timing.debounceShort
        onTriggered: root.start(true)
    }

    Item {
        id: enter

        Keys.onPressed: event => {
            if (event.key !== Qt.Key_Return && event.key !== Qt.Key_Enter)
                return;
            root.step(event.modifiers & Qt.ShiftModifier ? -1 : 1);
            event.accepted = true;
        }
    }

    DSearchField {
        id: field

        objectName: "searchField"
        anchors.fill: parent
        fieldHeight: root.height
        leftIconSize: Style.iconSizeMedium
        placeholderText: I18n.tr("Search", "action")
        showClearButton: false
        maximumLength: 500
        rightAccessoryWidth: accessories.width
        keyForwardTargets: [enter]
        onTextChanged: {
            if (root.opened)
                typing.restart();
        }
    }

    Row {
        id: accessories

        anchors.right: parent.right
        anchors.rightMargin: Style.spacingXS
        anchors.verticalCenter: parent.verticalCenter
        spacing: Style.spacingXXS

        StyledText {
            objectName: "searchCount"
            anchors.verticalCenter: parent.verticalCenter
            rightPadding: Style.spacingS
            text: root.countText
            font.pixelSize: Style.fontSizeSmall
            font.features: ({
                    "tnum": 1
                })
            color: Style.onSurfaceVariant
            Accessible.role: Accessible.StaticText
            Accessible.name: text
        }

        DIconButton {
            objectName: "previousMatch"
            focusPolicy: Qt.TabFocus
            buttonSize: Style.buttonHeightXS
            width: buttonSize
            iconSize: Style.iconSizeMedium
            iconName: "keyboard_arrow_up"
            enabled: root.total > 0
            tooltipText: Shortcuts.hint(I18n.tr("Previous match", "tooltip"), "previousMatch")
            onClicked: root.previous()
        }

        DIconButton {
            objectName: "nextMatch"
            focusPolicy: Qt.TabFocus
            buttonSize: Style.buttonHeightXS
            width: buttonSize
            iconSize: Style.iconSizeMedium
            iconName: "keyboard_arrow_down"
            enabled: root.total > 0
            tooltipText: Shortcuts.hint(I18n.tr("Next match", "tooltip"), "nextMatch")
            onClicked: root.next()
        }
    }
}
