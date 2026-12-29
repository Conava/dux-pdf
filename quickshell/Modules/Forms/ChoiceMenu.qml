pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Controls
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Modules.Forms

// The choices of a drop-down. Only those in sight are built, since a form can offer thousands.
Popup {
    id: root

    property string label: ""
    property var choices: []
    property string value: ""
    property string sought: ""
    readonly property int rowsShown: 8

    signal picked(string value)
    signal tabbed(bool back)
    // Before closing, or a key that comes while it closes goes to the window.
    signal handedBack

    // below the field, or above it where there is more room, and inside the window either way
    function place(): void {
        const window = parent.Window.window;
        const at = parent.mapToItem(null, 0, 0);
        const edge = Style.menuScreenMargin;
        const wanted = Math.min(choices.length, rowsShown) * Style.menuRowHeight + 2 * padding;
        const below = window.height - at.y - parent.height - edge;
        const above = at.y - edge;
        const under = below >= wanted || below >= above;
        width = Math.min(window.width - 2 * edge, Math.max(parent.width, Style.menuWidth));
        height = Math.max(Style.menuRowHeight + 2 * padding, Math.min(wanted, under ? below : above));
        x = Math.max(edge - at.x, Math.min(window.width - edge - width - at.x, 0));
        y = under ? parent.height + Style.spacingXXS : -height - Style.spacingXXS;
    }

    function openFor(offered: var, chosen: string): void {
        choices = offered;
        value = chosen;
        place();
        open();
        const at = choices.findIndex(option => option.export === chosen);
        // none while nothing is chosen, so that going on doesn't choose one
        rows.currentIndex = at;
        if (at >= 0)
            rows.positionViewAtIndex(at, ListView.Center);
    }

    function accept(): void {
        const option = choices[rows.currentIndex];
        handedBack();
        close();
        if (option)
            picked(option.export);
    }

    function step(to: int): void {
        rows.currentIndex = Math.max(0, Math.min(choices.length - 1, to));
        rows.positionViewAtIndex(rows.currentIndex, ListView.Contain);
    }

    function seek(typed: string): void {
        sought = pause.running ? sought + typed : typed;
        pause.restart();
        const wanted = sought.toLocaleLowerCase();
        const from = sought.length > 1 ? rows.currentIndex : rows.currentIndex + 1;
        for (let i = 0; i < choices.length; i++) {
            const at = (from + i) % choices.length;
            if (choices[at].label.toLocaleLowerCase().startsWith(wanted)) {
                step(at);
                return;
            }
        }
    }

    objectName: "fieldChoices"
    padding: Style.spacingXS
    margins: 0
    focus: true
    closePolicy: Popup.CloseOnEscape | Popup.CloseOnPressOutsideParent
    onAboutToShow: FormState.menu = root
    onClosed: {
        if (FormState.menu === root)
            FormState.menu = null;
    }
    Component.onDestruction: {
        if (FormState.menu === root)
            FormState.menu = null;
    }

    Timer {
        id: pause

        interval: 1000
    }

    background: ElevationShadow {
        level: Style.elevationLevel2
        fallbackOffset: Style.spacingXS
        targetColor: Style.cardSurface
        borderColor: Style.outlineMedium
        borderWidth: Style.layerOutlineWidth
        targetRadius: Style.cornerRadiusL
        shadowEnabled: Style.elevationEnabled && Style.popoutElevationEnabled
    }

    enter: Transition {
        enabled: !Style.reduceMotion

        DAnim {
            property: "opacity"
            from: 0
            to: 1
            duration: Style.expressiveDurations.expressiveEffects
            easing.bezierCurve: Style.expressiveCurves.expressiveEffects
        }
    }

    contentItem: DListView {
        id: rows

        clip: true
        focus: true
        model: root.choices
        Accessible.role: Accessible.List
        Accessible.name: root.label

        Keys.onPressed: event => {
            const page = Math.max(1, Math.floor(rows.height / Style.menuRowHeight) - 1);
            event.accepted = true;
            switch (event.key) {
            case Qt.Key_Escape:
                root.handedBack();
                root.close();
                return;
            case Qt.Key_Down:
                root.step(currentIndex + 1);
                return;
            case Qt.Key_Up:
                root.step(currentIndex - 1);
                return;
            case Qt.Key_PageDown:
                root.step(currentIndex + page);
                return;
            case Qt.Key_PageUp:
                root.step(currentIndex - page);
                return;
            case Qt.Key_Home:
                root.step(0);
                return;
            case Qt.Key_End:
                root.step(root.choices.length - 1);
                return;
            case Qt.Key_Return:
            case Qt.Key_Enter:
            case Qt.Key_Space:
                root.accept();
                return;
            case Qt.Key_Tab:
            case Qt.Key_Backtab:
                const back = event.key === Qt.Key_Backtab || (event.modifiers & Qt.ShiftModifier) !== 0;
                root.accept();
                root.tabbed(back);
                return;
            }
            if (event.text.trim() === "")
                event.accepted = false;
            else
                root.seek(event.text);
        }

        delegate: Rectangle {
            id: option

            required property var modelData
            required property int index
            readonly property bool current: rows.currentIndex === index

            width: rows.width
            height: Style.menuRowHeight
            radius: Style.cornerRadiusS
            color: modelData.export === root.value ? Style.secondaryContainer : "transparent"
            Accessible.role: Accessible.ListItem
            Accessible.name: modelData.label
            Accessible.selected: modelData.export === root.value

            StateLayer {
                stateColor: Style.surfaceText
                hovered: option.current
                onClicked: {
                    rows.currentIndex = option.index;
                    root.accept();
                }
            }

            StyledText {
                anchors.fill: parent
                anchors.leftMargin: Style.spacingM
                anchors.rightMargin: Style.spacingM
                text: option.modelData.label
                textFormat: Text.PlainText
                elide: Text.ElideRight
                wrapMode: Text.NoWrap
                verticalAlignment: Text.AlignVCenter
                color: option.modelData.export === root.value ? Style.onSecondaryContainer : Style.surfaceText
                font.pixelSize: Style.fontSizeMedium
            }
        }
    }
}
