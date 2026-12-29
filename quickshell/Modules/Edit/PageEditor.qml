pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.Modules.Edit
import "../../Common/PageContent.js" as Content
import "EditLogic.js" as Logic

Item {
    id: root

    required property var view
    required property string pageId
    required property real toView

    readonly property string tool: EditState.tool
    readonly property bool placing: ["note", "draw", "textbox"].includes(tool)
    // text under the pointer is selected by the view, everywhere else a rectangle is drawn
    readonly property bool redacting: tool === "redact"
    readonly property var pageSize: EditState.sizeOf(pageId)
    readonly property bool typingHere: EditState.typing?.page === pageId
    readonly property var chosen: EditState.chosen?.page === pageId ? EditState.chosen : null

    // While a text box is open only another one counts, all else just closes it.
    function takenAt(x: real, y: real): var {
        const only = EditState.only;
        if (only === "" && tool !== "select" && tool !== "textbox")
            return null;
        let annots = EditState.annotsOf(pageId);
        if (only !== "")
            annots = EditState.typing ? [] : annots.filter(annot => annot.id === only);
        else if (tool === "textbox" || EditState.typing)
            annots = annots.filter(annot => annot.kind === "textbox" && annot.id !== EditState.typing?.id);
        const found = Logic.hit(annots, x / toView, y / toView, pointer.tolerance / toView);
        return found && (tool === "textbox" || found.can.move) ? found : null;
    }

    function textAt(x: real, y: real): bool {
        return Content.inQuads(view.overlays[pageId]?.lines ?? [], x / toView, y / toView);
    }

    function markAt(x: real, y: real): var {
        return Logic.hit(EditState.annotsOf(pageId).filter(annot => annot.kind === "redact"), x / toView, y / toView, pointer.tolerance / toView);
    }

    function onText(annot: var, x: real, y: real): bool {
        return Logic.onText(annot, x / toView, y / toView, pointer.tolerance / 2 / toView);
    }

    MouseArea {
        id: pointer

        objectName: "editPointer"

        readonly property real tolerance: 6
        property point pressedAt: Qt.point(0, 0)
        property bool moved: false
        property bool spent: false
        property var grabbed: null
        property bool again: false

        readonly property var under: containsMouse ? root.takenAt(mouseX, mouseY) : null
        // reads mouseX to be asked again with every move
        readonly property bool unread: containsMouse && mouseX >= 0 && !EditState.knows(root.pageId)

        anchors.fill: parent
        hoverEnabled: true
        preventStealing: true
        cursorShape: {
            if (unread && root.tool === "textbox")
                return Qt.ArrowCursor;
            if (under && root.tool === "textbox" && !moved && root.onText(under, mouseX, mouseY))
                return under.can.comment ? Qt.IBeamCursor : Qt.ArrowCursor;
            if (under)
                return under.can.move ? Qt.SizeAllCursor : Qt.ArrowCursor;
            return EditState.typing ? Qt.ArrowCursor : root.placing || root.redacting ? Qt.CrossCursor : Qt.SizeAllCursor;
        }
        containmentMask: QtObject {
            function contains(point: point): bool {
                if (point.x < 0 || point.y < 0 || point.x > pointer.width || point.y > pointer.height)
                    return false;
                return root.placing || root.redacting && !root.textAt(point.x, point.y) || EditState.typing !== null || root.takenAt(point.x, point.y) !== null;
            }
        }

        function putAway(): bool {
            const open = (EditState.card?.opened ?? false) || EditState.chosenBox !== null;
            EditState.choose(null);
            EditState.card?.close();
            return open && !["draw", "redact"].includes(root.tool);
        }

        onPressedChanged: {
            if (pressed)
                EditState.pressed = pointer;
            else if (EditState.pressed === pointer)
                EditState.pressed = null;
        }
        onPressed: mouse => {
            EditState.keysWanted();
            pressedAt = Qt.point(mouse.x, mouse.y);
            moved = false;
            grabbed = root.takenAt(mouse.x, mouse.y);
            if (EditState.typing) {
                EditState.finishText();
                if (EditState.typing || !grabbed) {
                    grabbed = null;
                    spent = true;
                    return;
                }
            }
            if (grabbed) {
                spent = false;
                again = EditState.chosen?.id === grabbed.id;
                root.view.selection.clear();
                if (grabbed.kind === "textbox")
                    EditState.card?.close();
                // it is about to open, unless this becomes a drag
                const opens = root.tool === "textbox" && grabbed.can.comment && root.onText(grabbed, mouse.x, mouse.y);
                EditState.choose(opens && !again ? null : grabbed);
                return;
            }
            spent = putAway();
            if (!spent && root.tool === "draw")
                EditState.startStroke(root.pageId, mouse.x / root.toView, mouse.y / root.toView);
        }
        onPositionChanged: mouse => {
            if (!pressed || spent)
                return;
            const x = Math.max(0, Math.min(width, mouse.x));
            const y = Math.max(0, Math.min(height, mouse.y));
            if (root.tool === "draw") {
                EditState.growStroke(x / root.toView, y / root.toView, 1 / root.toView);
                return;
            }
            if (!moved) {
                if (Math.hypot(mouse.x - pressedAt.x, mouse.y - pressedAt.y) < Application.styleHints.startDragDistance)
                    return;
                moved = true;
                if (grabbed && !grabbed.can.move) {
                    spent = true;
                    return;
                }
                if (grabbed) {
                    EditState.choose(grabbed);
                    EditState.hold(grabbed, "");
                }
            }
            if (grabbed)
                EditState.drag((mouse.x - pressedAt.x) / root.toView, (mouse.y - pressedAt.y) / root.toView);
            else if (root.tool === "textbox" || root.redacting)
                outline.to = Qt.point(x, y);
        }
        onReleased: mouse => {
            if (spent)
                return;
            const from = [pressedAt.x / root.toView, pressedAt.y / root.toView];
            if (grabbed && moved)
                EditState.release();
            else if (grabbed?.kind === "textbox") {
                if (root.onText(grabbed, pressedAt.x, pressedAt.y) && (again || root.tool === "textbox"))
                    EditState.retype(grabbed, from);
            } else if (grabbed)
                root.view.annotationActivated(root.pageId, grabbed.id);
            else if (root.tool === "draw")
                EditState.endStroke();
            else if (root.tool === "note")
                EditState.addNote(root.pageId, from[0], from[1]);
            else if (root.redacting) {
                const mark = moved ? null : root.markAt(pressedAt.x, pressedAt.y);
                if (moved)
                    EditState.addArea(root.pageId, from, [outline.to.x / root.toView, outline.to.y / root.toView]);
                else if (mark)
                    root.view.annotationActivated(root.pageId, mark.id);
            } else if (root.tool === "textbox")
                EditState.placeBox(root.pageId, from, moved ? [outline.to.x / root.toView, outline.to.y / root.toView] : null, tolerance / root.toView);
            moved = false;
            grabbed = null;
        }
        onDoubleClicked: mouse => {
            // a second stroke right after the first
            if (root.tool === "draw")
                return;
            const found = root.tool === "select" ? root.takenAt(mouse.x, mouse.y) : null;
            if (found)
                EditState.retype(found, [mouse.x / root.toView, mouse.y / root.toView]);
            grabbed = null;
            spent = true;
        }
        onCanceled: {
            moved = false;
            grabbed = null;
            EditState.held = null;
            EditState.endStroke();
        }
    }

    Rectangle {
        id: outline

        property point to: Qt.point(0, 0)

        x: Math.min(pointer.pressedAt.x, to.x)
        y: Math.min(pointer.pressedAt.y, to.y)
        width: Math.abs(to.x - pointer.pressedAt.x)
        height: Math.abs(to.y - pointer.pressedAt.y)
        readonly property color line: root.redacting ? AnnotationKinds.redaction : AnnotationKinds.accent

        visible: pointer.pressed && pointer.moved && (root.tool === "textbox" || root.redacting)
        color: Style.withAlpha(line, 0.12)
        border.width: Style.outlineWidth
        border.color: line
    }

    Loader {
        readonly property string annotId: root.chosen?.id ?? ""

        // built anew for another annotation, so its entrance runs again
        onAnnotIdChanged: {
            active = false;
            active = Qt.binding(() => root.chosen !== null);
        }
        active: root.chosen !== null
        sourceComponent: SelectionFrame {
            annot: root.chosen
            toView: root.toView
            page: root
        }
    }

    Loader {
        active: root.typingHere
        sourceComponent: TextBoxEditor {
            toView: root.toView
            pageSize: root.pageSize
        }
    }
}
