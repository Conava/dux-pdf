pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Modules.View
import qs.Services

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

    property int asked: 0

    // Answered with accepted() or take().
    signal submitted(string text)
    signal abandoned(string text)
    signal editRequested
    signal deleteRequested
    signal boxActivated(var annot)
    signal colorPicked(string color)
    signal widthPicked(int width)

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
            const found = answer.ok ? answer.annots.find(annot => annot.id === id) : null;
            if (request !== asked || !found)
                return;
            if (editable && found.kind === "textbox") {
                view.ensureVisible(page, found.rect);
                boxActivated(found);
                return;
            }
            show(found, focused);
        });
    }

    function show(annot: var, focused: bool): void {
        view.ensureVisible(annot.page, annot.rect);
        const open = opened && annotation.id === annot.id;
        annotation = annot;
        if (!open) {
            sent = null;
            fill();
        }
        opened = true;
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
        if (!opened || editor.text === (sent ?? unchanged))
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
            if (!unsent)
                fill();
            else
                // line breaks as the field gives them back
                unchanged = found.text.replace(/\r\n?|\u2028|\u2029/g, "\n");
        });
    }

    onDocumentChanged: close()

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
            if (!inSight && root.opened && !editor.getActiveFocus())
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
                    if (item !== comment && item !== editor && item.visible && item.height > 0)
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
                visible: !root.writable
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
