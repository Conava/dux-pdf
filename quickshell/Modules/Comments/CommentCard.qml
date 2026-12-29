pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Modules.View
import qs.Services
import qs.Widgets
import "../Sidebar/SidebarLogic.js" as Logic

Item {
    id: root

    property PdfDocument document: null
    property PageView view: null
    // Not for a text box: its comment is the text it shows, so it is reported by boxActivated instead of opened.
    property bool editable: false
    property bool aside: false

    property var annotation: null
    property bool opened: false
    readonly property bool writable: editable && (annotation?.can.comment ?? false)
    readonly property bool changeable: (annotation?.can.comment ?? false) || annotation?.kind !== "textbox" && (annotation?.can.color ?? false)

    // as the field gives it back, whose line breaks may differ from the annotation's
    property string unchanged: ""
    property var sent: null
    readonly property bool unsent: opened && editor.text !== unchanged
    readonly property string typed: editor.text

    // the replies to the annotation and the statuses other apps gave it
    property var thread: ({
            "replies": [],
            "states": []
        })
    // the reply that was chosen in the list of annotations
    property string at: ""
    readonly property ReplyDrafts replies: ReplyDrafts {}
    readonly property var replyDraft: (annotation ? replies.entries[annotation.id] : null) ?? null

    property int asked: 0
    property int threadAsked: 0

    // Answered with accepted() or take().
    signal submitted(string text)
    signal abandoned(string text)
    signal editRequested
    signal deleteRequested
    signal boxActivated(var annot)
    signal colorPicked(string color)
    signal widthPicked(int width)
    // Answered with replies.answered().
    signal replySubmitted(var draft)
    signal replyRemoved(var reply)

    function isTyping(): bool {
        return editor.getActiveFocus() || replyField.getActiveFocus() || list.typing;
    }

    // whether the field with the keyboard has something that wasn't sent yet
    function holdsTyped(): bool {
        if (editor.getActiveFocus())
            return unsent;
        if (replyField.getActiveFocus())
            return replyField.text !== "";
        return list.typing && thread.replies.map(reply => replies.find(reply.id)).some(draft => draft?.edit && draft.text !== draft.original);
    }

    function openFor(page: string, id: string): void {
        load(page, id, false);
    }

    function editFor(page: string, id: string): void {
        load(page, id, true);
    }

    function load(page: string, id: string, focused: bool): void {
        close();
        const request = ++asked;
        document?.request("page.info", {
            "page": page
        }, answer => {
            let found = answer.ok ? answer.annots.find(annot => annot.id === id) : null;
            if (request !== asked || !found)
                return;
            // a reply shows in the card of its comment
            const threads = Logic.threads(answer.annots);
            const thread = threads.find(thread => thread.annot.id === id || thread.replies.some(reply => reply.id === id));
            found = thread?.annot ?? found;
            if (editable && found.kind === "textbox") {
                view.ensureVisible(page, found.rect);
                boxActivated(found);
                return;
            }
            show(found, focused);
            takeThread(answer.annots);
            at = found.id === id ? "" : id;
            if (at !== "")
                Qt.callLater(reveal);
        });
    }

    function takeThread(annots: var): void {
        const found = Logic.threads(annots).find(thread => thread.annot.id === annotation?.id);
        thread = found ?? {
            "replies": [],
            "states": []
        };
    }

    function readThread(): void {
        const request = ++threadAsked;
        const id = annotation.id;
        document?.request("page.info", {
            "page": annotation.page
        }, answer => {
            if (request === threadAsked && answer.ok && annotation?.id === id)
                takeThread(answer.annots);
        });
    }

    // Scrolls the thread to the chosen reply.
    function reveal(): void {
        const item = list.itemOf(at);
        if (item)
            body.contentY = Math.max(0, Math.min(item.mapToItem(bodyContent, 0, 0).y, body.contentHeight - body.height));
    }

    function sendReply(id: string): void {
        const draft = replies.send(id);
        if (draft)
            replySubmitted(draft);
    }

    // Everything typed for the document goes into it, as before saving it.
    function sendReplies(source: PdfDocument): void {
        for (const draft of replies.of(source))
            sendReply(draft.id);
    }

    function answerTyped(): void {
        if (!document.canEdit) {
            Documents.restrictionQuestion(document);
            return;
        }
        sendReply(annotation.id);
    }

    function show(annot: var, focused: bool): void {
        view.ensureVisible(annot.page, annot.rect);
        const open = opened && annotation.id === annot.id;
        annotation = annot;
        if (!open) {
            sent = null;
            fill();
            thread = {
                "replies": [],
                "states": []
            };
            at = "";
            body.contentY = 0;
            replyField.text = replies.find(annot.id)?.text ?? "";
        }
        opened = true;
        if (!open)
            readThread();
        if (focused && writable) {
            editor.cursorPosition = editor.text.length;
            editor.forceActiveFocus();
        }
    }

    function follow(annot: var): void {
        if (opened && annotation.id === annot.id)
            annotation = annot;
    }

    function fill(): void {
        editor.text = annotation.text;
        unchanged = editor.text;
    }

    function close(): void {
        asked++;
        if (!opened)
            return;
        commit();
        leave();
    }

    function leave(): void {
        asked++;
        if (!opened)
            return;
        const lost = unsent && editor.text !== sent;
        // before the card turns disabled, which would keep the focus for the next time
        if (card.activeFocus)
            view.forceActiveFocus();
        // first, because closing also ends the editing it comes from
        if (lost)
            abandoned(editor.text);
        opened = false;
    }

    function commit(): void {
        if (!opened)
            return;
        // An edited reply goes in like an edited comment. A new one waits for its button.
        for (const reply of thread.replies) {
            if (replies.find(reply.id)?.edit)
                sendReply(reply.id);
        }
        if (editor.text === (sent ?? unchanged))
            return;
        sent = editor.text;
        submitted(editor.text);
    }

    function accepted(id: string, text: string): void {
        if (!opened || annotation.id !== id || sent !== text)
            return;
        unchanged = text;
        sent = null;
    }

    // A newer text in the field stays.
    function take(id: string, text: string): bool {
        if (!opened || !writable || annotation.id !== id)
            return false;
        if (sent === text)
            sent = null;
        if (editor.text === unchanged) {
            editor.text = text;
            editor.cursorPosition = text.length;
        }
        return true;
    }

    function refresh(pages: var): void {
        if (!opened || !pages.includes(annotation.page))
            return;
        const request = ++asked;
        const id = annotation.id;
        document.request("page.info", {
            "page": annotation.page
        }, answer => {
            if (request !== asked || !answer.ok)
                return;
            const found = answer.annots.find(annot => annot.id === id);
            if (!found) {
                leave();
                return;
            }
            annotation = found;
            takeThread(answer.annots);
            if (!unsent)
                fill();
            else
                // line breaks as the field gives them back
                unchanged = found.text.replace(/\r\n?|\u2028|\u2029/g, "\n");
        });
    }

    onDocumentChanged: close()
    onReplyDraftChanged: {
        if (replyField.text !== (replyDraft?.text ?? ""))
            replyField.text = replyDraft?.text ?? "";
    }

    Connections {
        target: root.document
        function onAnnotationsChanged(pages) {
            root.refresh(pages);
        }
    }

    Connections {
        target: root.view
        function onAnnotationActivated(page, id) {
            if (!root.opened || root.annotation.id !== id)
                root.openFor(page, id);
        }
        function onEmptyClicked() {
            root.close();
        }
    }

    FocusScope {
        id: card

        readonly property real gap: Style.spacingS
        readonly property rect place: {
            const view = root.view;
            const annot = root.annotation;
            if (!visible && !root.opened || !annot || view.indexById[annot.page] === undefined)
                return Qt.rect(0, 0, 0, 0);
            const toView = view.pageScale / view.pixelRatio;
            const corner = view.mapFromPage(annot.page, Qt.point(annot.rect[0], annot.rect[1]));
            return Qt.rect(corner.x, corner.y, annot.rect[2] * toView, annot.rect[3] * toView);
        }
        readonly property bool inSight: place.bottom > 0 && place.top < root.height && place.right > 0 && place.left < root.width
        readonly property bool fitsBelow: place.bottom + gap + height + gap <= root.height
        readonly property bool fitsAbove: place.top - gap - height - gap >= 0
        readonly property bool beside: !fitsBelow && !fitsAbove
        readonly property bool fitsAfter: place.right + gap + width + gap <= root.width

        objectName: "commentCard"
        x: {
            const at = !beside ? place.left : fitsAfter ? place.right + gap : place.left - gap - width;
            return root.view?.snapped(Math.max(gap, Math.min(root.width - width - gap, at))) ?? 0;
        }
        y: {
            const at = fitsBelow ? place.bottom + gap : fitsAbove ? place.top - gap - height : place.top;
            return root.view?.snapped(Math.max(gap, Math.min(root.height - height - gap, at))) ?? 0;
        }
        width: Math.min(Style.fieldDefaultWidth * 1.5, root.width - 2 * gap)
        height: content.height + 2 * Style.spacingM
        opacity: root.opened && !root.aside ? 1 : 0
        visible: opacity > 0
        enabled: root.opened
        scale: root.opened ? 1 : Style.popupEnterScale
        transformOrigin: beside ? (fitsAfter ? Item.TopLeft : Item.TopRight) : fitsBelow ? Item.TopLeft : Item.BottomLeft

        Accessible.role: Accessible.Dialog
        Accessible.name: title.text

        // Scrolled away, it would only cover the text being read.
        onInSightChanged: {
            if (!inSight && root.opened && !root.isTyping())
                root.close();
        }

        Behavior on opacity {
            enabled: !Style.reduceMotion
            DAnim {
                duration: Style.expressiveDurations.expressiveFastEffects
                easing.bezierCurve: Style.expressiveCurves.expressiveFastEffects
            }
        }

        Behavior on scale {
            enabled: !Style.reduceMotion
            DAnim {
                duration: Style.expressiveDurations.expressiveFastSpatial
                easing.bezierCurve: Style.expressiveCurves.expressiveFastSpatial
            }
        }

        ElevationShadow {
            anchors.fill: parent
            level: Style.elevationLevel2
            targetColor: Style.isLightMode ? Style.surfaceContainerHigh : Style.surfaceContainerHighest
            targetRadius: Style.cornerRadiusL
        }

        // nothing on the card reaches the page below
        MouseArea {
            anchors.fill: parent
            acceptedButtons: Qt.AllButtons
            hoverEnabled: true
            cursorShape: Qt.ArrowCursor
            onWheel: wheel => wheel.accepted = true
        }

        Column {
            id: content

            readonly property real room: {
                let taken = 2 * card.gap + 2 * Style.spacingM;
                for (const item of children) {
                    if (item !== body && item.visible && item.height > 0)
                        taken += item.height + spacing;
                }
                return Math.max(Style.buttonHeightS, root.height - taken);
            }

            anchors.left: parent.left
            anchors.right: parent.right
            anchors.top: parent.top
            anchors.margins: Style.spacingM
            spacing: Style.spacingS

            Item {
                width: parent.width
                height: Style.buttonHeightXS

                Row {
                    anchors.left: parent.left
                    anchors.right: copyButton.left
                    anchors.verticalCenter: parent.verticalCenter
                    spacing: Style.spacingS

                    DIcon {
                        id: kindIcon

                        anchors.verticalCenter: parent.verticalCenter
                        name: AnnotationKinds.icon(root.annotation?.kind ?? "")
                        size: Style.iconSizeMedium
                        color: Style.onSurfaceVariant

                        RedactIcon {
                            visible: root.annotation?.kind === "redact"
                            size: Style.iconSizeMedium
                            color: Style.onSurfaceVariant
                        }
                    }

                    StyledText {
                        id: title

                        anchors.verticalCenter: parent.verticalCenter
                        width: parent.width - kindIcon.width - parent.spacing
                        text: AnnotationKinds.title(root.annotation)
                        font.pixelSize: Style.fontSizeMedium
                        font.weight: Style.fontWeightMedium
                        color: Style.onSurface
                        elide: Text.ElideRight
                        wrapMode: Text.NoWrap
                    }
                }

                DActionButton {
                    id: copyButton

                    objectName: "copyComment"
                    anchors.right: parent.right
                    anchors.verticalCenter: parent.verticalCenter
                    visible: comment.shown !== ""
                    focusPolicy: Qt.TabFocus
                    iconName: "content_copy"
                    tooltipText: I18n.tr("Copy comment", "tooltip")
                    onClicked: root.view.selection.put(comment.shown)
                }
            }

            DFlickable {
                id: body

                // set by a reply that was just sent, so that it comes into view
                property bool follows: false

                width: parent.width
                height: Math.min(contentHeight, content.room)
                clip: true
                contentWidth: width
                contentHeight: bodyContent.height
                onContentHeightChanged: {
                    if (follows) {
                        follows = false;
                        contentY = Math.max(0, contentHeight - height);
                    }
                }

                Column {
                    id: bodyContent

                    width: body.width
                    spacing: Style.spacingS

                    Item {
                        width: parent.width
                        height: Math.max(author.height, date.height)
                        visible: author.text !== "" || date.text !== ""

                        StyledText {
                            id: author

                            anchors.left: parent.left
                            anchors.right: date.left
                            anchors.rightMargin: Style.spacingS
                            text: root.annotation?.author ?? ""
                            textFormat: Text.PlainText
                            font.pixelSize: Style.fontSizeSmall
                            color: Style.onSurfaceVariant
                            elide: Text.ElideRight
                            wrapMode: Text.NoWrap
                        }

                        StyledText {
                            id: date

                            anchors.right: parent.right
                            text: {
                                const time = new Date(root.annotation?.modified ?? NaN);
                                return isNaN(time) ? "" : time.toLocaleString(Qt.locale(), Locale.ShortFormat);
                            }
                            font.pixelSize: Style.fontSizeSmall
                            color: Style.onSurfaceVariant
                            wrapMode: Text.NoWrap
                        }
                    }

                    DFlickable {
                        id: comment

                        readonly property string shown: root.writable ? editor.text : root.annotation?.text ?? ""

                        width: parent.width
                        height: Math.min(contentHeight, Style.textEditHeight * 2, content.room)
                        // a mark for redaction has no comment
                        visible: !root.writable && root.annotation?.kind !== "redact"
                        clip: true
                        contentWidth: width
                        contentHeight: commentText.height

                        StyledText {
                            id: commentText

                            width: comment.width
                            text: root.annotation?.text || I18n.tr("No comment", "annotation without a comment")
                            textFormat: Text.PlainText
                            font.pixelSize: Style.fontSizeMedium
                            color: root.annotation?.text ? Style.onSurface : Style.onSurfaceVariant
                            wrapMode: Text.Wrap
                        }
                    }

                    DTextEdit {
                        id: editor

                        objectName: "commentField"
                        width: parent.width
                        height: Math.min(Style.textEditHeight, content.room)
                        visible: root.writable
                        placeholderText: I18n.tr("Comment", "placeholder of the field for a comment")
                        textFormat: TextEdit.PlainText
                        wrapMode: TextEdit.Wrap
                        cornerRadius: Style.cornerRadiusM
                    }

                    Repeater {
                        model: root.thread.states

                        Row {
                            id: status

                            required property var modelData

                            width: bodyContent.width
                            spacing: Style.spacingXS

                            DIcon {
                                anchors.verticalCenter: parent.verticalCenter
                                name: "check"
                                size: Style.iconSizeSmall
                                color: Style.onSurfaceVariant
                            }

                            StyledText {
                                anchors.verticalCenter: parent.verticalCenter
                                width: status.width - Style.iconSizeSmall - status.spacing
                                text: AnnotationKinds.status(status.modelData)
                                textFormat: Text.PlainText
                                font.pixelSize: Style.fontSizeSmall
                                color: Style.onSurfaceVariant
                                elide: Text.ElideRight
                                wrapMode: Text.NoWrap
                            }
                        }
                    }

                    ReplyList {
                        id: list

                        width: parent.width
                        visible: root.thread.replies.length > 0
                        replies: root.thread.replies
                        drafts: root.replies
                        at: root.at
                        onTyped: (reply, text) => root.replies.type(root.document, reply, true, text)
                        onEditStarted: reply => root.replies.type(root.document, reply, true, reply.text)
                        onSaved: reply => {
                            if (!root.document.canEdit)
                                Documents.restrictionQuestion(root.document);
                            else if (root.replies.find(reply.id)?.text === reply.text)
                                root.replies.put(reply.id, null);
                            else
                                root.sendReply(reply.id);
                        }
                        onRemoved: reply => root.replyRemoved(reply)
                    }
                }
            }

            StyledRect {
                width: parent.width
                // without a comment there is nothing to answer
                visible: root.thread.replies.length > 0 || (root.annotation?.text ?? "") !== "" || replyField.text !== ""
                height: replyField.height + 2 * Style.spacingXS
                radius: Math.min(Style.cornerRadiusXL, height / 2)
                color: Style.isLightMode ? Style.surfaceContainerHighest : Style.surfaceContainerHigh
                border.width: replyField.getActiveFocus() ? Style.outlineWidthFocused : 0
                border.color: Style.primary

                ReplyField {
                    id: replyField

                    objectName: "replyField"
                    anchors.left: parent.left
                    anchors.leftMargin: Style.spacingXS
                    anchors.right: send.left
                    anchors.verticalCenter: parent.verticalCenter
                    // grows with its text up to four lines
                    height: Math.max(Style.buttonHeightXS, Math.min(contentHeight + topPadding + bottomPadding, Style.textEditHeight))
                    color: "transparent"
                    border.width: 0
                    topPadding: Math.max(0, (Style.buttonHeightXS - Math.ceil(Style.fontSizeMedium * 1.35)) / 2)
                    bottomPadding: topPadding
                    placeholderText: I18n.tr("Reply", "placeholder of the field for a reply")
                    hidePlaceholderOnFocus: false
                    onTextEdited: {
                        if (root.opened && text !== (root.replyDraft?.text ?? ""))
                            root.replies.type(root.document, root.annotation, false, text);
                    }
                    onAccepted: {
                        body.follows = true;
                        root.answerTyped();
                    }
                }

                DActionButton {
                    id: send

                    objectName: "sendReply"
                    anchors.right: parent.right
                    anchors.rightMargin: Style.spacingXS
                    anchors.bottom: parent.bottom
                    anchors.bottomMargin: Style.spacingXS
                    enabled: replyField.text.trim() !== ""
                    focusPolicy: Qt.TabFocus
                    backgroundColor: enabled ? Style.secondaryContainer : "transparent"
                    iconColor: enabled ? Style.onSecondaryContainer : Style.onSurfaceVariant
                    iconName: "send"
                    tooltipText: I18n.tr("Send reply (Ctrl+Enter)", "tooltip")
                    onClicked: {
                        body.follows = true;
                        root.answerTyped();
                    }
                }
            }

            WidthPicker {
                visible: root.editable && root.annotation?.kind === "ink"
                lineWidth: root.annotation?.width ?? 0
                onPicked: width => root.widthPicked(width)
            }

            Item {
                readonly property bool recolors: root.editable && (root.annotation?.can.color ?? false)
                readonly property bool opens: !root.editable && root.changeable
                readonly property bool deletes: root.annotation?.can.delete ?? false

                width: parent.width
                height: Style.buttonHeightXS
                visible: recolors || opens || deletes

                ColorSwatches {
                    anchors.left: parent.left
                    visible: parent.recolors
                    kind: root.annotation?.kind ?? ""
                    color: root.annotation?.color ?? ""
                    onPicked: color => root.colorPicked(color)
                }

                DButton {
                    objectName: "editAnnotation"
                    anchors.left: parent.left
                    visible: parent.opens
                    focusPolicy: Qt.TabFocus
                    buttonHeight: Style.buttonHeightXS
                    variant: "tonal"
                    iconName: "edit"
                    text: I18n.tr("Edit", "button that opens an annotation for editing")
                    onClicked: root.editRequested()
                }

                DActionButton {
                    objectName: "deleteAnnotation"
                    anchors.right: parent.right
                    visible: parent.deletes
                    focusPolicy: Qt.TabFocus
                    iconName: "delete"
                    iconColor: Style.error
                    tooltipText: I18n.tr("Delete", "action")
                    onClicked: root.deleteRequested()
                }
            }
        }
    }
}
