import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Modules.Edit
import qs.Services

// What happens when another program changed the file of a document. It is loaded at once when nothing gets lost by that,
// and otherwise the user decides. A document that isn't in front waits.
OverlayDialog {
    id: root

    required property SaveFlow saving
    property PdfDocument document: null
    // something else is asked at the moment
    property bool held: false

    readonly property bool possible: document !== null && !saving.underway(document) && !document.reloading && !begun
    readonly property bool due: document !== null && document.diskChanges !== document.diskSeen && !held && possible
    property PdfDocument asked: null
    property bool begun: false

    // Before the document is asked for the new version. then has to be called when that may happen.
    signal starting(var then)

    // A text box that is open, even when nothing was typed yet, or something that is being drawn or moved.
    function inHand(source: PdfDocument): bool {
        return EditState.document === source && (EditState.typing !== null || EditState.stroke !== null || EditState.held !== null);
    }

    // Changes with everything the user does to the document, finished or not.
    function stateOf(source: PdfDocument): string {
        return JSON.stringify([source.docId, source.rev, saving.unfinished(source), EditState.held?.id, EditState.unfinished(source)]);
    }

    function decide(): void {
        if (!due)
            return;
        if (saving.atStake(document) || inHand(document))
            tell("changed");
        else
            reload(false, false);
    }

    function tell(notice: string): void {
        document.diskSeen = document.diskChanges;
        document.diskNotice = notice;
    }

    function request(): void {
        if (!possible)
            return;
        if (saving.atStake(document))
            question();
        else
            proceed(false);
    }

    function question(): void {
        asked = document;
        open();
    }

    function proceed(discard: bool): void {
        if (document.diskNotice !== "locked") {
            reload(discard, true);
            return;
        }
        EditState.forget(document);
        document.reopen();
    }

    function dismiss(): void {
        document.diskNotice = "";
    }

    // wanted: the user asked for it, and learns when it fails.
    function reload(discard: bool, wanted: bool): void {
        const source = document;
        const life = source.life;
        const before = stateOf(source);
        // a text box without anything new may be open when the user asks
        const allowed = discard || inHand(source);
        const untouched = () => !saving.underway(source) && stateOf(source) === before && (allowed || !inHand(source));
        source.diskSeen = source.diskChanges;
        begun = true;
        starting(() => {
            begun = false;
            if (life.over)
                return;
            if (untouched())
                send(source, discard, wanted, untouched);
            else
                refuse(source, discard, wanted);
        });
    }

    function refuse(source: PdfDocument, discard: bool, wanted: bool): void {
        source.diskNotice = "changed";
        if (wanted && !discard && source === document)
            question();
    }

    function send(source: PdfDocument, discard: bool, wanted: bool, untouched: var): void {
        source.reload(discard, wanted, untouched, answer => {
            switch (answer.ok ? "" : answer.code) {
            case "":
                return;
            case "SAME":
                source.diskNotice = "";
                return;
            case "PASSWORD":
                source.diskNotice = "locked";
                return;
            case "UNSAVED":
                refuse(source, discard, wanted);
                return;
            case "UNREADY":
            case "NOTFOUND":
                if (!wanted)
                    return;
                break;
            }
            source.diskNotice = "changed";
            if (wanted)
                ToastService.show(I18n.tr("Couldn't reload the file", "toast"));
        });
    }

    title: I18n.tr("Reload file?", "title of a question")
    supportingText: I18n.tr("Your unsaved changes will be lost.", "question before reloading a file")
    onAccepted: {
        if (!opened)
            return;
        close();
        if (asked === document && document !== null)
            proceed(true);
    }
    onRejected: close()
    onDueChanged: Qt.callLater(decide)
    onDocumentChanged: {
        if (visible)
            close();
    }

    actions: [
        DButton {
            objectName: "reload-cancel"
            variant: "text"
            text: I18n.tr("Cancel", "button")
            onClicked: root.rejected()
        },
        DButton {
            objectName: "reload-accept"
            text: I18n.tr("Reload", "button that opens the new version of a file")
            onClicked: root.accepted()
        }
    ]
}
