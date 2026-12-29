pragma ComponentBehavior: Bound

import QtQuick
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Modules.Edit
import qs.Modules.Forms
import "FormLogic.js" as Logic

// One field over the drawn one. While it has the keyboard it takes input, afterwards it shows the value until the
// page has the new picture.
Item {
    id: root

    required property var view
    required property string pageId
    required property var info
    // logical pixels per point
    required property real toView
    required property bool live

    objectName: live ? "fieldEditor" : "fieldCover"

    readonly property var document: view.document
    readonly property bool writes: info.type === "text" || info.type === "dropdown" && info.editable
    readonly property bool lists: info.type === "list"
    readonly property bool multiline: info.type === "text" && info.multiline
    readonly property int comb: info.type === "text" && !info.multiline ? info.comb : 0
    readonly property bool opaque: writes || lists
    readonly property var values: FormState.valuesOf(info)
    readonly property string shownText: live ? FormState.text : FormState.textOf(document, info, values)
    readonly property bool refused: !live && FormState.refused[FormState.keyOf(document, info.id)] !== undefined

    // the field in points, upright
    readonly property real across: info.turns % 2 ? info.rect[3] : info.rect[2]
    readonly property real down: info.turns % 2 ? info.rect[2] : info.rect[3]
    // as the backend draws it: the border, then room beside the text
    readonly property real inset: (info.border ?? 0) + 2
    // text is laid out large and scaled down, since fonts only come in whole pixels
    readonly property real fine: 8
    // of a line of text for each point of its size
    readonly property real lineRatio: metrics.ready ? metrics.height / 12 : 1.2
    readonly property real size: {
        if (info.size > 0)
            return info.size;
        if (lists || multiline)
            return multiline ? fittedLines : 12;
        const high = (down - 2 * (info.border ?? 0)) / lineRatio;
        const room = comb > 0 ? across / comb : across - 2 * inset;
        const wide = comb > 0 ? 1 : measure.advanceWidth / fine;
        return Math.max(4, Math.min(high, wide > 0 ? room * 12 / wide : high));
    }
    property real fittedLines: 12
    // A field too small to type in grows while it is typed in, until its text has this many pixels.
    readonly property real leastText: 7.5
    readonly property real grow: live && opaque ? Math.max(1, leastText / (size * toView)) : 1
    readonly property real perUnit: toView * grow / fine

    // what the loader has: one line, several, or a list
    readonly property LineField single: entry.item as LineField
    readonly property TextEdit several: (entry.item as LineBox)?.typing ?? null
    readonly property OptionList rows: entry.item as OptionList
    // the item with the text cursor, else the one that takes the keys
    readonly property Item keyTarget: writes ? single?.typing ?? several : keys

    function take(): void {
        const what = FormState.current;
        keyTarget?.forceActiveFocus(Qt.TabFocusReason);
        if (writes && entry.item) {
            // the text can still be missing, and is then not selected
            show(shownText);
            if (what?.place) {
                const at = root.mapToItem(single ?? several, what.place.x * grow, what.place.y * grow);
                if (single)
                    single.typing.cursorPosition = single.positionAt(at.x, at.y);
                else
                    several.cursorPosition = several.positionAt(at.x, at.y);
            } else if (what?.fresh) {
                const editor = single?.typing ?? several;
                if (what.appends)
                    editor.cursorPosition = editor.length;
                else
                    editor.selectAll();
            }
        }
        if (!what)
            return;
        const ahead = what.ahead;
        what.fresh = false;
        what.place = null;
        what.ahead = "";
        if (ahead !== "" && writes) {
            const editor = single?.typing ?? several;
            held.carrying = true;
            editor.remove(editor.selectionStart, editor.selectionEnd);
            editor.insert(editor.cursorPosition, ahead);
            held.carrying = false;
        }
    }

    // What show() was given, and what the editor made of it: it drops or changes letters that it can't hold. Only
    // what differs from that was typed.
    readonly property var held: ({
            "given": "",
            "seen": "",
            "length": 0,
            "filling": false,
            "carrying": false,
            "waiting": false
        })

    function show(text: string): void {
        const editor = single?.typing ?? several;
        if (!editor || Logic.lineText(editor.text) === Logic.lineText(text) || text === held.given && editor.text === held.seen)
            return;
        held.filling = true;
        editor.text = text;
        held.filling = false;
        held.given = text;
        held.seen = editor.text;
        held.length = Array.from(editor.text).length;
    }

    // A text that is already too long can get shorter, but not longer.
    function edited(editor: var): void {
        if (!live || held.filling)
            return;
        const max = Logic.limit(info);
        const typed = editor.text.slice(0, editor.cursorPosition);
        const [textBefore, lengthBefore] = [FormState.text, held.length];
        const [kept, at] = Logic.limited(editor.text, editor.cursorPosition, max > 0 ? Math.max(max, held.length) : 0);
        if (kept !== editor.text) {
            held.filling = true;
            editor.text = kept;
            editor.cursorPosition = at;
            held.filling = false;
        }
        held.length = Array.from(kept).length;
        FormState.text = kept === held.seen ? held.given : Logic.lineText(kept);
        if (Logic.holdsOne(info))
            passOn(editor, typed.slice(at), typed.length === at || FormState.text !== textBefore, lengthBefore);
    }

    // From a field for one character to the next once it has it. What is typed while the next one is still on its way
    // goes along.
    function passOn(editor: var, over: string, taken: bool, lengthBefore: int): void {
        if (held.length === 0) {
            if (FormState.crossing > 0)
                FormState.stopSeeking();
            return;
        }
        if (held.carrying || held.waiting || FormState.crossing > 0)
            FormState.current.over += over;
        else if (!taken || lengthBefore > 1 || editor.canRedo)
            return;
        // leaving would end what an input method composes
        held.waiting = editor.preeditText !== "";
        if (!held.waiting && FormState.crossing <= 0)
            FormState.move(1);
    }

    // Backspace and Delete in a field for one character, where it has nothing for them to erase
    function erasesBeside(by: int): bool {
        const typing = single?.typing;
        if (!typing || !Logic.holdsOne(info) || typing.preeditText !== "")
            return false;
        if (FormState.current.over !== "") {
            if (by < 0)
                FormState.current.over = Logic.shortened(FormState.current.over);
            return true;
        }
        if (typing.selectedText !== "" || typing.cursorPosition !== (by < 0 ? 0 : typing.length))
            return false;
        FormState.eraseBeside(by);
        return true;
    }

    // once, as soon as the item that gets the focus is there
    function takeIfNew(): void {
        if (!live || !FormState.current?.fresh || !keyTarget)
            return;
        // what was typed ahead can lead on to the next field, which this one has to be finished for
        if (FormState.current.ahead !== "")
            Qt.callLater(takeAhead);
        else
            take();
    }

    function takeAhead(): void {
        if (live && FormState.current?.fresh && keyTarget)
            take();
    }

    function openMenu(): void {
        if (info.type !== "dropdown")
            return;
        FormState.fetchOptions(info, () => {
            if (!root.live)
                return;
            choices.active = true;
            (choices.item as ChoiceMenu).openFor(FormState.options(info.id), root.values[0] ?? "");
        });
    }

    function pick(value: string): void {
        if (info.editable) {
            FormState.pickEditable(value);
        } else {
            FormState.choose(pageId, info, [value]);
        }
    }

    // what every kind of field does with a key before the text gets it
    function pressed(event: var): void {
        if (live && FormState.takesStep(event, writes ? single?.typing ?? several : null)) {
            event.accepted = true;
            return;
        }
        const back = event.key === Qt.Key_Backtab || (event.modifiers & Qt.ShiftModifier) !== 0;
        if (!live || (event.modifiers & Qt.ControlModifier))
            return;
        event.accepted = true;
        switch (event.key) {
        case Qt.Key_Tab:
        case Qt.Key_Backtab:
            FormState.move(back ? -1 : 1);
            return;
        case Qt.Key_Return:
        case Qt.Key_Enter:
            if (multiline || (event.modifiers & Qt.AltModifier))
                break;
            if (info.type === "checkbox" || info.type === "radio")
                FormState.toggle(pageId, info);
            else if (info.type === "dropdown" && !info.editable)
                openMenu();
            else
                FormState.leave();
            return;
        case Qt.Key_Backspace:
        case Qt.Key_Delete:
            if (!erasesBeside(event.key === Qt.Key_Backspace ? -1 : 1))
                break;
            return;
        case Qt.Key_Down:
            if (info.type !== "dropdown")
                break;
            openMenu();
            return;
        }
        event.accepted = false;
    }

    function pressedBeside(event: var): void {
        const by = event.key === Qt.Key_Up || event.key === Qt.Key_Left ? -1 : event.key === Qt.Key_Down || event.key === Qt.Key_Right ? 1 : 0;
        if (info.type === "radio" && by !== 0) {
            const next = Logic.sibling(view.overlays[pageId]?.fields ?? [], info.id, by);
            if (next) {
                FormState.show(pageId, next, "");
                if (next.values[0] !== next.on)
                    FormState.choose(pageId, next, [next.on]);
            }
        } else if (lists && by !== 0) {
            rows?.step(by);
        } else if (event.key === Qt.Key_Space) {
            if (info.type === "checkbox" || info.type === "radio")
                FormState.toggle(pageId, info);
            else if (info.type === "dropdown")
                openMenu();
            else if (lists)
                rows?.pickCursor();
        } else if (lists && (event.key === Qt.Key_Home || event.key === Qt.Key_End)) {
            rows?.step(event.key === Qt.Key_Home ? -info.options : info.options);
        } else if (by === 0 && event.key !== Qt.Key_Home && event.key !== Qt.Key_End) {
            if (!lists || event.text.trim() === "")
                return;
            rows?.seek(event.text);
        }
        // the pages stay put under an open field
        event.accepted = true;
    }

    function fitLines(): void {
        if (!multiline || info.size > 0)
            return;
        let size = 12;
        for (; size > 4; size -= 0.5) {
            probe.font.pixelSize = Math.round(size * fine);
            if (probe.contentHeight <= (down - 2 * inset) * fine)
                break;
        }
        fittedLines = size;
    }

    width: info.rect[2] * toView * grow
    height: info.rect[3] * toView * grow

    onShownTextChanged: {
        show(shownText);
    }
    onLiveChanged: takeIfNew()
    // also when it comes back after scrolling away, then without taking the keyboard from anyone
    Component.onCompleted: takeIfNew()
    onKeyTargetChanged: takeIfNew()
    Component.onDestruction: {
        life.over = true;
        if (live && FormState.current)
            FormState.current.fresh = true;
    }

    readonly property var life: ({
            "over": false
        })

    Connections {
        target: root.keyTarget
        function onActiveFocusChanged() {
            const life = root.life;
            // later, since focus also leaves while the window or a menu has it
            Qt.callLater(() => {
                if (!life.over && root.live && !root.keyTarget.activeFocus && root.Window.active && !FormState.menu && !FormState.held)
                    FormState.commit();
            });
        }
    }

    Connections {
        target: FormState
        function onHeldChanged() {
            // later, once the dialog has let go of the keyboard
            const life = root.life;
            if (!FormState.held)
                Qt.callLater(() => {
                    if (!life.over && root.live)
                        root.keyTarget?.forceActiveFocus(Qt.OtherFocusReason);
                });
        }
        function onClicked(page, id) {
            if (page === root.pageId && id === root.info.id)
                root.openMenu();
        }
    }

    TextLayout {
        id: metrics

        wanted: root.opaque
        text: "x"
        fontSize: 12
        width: 14400
    }

    TextMetrics {
        id: measure

        font.family: metrics.family || Style.fontFamily
        font.pixelSize: 12 * root.fine
        text: root.writes && !root.multiline ? root.shownText : ""
    }

    TextEdit {
        id: probe

        visible: false
        width: (root.across - 2 * root.inset) * root.fine
        font.family: metrics.family || Style.fontFamily
        font.hintingPreference: Font.PreferNoHinting
        wrapMode: TextEdit.Wrap
        text: root.multiline ? root.shownText : ""
        onTextChanged: root.fitLines()
    }

    Item {
        id: keys

        anchors.fill: parent
        // before the window's own undo, which wouldn't bring the keyboard back
        Keys.onShortcutOverride: event => event.accepted = root.live && FormState.stepOf(event) !== ""
        Keys.onPressed: event => {
            root.pressed(event);
            if (!event.accepted)
                root.pressedBeside(event);
        }
        Accessible.role: root.info.type === "checkbox" ? Accessible.CheckBox : root.info.type === "radio" ? Accessible.RadioButton : root.lists ? Accessible.List : Accessible.ComboBox
        Accessible.name: root.info.label || root.info.name
        Accessible.checkable: root.info.type === "checkbox" || root.info.type === "radio"
        Accessible.checked: root.values[0] === root.info.on
        Accessible.description: root.info.type === "dropdown" ? FormState.labelOf(root.document, root.info.id, root.values[0] ?? "") : ""
        Accessible.focusable: true
        Accessible.focused: activeFocus
    }

    // upright, in eighths of a point
    Item {
        id: sheet

        x: (root.width - width) / 2
        y: (root.height - height) / 2
        width: root.across * root.fine
        height: root.down * root.fine
        scale: root.perUnit
        rotation: 90 * root.info.turns
        clip: true

        // white over the old text, box by box, so that the drawn border and the lines between the boxes stay
        Repeater {
            model: root.opaque ? Math.max(1, root.comb) : 0

            Rectangle {
                required property int index
                readonly property real edge: root.grow > 1 ? 0 : (root.info.border ?? 0) * root.fine
                readonly property real box: sheet.width / Math.max(1, root.comb)

                x: index * box + edge
                y: edge
                width: box - 2 * edge
                height: sheet.height - 2 * edge
                color: root.info.fill || FormState.paper
            }
        }

        Loader {
            id: entry

            anchors.fill: parent
            sourceComponent: root.lists ? list : !root.writes ? null : root.multiline ? lines : line
            onLoaded: {
                if (root.writes)
                    root.show(root.shownText);
                root.takeIfNew();
                root.fitLines();
            }
        }

        Repeater {
            model: root.comb > 0 ? root.comb : 0

            Item {
                id: cell

                required property int index
                readonly property TextInput field: root.single?.typing ?? null
                readonly property var letters: Array.from(field ? field.text.slice(0, field.cursorPosition) + field.preeditText + field.text.slice(field.cursorPosition) : "")
                readonly property int cursorAt: field ? Array.from(field.text.slice(0, field.cursorPosition) + field.preeditText).length : -1

                x: index * width
                width: sheet.width / root.comb
                height: sheet.height

                Text {
                    anchors.centerIn: parent
                    text: cell.letters[cell.index] ?? ""
                    textFormat: Text.PlainText
                    color: root.info.color || "#000000"
                    font.family: metrics.family || Style.fontFamily
                    font.pixelSize: Math.max(1, Math.round(root.size * root.fine))
                }

                Rectangle {
                    anchors.horizontalCenter: cell.cursorAt < root.comb ? parent.left : parent.right
                    anchors.horizontalCenterOffset: cell.cursorAt < root.comb ? width : -width
                    anchors.verticalCenter: parent.verticalCenter
                    width: root.fine
                    height: parent.height * 0.7
                    color: root.info.color || "#000000"
                    visible: root.live && (cell.field?.activeFocus ?? false) && (cell.cursorAt === cell.index || cell.cursorAt >= root.comb && cell.index === root.comb - 1)
                }
            }
        }

        DIcon {
            id: arrow

            anchors.right: parent.right
            anchors.verticalCenter: parent.verticalCenter
            visible: root.writes && root.info.type === "dropdown"
            size: Math.min(sheet.height, 16 * root.fine)
            name: "arrow_drop_down"
            color: root.info.color || "#000000"

            MouseArea {
                anchors.fill: parent
                enabled: root.live
                cursorShape: Qt.PointingHandCursor
                onClicked: root.openMenu()
            }
        }
    }

    Rectangle {
        anchors.fill: parent
        anchors.margins: -border.width
        visible: root.live || root.refused
        color: "transparent"
        radius: root.info.type === "radio" ? width / 2 : Style.cornerRadiusXXS
        border.width: Math.max(Style.focusRingWidth, Style.outlineWidthFocused)
        border.color: root.refused ? FormState.alarm : FormState.ring
    }

    Loader {
        id: choices

        active: false
        sourceComponent: ChoiceMenu {
            parent: root
            label: root.info.label || root.info.name
            onPicked: value => root.pick(value)
            onHandedBack: root.keyTarget?.forceActiveFocus(Qt.TabFocusReason)
            onTabbed: back => FormState.move(back ? -1 : 1)
        }
    }

    component Caret: DTextCursor {
        required property var field

        width: 2 / root.perUnit
        color: field.color
        shown: field.cursorVisible
    }

    component LineField: Item {
        id: holder

        readonly property TextInput typing: letters

        function positionAt(x: real, y: real): int {
            if (root.comb > 0)
                return Math.round(x / (width / root.comb));
            return letters.positionAt(x - letters.x, y - letters.y);
        }

        TextInput {
            id: letters

            x: root.inset * root.fine
            anchors.verticalCenter: parent.verticalCenter
            width: holder.width - 2 * x - (arrow.visible ? arrow.width - x : 0)
            readOnly: !root.live
            enabled: root.live
            focus: true
            selectByMouse: true
            // the comb draws the letters itself, each in its box
            opacity: root.comb > 0 ? 0 : 1
            maximumLength: 32767
            horizontalAlignment: root.info.align === 1 ? TextInput.AlignHCenter : root.info.align === 2 ? TextInput.AlignRight : TextInput.AlignLeft
            font.family: metrics.family || Style.fontFamily
            font.pixelSize: Math.max(1, Math.round(root.size * root.fine))
            font.hintingPreference: Font.PreferNoHinting
            color: root.info.color || "#000000"
            selectionColor: root.view.selectionColor
            selectedTextColor: color
            Accessible.name: root.info.label || root.info.name

            Keys.onPressed: event => root.pressed(event)
            onTextChanged: root.edited(letters)

            cursorDelegate: Caret {
                field: letters
            }
        }
    }

    Component {
        id: line

        LineField {}
    }

    component LineBox: Item {
        id: box

        readonly property TextEdit typing: several

        // inside the border, which the moved text must not cross
        Item {
            id: frame

            anchors.fill: parent
            anchors.topMargin: (root.info.border ?? 0) * root.fine
            anchors.bottomMargin: anchors.topMargin
            clip: true

            TextEdit {
                id: several

                // how far the text is moved up, so that the cursor stays in the field
                property real shift: 0

                function follow(): void {
                    const cursor = cursorRectangle;
                    const low = cursor.y + cursor.height + bottomPadding - box.height;
                    const to = root.live ? Math.min(Math.max(shift, low), cursor.y - topPadding) : 0;
                    shift = Math.max(0, Math.min(to, contentHeight + topPadding + bottomPadding - box.height));
                }

                y: -frame.anchors.topMargin - shift
                width: frame.width
                height: Math.max(box.height, contentHeight + topPadding + bottomPadding)
                onCursorRectangleChanged: follow()
                onContentHeightChanged: follow()
                leftPadding: root.inset * root.fine
                rightPadding: leftPadding
                topPadding: leftPadding
                readOnly: !root.live
                enabled: root.live
                selectByMouse: true
                textFormat: TextEdit.PlainText
                wrapMode: TextEdit.Wrap
                horizontalAlignment: root.info.align === 1 ? Text.AlignHCenter : root.info.align === 2 ? Text.AlignRight : Text.AlignLeft
                font.family: metrics.family || Style.fontFamily
                font.pixelSize: Math.max(1, Math.round(root.size * root.fine))
                font.hintingPreference: Font.PreferNoHinting
                color: root.info.color || "#000000"
                selectionColor: root.view.selectionColor
                selectedTextColor: color
                Accessible.name: root.info.label || root.info.name

                Keys.onPressed: event => root.pressed(event)
                onTextChanged: root.edited(several)

                cursorDelegate: Caret {
                    field: several
                }
            }
        }
    }

    Component {
        id: lines

        LineBox {}
    }

    Component {
        id: list

        OptionList {}
    }

    component OptionList: ListView {
        id: rows

        property int cursor: Math.max(0, model.findIndex(option => root.values.includes(option.export)))
        property string sought: ""
        readonly property real row: root.size * root.lineRatio * root.fine

        function step(by: int): void {
            cursor = Math.max(0, Math.min(count - 1, cursor + by));
            positionViewAtIndex(cursor, ListView.Contain);
            if (!root.info.multi)
                FormState.chosen = [model[cursor]?.export ?? ""];
        }
        function pickCursor(): void {
            pick(cursor);
        }
        function pick(at: int): void {
            const value = model[at]?.export;
            if (value === undefined || !root.live)
                return;
            cursor = at;
            FormState.chosen = !root.info.multi ? [value] : FormState.chosen.includes(value) ? FormState.chosen.filter(other => other !== value) : FormState.chosen.concat(value);
            FormState.apply();
        }
        // typing goes to the next entry that starts so
        function seek(typed: string): void {
            sought = pause.running ? sought + typed : typed;
            pause.restart();
            const wanted = sought.toLocaleLowerCase();
            const from = sought.length > 1 ? cursor : cursor + 1;
            for (let i = 0; i < count; i++) {
                const at = (from + i) % count;
                if (model[at].label.toLocaleLowerCase().startsWith(wanted)) {
                    step(at - cursor);
                    return;
                }
            }
        }
        // the first chosen line is in sight, as in the drawn field
        function place(): void {
            const whole = Math.max(1, Math.floor(height / row));
            const first = Math.max(0, model.findIndex(option => root.values.includes(option.export)));
            contentY = originY + (first < whole ? 0 : Math.min(first, Math.max(0, count - whole))) * row;
        }

        anchors.fill: parent
        anchors.margins: (root.info.border ?? 0) * root.fine
        boundsBehavior: Flickable.StopAtBounds
        enabled: root.live
        model: FormState.options(root.info.id)
        onModelChanged: Qt.callLater(place)

        Timer {
            id: pause

            interval: 1000
        }

        delegate: Rectangle {
            id: option

            required property var modelData
            required property int index
            readonly property bool picked: root.values.includes(modelData.export)

            width: rows.width
            height: rows.row
            // the color the drawn field has behind a chosen line
            color: picked ? "#99c1da" : "transparent"
            border.width: root.live && rows.cursor === index && root.keyTarget.activeFocus ? root.fine : 0
            border.color: FormState.ring
            Accessible.role: Accessible.ListItem
            Accessible.name: modelData.label
            Accessible.selected: picked

            Text {
                anchors.fill: parent
                anchors.leftMargin: 2 * root.fine
                anchors.rightMargin: 2 * root.fine
                text: option.modelData.label
                textFormat: Text.PlainText
                elide: Text.ElideRight
                verticalAlignment: Text.AlignVCenter
                horizontalAlignment: root.info.align === 1 ? Text.AlignHCenter : root.info.align === 2 ? Text.AlignRight : Text.AlignLeft
                color: root.info.color || "#000000"
                font.family: metrics.family || Style.fontFamily
                font.pixelSize: Math.max(1, Math.round(root.size * root.fine))
            }

            MouseArea {
                anchors.fill: parent
                onClicked: {
                    root.keyTarget.forceActiveFocus(Qt.MouseFocusReason);
                    rows.pick(option.index);
                }
            }
        }
    }
}
