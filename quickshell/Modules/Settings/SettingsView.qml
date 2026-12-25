pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Settings
import qs.DCommon.Widgets

// Covers the window's content. Narrow, the list of pages comes first and a page takes its place.
FocusScope {
    id: root

    required property FloatingWindowControls controls
    property string page: "general"

    readonly property bool narrow: width < Style.mediumBreakpoint
    property bool listChosen: true
    readonly property bool listShown: narrow && listChosen
    // of the row that was searched for but is hidden
    property FoldingRow missing: null

    readonly property real sidebarWidth: 260
    readonly property real turnDuration: Style.motionMs(450)
    readonly property real leavingShare: 0.35
    readonly property real enterScale: 0.94
    readonly property real slide: (I18n.isRtl ? -1 : 1) * 30

    readonly property var pages: [
        {
            "id": "general",
            "icon": "tune",
            "accent": "teal",
            "title": I18n.tr("General", "settings page"),
            "hint": I18n.tr("Name and documents", "description of a settings page"),
            "component": generalPage
        },
        {
            "id": "appearance",
            "icon": "palette",
            "accent": "purple",
            "title": I18n.tr("Appearance", "settings page"),
            "hint": I18n.tr("Theme, colors and fonts", "description of a settings page"),
            "component": appearancePage
        },
        {
            "id": "motion",
            "icon": "animation",
            "accent": "pink",
            "title": I18n.tr("Motion", "settings page"),
            "hint": I18n.tr("Animations and springs", "description of a settings page"),
            "component": motionPage
        },
        {
            "id": "about",
            "icon": "info",
            "accent": "blue",
            "title": I18n.tr("About", "settings page"),
            "hint": I18n.tr("Version, links and runtime", "description of a settings page"),
            "component": aboutPage
        }
    ]

    signal closeRequested
    signal windowCloseRequested

    function start(): void {
        if (narrow)
            takeFocus();
        else
            sidebar.focusSearch();
    }

    // away from a field, which stores its text then
    function takeFocus(): void {
        body.forceActiveFocus();
    }

    function show(id: string): void {
        const fromList = listShown;
        listChosen = false;
        if (id !== page) {
            missing = null;
            page = id;
        }
        if (fromList) {
            takeFocus();
            enter(slide);
        } else if (stack.currentPage !== page && !Style.reduceMotion) {
            turn.restart();
        } else {
            enterAtOnce();
        }
    }

    function showResult(result: var, keyboard: bool): void {
        const hidden = result.row?.parent as FoldingRow;
        const fromList = listShown;
        const other = result.page !== page;
        listChosen = false;
        // before the search ends, which drops the rows of all pages but this one
        page = result.page;
        enterAtOnce();
        missing = hidden && !hidden.shown ? hidden : null;
        if (!missing)
            stack.showResult(result, keyboard || fromList);
        else if (fromList)
            takeFocus();
        if (fromList || other)
            enter(fromList ? slide : 0);
    }

    function enterAtOnce(): void {
        turn.stop();
        entrance.stop();
        stack.currentPage = page;
        content.opacity = 1;
        content.scale = 1;
        shift.x = 0;
        sidebar.opacity = 1;
        sidebarShift.x = 0;
    }

    function enter(from: real): void {
        enterAtOnce();
        if (Style.reduceMotion)
            return;
        entrance.from = from;
        entrance.restart();
    }

    function back(): void {
        if (!narrow || listChosen) {
            closeRequested();
            return;
        }
        listChosen = true;
        missing = null;
        sidebar.rowAt(pages.findIndex(entry => entry.id === page))?.focusFromPointer();
        enter(-slide);
    }

    function dismiss(): void {
        if (!sidebar.clearSearch())
            closeRequested();
    }

    LayoutMirroring.enabled: I18n.isRtl
    LayoutMirroring.childrenInherit: true

    onNarrowChanged: {
        if (!narrow)
            return;
        // what is in use stays in front, and what is hidden must not keep the keys
        if (content.focus)
            listChosen = false;
        else if (!listShown)
            takeFocus();
    }

    Rectangle {
        anchors.fill: parent
        color: Style.hostSurface

        MouseArea {
            anchors.fill: parent
            acceptedButtons: Qt.AllButtons
            hoverEnabled: true
            onWheel: {}
        }
    }

    Item {
        id: header

        anchors.top: parent.top
        anchors.left: parent.left
        anchors.right: parent.right
        height: Style.windowChromeHeight

        DWindowDragArea {
            anchors.fill: parent
            controls: buttons.compositorDecorated ? null : root.controls
        }

        DActionButton {
            id: backButton

            objectName: "settings-back"
            anchors.left: parent.left
            anchors.leftMargin: Style.spacingM
            anchors.verticalCenter: parent.verticalCenter
            focusPolicy: Qt.TabFocus
            buttonSize: Style.buttonHeightS
            iconName: I18n.isRtl ? "arrow_forward" : "arrow_back"
            tooltipText: root.narrow && !root.listChosen ? I18n.tr("Back", "action") : I18n.tr("Close settings", "action")
            onClicked: root.back()
        }

        StyledText {
            anchors.left: backButton.right
            anchors.leftMargin: Style.spacingS
            anchors.right: buttons.left
            anchors.verticalCenter: parent.verticalCenter
            horizontalAlignment: Text.AlignLeft
            text: I18n.tr("Settings", "title of the settings")
            font.pixelSize: Style.fontSizeXLarge
            color: Style.onSurface
            elide: Text.ElideRight
            wrapMode: Text.NoWrap
        }

        DWindowHeader {
            id: buttons

            anchors.top: parent.top
            anchors.right: parent.right
            height: parent.height
            buttonsOnly: true
            controls: root.controls
            onCloseRequested: root.windowCloseRequested()
        }
    }

    Item {
        id: body

        anchors.top: header.bottom
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        focus: true
        clip: true

        SettingsSidebar {
            id: sidebar

            anchors.top: parent.top
            anchors.bottom: parent.bottom
            anchors.left: parent.left
            width: root.narrow ? parent.width : root.sidebarWidth
            visible: !root.narrow || root.listChosen
            groups: [root.pages]
            currentPage: root.narrow ? null : root.page
            results: stack.results
            onPageRequested: page => root.show(page)
            onResultRequested: (result, keyboard) => root.showResult(result, keyboard)
            transform: Translate {
                id: sidebarShift
            }
        }

        Rectangle {
            anchors.top: parent.top
            anchors.bottom: parent.bottom
            anchors.bottomMargin: root.narrow ? Style.spacingXS : Style.windowInset
            anchors.left: root.narrow ? parent.left : sidebar.right
            anchors.leftMargin: root.narrow ? Style.spacingXS : 0
            anchors.right: parent.right
            anchors.rightMargin: anchors.bottomMargin
            visible: !root.listShown
            radius: Style.cornerRadiusL
            color: Style.surfaceContainer
            clip: true

            FocusScope {
                id: content

                anchors.fill: parent
                // in a narrow window this keeps the scroll bar off the edge that resizes the window
                anchors.leftMargin: root.narrow ? Style.spacingL : Style.spacingXL
                anchors.rightMargin: anchors.leftMargin
                // scaled text shakes unless it is one picture
                layer.enabled: scale !== 1
                layer.smooth: true
                transform: Translate {
                    id: shift
                }

                Column {
                    id: heading

                    anchors.top: parent.top
                    anchors.horizontalCenter: parent.horizontalCenter
                    width: Math.min(parent.width, SettingsMetrics.contentMaxWidth)
                    topPadding: Style.spacingL
                    bottomPadding: Style.spacingS

                    StyledText {
                        objectName: "settings-title"
                        width: parent.width
                        horizontalAlignment: Text.AlignLeft
                        text: root.pages.find(entry => entry.id === stack.currentPage).title
                        font.pixelSize: Style.fontSizeXXLarge
                        color: Style.onSurface
                        elide: Text.ElideRight
                        wrapMode: Text.NoWrap
                        Accessible.role: Accessible.Heading
                    }

                    StyledText {
                        objectName: "settings-reason"
                        width: parent.width
                        horizontalAlignment: Text.AlignLeft
                        topPadding: Style.spacingS
                        bottomPadding: Style.spacingXS
                        visible: text !== ""
                        text: root.missing && !root.missing.shown ? root.missing.reason : ""
                        font.pixelSize: Style.fontSizeSmall
                        color: Style.onSurfaceVariant
                        wrapMode: Text.Wrap
                        Accessible.role: Accessible.AlertMessage
                        Accessible.name: text
                    }
                }

                SettingsPageStack {
                    id: stack

                    // hidden rows count too, unlike in the shared search
                    function searchEntries(): var {
                        const entries = [];
                        const collect = (item, page, section) => {
                            for (const child of item.children) {
                                if (child.isSettingsRow !== true)
                                    collect(child, page, child.isSettingsCard === true ? child.title : section);
                                else if (child.title && child.searchable !== false)
                                    entries.push({
                                        "page": page,
                                        "title": child.title,
                                        "subtitle": child.subtitle,
                                        "keywords": child.keywords,
                                        "section": section,
                                        "row": child
                                    });
                            }
                        };
                        for (const loader of children) {
                            if (loader.item?.isSettingsPage === true)
                                collect(loader.item, pages[loader.index].id, "");
                        }
                        return entries;
                    }

                    anchors.top: heading.bottom
                    anchors.left: parent.left
                    anchors.right: parent.right
                    anchors.bottom: parent.bottom
                    pages: root.pages
                    query: sidebar.query
                    Component.onCompleted: currentPage = root.page
                }
            }
        }
    }

    SequentialAnimation {
        id: turn

        DAnim {
            target: content
            property: "opacity"
            to: 0
            duration: root.turnDuration * root.leavingShare
            easing.bezierCurve: Style.expressiveCurves.standard
        }

        ScriptAction {
            script: root.enter(0)
        }
    }

    ParallelAnimation {
        id: entrance

        property real from: 0
        readonly property bool toList: root.listShown

        DAnim {
            target: entrance.toList ? sidebar : content
            property: "opacity"
            from: 0
            to: 1
            duration: root.turnDuration * (1 - root.leavingShare)
            easing.bezierCurve: Style.expressiveCurves.standard
        }

        DAnim {
            target: entrance.toList ? sidebarShift : shift
            property: "x"
            from: entrance.from
            to: 0
            duration: root.turnDuration * (1 - root.leavingShare)
            easing.bezierCurve: Style.expressiveCurves.standard
        }

        DAnim {
            target: content
            property: "scale"
            from: entrance.from === 0 ? root.enterScale : 1
            to: 1
            duration: root.turnDuration * (1 - root.leavingShare)
            easing.bezierCurve: Style.expressiveCurves.standard
        }
    }

    Component {
        id: generalPage

        GeneralPage {}
    }

    Component {
        id: appearancePage

        AppearancePage {}
    }

    Component {
        id: motionPage

        MotionPage {}
    }

    Component {
        id: aboutPage

        AboutPage {}
    }
}
