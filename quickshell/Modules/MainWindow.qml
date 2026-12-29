pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Modules.Comments
import qs.Modules.Dialogs
import qs.Modules.Edit
import qs.Modules.Forms
import qs.Modules.Pages
import qs.Modules.Sidebar
import qs.Modules.View
import qs.Services
import qs.Widgets
import "../Common/PageGeometry.js" as Geometry

FloatingWindow {
    id: window

    readonly property PdfDocument current: Documents.current
    readonly property PdfDocument readyDocument: current?.ready ? current : null
    property PdfDocument shownDocument: null
    property bool switching: false
    // while the shown document takes the new version of its file
    property bool reloading: false

    readonly property var runtimeWindow: window
    readonly property bool suspended: !visible || runtimeWindow.minimized === true || settingsLoader.covering
    readonly property bool compact: root.width < compactBelow
    readonly property real compactBelow: 720
    readonly property real dropAlpha: 0.9
    readonly property bool dialogOpen: propertiesDialog.opened || saveFlow.opened || signatureDialog.opened || restrictedDialog.opened || reloadFlow.opened || redactDialog.opened
    // these need the window, even after the compositor closed it
    readonly property bool asking: (saveFlow.question !== null && saveFlow.question.kind !== "interrupted") || signatureDialog.visible
    property bool quitting: false
    // a wait that began before the latest request to close, or before staying, no longer counts
    property int closeRound: 0
    // makes the title differ from that of another window while this one looks for itself among them
    property string titleMark: ""
    readonly property bool typing: root.Window.activeFocusItem instanceof TextInput || root.Window.activeFocusItem instanceof TextEdit

    property bool sidebarWanted: true
    property bool sidebarOverlaid: false
    readonly property bool sidebarOpen: (compact ? sidebarOverlaid : sidebarWanted) && !gridOpen
    property bool searchOpen: false
    property bool gridOpen: false

    property bool settingsOpen: false
    property string settingsPage: "general"
    property Item focusBeforeSettings: null
    readonly property var settings: settingsLoader.item
    readonly property alias saveQuestions: saveFlow
    readonly property alias reloadQuestion: reloadFlow

    function openSettings(): void {
        if (settingsOpen)
            return;
        focusBeforeSettings = root.Window.activeFocusItem;
        settingsLoader.setSource("Settings/SettingsView.qml", {
            "controls": windowControls,
            "page": settingsPage
        });
        settingsOpen = true;
        settings.start();
    }

    function closeSettings(): void {
        if (!settingsOpen)
            return;
        // A field stores its text when it loses the focus, and without motion the page is gone with the next line.
        settings.takeFocus();
        settingsOpen = false;
        (focusBeforeSettings?.visible ? focusBeforeSettings : root).forceActiveFocus();
        focusBeforeSettings = null;
    }

    function showDocument(): void {
        if (shownDocument === readyDocument)
            return;
        // also a move that isn't over yet belongs to the document it began in
        shownDocument?.finishRequested();
        travel.stop();
        rememberPlace();
        gridOpen = false;
        searchOpen = false;
        sidebarOverlaid = false;
        commentCard.close();
        switching = true;
        shownDocument = readyDocument;
        restorePlace();
        switching = false;
        // a new document starts with choosing its pages
        if (shownDocument?.editing && shownDocument.path === "")
            gridOpen = true;
        if (shownDocument) {
            if (!dialogOpen && !settingsOpen)
                root.forceActiveFocus();
            coverFade.restart();
        } else if (passwordPage.visible) {
            // finishing a text above took it
            passwordPage.takeFocus();
        }
    }

    function rememberPlace(): void {
        const document = shownDocument;
        placeTimer.stop();
        if (!document || document.closed || pageView.pages.length === 0 || pageView.viewHeight < 1)
            return;
        const top = pageView.mapToPage(pageView.currentPageId, Qt.point(0, pageView.pageGap / pageView.pixelRatio));
        const fit = pageView.fitMode || "none";
        document.place = {
            "page": pageView.currentPage,
            "y": top.y,
            "zoom": pageView.zoom,
            "fit": fit
        };
        document.sentPlace = {
            "page": pageView.currentPageId,
            "y": top.y,
            "zoom": pageView.zoom,
            "fit": fit
        };
        document.request("position.set", Object.assign({}, document.sentPlace), null);
    }

    // The pages stay where they are in the window while the bar above them comes and goes.
    function holdPages(taken: real): void {
        if (switching || !shownDocument)
            return;
        const [docId, scale, at] = [pageView.shownDocument, pageView.pageScale, pageView.scrollY];
        Qt.callLater(() => {
            if (docId === pageView.shownDocument && scale === pageView.pageScale)
                pageView.scrollTo(pageView.scrollX, at + taken * pageView.pixelRatio);
        });
    }

    function restorePlace(): void {
        const place = shownDocument?.place;
        const fit = Geometry.fitOf(place, pageView.scaleToFit("width", "") / pageView.fullScale, OwnSettings.fit);
        if (fit !== "")
            pageView.fitMode = fit;
        else
            pageView.zoomTo(place.zoom);
        if (!place)
            return;
        const page = pageView.pages[place.page];
        if (page)
            pageView.scrollToPage(page[0], place.y);
    }

    function closeDocument(document: PdfDocument): void {
        if (!document)
            return;
        if (document === shownDocument) {
            // a fit is only known once the zoom is there
            travel.finishZoom();
            rememberPlace();
        }
        if (quitting)
            stay();
        finishTyping();
        saveFlow.confirm([document], false, () => Documents.close(document));
    }

    function closeOthers(document: PdfDocument): void {
        const others = Documents.tabs.filter(tab => tab !== document);
        if (quitting)
            stay();
        finishTyping();
        saveFlow.confirm(others, false, () => {
            for (const other of others)
                Documents.close(other);
        });
    }

    // Closing asks about unsent text and drawings as they are: sending them could ask about a signature first.
    function finishTyping(): void {
        commentCard.close();
        if (settingsOpen)
            settings.takeFocus();
        else if (!passwordPage.visible)
            root.forceActiveFocus();
        if (shownDocument && !EditState.unsent(shownDocument))
            shownDocument.finishRequested();
    }

    // When the compositor asks, it takes the window away first.
    function requestClose(): void {
        quitting = true;
        const round = ++closeRound;
        redactDialog.cancel();
        redactDialog.close();
        finishTyping();
        propertiesDialog.finish();
        saveFlow.confirm(Documents.tabs, true, dropped => OwnSettings.whenStored(stored => {
                if (round !== closeRound)
                    return;
                if (quitting && stored)
                    quit(dropped);
                else
                    stay();
            }));
        if (asking)
            reveal();
    }

    function stay(): void {
        quitting = false;
        closeRound++;
        reveal();
        // whoever asked from outside waits for an answer
        Backend.call("ui.stay", null, null);
    }

    function reveal(): void {
        if (visible)
            return;
        // The window counts as wanted although the compositor closed it.
        visible = false;
        visible = true;
    }

    function comeBack(): void {
        saveFlow.cancelClosing();
        stay();
    }

    function quit(dropped: var): void {
        travel.finishZoom();
        rememberPlace();
        visible = false;
        SessionData.flush();
        Documents.quit(dropped);
    }

    function toggleSidebar(): void {
        if (gridOpen || !shownDocument)
            return;
        if (compact)
            sidebarOverlaid = !sidebarOverlaid;
        else
            sidebarWanted = !sidebarWanted;
    }

    function openSearch(): void {
        if (!shownDocument || gridOpen)
            return;
        shownDocument.finishRequested();
        searchOpen = true;
        toolbar.searchBar.open();
    }

    function closeSearch(): void {
        searchOpen = false;
        root.forceActiveFocus();
    }

    function toggleMode(): void {
        if (!shownDocument)
            return;
        travel.stop();
        shownDocument.setMode(shownDocument.editing ? "browse" : "edit");
    }

    function dismiss(): void {
        if (redactDialog.checking)
            redactDialog.cancel();
        else if (FormState.dismiss())
            return;
        else if (EditState.typing || EditState.held)
            EditState.dismiss();
        else if (sidebarOverlaid && compact)
            sidebarOverlaid = false;
        else if (commentCard.opened)
            commentCard.close();
        else if (!gridOpen && pageView.selection.dismiss())
            return;
        else if (searchOpen)
            closeSearch();
        else if (gridOpen)
            (gridLoader.item as PageGrid)?.dismiss() || closeGrid();
        else if (!EditState.dismiss() && fullscreen)
            fullscreen = false;
    }

    function closeGrid(): void {
        gridOpen = false;
        root.forceActiveFocus();
    }

    function run(id: string): void {
        if (id.startsWith("tab")) {
            Documents.activate(parseInt(id.slice(3), 10) - 1);
            return;
        }
        switch (id) {
        case "open":
            Documents.openWithDialog();
            return;
        case "new":
            Documents.create();
            return;
        case "close":
            if (current)
                closeDocument(current);
            else
                Documents.closeStart();
            return;
        case "nextTab":
            Documents.cycle(1);
            return;
        case "previousTab":
            Documents.cycle(-1);
            return;
        case "settings":
            openSettings();
            return;
        case "quit":
            requestClose();
            return;
        case "fullscreen":
            fullscreen = !fullscreen;
            return;
        case "dismiss":
            dismiss();
            return;
        }
        if (shownDocument)
            runOnDocument(id);
    }

    function runOnDocument(id: string): void {
        switch (id) {
        case "save":
            saveFlow.save(shownDocument);
            return;
        case "saveAs":
            saveFlow.saveAs(shownDocument);
            return;
        case "print":
            printFlow.start(shownDocument, pageView.currentPageId);
            return;
        case "properties":
            propertiesDialog.openFor(shownDocument);
            return;
        case "edit":
            toggleMode();
            return;
        case "textLarger":
        case "textSmaller":
            EditState.stepText(id === "textLarger" ? 1 : -1);
            return;
        case "undo":
            if (!EditState.takeBack())
                shownDocument.undo();
            return;
        case "redo":
            if (!EditState.putBack())
                shownDocument.redo();
            return;
        case "rotateLeft":
        case "rotateRight":
        case "rotateAllLeft":
        case "rotateAllRight":
            rotate(id.includes("All"), id.endsWith("Left") ? 270 : 90);
            return;
        case "selectAll":
            if (gridOpen)
                (gridLoader.item as PageGrid)?.selectAll();
            else
                shownDocument.selectAllRequested();
            return;
        }
        if (gridOpen)
            runOnGrid(id);
        else
            runOnPages(id);
    }

    // what an undo or redo changed
    function showPlaces(places: var): void {
        if (gridOpen) {
            (gridLoader.item as PageGrid)?.showPlaces(places);
            return;
        }
        if (atWork())
            return;
        travel.finish();
        pageView.showPlaces(places);
    }

    // while the user draws, drags or types on the pages, which must stay where they are meanwhile
    function atWork(): bool {
        return EditState.growing !== null || EditState.typing !== null || EditState.held !== null || EditState.pressed !== null || FormState.current !== null || pageView.pressed || commentCard.holdsTyped();
    }

    function runOnGrid(id: string): void {
        const grid = gridLoader.item as PageGrid;
        switch (id) {
        case "cut":
        case "copy":
        case "paste":
        case "duplicate":
            grid?.act(id);
            return;
        case "zoomIn":
            grid?.zoomStep(1, null);
            return;
        case "zoomOut":
            grid?.zoomStep(-1, null);
            return;
        case "zoomFull":
            grid?.zoomTo(100, null);
            return;
        }
    }

    // the current page, in the overview the selected ones, or all pages
    function rotate(all: bool, by: int): void {
        if (!shownDocument.editing)
            return;
        const grid = gridLoader.item as PageGrid;
        const ids = all ? shownDocument.pages.map(page => page[0]) : grid ? grid.targets() : [shownDocument.pages[pageView.currentPage]?.[0]].filter(id => id !== undefined);
        if (grid)
            grid.rotatePages(ids, by);
        else
            PageEdits.rotate(shownDocument, ids, by);
    }

    function runOnPages(id: string): void {
        switch (id) {
        case "copy":
            shownDocument.copyRequested();
            return;
        case "search":
            openSearch();
            return;
        case "nextMatch":
        case "previousMatch":
            if (!searchOpen)
                openSearch();
            else if (id === "nextMatch")
                toolbar.searchBar.next();
            else
                toolbar.searchBar.previous();
            return;
        case "sidebar":
            toggleSidebar();
            return;
        case "selectTool":
            if (EditState.active)
                EditState.pick("select");
            Documents.pointerTool = "select";
            return;
        case "handTool":
            Documents.pointerTool = "hand";
            return;
        case "zoomIn":
            travel.zoomStep(1);
            return;
        case "zoomOut":
            travel.zoomStep(-1);
            return;
        case "zoomFull":
            travel.zoomTo(1);
            return;
        case "fitWidth":
            travel.fit("width");
            return;
        case "fitPage":
            travel.fit("page");
            return;
        case "pageNumber":
            toolbar.focusPageNumber();
            return;
        }
    }

    function movePages(event: var): void {
        const shift = (event.modifiers & Qt.ShiftModifier) !== 0;
        if ((event.modifiers & ~(Qt.ShiftModifier | Qt.KeypadModifier)) !== 0)
            return;
        switch (event.key) {
        case Qt.Key_Tab:
        case Qt.Key_Backtab:
            // elsewhere Tab goes on to the next button
            const onPages = [root, pageView].includes(root.Window.activeFocusItem);
            if (!onPages || !FormState.enter(shift || event.key === Qt.Key_Backtab ? -1 : 1))
                return;
            break;
        case Qt.Key_PageDown:
            travel.scrollScreens(1);
            break;
        case Qt.Key_PageUp:
            travel.scrollScreens(-1);
            break;
        case Qt.Key_Space:
            travel.scrollScreens(shift ? -1 : 1);
            break;
        case Qt.Key_Down:
            travel.scrollBy(travel.overlap);
            break;
        case Qt.Key_Up:
            travel.scrollBy(-travel.overlap);
            break;
        case Qt.Key_Left:
        case Qt.Key_Right:
            // a field lets the arrow through when its cursor is already at the end
            if (typing)
                return;
            const direction = event.key === Qt.Key_Left ? -1 : 1;
            if (shift)
                pageView.scrollTo(pageView.scrollX + direction * travel.overlap * pageView.pixelRatio, pageView.scrollY);
            else
                travel.turn(direction);
            break;
        case Qt.Key_Home:
            travel.toPage(0);
            break;
        case Qt.Key_End:
            travel.toEnd();
            break;
        default:
            return;
        }
        event.accepted = true;
    }

    title: (current ? current.title || I18n.tr("Untitled", "name of a new document") : I18n.tr("PDF Viewer", "application name")) + titleMark
    implicitWidth: SessionData.windowWidth
    implicitHeight: SessionData.windowHeight
    minimumSize: Qt.size(420, 320)
    color: Style.hostSurface

    onReadyDocumentChanged: showDocument()
    onAskingChanged: {
        if (asking)
            reveal();
    }
    onWidthChanged: {
        if (visible && width > 0 && !fullscreen && runtimeWindow.maximized !== true)
            SessionData.windowWidth = Math.round(width);
    }
    onHeightChanged: {
        if (visible && height > 0 && !fullscreen && runtimeWindow.maximized !== true)
            SessionData.windowHeight = Math.round(height);
    }
    // later, because Qt is still hiding the window here and would undo bringing it back
    onClosed: Qt.callLater(requestClose)
    Component.onCompleted: showDocument()

    Binding {
        target: Documents
        property: "windowActive"
        value: root.Window.active
    }

    Timer {
        id: placeTimer

        interval: Timing.settleLong
        onTriggered: window.rememberPlace()
    }

    Connections {
        target: Backend
        function onQuitRequested() {
            window.requestClose();
        }
        function onQuitRefused() {
            window.stay();
        }
    }

    Connections {
        target: FormState
        function onRunRequested(command) {
            window.run(command);
        }
    }

    Connections {
        target: Documents
        function onSignatureQuestion(request) {
            signatureDialog.ask(request);
        }
        function onRestrictionQuestion(document) {
            restrictedDialog.openFor(document, false);
        }
        function onOpened() {
            window.closeSettings();
        }
        function onReplaced(document) {
            if (document === window.shownDocument)
                window.restorePlace();
        }
        function onReloading(document, answer) {
            EditState.forget(document);
            if (document !== window.shownDocument)
                return;
            pageView.coverPages();
            window.reloading = true;
            pageView.follow(answer.docId, answer.pages);
        }
        function onReloaded(document) {
            if (document !== window.shownDocument)
                return;
            window.reloading = false;
            EditState.count();
        }
    }

    Connections {
        target: window.shownDocument
        function onEditingChanged() {
            if (!window.shownDocument.editing)
                window.gridOpen = false;
        }
        function onStepped(places) {
            window.showPlaces(places);
        }
    }

    Connections {
        target: EditState
        function onStrokeStepped(place) {
            window.showPlaces([place]);
        }
    }

    Instantiator {
        model: Shortcuts.list

        Shortcut {
            required property var modelData

            sequences: modelData.keys
            enabled: !window.dialogOpen && (!window.settingsOpen || modelData.inSettings === true) && !(modelData.fieldKey && (window.typing || modelData.keys[0].length === 1 && (FormState.current !== null || FormState.menu !== null)))
            onActivated: window.run(modelData.id)
        }
    }

    Item {
        id: root

        anchors.fill: parent
        focus: true
        LayoutMirroring.enabled: I18n.isRtl
        LayoutMirroring.childrenInherit: true

        Keys.onPressed: event => {
            if (window.settingsOpen && event.key === Qt.Key_Escape) {
                window.settings.dismiss();
                event.accepted = true;
            } else if (window.shownDocument && !window.gridOpen && !window.dialogOpen && !window.settingsOpen)
                window.movePages(event);
        }

        DropArea {
            id: dropArea

            anchors.fill: parent
            keys: ["text/uri-list"]
            enabled: !window.dialogOpen
            onDropped: drop => {
                drop.accept(Qt.CopyAction);
                const paths = drop.urls.map(url => AppPaths.fromUrl(url.toString()));
                if (paths.length === 0 || paths.includes(""))
                    ToastService.show(I18n.tr("Couldn't open the file", "toast"));
                Documents.openHere(paths.filter(path => path !== ""));
            }
        }

        Item {
            anchors.fill: parent
            visible: !settingsLoader.covering

            Item {
                id: titleBand

                anchors.top: parent.top
                anchors.left: parent.left
                anchors.right: parent.right
                height: Style.windowChromeHeight

                DWindowDragArea {
                    anchors.fill: parent
                    controls: header.compositorDecorated ? null : windowControls
                }

                DTabStrip {
                    anchors.left: parent.left
                    anchors.leftMargin: Style.spacingS
                    anchors.right: parent.right
                    anchors.rightMargin: header.compositorDecorated ? Style.spacingS : header.rowReserve
                    anchors.bottom: parent.bottom
                    height: implicitHeight
                    tabMinWidth: Style.minimumTouchTargetSize * 2
                    tabMaxWidth: Style.sidebarWidth
                    addTooltip: I18n.tr("New tab", "tooltip")
                    onDraggingIndexChanged: Documents.tabDragged = draggingIndex >= 0
                    model: Documents.tabModel
                    currentIndex: Documents.current ? Documents.currentIndex : Documents.tabs.length
                    tabInfo: index => {
                        const tab = Documents.tabs[index];
                        if (index >= Documents.tabs.length)
                            return {
                                "title": I18n.tr("New tab", "title of the tab with the recent files"),
                                "icon": "home",
                                "closable": Documents.tabs.length > 0
                            };
                        return {
                            "title": tab?.title || I18n.tr("Untitled", "name of a new document"),
                            "tooltip": tab?.path ? AppPaths.shortenHome(tab.path) : "",
                            "icon": tab?.stage === "password" || tab?.unlocking ? "lock" : "",
                            "marked": (tab?.dirty ?? false) || (tab?.recovery ?? "") !== "",
                            "closable": true
                        };
                    }
                    onActivated: index => Documents.activate(index)
                    onCloseRequested: index => {
                        if (index < Documents.tabs.length)
                            window.closeDocument(Documents.tabs[index]);
                        else
                            Documents.closeStart();
                    }
                    onAddRequested: Documents.showStart()
                    onMoveRequested: (from, to) => Documents.move(from, to)
                    onContextMenuRequested: (index, item, at) => {
                        if (index >= Documents.tabs.length)
                            return;
                        tabMenu.document = Documents.tabs[index];
                        const point = item.mapToItem(root, at.x, at.y);
                        tabMenu.openAt(point.x, point.y);
                    }
                }

                DWindowHeader {
                    id: header

                    anchors.top: parent.top
                    anchors.right: parent.right
                    height: parent.height
                    buttonsOnly: true
                    controls: windowControls
                    onCloseRequested: window.requestClose()
                }
            }

            StartPage {
                anchors.top: titleBand.bottom
                anchors.left: parent.left
                anchors.right: parent.right
                anchors.bottom: parent.bottom
                visible: !window.current
                onNewRequested: window.run("new")
                onOpenRequested: window.run("open")
                onSettingsRequested: window.run("settings")
            }

            Toolbar {
                id: toolbar

                anchors.top: titleBand.bottom
                anchors.left: parent.left
                anchors.right: parent.right
                height: implicitHeight
                visible: window.current !== null
                z: 1
                document: window.current
                view: pageView
                travel: travel // qmllint disable id-shadows-member
                compact: window.compact
                sidebarOpen: window.sidebarOpen
                gridOpen: window.gridOpen
                searchOpen: window.searchOpen
                onSidebarToggled: window.toggleSidebar()
                onGridToggled: {
                    if (window.gridOpen)
                        window.closeGrid();
                    else
                        window.gridOpen = true;
                }
                onSearchToggled: {
                    if (window.searchOpen)
                        window.closeSearch();
                    else
                        window.openSearch();
                }
                onEditToggled: window.toggleMode()
                onSaveRequested: window.run("save")
                onPrintRequested: window.run("print")
                onSelectAllRequested: window.run("selectAll")
                onMoreRequested: {
                    const corner = moreButton.mapToItem(root, moreButton.width, moreButton.height + Style.spacingXS);
                    moreMenu.openAt(I18n.isRtl ? corner.x - moreButton.width : corner.x - moreMenu.width, corner.y);
                }
                onFinished: root.forceActiveFocus()
            }

            Item {
                anchors.top: toolbar.bottom
                anchors.left: parent.left
                anchors.right: parent.right
                anchors.bottom: parent.bottom
                visible: window.current !== null
                clip: true

                Rectangle {
                    id: stage

                    readonly property real reserve: Math.max((editLoader.item as EditDock)?.reserve ?? 0, (boxLoader.item as EditDock)?.reserve ?? 0)

                    anchors.top: parent.top
                    anchors.topMargin: changedBar.reserve + formBar.reserve
                    anchors.bottom: parent.bottom
                    anchors.left: parent.left
                    anchors.leftMargin: window.compact ? 0 : sidebarPanel.taken
                    anchors.right: parent.right
                    visible: window.shownDocument !== null || waiting.running || loading.visible
                    color: Style.lightSurfaces ? Style.surfaceContainerHigh : Style.surfaceContainerLowest

                    PageTravel {
                        id: travel

                        view: pageView
                    }

                    // Organize takes the dock away, so the room for it stays until the dock is back.
                    Binding {
                        target: pageView
                        property: "bottomReserve"
                        value: stage.reserve
                        when: !window.gridOpen && (stage.reserve > 0 || !(window.shownDocument?.editing ?? false))
                        restoreMode: Binding.RestoreNone
                    }

                    PageView {
                        id: pageView

                        objectName: "pageView"
                        anchors.fill: parent
                        visible: !window.gridOpen
                        document: window.shownDocument
                        suspended: window.suspended || window.switching || window.reloading || window.gridOpen
                        onScrollYChanged: placeTimer.restart()
                        onZoomChanged: placeTimer.restart()
                        // a fit can change at the same zoom
                        onFitModeChanged: placeTimer.restart()
                        // let go of while it still has its document, or the bindings warn when the window closes
                        Component.onDestruction: EditState.view = null
                    }

                    CommentCard {
                        id: commentCard

                        anchors.fill: parent
                        anchors.bottomMargin: stage.reserve
                        visible: !window.gridOpen
                        document: window.shownDocument
                        view: pageView
                        editable: EditState.active || annotation !== null && EditState.only === annotation.id
                        aside: EditState.only !== "" && EditState.held !== null && !EditState.nudging
                        Component.onCompleted: EditState.card = commentCard
                        Component.onDestruction: EditState.card = null
                    }

                    AnnotationKeys {}

                    Loader {
                        id: boxLoader

                        readonly property bool wanted: EditState.only !== "" && EditState.typing !== null

                        anchors.fill: parent
                        active: false
                        onWantedChanged: {
                            if (wanted)
                                active = true;
                        }

                        sourceComponent: BoxBar {
                            view: pageView
                            shown: boxLoader.wanted
                            onGone: boxLoader.active = boxLoader.wanted
                        }
                    }

                    Loader {
                        id: editLoader

                        readonly property bool wanted: (window.shownDocument?.editing ?? false) && !window.gridOpen

                        anchors.fill: parent
                        active: false
                        onWantedChanged: {
                            if (wanted)
                                active = true;
                        }

                        sourceComponent: EditBar {
                            view: pageView
                            compact: window.compact
                            shown: editLoader.wanted
                            onGone: editLoader.active = editLoader.wanted
                            onApplyRequested: redactDialog.start(window.shownDocument)
                        }
                    }

                    Loader {
                        id: gridLoader

                        anchors.fill: parent
                        active: window.gridOpen && window.shownDocument !== null

                        sourceComponent: PageGrid {
                            document: window.shownDocument
                            currentPage: pageView.currentPage
                            compact: window.compact
                            suspended: window.suspended
                            onPageActivated: page => {
                                window.closeGrid();
                                pageView.scrollToPage(page, 0);
                            }
                        }
                    }

                    Rectangle {
                        anchors.fill: parent
                        color: stage.color
                        opacity: 0
                        visible: opacity > 0

                        DAnim on opacity {
                            id: coverFade

                            running: false
                            from: Style.reduceMotion ? 0 : 1
                            to: 0
                            duration: Style.expressiveDurations.expressiveEffects
                            easing.bezierCurve: Style.expressiveCurves.expressiveEffects
                        }
                    }

                    Timer {
                        id: waiting

                        interval: Timing.settle
                        running: window.current?.stage === "loading" && !window.current.unlocking
                    }

                    DLoadingIndicator {
                        id: loading

                        anchors.centerIn: parent
                        visible: window.current?.stage === "loading" && !window.current.unlocking && !waiting.running
                    }
                }

                // It lies above the stage, which makes room for it.
                ChangedBar {
                    id: changedBar

                    property real taken: 0

                    anchors.top: parent.top
                    anchors.left: stage.left
                    anchors.right: stage.right
                    shown: (window.shownDocument?.diskNotice ?? "") !== ""
                    locked: window.shownDocument?.diskNotice === "locked"
                    reloadEnabled: reloadFlow.possible
                    onReserveChanged: {
                        window.holdPages(reserve - taken);
                        taken = reserve;
                    }
                    onReloadRequested: reloadFlow.request()
                    onDismissed: {
                        reloadFlow.dismiss();
                        root.forceActiveFocus();
                    }
                }

                FormBar {
                    id: formBar

                    property real taken: 0

                    anchors.top: changedBar.bottom
                    anchors.topMargin: changedBar.reserve - changedBar.height
                    anchors.left: stage.left
                    anchors.right: stage.right
                    document: window.shownDocument
                    onReserveChanged: {
                        window.holdPages(reserve - taken);
                        taken = reserve;
                    }
                    onDismissed: root.forceActiveFocus()
                }

                PasswordPage {
                    id: passwordPage

                    anchors.fill: parent
                    visible: window.current?.stage === "password" || (window.current?.unlocking ?? false)
                    document: window.current
                }

                FailedPage {
                    anchors.fill: parent
                    visible: window.current?.stage === "failed"
                    document: window.current
                }

                Rectangle {
                    anchors.fill: parent
                    color: Style.withAlpha(Style.scrimColor, Style.scrimAlpha)
                    visible: opacity > 0
                    opacity: window.compact ? sidebarPanel.shown : 0

                    TapHandler {
                        onTapped: window.sidebarOverlaid = false
                    }
                    HoverHandler {
                        blocking: true
                        cursorShape: Qt.ArrowCursor
                    }
                    WheelHandler {
                        onWheel: {}
                    }
                }

                Rectangle {
                    id: sidebarPanel

                    readonly property bool open: window.sidebarOpen && window.shownDocument !== null
                    property real shown: open ? 1 : 0
                    readonly property real taken: Math.round(width * shown)
                    readonly property real pageRadius: window.compact ? Style.cornerRadiusL : 0

                    anchors.top: parent.top
                    anchors.bottom: parent.bottom
                    anchors.left: parent.left
                    anchors.leftMargin: taken - width
                    width: sidebarSplitter.sidebarWidth
                    visible: shown > 0
                    topLeftRadius: I18n.isRtl ? pageRadius : 0
                    bottomLeftRadius: topLeftRadius
                    topRightRadius: I18n.isRtl ? 0 : pageRadius
                    bottomRightRadius: topRightRadius
                    color: toolbar.color

                    Behavior on shown {
                        enabled: !Style.reduceMotion && window.shownDocument !== null && !window.switching
                        DAnim {
                            duration: Style.expressiveDurations.normal
                            easing.bezierCurve: Style.expressiveCurves.emphasizedDecel
                        }
                    }

                    // keeps the pages below from taking clicks
                    TapHandler {}

                    Sidebar {
                        anchors.fill: parent
                        document: window.shownDocument
                        currentPage: pageView.currentPage
                        suspended: window.suspended || !sidebarPanel.open
                        onPageActivated: (page, y) => {
                            travel.stop();
                            pageView.scrollToPage(page, y);
                            window.sidebarOverlaid = false;
                        }
                        onAnnotationActivated: (page, id) => {
                            window.sidebarOverlaid = false;
                            commentCard.openFor(page, id);
                        }
                    }

                    DSidebarSplitter {
                        id: sidebarSplitter

                        anchors.right: parent.right
                        anchors.rightMargin: -width / 2
                        height: parent.height
                        visible: !window.compact && sidebarPanel.open
                        cacheKey: "window"
                        defaultWidth: SessionData.defaultSidebarWidth
                        minimumWidth: SessionData.minSidebarWidth
                        maximumWidth: SessionData.maxSidebarWidth
                    }
                }
            }
        }

        Loader {
            id: settingsLoader

            // Loaded by its file, or the window would compile all of the settings at every start.
            property real shown: window.settingsOpen ? 1 : 0
            readonly property bool covering: window.settingsOpen && shown === 1

            anchors.fill: parent
            active: window.settingsOpen || shown > 0
            opacity: shown
            // one picture while it fades, or what lies below its rows would shine through them
            layer.enabled: shown > 0 && shown < 1

            transform: Translate {
                y: Style.spacingL * (1 - settingsLoader.shown)
            }

            Behavior on shown {
                enabled: !Style.reduceMotion
                DAnim {
                    duration: window.settingsOpen ? Style.mediumDuration : Style.shortDuration
                    easing.bezierCurve: window.settingsOpen ? Style.expressiveCurves.emphasizedDecel : Style.expressiveCurves.emphasizedAccel
                }
            }
        }

        Connections {
            target: window.settings
            function onPageChanged() {
                window.settingsPage = window.settings.page;
            }
            function onCloseRequested() {
                window.closeSettings();
            }
            function onWindowCloseRequested() {
                window.requestClose();
            }
        }

        Rectangle {
            anchors.fill: parent
            anchors.margins: Style.spacingS
            visible: dropArea.containsDrag
            radius: Style.cornerRadiusL
            color: Style.withAlpha(Style.primaryContainer, window.dropAlpha)
            border.width: Style.focusRingWidth
            border.color: Style.primary

            Column {
                anchors.centerIn: parent
                spacing: Style.spacingM

                DIcon {
                    anchors.horizontalCenter: parent.horizontalCenter
                    name: "file_open"
                    size: Style.iconSizeLarge
                    color: Style.onPrimaryContainer
                }

                StyledText {
                    text: I18n.tr("Drop to open", "shown while files are dragged over the window")
                    font.pixelSize: Style.fontSizeXLarge
                    color: Style.onPrimaryContainer
                }
            }
        }

        Toast {
            readonly property real center: window.shownDocument && stage.visible && !window.settingsOpen ? stage.x + stage.width / 2 : root.width / 2

            x: Math.round(center - width / 2)
            anchors.bottom: parent.bottom
            anchors.bottomMargin: Style.buttonHeightM + Style.spacingXL * 2
            maximumWidth: (window.shownDocument && !window.settingsOpen ? stage.width : root.width) - Style.spacingL * 2
            message: ToastService.message
            progress: ToastService.progress
            // the action may change the document, which the settings hide
            actionLabel: window.settingsOpen ? "" : ToastService.actionLabel
            // a dialog shows it above itself
            shown: ToastService.active && !window.dialogOpen
            onActionTriggered: ToastService.runAction()
            onActionShown: ToastService.actionShown()
        }

        MoreMenu {
            id: moreMenu

            parent: root
            document: window.current
            compact: window.compact
            zoomFolded: toolbar.zoomFolded
            fitMode: pageView.fitMode
            gridOpen: window.gridOpen
            onChosen: id => window.run(id)
        }

        DMenu {
            id: tabMenu

            property PdfDocument document: null

            parent: root

            DMenuItem {
                iconName: "close"
                text: I18n.tr("Close tab", "action")
                onClicked: {
                    tabMenu.close();
                    window.closeDocument(tabMenu.document);
                }
            }

            DMenuItem {
                visible: Documents.tabs.length > 1
                iconName: "tab_close"
                text: I18n.tr("Close other tabs", "action")
                onClicked: {
                    tabMenu.close();
                    window.closeOthers(tabMenu.document);
                }
            }
        }

        PropertiesDialog {
            id: propertiesDialog
        }

        RestrictedDialog {
            id: restrictedDialog
        }

        SaveFlow {
            id: saveFlow

            properties: propertiesDialog
            card: commentCard
            onCanceled: window.stay()
            onGridNeeded: {
                window.closeSettings();
                window.gridOpen = true;
            }
        }

        PrintFlow {
            id: printFlow

            restricted: restrictedDialog
        }

        SignatureDialog {
            id: signatureDialog
        }

        RedactDialog {
            id: redactDialog

            document: window.shownDocument
        }

        ReloadFlow {
            id: reloadFlow

            saving: saveFlow
            document: window.shownDocument
            held: window.dialogOpen
            onStarting: then => pageView.capture(then)
        }
    }

    FloatingWindowControls {
        id: windowControls
        targetWindow: window
    }
}
