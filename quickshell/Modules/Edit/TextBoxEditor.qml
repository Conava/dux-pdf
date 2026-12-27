pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Modules.Edit
import "EditLogic.js" as Logic

Item {
    id: root

    required property real toView
    required property var pageSize

    readonly property var typing: EditState.typing
    readonly property int turns: typing?.before?.turns ?? 0
    readonly property real reach: Style.spacingXS + (frame.visible ? -frame.anchors.margins : 0)
    readonly property real needed: Math.max(EditState.typedKept, layout.ready ? layout.height : 0, layout.ready && !layout.busy ? 0 : writing.textHeight)

    readonly property bool movable: EditState.only !== ""
    property var held: null
    property string heldEdges: ""
    property real heldKept: 0
    property point way: Qt.point(0, 0)
    readonly property real grip: Style.spacingXS

    objectName: "textBoxEditor"
    x: EditState.typedBox[0] * toView
    y: EditState.typedBox[1] * toView
    width: EditState.typedBox[2] * toView
    height: EditState.typedBox[3] * toView

    onNeededChanged: fit()
    Component.onCompleted: {
        const what = typing;
        writing.input.text = EditState.typedText;
        writing.input.cursorPosition = writing.input.length;
        // the field may change line breaks, which is no edit
        what.original = what.original ?? writing.input.text;
        fit();
        // built again after scrolling back, it leaves the focus where it is by now
        if (what.fresh) {
            writing.input.forceActiveFocus();
            if (what.place)
                putCursor(writing, (what.place[0] - EditState.typedBox[0]) * toView, (what.place[1] - EditState.typedBox[1]) * toView);
        }
        what.fresh = false;
        what.place = null;
    }

    function putCursor(from: Item, x: real, y: real): void {
        const at = from.mapToItem(writing.input, x, y);
        writing.input.cursorPosition = writing.input.positionAt(at.x, at.y);
    }

    function fit(): void {
        if (needed > 0 && typing)
            EditState.typedBox = Logic.fitted(EditState.typedBox, needed, turns, ...pageSize);
    }

    function hold(edges: string): void {
        held = EditState.typedBox;
        heldEdges = edges;
        heldKept = EditState.typedKept;
        way = Qt.point(0, 0);
    }

    function drag(dx: real, dy: real): void {
        if (!held)
            return;
        way = Qt.point(dx, dy);
        typing.reshaped = true;
        if (heldEdges === "") {
            const [x, y] = Logic.clampedMove(held, dx, dy, ...pageSize);
            EditState.typedBox = [held[0] + x, held[1] + y, held[2], held[3]];
            return;
        }
        const least = layout.ready ? layout.height : Logic.textHeight(held, turns);
        const box = Logic.resized(held, heldEdges, dx, dy, Logic.leastBoxWidth, least, ...pageSize, turns, heldKept === 0);
        const height = Logic.textHeight(box, turns);
        const higher = (turns % 2 ? /[ew]/ : /[ns]/).test(heldEdges);
        // before the box, which is fitted to it
        EditState.typedKept = !higher ? heldKept : height > least + 1 ? height : 0;
        EditState.typedBox = box;
    }

    TextLayout {
        id: layout

        text: writing.composed
        fontSize: EditState.typedLook.fontSize
        width: Logic.lineWidth(EditState.typedBox, root.turns)
        onMissingChanged: EditState.typedMissing = missing
        onAnswered: {
            // an existing box is taller than its text only when somebody made it so
            const before = root.typing?.before;
            if (before && text === root.typing.original && fontSize === (before.fontSize || Logic.usualFontSize) && Logic.textHeight(before.rect, root.turns) <= height + 1)
                EditState.typedKept = 0;
            if (root.held && root.heldEdges !== "")
                root.drag(root.way.x, root.way.y);
        }
    }

    DraftShape {
        x: -root.x
        y: -root.y
        visible: root.typing?.before !== null
        annot: root.typing?.before ?? {
            "rect": [0, 0, 0, 0]
        }
        cover: true
        toView: root.toView
    }

    Loader {
        x: -root.x
        y: -root.y
        active: (root.typing?.before?.callout ?? []).length > 0
        sourceComponent: Callout {
            // with the width that is being set, which also sizes the ending
            annot: Object.assign({}, root.typing?.before, {
                "border": EditState.typedLook.border
            })
            box: EditState.typedBox
            color: EditState.typedLook.borderColor
            fill: root.typing?.before?.endingFill || "transparent"
            lineWidth: EditState.typedLook.border || 1
            toView: root.toView
        }
    }

    BoxFrame {
        id: frame

        fill: EditState.typedLook.fill
        lineColor: EditState.typedLook.borderColor
        lineWidth: EditState.typedLook.border
        corners: EditState.typedLook.radius
        dash: root.typing?.before?.dash ?? []
        cloud: root.typing?.before?.cloud ?? 0
        padding: root.typing?.before?.padding ?? Logic.boxPadding
        toView: root.toView
    }

    Rectangle {
        anchors.fill: parent
        anchors.margins: -root.reach
        radius: frame.visible && frame.radius > 0 ? frame.radius + Style.spacingXS : Style.cornerRadiusXS
        color: "transparent"
        border.width: Style.focusRingWidth
        border.color: EditState.typedMissing === "" ? AnnotationKinds.accent : Style.error

        DAnim on opacity {
            running: !Style.reduceMotion
            from: 0
            to: 1
            duration: Style.expressiveDurations.expressiveFastEffects
            easing.bezierCurve: Style.expressiveCurves.expressiveFastEffects
        }
    }

    MouseArea {
        property point pressedAt: Qt.point(0, 0)

        anchors.fill: parent
        anchors.margins: -root.reach - root.grip
        enabled: root.movable
        preventStealing: true
        cursorShape: Qt.SizeAllCursor
        onPressed: mouse => {
            pressedAt = mapToItem(root.parent, mouse.x, mouse.y);
            root.hold("");
        }
        onPositionChanged: mouse => {
            const at = mapToItem(root.parent, mouse.x, mouse.y);
            root.drag((at.x - pressedAt.x) / root.toView, (at.y - pressedAt.y) / root.toView);
        }
        onReleased: root.held = null
        onCanceled: root.held = null
    }

    // a click beside the text stays in the box
    MouseArea {
        anchors.fill: parent
        anchors.margins: root.movable ? root.grip - root.reach : -root.reach
        cursorShape: Qt.IBeamCursor
        onPressed: mouse => {
            writing.input.forceActiveFocus();
            root.putCursor(this, mouse.x, mouse.y);
        }
    }

    BoxText {
        id: writing

        // with what an input method is still working on
        readonly property string composed: input.text.slice(0, input.cursorPosition) + input.preeditText + input.text.slice(input.cursorPosition)

        areaWidth: root.width
        areaHeight: root.height
        turns: root.turns
        editable: true
        family: layout.family || EditState.layout.family
        fontSize: EditState.typedLook.fontSize
        ink: EditState.typedLook.color
        toView: root.toView

        input.Accessible.role: Accessible.EditableText
        input.Accessible.name: I18n.tr("Text box", "annotation kind")

        Connections {
            target: writing.input
            function onTextChanged() {
                const over = writing.input.length - Logic.mostCharacters;
                if (over > 0) {
                    const at = writing.input.cursorPosition;
                    writing.input.remove(at - over, at);
                    return;
                }
                EditState.typedText = writing.input.text;
            }
        }

        input.Keys.onTabPressed: event => {
            if (!(event.modifiers & Qt.ShiftModifier))
                input.cursorSelection.text = "    ";
        }
        // left alone, it would take the focus out of the box
        input.Keys.onBacktabPressed: event => event.accepted = true
    }

    Loader {
        anchors.fill: parent
        anchors.margins: -root.reach
        active: root.movable
        sourceComponent: ResizeHandles {
            page: root.parent
            line: Style.focusRingWidth
            onGrabbed: edges => root.hold(edges)
            onDragged: (dx, dy) => root.drag(dx / root.toView, dy / root.toView)
            onReleased: root.held = null
            onCanceled: root.held = null
        }
    }

    Rectangle {
        anchors.top: parent.bottom
        anchors.topMargin: root.reach + Style.spacingXS
        x: Math.min(0, root.pageSize[0] * root.toView - root.x - width)
        visible: EditState.typedMissing !== ""
        width: warning.implicitWidth + 2 * Style.spacingS
        height: warning.implicitHeight + 2 * Style.spacingXS
        radius: Style.cornerRadiusXS
        color: Style.errorContainer

        StyledText {
            id: warning

            anchors.centerIn: parent
            text: EditState.missingText()
            textFormat: Text.PlainText
            font.pixelSize: Style.fontSizeSmall
            color: Style.onErrorContainer
            wrapMode: Text.NoWrap
        }
    }
}
