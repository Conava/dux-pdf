import QtQuick
import qs.DCommon.Common
import qs.DCommon.Widgets

DMenu {
    id: root

    property Item room: null

    function place(): void {
        const left = parent.mapToItem(room, 0, 0).x;
        x = Math.max(Style.spacingS, Math.min(room.width - width - Style.spacingS, left + (parent.width - width) / 2)) - left;
        y = -(height || implicitHeight) - Style.spacingM;
    }

    function openAbove(): void {
        place();
        open();
    }

    // its size may be known only once it shows, and it must not sit over the button until it has faded in
    onHeightChanged: {
        if (visible)
            place();
    }
    onOpened: place()
}
