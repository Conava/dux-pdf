pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets

// A text field for a reply. Ctrl+Enter is handed on, Enter alone starts a new line.
DTextEdit {
    id: root

    signal accepted

    textFormat: TextEdit.PlainText
    wrapMode: TextEdit.Wrap
    keyForwardTargets: [keys]

    Item {
        id: keys

        Keys.onPressed: event => {
            if ((event.key === Qt.Key_Return || event.key === Qt.Key_Enter) && event.modifiers & Qt.ControlModifier) {
                event.accepted = true;
                root.accepted();
            } else if ((event.key === Qt.Key_Tab || event.key === Qt.Key_Backtab) && !(event.modifiers & Qt.ControlModifier)) {
                // a text edit types a tab, which would leave no way out with the keyboard
                event.accepted = true;
                const forward = event.key === Qt.Key_Tab && !(event.modifiers & Qt.ShiftModifier);
                root.Window.activeFocusItem?.nextItemInFocusChain(forward)?.forceActiveFocus(forward ? Qt.TabFocusReason : Qt.BacktabFocusReason);
            }
        }
    }
}
