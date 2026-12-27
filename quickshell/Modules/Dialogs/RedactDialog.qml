import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Services
import "RedactText.js" as RedactText

// Applies the redaction marks of a document: the backend first tries it out, then the user is asked what the answer
// says. It is also what shows how far a check or the saving of a redacted document is.
OverlayDialog {
    id: root

    // the one in front
    property PdfDocument document: null
    property PdfDocument target: null
    property bool checking: false
    property bool sent: false
    property var found: null
    property int areas: 0
    // why it couldn't be done, or empty
    property string failure: ""
    property var refused: null
    // answers to an earlier check don't count
    property int run: 0
    property string told: ""
    // what the toast says once the check takes long
    property var latest: null
    // how far each save of a redacted document is, by docId, and whose progress was told last
    property var reached: ({})
    property string shownFor: ""
    // the document whose finished file the backend holds for the save
    property string held: ""

    readonly property bool ready: checking && !sent && target !== null && !target.busy && !target.saving
    readonly property var said: found ? RedactText.lines(found, numbers(), I18n.tr) : []

    function start(source: PdfDocument): void {
        // shown, not visible: the question may still be fading when it has to be asked anew
        if (!source || checking || shown)
            return;
        target = source;
        found = null;
        failure = "";
        sent = false;
        checking = true;
        told = "";
        shownFor = "";
        latest = {
            "message": I18n.tr("Checking…", "toast while the pages are checked before redacting"),
            "share": -1
        };
        patience.restart();
    }

    // Changes that are on their way go first.
    function send(): void {
        if (!ready)
            return;
        const source = target;
        const id = ++run;
        sent = true;
        source.request("redact.check", null, answer => {
            if (id !== run)
                return;
            if (!answer.ok) {
                if (answer.code === "STALE")
                    again();
                else if (answer.code === "CANCELED" || answer.code === "NODOC")
                    stop();
                else
                    fail(answer);
                return;
            }
            source.request("annots.count", null, counted => {
                if (id !== run)
                    return;
                // a change on its way would outdate the question, so that means checking again too
                if (!counted.ok)
                    fail(counted);
                else if (answer.rev !== source.rev || source.busy)
                    again();
                else
                    ask(answer, Object.values(counted.counts).reduce((sum, page) => sum + (page.redact ?? 0), 0));
            });
        });
    }

    function again(): void {
        sent = false;
    }

    function ask(answer: var, marked: int): void {
        stop();
        found = answer;
        areas = marked;
        held = target.docId;
        open();
    }

    function fail(answer: var): void {
        stop();
        refused = answer;
        failure = answer.code;
        open();
    }

    // The check is over, whatever came of it.
    function stop(): void {
        run++;
        checking = false;
        patience.stop();
        if (ToastService.active && ToastService.message === told)
            ToastService.dismiss();
        told = "";
        shownFor = "";
    }

    function cancel(): void {
        if (!checking)
            return;
        if (sent)
            target?.request("redact.stop", null, null);
        stop();
    }

    function progress(message: string, share: real, cancels: bool): void {
        // another message is read first
        if (told !== "" && ToastService.active && ToastService.message !== told)
            return;
        told = message;
        ToastService.show(message, {
            // longer than the backend works on one file
            "duration": 300000,
            "progress": share,
            "actionLabel": cancels ? I18n.tr("Cancel", "button") : "",
            "action": cancels ? () => root.cancel() : null
        });
    }

    function saved(docId: string): void {
        const far = reached[docId];
        shownFor = docId;
        progress(far?.message ?? I18n.tr("Saving…", "toast while a file is written"), far?.share ?? -1, false);
    }

    function numbers(): var {
        const found = {};
        (target?.pages ?? []).forEach((page, i) => found[page[0]] = i + 1);
        return found;
    }

    function apply(): void {
        const source = target;
        const checked = found;
        if (!opened || !source || !checked)
            return;
        held = "";
        close();
        source.enqueue({
            "method": "doc.edit",
            "params": {
                "baseRev": checked.rev,
                "op": {
                    "type": "redact.apply",
                    "picture": checked.pages.filter(page => page.picture).map(page => page.page)
                }
            },
            // what was asked about is what gets done, so a change in between means asking again
            "once": true,
            "callback": answer => {
                if (answer.ok || answer.code === "CANCELED")
                    return;
                if (answer.code === "STALE")
                    root.start(source);
                else
                    root.fail(answer);
            }
        });
    }

    title: {
        if (failure !== "")
            return I18n.tr("Couldn't redact", "title of a message");
        return found ? RedactText.title(areas, I18n.tr) : "";
    }
    supportingText: {
        switch (failure) {
        case "":
            return said[0]?.text ?? "";
        case "REDACT":
            const why = RedactText.partlyShown(refused, target?.pages ?? [], I18n.tr);
            if (why !== "")
                return why + " " + I18n.tr("Nothing was changed.", "after why redacting failed");
            return I18n.tr("What is marked can't be removed for certain. Nothing was changed.", "why redacting failed");
        case "TOOLARGE":
            return I18n.tr("This file is too large to remove something from it for certain. Nothing was changed.", "why redacting failed");
        }
        return I18n.tr("The document couldn't be checked. Nothing was changed.", "why redacting failed");
    }
    // Enter alone doesn't remove anything
    acceptEnabled: false
    // later, because sending changes what ready is made of
    onReadyChanged: Qt.callLater(send)
    onRejected: close()
    onShownChanged: {
        if (shown || held === "")
            return;
        Backend.call("redact.stop", {
            "docId": held
        }, null);
        held = "";
    }
    onDocumentChanged: {
        if (target === document)
            return;
        cancel();
        close();
    }

    Connections {
        target: root.target
        function onDocIdChanged() {
            root.cancel();
            root.close();
        }
        function onModeChanged() {
            if (!root.target.editing) {
                root.cancel();
                root.close();
            }
        }
    }

    // A save that fails, or whose tab is closed, leaves its progress up otherwise.
    readonly property var storing: Documents.tabs.filter(tab => tab.saving && tab.needsName).map(tab => tab.docId)
    onStoringChanged: {
        for (const id in reached) {
            if (!storing.includes(id))
                delete reached[id];
        }
        if (checking || storing.includes(shownFor))
            return;
        if (shownFor !== "" && storing.length > 0) {
            saved(storing[0]);
            return;
        }
        if (ToastService.active && ToastService.message === told)
            ToastService.dismiss();
        told = "";
        shownFor = "";
    }

    // Only the proof of several pages is worth counting; until then the plain message stays.
    Component.onCompleted: Backend.subscribe("redact", event => {
        const counts = event.step === "check" && event.pages > 1;
        const count = I18n.tr("Checking page %1 of %2", "toast while the redacted pages are checked").arg(event.done + 1).replace("%2", event.pages);
        if (checking && target?.docId === event.docId) {
            latest = {
                "message": counts ? count : I18n.tr("Checking…", "toast while the pages are checked before redacting"),
                "share": counts ? event.done / event.pages : -1
            };
            if (!patience.running)
                progress(latest.message, latest.share, true);
        } else if (Documents.tabs.some(tab => tab.docId === event.docId && tab.saving && tab.needsName)) {
            reached[event.docId] = {
                "message": counts ? count : I18n.tr("Saving…", "toast while a file is written"),
                "share": counts ? event.done / event.pages : -1
            };
            if (counts || told !== "")
                saved(event.docId);
        }
    })

    // a short check is over before anything is said
    Timer {
        id: patience

        interval: Timing.settle
        onTriggered: root.progress(root.latest.message, root.latest.share, true)
    }

    Repeater {
        model: root.failure === "" ? root.said.slice(1) : []

        Rectangle {
            id: entry

            required property var modelData
            readonly property int inset: modelData.warning ? Style.spacingS : 0
            readonly property color ink: modelData.warning ? Style.onErrorContainer : Style.onSurfaceVariant

            width: parent?.width ?? 0
            height: line.height + 2 * inset
            radius: Style.cornerRadiusS
            color: modelData.warning ? Style.errorContainer : "transparent"

            Row {
                id: line

                x: entry.inset
                y: entry.inset
                width: entry.width - 2 * entry.inset
                spacing: Style.spacingS

                DIcon {
                    id: warning

                    visible: entry.modelData.warning
                    name: "warning"
                    size: Style.iconSizeSmall
                    color: entry.ink
                }

                StyledText {
                    width: line.width - (warning.visible ? warning.width + line.spacing : 0)
                    text: entry.modelData.text
                    textFormat: Text.PlainText
                    color: entry.ink
                    font.pixelSize: Style.fontSizeMedium
                    wrapMode: Text.Wrap
                    Accessible.role: Accessible.StaticText
                    Accessible.name: text
                }
            }
        }
    }

    actions: [
        DButton {
            objectName: "redact-cancel"
            variant: "text"
            text: root.failure === "" ? I18n.tr("Cancel", "button") : I18n.tr("Close", "button")
            onClicked: root.rejected()
        },
        DButton {
            objectName: "redact-accept"
            visible: root.failure === ""
            variant: "tonal"
            danger: true
            text: I18n.tr("Remove", "button that removes what is marked for redaction")
            onClicked: root.apply()
        }
    ]
}
