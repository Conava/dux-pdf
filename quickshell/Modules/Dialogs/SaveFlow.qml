import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Modules.Comments
import qs.Modules.Edit
import qs.Modules.Forms
import qs.Services
import "RedactText.js" as RedactText

Item {
    id: root

    property PropertiesDialog properties: null
    property CommentCard card: null

    property var questions: []
    readonly property var question: yielding || signing ? null : questions[0] ?? Documents.originals[0] ?? null
    property var shown: null
    property var closing: null
    property PdfDocument leaving: null
    property bool storing: false

    // what runs once nothing of the document is on its way any more
    property var waiting: []

    readonly property bool opened: questions.length > 0 || Documents.originals.length > 0 || closing !== null
    // the pages being inserted have a question of their own, and saving waits for them
    readonly property bool yielding: storing && (Inserts.current(leaving)?.question ?? null) !== null
    // A question about closing brings its document to the front, a plain save waits until it is there.
    readonly property PdfDocument unanswered: waiting.map(entry => entry.document).find(document => document === (storing ? leaving : Documents.current) && (Inserts.current(document)?.question ?? null) !== null && Inserts.attended !== document) ?? null
    readonly property bool signing: Documents.tabs.some(tab => tab.signatureWaiters !== null)
    // how often something was saved, so a late count doesn't speak for another save
    property int saves: 0
    readonly property bool leavingAtStake: leaving !== null && atStake(leaving)
    readonly property bool leavingUnderway: leaving !== null && underway(leaving)
    readonly property bool someDue: waiting.some(due)

    // the time in ms, replaced by tests
    property var clock: () => Date.now()

    signal canceled
    signal gridNeeded

    onClosingChanged: EditState.closing = closing !== null

    // Everything that closes a document asks this.
    function atStake(document: PdfDocument): bool {
        return document.dirty || underway(document) || unfinished(document) || failed(document) || (document.recovery !== "" && !closing?.quitting);
    }

    // Something that ends by itself, after which the document may have changes or be in its file.
    function underway(document: PdfDocument): bool {
        return !idle(document) || picker.document === document;
    }

    function idle(document: PdfDocument): bool {
        return !document.busy && !document.saving && Inserts.current(document) === null;
    }

    // An answer to the question about closing also waits for an open file dialog, which may be about to save.
    function due(entry: var): bool {
        return entry.plain ? idle(entry.document) : !underway(entry.document);
    }

    function unfinished(document: PdfDocument): bool {
        return EditState.unsent(document) || (properties !== null && properties.edited && properties.document === document);
    }

    function failed(document: PdfDocument): bool {
        return questions.some(entry => entry.kind !== "close" && entry.document === document);
    }

    // Also during a running save: another one follows if there are changes by then.
    function save(document: PdfDocument): void {
        if (waiting.some(entry => entry.plain && entry.document === document))
            return;
        whenIdle(document, true, () => {
            if (failed(document))
                return;
            if (document.dirty) {
                storeChanged(document);
                return;
            }
            // a reply that waits for its button goes into the file too
            card?.sendReplies(document);
            keepingField(() => document.finishRequested());
            whenIdle(document, true, () => {
                if (document.dirty)
                    storeChanged(document);
                else
                    tellUnfinished(document);
            });
        });
    }

    function storeChanged(document: PdfDocument): void {
        if (document.path !== "" || picker.document === null)
            store(document, {}, null);
    }

    function saveAs(document: PdfDocument): void {
        if (picker.document === null)
            storeElsewhere(document, "", null);
    }

    // then gets the documents whose changes were given up. It isn't called when the user canceled. Quitting leaves
    // changes that aren't back yet for the next start.
    function confirm(documents: var, quitting: bool, then: var): void {
        cancelClosing();
        closing = {
            "documents": documents.filter(document => document.ready || document.recovery !== ""),
            "quitting": quitting,
            "dropped": [],
            "then": then
        };
        advance();
    }

    function advance(): void {
        const flow = closing;
        if (!flow || storing || signing)
            return;
        // the tab stays, or nobody would learn that its changes couldn't be brought back
        const lost = flow.quitting ? null : flow.documents.find(document => Documents.tabs.includes(document) && !flow.dropped.includes(document) && document.stage === "failed");
        if (lost) {
            Documents.current = lost;
            cancelClosing();
            return;
        }
        const next = flow.documents.find(document => Documents.tabs.includes(document) && !flow.dropped.includes(document) && atStake(document)) ?? null;
        if (leaving !== next) {
            questions = questions.filter(entry => entry.kind !== "close");
            leaving = next;
            patience.stop();
            patience.over = false;
        }
        if (!next) {
            closing = null;
            flow.then(flow.dropped);
            return;
        }
        const asking = questions.some(entry => entry.kind === "close");
        if (failed(next)) {
            if (asking)
                questions = questions.filter(entry => entry.kind !== "close");
            return;
        }
        if (asking)
            return;
        if (underway(next) && !patience.over) {
            patience.start();
            return;
        }
        Documents.current = next;
        ask({
            "kind": "close",
            "document": next
        }, false);
    }

    function whenIdle(document: PdfDocument, plain: bool, then: var): void {
        waiting = [...waiting,
            {
                "document": document,
                "plain": plain,
                "then": then
            }
        ];
    }

    // one at a time, because each may keep its document busy again
    function goOn(): void {
        const next = waiting.find(due);
        if (!next)
            return;
        waiting = waiting.filter(entry => entry !== next);
        next.then();
    }

    function callUp(): void {
        if (!unanswered)
            return;
        const document = unanswered;
        Documents.current = document;
        // pages only go in while editing
        if (!document.editing)
            document.setMode("edit");
        gridNeeded();
    }

    function tellUnfinished(document: PdfDocument): void {
        if (!unfinished(document))
            return;
        ToastService.show(undrawable(document) ? EditState.missingText() : I18n.tr("An unfinished change isn't in the file", "toast after saving"));
    }

    // It isn't sent, so there is nothing to ask about.
    function undrawable(document: PdfDocument): bool {
        return EditState.typing?.document === document && EditState.typedMissing !== "";
    }

    function sendUnfinished(document: PdfDocument): void {
        card?.close();
        if (properties?.edited && properties.document === document)
            properties.finish();
        if (EditState.drawing?.document === document)
            EditState.finishDrawing();
        card?.sendReplies(document);
        document.finishRequested();
    }

    function stayUnfinished(document: PdfDocument): void {
        tellUnfinished(document);
        cancelClosing();
        canceled();
        if (!document.editing && !EditState.staysReading(document))
            document.setMode("edit");
    }

    function cancelClosing(): void {
        closing = null;
        leaving = null;
        storing = false;
        patience.stop();
        patience.over = false;
        questions = questions.filter(entry => entry.kind !== "close");
    }

    function store(document: PdfDocument, options: var, done: var): void {
        if (!options.path && (document.path === "" || document.needsName)) {
            storeElsewhere(document, "", done);
            return;
        }
        card?.sendReplies(document);
        keepingField(() => document.save(options, answer => {
                if (answer.ok && unfinished(document))
                    tellUnfinished(document);
                else if (answer.ok)
                    saySaved(document);
                if (answer.ok || answer.code === "CANCELED") {
                    done?.(answer.ok);
                    return;
                }
                ask({
                    "kind": answer.code === "CHANGED" ? "changed" : "failed",
                    "document": document,
                    "code": answer.code,
                    "refused": answer,
                    "kept": answer.kept ?? "",
                    "options": options,
                    "done": done
                }, done !== null);
            }));
    }

    // Nothing waits for the count, which takes a while with many pages. A document that is closed by then drops it.
    function saySaved(document: PdfDocument): void {
        const saved = I18n.tr("Saved", "toast");
        const save = ++saves;
        ToastService.show(saved);
        document.request("annots.count", null, counted => {
            if (counted.ok && save === saves && !opened && ToastService.message === saved && Documents.current === document && Object.values(counted.counts).some(page => page.redact > 0))
                ToastService.show(I18n.tr("Saved. Marked text isn't removed until Apply.", "toast after saving with redaction marks left"));
        });
    }

    // A form field that is being typed in keeps the keyboard.
    function keepingField(finish: var): void {
        FormState.keeping = true;
        finish();
        FormState.keeping = false;
    }

    function storeElsewhere(document: PdfDocument, folder: string, done: var): void {
        const path = document.path;
        const start = folder || (path === "" ? picker.documentsFolder : AppPaths.folderOf(path));
        const name = document.needsName ? RedactText.suggestedName(document.title, nameOf(document), I18n.tr) : path === "" ? nameOf(document) + ".pdf" : document.title;
        picker.pick(document, name, start, (chosen, exists) => {
            const options = {
                "path": chosen
            };
            if (chosen === "")
                done?.(false);
            else if (exists)
                ask({
                    "kind": "exists",
                    "document": document,
                    "options": options,
                    "done": done
                }, done !== null);
            else
                store(document, options, done);
        });
    }

    function nameOf(document: PdfDocument): string {
        return document?.title || I18n.tr("Untitled", "name of a new document");
    }

    function reason(failure: var): string {
        if (failure.kept)
            return kept.reason(failure.code);
        switch (failure.code) {
        case "EACCES":
            return I18n.tr("No permission to write to this file.", "why a document couldn't be saved");
        case "NOSPACE":
            return I18n.tr("The disk is full.", "why a document couldn't be saved");
        case "INVALID":
            return I18n.tr("This file is already open.", "why a document couldn't be saved");
        case "TOOLARGE":
            return failure.document.needsName ? I18n.tr("The file is too large to remove something from it for certain. Nothing was saved.", "why a document couldn't be saved") : I18n.tr("Saving this document needs too much memory. The original file stays as it was.", "why a document couldn't be saved");
        case "REDACT":
            const why = RedactText.partlyShown(failure.refused, failure.document.pages, I18n.tr);
            if (why !== "")
                return why + " " + I18n.tr("Nothing was saved.", "after why redacting failed");
            return I18n.tr("What was redacted can't be removed for certain, so nothing was saved.", "why a document couldn't be saved");
        case "REOPEN":
            return I18n.tr("Another program changed the file while it was open. Open the file again.", "why a document couldn't be saved");
        case "UNENCODABLE":
            return I18n.tr("A text box has a character that no installed font contains.", "why a document couldn't be saved");
        case "UNBUILT":
            return I18n.tr("This change can't be saved. It is still here.", "why a document couldn't be saved");
        }
        return I18n.tr("The changes are still here. Another place may work.", "why a document couldn't be saved");
    }

    function interruption(original: var): string {
        if (original.damaged)
            return kept.reason(original.code);
        switch (original.code) {
        case undefined:
            return I18n.tr("The file may be damaged. The original is kept here:", "after a crash while saving, a path follows");
        case "EACCES":
            return I18n.tr("No permission to write to this file. The original is kept here:", "why the original of a file couldn't be restored, a path follows");
        case "NOSPACE":
            return I18n.tr("The disk is full. The original is kept here:", "why the original of a file couldn't be restored, a path follows");
        case "TIMEOUT":
            return I18n.tr("The drive of this file doesn't answer. The original is kept here:", "why the original of a file couldn't be restored, a path follows");
        case "CHANGED":
            return I18n.tr("Another window or program is changing this file. The original is kept here:", "why the original of a file couldn't be restored, a path follows");
        case "INVALID":
            return I18n.tr("Something else has the name of this file now. The original is kept here:", "why the original of a file couldn't be restored, a path follows");
        case "NOTFOUND":
            return I18n.tr("The original is gone. The file may be damaged.", "why the original of a file couldn't be restored");
        case "NOFOLDER":
            return I18n.tr("The folder of this file is gone. The original is kept here:", "why the original of a file couldn't be restored, a path follows");
        }
        return I18n.tr("The original couldn't be restored. It is kept here:", "a path follows");
    }

    function ask(question: var, first: bool): void {
        // "Saved" from the time before would contradict it
        if (question.kind !== "close")
            ToastService.dismiss();
        questions = first ? [question, ...questions] : [...questions, question];
    }

    function present(): void {
        // The reason why it couldn't be restored has come. It moves the buttons.
        if (dialog.visible && question?.kind === "interrupted" && question.id === shown.id) {
            shown = question;
            dialog.shownAt = root.clock();
            return;
        }
        if (dialog.visible && shown !== question) {
            dialog.close();
            return;
        }
        if (!question || dialog.visible)
            return;
        shown = question;
        dialog.shownAt = root.clock();
        dialog.open();
    }

    function drop(question: var): void {
        questions = questions.filter(entry => entry !== question);
    }

    function accept(): void {
        if (!dialog.answerable)
            return;
        const asked = question;
        if (asked.kind === "interrupted") {
            restore();
            return;
        }
        if (asked.kind !== "close") {
            drop(asked);
            storeElsewhere(asked.document, asked.kind === "failed" ? picker.documentsFolder : "", asked.done);
            return;
        }
        const flow = closing;
        const document = asked.document;
        const stored = saved => {
            if (closing !== flow)
                return;
            storing = false;
            // It stays open for what the file doesn't have.
            if (saved && unfinished(document))
                stayUnfinished(document);
            else
                advance();
        };
        storing = true;
        sendUnfinished(document);
        whenIdle(document, false, () => {
            if (closing !== flow)
                return;
            // Saving now would only ask the same question again.
            if (unfinished(document) && !undrawable(document))
                stayUnfinished(document);
            else if (document.dirty || document.path === "")
                store(document, {}, stored);
            else
                stored(true);
        });
    }

    // The second half of a double click on the question before doesn't count.
    function justShown(): bool {
        return root.clock() - dialog.shownAt < Application.styleHints.mouseDoubleClickInterval;
    }

    function giveUp(): void {
        if (!dialog.answerable || justShown())
            return;
        const asked = question;
        if (asked.kind === "close") {
            closing.dropped.push(asked.document);
            advance();
            return;
        }
        drop(asked);
        store(asked.document, Object.assign({}, asked.options, {
            "overwrite": true
        }), asked.done);
    }

    // The message comes by itself, so also an Enter meant for something else must not count.
    function restore(): void {
        if (dialog.answerable && !justShown())
            Documents.restoreOriginal(question.id);
    }

    // Also possible while a save for closing runs: the save goes on, the closing doesn't.
    function cancel(): void {
        const asked = question;
        if (!dialog.opened || shown !== asked)
            return;
        if (asked.kind === "interrupted") {
            // A stray click must not leave the focus on Close, where Enter would press it.
            if (justShown()) {
                dialog.takeFocus();
                return;
            }
            Documents.dropOriginal(asked.id);
            return;
        }
        if (asked.kind !== "close")
            drop(asked);
        if (asked.done) {
            asked.done(false);
        } else if (closing?.documents.includes(asked.document)) {
            cancelClosing();
            canceled();
        }
    }

    Binding {
        target: FormState
        property: "held"
        value: root.opened || picker.document !== null
    }

    onQuestionChanged: present()
    // later, so that whatever ends has told its result by then: a failed save asks its question
    onQuestionsChanged: Qt.callLater(advance)
    onSigningChanged: Qt.callLater(advance)
    onLeavingAtStakeChanged: Qt.callLater(advance)
    onLeavingUnderwayChanged: Qt.callLater(advance)
    onWaitingChanged: Qt.callLater(goOn)
    onSomeDueChanged: Qt.callLater(goOn)
    // later, because the grid closes when another document comes to the front
    onUnansweredChanged: Qt.callLater(callUp)

    Connections {
        target: Documents
        function onTabsChanged() {
            root.questions = root.questions.filter(entry => Documents.tabs.includes(entry.document));
            root.waiting = root.waiting.filter(entry => Documents.tabs.includes(entry.document));
        }
    }

    Timer {
        id: patience

        property bool over: false

        interval: Timing.hold
        onTriggered: {
            over = true;
            root.advance();
        }
    }

    SavePicker {
        id: picker
    }

    SavingNotice {
        active: Documents.tabs.some(tab => tab.saving && tab.signatureWaiters === null)
    }

    OverlayDialog {
        id: dialog

        property real shownAt: 0
        readonly property string kind: root.shown?.kind ?? ""
        readonly property string name: kind === "exists" ? AppPaths.baseName(root.shown.options.path) : kind === "interrupted" ? AppPaths.baseName(root.shown.path) : root.nameOf(root.shown?.document ?? null)
        // no other place helps against these
        readonly property bool savable: kind !== "interrupted" && !["UNENCODABLE", "TOOLARGE", "REOPEN", "REDACT", "UNBUILT"].includes(root.shown?.code)
        readonly property bool redacted: kind === "close" && (root.shown?.document?.needsName ?? false)
        // changes that aren't back yet can only be given up
        readonly property bool pending: kind === "close" && (root.shown?.document?.recovery ?? "") !== ""
        readonly property bool restoring: kind === "interrupted" && Documents.restoring.includes(root.shown.id)
        readonly property bool restorable: !restoring && root.shown?.code !== "NOTFOUND"
        readonly property bool settling: root.storing && kind === "close"
        readonly property bool answerable: opened && !settling && root.question !== null && root.shown === root.question

        title: {
            switch (kind) {
            case "changed":
            case "exists":
                return I18n.tr("Overwrite %1?", "title of a question, %1 is a file name").arg(name);
            case "failed":
                return I18n.tr("Couldn't save %1", "title of a question, %1 is a file name").arg(name);
            case "interrupted":
                return I18n.tr("Saving %1 was interrupted", "title of a message, %1 is a file name").arg(name);
            }
            return I18n.tr("Save changes to %1?", "title of a question, %1 is a file name").arg(name);
        }
        supportingText: {
            switch (kind) {
            case "changed":
                return I18n.tr("Another window or program changed this file.", "question before saving");
            case "exists":
                return I18n.tr("A file with this name already exists.", "question before saving");
            case "failed":
                return root.reason(root.shown);
            case "interrupted":
                return root.interruption(root.shown);
            }
            return redacted ? I18n.tr("The redaction isn't saved yet. Unsaved changes will be lost.", "question before closing a document") : I18n.tr("Unsaved changes will be lost.", "question before closing a document");
        }
        acceptEnabled: answerable && (kind === "interrupted" ? restorable : savable && !pending)
        // a click next to it would dismiss a message for good that nobody has read
        closeEnabled: kind !== "interrupted"
        toastActions: kind === "interrupted"
        // somebody who was typing when the message came may go on with Enter
        onCharacterEntered: {
            if (kind === "interrupted")
                shownAt = root.clock();
        }
        onAccepted: root.accept()
        onRejected: root.cancel()
        onClosed: root.present()

        Shortcut {
            sequence: "Escape"
            enabled: dialog.opened && !dialog.closeEnabled
            autoRepeat: false
            onActivated: root.cancel()
        }

        KeptOriginal {
            id: kept

            objectName: "save-kept"
            path: dialog.kind === "interrupted" && root.shown.code === "NOTFOUND" ? "" : root.shown?.kept ?? ""
        }

        StyledText {
            width: parent?.width ?? 0
            visible: later.count > 0
            text: I18n.tr("A later save was interrupted too. The version before that save is kept here:", "in the message about an interrupted save, a path follows")
            color: Style.onSurfaceVariant
            font.pixelSize: Style.fontSizeMedium
            wrapMode: Text.Wrap
        }

        Repeater {
            id: later

            model: dialog.kind === "interrupted" ? root.shown.later ?? [] : []

            KeptOriginal {
                required property string modelData

                path: modelData
                name: I18n.tr("Path of a later version", "name of a field for screen readers")
            }
        }

        actions: [
            DButton {
                objectName: "save-cancel"
                variant: "text"
                text: dialog.savable ? I18n.tr("Cancel", "button") : I18n.tr("Close", "button")
                onClicked: root.cancel()
            },
            DButton {
                objectName: "save-restore"
                visible: dialog.kind === "interrupted"
                enabled: dialog.restorable
                busy: dialog.restoring
                // it always has room for the spinner
                property real idleWidth: 0
                width: idleWidth
                onImplicitWidthChanged: {
                    if (!busy)
                        idleWidth = implicitWidth + iconSize + Style.spacingS;
                }
                text: I18n.tr("Restore original", "button that puts the kept original back into the file")
                onClicked: root.accept()
            },
            DButton {
                objectName: "save-give-up"
                visible: !["failed", "interrupted"].includes(dialog.kind)
                variant: "tonal"
                danger: true
                enabled: !dialog.settling
                text: dialog.kind === "close" ? I18n.tr("Don't save", "button") : I18n.tr("Overwrite", "button")
                onClicked: root.giveUp()
            },
            DButton {
                objectName: "save-accept"
                visible: dialog.savable && !dialog.pending
                enabled: !dialog.settling
                text: dialog.kind === "close" && !dialog.redacted ? I18n.tr("Save", "action") : I18n.tr("Save as…", "action that asks for a file")
                onClicked: root.accept()
            }
        ]
    }
}
