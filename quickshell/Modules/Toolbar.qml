pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Modules.Edit
import qs.Modules.Search
import qs.Modules.View
import qs.Services

// A button that isn't available is hidden in its slot, so none ever moves. Only a narrow window leaves slots out.
Rectangle {
    id: root

    property PdfDocument document: null
    property PageView view: null
    required property PageTravel travel
    property bool compact: false
    property bool sidebarOpen: false
    property bool gridOpen: false
    property bool searchOpen: false

    readonly property bool ready: document?.ready ?? false
    readonly property bool editing: ready && document.editing
    readonly property bool unsaved: ready && (document.dirty || EditState.unsent(document))
    readonly property bool onPages: ready && !gridOpen
    readonly property int pageCount: document?.pages.length ?? 0
    readonly property alias searchBar: searchBar
    readonly property alias moreButton: moreButton
    // no room for the zoom button, so the More menu has to zoom
    readonly property bool zoomFolded: compact || middle.width < middle.zoomWidth

    signal sidebarToggled
    signal gridToggled
    signal searchToggled
    signal editToggled
    signal saveRequested
    signal printRequested
    signal selectAllRequested
    signal moreRequested
    signal finished

    function focusPageNumber(): void {
        pageField.forceActiveFocus();
        pageField.selectAll();
    }

    component Slot: Item {
        id: slot

        property string name: ""
        property bool available: true
        // left out for want of room
        property bool folded: false
        property alias iconName: button.iconName
        property alias iconFilled: button.iconFilled
        property alias variant: button.variant
        property alias checkable: button.checkable
        property alias checked: button.checked
        property alias tooltipText: button.tooltipText

        signal clicked

        implicitWidth: button.width
        implicitHeight: button.height
        visible: !folded
        enabled: available && !folded
        // The button that had the keyboard would keep it and let no key through.
        onEnabledChanged: {
            if (!enabled && button.focus)
                root.finished();
        }

        DIconButton {
            id: button

            objectName: slot.name
            focusPolicy: Qt.TabFocus
            iconSize: Style.iconSizeMedium
            width: buttonSize
            opacity: slot.available ? 1 : 0
            visible: opacity > 0
            onClicked: slot.clicked()

            Behavior on opacity {
                enabled: !Style.reduceMotion
                DAnim {
                    duration: Style.expressiveDurations.expressiveEffects
                    easing.bezierCurve: Style.expressiveCurves.expressiveEffects
                }
            }
        }
    }

    implicitHeight: Style.buttonHeightM
    // the current tab's color, so the tab runs into the bar
    color: Style.foregroundColor(Style.cardSurface, true)

    Accessible.role: Accessible.ToolBar
    Accessible.name: I18n.tr("Toolbar", "accessible name of the toolbar")

    Row {
        id: start

        anchors.left: parent.left
        anchors.leftMargin: root.compact ? Style.spacingS : Style.spacingM
        anchors.verticalCenter: parent.verticalCenter
        spacing: root.compact ? Style.spacingXXS : Style.spacingXS
        visible: !(root.compact && root.searchOpen)

        // In the overview undo and redo take these places.
        Slot {
            name: "slot-sidebar"
            visible: !root.gridOpen
            available: root.onPages
            iconName: root.sidebarOpen ? "menu_open" : "menu"
            tooltipText: Shortcuts.hint(I18n.tr("Toggle sidebar", "tooltip"), "sidebar")
            onClicked: root.sidebarToggled()
        }

        PointerToolPair {
            objectName: "slot-tools"
            visible: !root.gridOpen
            available: root.onPages
            compact: root.compact
        }

        Slot {
            name: "slot-undo"
            available: root.editing
            enabled: available && (root.document.canUndo || EditState.drawing !== null)
            iconName: "undo"
            tooltipText: Shortcuts.hint(I18n.tr("Undo", "action"), "undo")
            onClicked: {
                if (!EditState.takeBack())
                    root.document.undo();
            }
        }

        Slot {
            name: "slot-redo"
            folded: root.compact
            available: root.editing
            enabled: available && !folded && (root.document.canRedo || EditState.undone !== null)
            iconName: "redo"
            tooltipText: Shortcuts.hint(I18n.tr("Redo", "action"), "redo")
            onClicked: {
                if (!EditState.putBack())
                    root.document.redo();
            }
        }
    }

    Item {
        id: middle

        // A search takes the page controls' place and, when it is tight, the first group's and the places of buttons
        // that aren't shown.
        readonly property real innerEdge: {
            if (!root.searchOpen)
                return I18n.isRtl ? end.x + end.width : end.x;
            const first = root.editing ? organizeSlot : root.unsaved && !root.compact ? saveSlot : editPlace;
            return end.x + (I18n.isRtl ? first.x + first.width : first.x);
        }
        readonly property real outerEdge: {
            if (!start.visible)
                return I18n.isRtl ? root.width : 0;
            return I18n.isRtl ? start.x : start.x + start.width;
        }

        // what the page controls need with the zoom button, and with - and + beside it too
        readonly property real zoomWidth: pageField.implicitWidth + Style.spacingL + zoomButton.implicitWidth
        readonly property real stepsWidth: zoomWidth + zoomOut.implicitWidth + zoomIn.implicitWidth

        function centered(size: real): real {
            return Math.round(Math.max(0, Math.min(width - size, (root.width - size) / 2 - x)));
        }

        anchors.top: parent.top
        anchors.bottom: parent.bottom
        x: Math.min(innerEdge, outerEdge) + Style.spacingS
        width: Math.max(0, Math.abs(innerEdge - outerEdge) - Style.spacingS * 2)

        Row {
            x: middle.centered(width)
            anchors.verticalCenter: parent.verticalCenter
            spacing: root.compact ? Style.spacingXS : Style.spacingL
            visible: root.onPages && !root.searchOpen

            PageField {
                id: pageField

                anchors.verticalCenter: parent.verticalCenter
                compact: root.compact
                maximumWidth: middle.width
                count: root.pageCount
                current: root.view?.currentPage ?? 0
                onPicked: index => root.travel.toPage(index)
                onFinished: root.finished()
            }

            Row {
                anchors.verticalCenter: parent.verticalCenter
                visible: !root.zoomFolded

                Slot {
                    id: zoomOut

                    name: "zoomOut"
                    folded: root.zoomFolded || middle.width < middle.stepsWidth
                    iconName: "remove"
                    tooltipText: Shortcuts.hint(I18n.tr("Zoom out", "action"), "zoomOut")
                    onClicked: root.travel.zoomStep(-1)
                }

                ZoomButton {
                    id: zoomButton

                    objectName: "zoom"
                    anchors.verticalCenter: parent.verticalCenter
                    view: root.view
                    travel: root.travel
                    enabled: !root.zoomFolded
                    onEnabledChanged: {
                        if (!enabled && focus)
                            root.finished();
                    }
                }

                Slot {
                    id: zoomIn

                    name: "zoomIn"
                    folded: root.zoomFolded || middle.width < middle.stepsWidth
                    iconName: "add"
                    tooltipText: Shortcuts.hint(I18n.tr("Zoom in", "action"), "zoomIn")
                    onClicked: root.travel.zoomStep(1)
                }
            }
        }

        Row {
            x: middle.centered(width)
            anchors.verticalCenter: parent.verticalCenter
            spacing: Style.spacingM
            visible: root.ready && root.gridOpen

            StyledText {
                anchors.verticalCenter: parent.verticalCenter
                text: root.pageCount === 1 ? I18n.tr("1 page", "number of pages") : I18n.tr("%1 pages", "number of pages").arg(root.pageCount)
                font.pixelSize: Style.fontSizeMedium
                font.weight: Style.fontWeightMedium
                color: Style.onSurface
            }

            DButton {
                visible: !root.compact
                variant: "text"
                focusPolicy: Qt.TabFocus
                text: I18n.tr("Select all", "action")
                onClicked: root.selectAllRequested()
            }
        }

        SearchBar {
            id: searchBar

            readonly property real limit: Style.fieldDefaultWidth * 2.2

            width: Math.min(limit, middle.width)
            height: Style.buttonHeightS
            x: middle.centered(width)
            anchors.verticalCenter: parent.verticalCenter
            visible: root.onPages && root.searchOpen
            document: root.document
            view: root.view
            opened: visible
            onCloseRequested: root.searchToggled()
        }
    }

    Row {
        id: end

        anchors.right: parent.right
        anchors.rightMargin: start.anchors.leftMargin
        anchors.verticalCenter: parent.verticalCenter
        spacing: root.compact ? Style.spacingXXS : Style.spacingXS

        Slot {
            id: organizeSlot

            name: "slot-organize"
            available: root.editing
            checkable: true
            checked: root.gridOpen
            iconName: "grid_view"
            tooltipText: I18n.tr("Organize pages", "tooltip")
            onClicked: root.gridToggled()
        }

        Slot {
            id: saveSlot

            name: "slot-save"
            folded: root.compact
            available: root.ready && (root.editing || root.unsaved)
            enabled: available && !folded && root.unsaved
            variant: root.unsaved ? "tonal" : "standard"
            iconName: "save"
            iconFilled: root.unsaved
            tooltipText: Shortcuts.hint(I18n.tr("Save", "action"), "save")
            onClicked: root.saveRequested()
        }

        Item {
            id: editPlace

            anchors.verticalCenter: parent.verticalCenter
            width: editButton.width
            height: editButton.height

            EditButton {
                id: editButton

                objectName: "slot-edit"
                visible: root.ready
                compact: root.compact
                on: root.editing
                onClicked: root.editToggled()
            }
        }

        Slot {
            name: "slot-search"
            available: root.onPages
            checkable: true
            checked: root.searchOpen
            iconName: root.searchOpen ? "close" : "search"
            tooltipText: root.searchOpen ? I18n.tr("Close search", "tooltip") : Shortcuts.hint(I18n.tr("Search", "action"), "search")
            onClicked: root.searchToggled()
        }

        Slot {
            name: "slot-print"
            folded: root.compact
            available: root.ready
            iconName: "print"
            tooltipText: Shortcuts.hint(I18n.tr("Print…", "action that opens the print dialog"), "print")
            onClicked: root.printRequested()
        }

        Slot {
            id: moreButton

            name: "slot-more"
            iconName: "more_vert"
            tooltipText: I18n.tr("More actions", "tooltip")
            onClicked: root.moreRequested()
        }
    }
}
