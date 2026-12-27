pragma ComponentBehavior: Bound

import QtQuick
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Services

// One recent file: opens on click, and has a menu.
StyledButton {
    id: root

    // as in recent.list
    property var modelData: null
    // the file that is shown cut off somewhere inside, for its tooltip
    property Text nameText: null
    property color stateColor: Style.onSurface

    readonly property bool exists: modelData?.exists ?? true
    readonly property bool hovering: hover.hovered

    signal menuRequested(real x, real y)
    signal moveRequested(string way)

    function openMenuInMiddle(): void {
        menuRequested(width / 2, height / 2);
    }

    Accessible.name: modelData?.title ?? ""
    onClicked: {
        if (exists)
            Documents.openHere([modelData.path]);
        else
            openMenuInMiddle();
    }
    Keys.onPressed: event => {
        const ways = {
            [Qt.Key_Left]: "left",
            [Qt.Key_Right]: "right",
            [Qt.Key_Up]: "up",
            [Qt.Key_Down]: "down",
            [Qt.Key_Home]: "home",
            [Qt.Key_End]: "end"
        };
        if (event.key === Qt.Key_Menu || (event.key === Qt.Key_F10 && event.modifiers & Qt.ShiftModifier))
            openMenuInMiddle();
        else if (ways[event.key] !== undefined && !event.modifiers)
            moveRequested(ways[event.key]);
        else
            return;
        event.accepted = true;
    }

    HoverHandler {
        id: hover
    }

    TapHandler {
        acceptedButtons: Qt.RightButton
        onTapped: point => root.menuRequested(point.position.x, point.position.y)
    }

    StateLayer {
        control: root
        stateColor: root.stateColor
        cornerRadius: root.radius
    }

    FocusRing {
        visible: root.visualFocus
    }

    DTooltipHost {
        id: tooltip

        readonly property bool wanted: (root.hovering || root.visualFocus) && (root.nameText?.truncated ?? false)

        target: root.nameText
        multiline: true
        text: root.modelData?.title ?? ""
        onWantedChanged: wanted ? schedule() : dismiss()
    }
}
