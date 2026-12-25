pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Modules.Edit
import qs.Services
import qs.Widgets
import "../../Common/PageContent.js" as Content

Item {
    id: root

    required property var view

    property var range: null
    property var quads: ({})
    property bool everything: false
    property bool settled: false

    // {page, x, y} in points, x being the middle of the line; kept while the bar fades out
    property var head: null
    property var foot: null

    property bool busy: false
    property bool due: false
    property int asked: 0
    property int copies: 0
    property var shownRange: null
    property bool held: false
    property bool dismissed: false

    readonly property PdfDocument document: view.document
    readonly property var pages: view.pages

    // A handler that uses the selection up may clear() it right away.
    signal finished

    function begin(from: var, unit: string): void {
        clear();
        held = true;
        range = {
            "from": from,
            "to": from,
            "unit": unit
        };
        if (unit !== "char")
            ask();
    }

    function extend(to: var): void {
        if (!range || !to)
            return;
        held = true;
        settled = false;
        everything = false;
        range = Object.assign({}, range, {
            "to": to
        });
        ask();
    }

    function finish(): void {
        if (!held)
            return;
        held = false;
        settle();
    }

    function clear(): void {
        settled = false;
        range = null;
        shownRange = null;
        quads = {};
        everything = false;
        held = false;
        due = false;
    }

    function selectAll(): void {
        const first = pages[0];
        const last = pages[pages.length - 1];
        if (!first)
            return;
        clear();
        range = {
            "from": {
                "page": first[0],
                "x": 0,
                "y": 0
            },
            "to": {
                "page": last[0],
                "x": last[1],
                "y": last[2]
            },
            "unit": "char"
        };
        everything = true;
        head = null;
        foot = null;
        dismissed = false;
        settled = true;
    }

    function copy(): void {
        if (!settled)
            return;
        const request = ++copies;
        const copied = range;
        document.request("text.copy", everything ? {
            "all": true
        } : copied, answer => {
            if (request !== copies)
                return;
            if (!answer.ok) {
                ToastService.show(answer.code === "TOOLARGE" ? I18n.tr("Too much text to copy", "toast") : I18n.tr("Couldn't copy", "toast"));
                return;
            }
            if (answer.text === "")
                return;
            put(answer.text);
            if (range === copied)
                dismissed = true;
        });
    }

    // Also for the comment card: a copy still on its way must not replace it.
    function put(text: string): void {
        copies++;
        Quickshell.clipboardText = text;
        ToastService.show(I18n.tr("Copied", "toast"));
    }

    function dismiss(): bool {
        if (!range)
            return false;
        clear();
        return true;
    }

    function ask(): void {
        due = true;
        if (busy)
            return;
        due = false;
        busy = true;
        const request = ++asked;
        const wanted = range;
        document.request("text.select", wanted, answer => {
            if (request !== asked)
                return;
            busy = false;
            const current = range?.from === wanted.from && !everything;
            if (current && answer.ok) {
                show(answer.pages);
                shownRange = wanted;
            }
            if (due) {
                ask();
                return;
            }
            // what is copied has to be what is marked
            if (current && !answer.ok && shownRange)
                range = shownRange;
            settle();
        });
    }

    function show(found: var): void {
        const byPage = {};
        for (const part of found)
            byPage[part.page] = part.quads;
        quads = byPage;
        if (found.length === 0)
            return;
        const last = found[found.length - 1];
        const top = Content.bounds([found[0].quads[0]]);
        const bottom = Content.bounds([last.quads[last.quads.length - 1]]);
        head = {
            "page": found[0].page,
            "x": top[0] + top[2] / 2,
            "y": top[1]
        };
        foot = {
            "page": last.page,
            "x": bottom[0] + bottom[2] / 2,
            "y": bottom[1] + bottom[3]
        };
    }

    function settle(): void {
        if (held || busy || !range || settled)
            return;
        if (Object.keys(quads).length === 0) {
            clear();
            return;
        }
        finished();
        if (!range)
            return;
        dismissed = false;
        settled = true;
    }

    onDocumentChanged: {
        clear();
        asked++;
        busy = false;
    }
    // Places are only good for the pages as they were.
    onPagesChanged: clear()

    Connections {
        target: root.document
        function onCopyRequested() {
            root.copy();
        }
        function onSelectAllRequested() {
            root.selectAll();
        }
    }

    FloatingToolbar {
        id: bar

        readonly property bool shown: root.settled && !root.dismissed && inReach
        readonly property real gap: Style.spacingS
        readonly property point above: visible && root.head ? root.view.mapFromPage(root.head.page, root.head) : Qt.point(root.width / 2, 0)
        readonly property point below: visible && root.foot ? root.view.mapFromPage(root.foot.page, root.foot) : Qt.point(root.width / 2, root.height)
        readonly property bool inReach: !root.settled || root.everything || (root.view.mapFromPage(root.head.page, root.head).y < root.height && root.view.mapFromPage(root.foot.page, root.foot).y > 0)

        objectName: "selectionBar"
        accessibleName: I18n.tr("Selection", "accessible name of the buttons at selected text")
        x: root.view.snapped(Math.max(gap, Math.min(root.width - width - gap, above.x - width / 2)))
        y: {
            const over = above.y - gap - height;
            const under = below.y + gap;
            const lowest = root.height - height - gap;
            return root.view.snapped(over >= gap ? Math.min(over, lowest) : under <= lowest && !root.everything ? under : gap);
        }
        height: Style.buttonHeightS + 2 * Style.spacingXS
        opacity: shown ? 1 : 0
        visible: opacity > 0
        enabled: shown

        transform: Translate {
            y: bar.shown ? 0 : bar.gap

            Behavior on y {
                enabled: !Style.reduceMotion
                DAnim {
                    duration: Style.expressiveDurations.expressiveFastSpatial
                    easing.bezierCurve: Style.expressiveCurves.expressiveFastSpatial
                }
            }
        }

        Behavior on opacity {
            enabled: !Style.reduceMotion
            DAnim {
                duration: Style.expressiveDurations.expressiveFastEffects
                easing.bezierCurve: Style.expressiveCurves.expressiveFastEffects
            }
        }

        SelectionActions {
            document: root.document
            selection: root.range
            onDone: root.clear()
        }

        DIconButton {
            objectName: "copySelection"
            focusPolicy: Qt.TabFocus
            iconName: "content_copy"
            iconSize: Style.iconSizeMedium
            width: buttonSize
            tooltipText: Shortcuts.hint(I18n.tr("Copy", "action"), "copy")
            onClicked: root.copy()
        }
    }
}
