import QtQuick
import qs.DCommon.Common
import qs.DCommon.Widgets

DMenu {
    id: root

    property Item room: null

    function place(): void {
        const left = parent.mapToItem(room, 0, 0).x;
        x = Math.max(Style.spacingS, Math.min(room.width - width - Style.spacingS, left + (parent.width - width) / 2)) - left;
    }

    function openAbove(): void {
        place();
        open();
    }

    // bound: its size may be known only once it shows, and it must never sit over the button
    y: -implicitHeight - Style.spacingM
    onOpened: place()
}
