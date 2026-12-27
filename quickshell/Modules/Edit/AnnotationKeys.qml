import QtQuick
import qs.Modules.Edit

Item {
    id: root

    readonly property var steps: ({
            [Qt.Key_Left]: [-1, 0],
            [Qt.Key_Right]: [1, 0],
            [Qt.Key_Up]: [0, -1],
            [Qt.Key_Down]: [0, 1]
        })

    onActiveFocusChanged: {
        if (!activeFocus)
            EditState.release();
    }
    Keys.onPressed: event => {
        const annot = EditState.chosen;
        if (!annot || (event.modifiers & ~Qt.KeypadModifier) !== 0)
            return;
        const step = steps[event.key];
        if (step && annot.can.move)
            EditState.nudge(step[0], step[1]);
        else if (event.key === Qt.Key_Delete || event.key === Qt.Key_Backspace)
            EditState.remove(annot);
        else if (event.key === Qt.Key_Return || event.key === Qt.Key_Enter)
            EditState.editChosen();
        else
            return;
        event.accepted = true;
    }
    Keys.onReleased: event => {
        if (!event.isAutoRepeat && steps[event.key])
            EditState.release();
    }

    Connections {
        target: EditState
        function onKeysWanted() {
            root.forceActiveFocus();
        }
    }
}
