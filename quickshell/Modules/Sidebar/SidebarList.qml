pragma ComponentBehavior: Bound

import QtQuick
import qs.DCommon.Common
import qs.DCommon.Widgets

DListView {
    id: root

    property string label: ""
    property var selectable: index => true

    signal activated(int index)
    signal expandRequested(int index, bool expand)

    function step(by: int): void {
        const direction = by < 0 ? -1 : 1;
        let target = Math.max(0, Math.min(count - 1, currentIndex + by));
        while (target >= 0 && target < count && !selectable(target))
            target += direction;
        if (target < 0 || target >= count)
            return;
        currentIndex = target;
        stopMomentum();
        // the heading above the first row comes into view with it
        revealIndex(target > 0 && !selectable(target - 1) ? target - 1 : target);
        revealIndex(target);
    }

    // a click leaves the keys with the document
    function activate(index: int): void {
        currentIndex = index;
        activated(index);
    }

    activeFocusOnTab: true
    keyNavigationEnabled: false
    highlightFollowsCurrentItem: false
    spacing: Style.groupedListGap
    cacheBuffer: Math.round(height / 2)
    Accessible.role: Accessible.List
    Accessible.name: label

    onActiveFocusChanged: {
        if (activeFocus && count > 0 && (currentIndex < 0 || !selectable(currentIndex))) {
            currentIndex = 0;
            step(0);
            if (!selectable(currentIndex))
                step(1);
        }
    }

    Keys.onPressed: event => {
        if ((event.modifiers & ~Qt.KeypadModifier) !== Qt.NoModifier)
            return;
        const screen = Math.max(1, Math.floor(height / Math.max(1, currentItem?.height ?? height)) - 1);
        switch (event.key) {
        case Qt.Key_Up:
            step(-1);
            break;
        case Qt.Key_Down:
            step(1);
            break;
        case Qt.Key_PageUp:
            step(-screen);
            break;
        case Qt.Key_PageDown:
            step(screen);
            break;
        case Qt.Key_Home:
            step(-count);
            break;
        case Qt.Key_End:
            step(count);
            break;
        case Qt.Key_Left:
        case Qt.Key_Right:
            expandRequested(currentIndex, (event.key === Qt.Key_Right) !== I18n.isRtl);
            break;
        case Qt.Key_Return:
        case Qt.Key_Enter:
        case Qt.Key_Space:
            if (!event.isAutoRepeat && currentIndex >= 0 && selectable(currentIndex))
                activated(currentIndex);
            break;
        default:
            return;
        }
        event.accepted = true;
    }
}
