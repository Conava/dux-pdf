pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Services

Item {
    id: root

    property PdfDocument document: null
    property int currentPage: 0
    property bool suspended: false

    signal pageActivated(string page, real y)
    signal annotationActivated(string page, string id)

    readonly property var views: ["thumbs", "toc", "annots"]
    readonly property string view: SessionData.sidebarView
    readonly property bool usable: !suspended && (document?.ready ?? false)
    property var opened: ({})

    property Item keysBefore: null
    readonly property Item focused: Window.activeFocusItem

    function holds(item: Item): bool {
        for (let at = item; at; at = at.parent) {
            if (at === root)
                return true;
        }
        return false;
    }

    function open(): void {
        if (usable && !opened[view]) {
            const next = Object.assign({}, opened);
            next[view] = true;
            opened = next;
        }
    }

    function show(next: string): void {
        if (next === view)
            return;
        slide.from = (views.indexOf(next) > views.indexOf(view) ? 1 : -1) * (I18n.isRtl ? -1 : 1) * Style.spacingL;
        SessionData.sidebarView = next;
        if (!Style.reduceMotion)
            enter.restart();
    }

    onViewChanged: open()
    onUsableChanged: open()
    Component.onCompleted: open()
    onFocusedChanged: {
        if (focused && !holds(focused))
            keysBefore = focused;
    }
    // A closed panel must not keep the keys.
    onSuspendedChanged: {
        if (suspended && holds(focused))
            keysBefore?.forceActiveFocus();
    }

    DButtonGroup {
        id: segments

        anchors.top: parent.top
        anchors.topMargin: Style.spacingXS
        anchors.left: parent.left
        anchors.leftMargin: Style.spacingM
        width: parent.width - 2 * Style.spacingM
        fillWidth: true
        selectedWidthShare: 2.6
        labelOnlySelected: true
        checkEnabled: false
        minButtonWidth: Style.buttonHeightS
        buttonPadding: Style.spacingS
        buttonHeight: Style.buttonHeightS
        selectedColor: Style.secondary
        selectedContentColor: Style.surface
        currentIndex: root.views.indexOf(root.view)
        model: [
            {
                "text": I18n.tr("Pages", "sidebar view"),
                "icon": "description"
            },
            {
                "text": I18n.tr("Contents", "sidebar view"),
                "icon": "toc"
            },
            {
                "text": I18n.tr("Annotations", "sidebar view"),
                "icon": "comment"
            }
        ]
        onSelectionChanged: (index, selected) => {
            if (selected)
                root.show(root.views[index]);
        }
    }

    Item {
        anchors.top: segments.bottom
        anchors.topMargin: Style.spacingS
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        clip: true

        Item {
            id: body

            property real offset: 0

            x: offset
            width: parent.width
            height: parent.height

            Loader {
                anchors.fill: parent
                active: root.opened.thumbs === true
                visible: root.view === "thumbs"

                sourceComponent: ThumbnailList {
                    document: root.document
                    currentPage: root.currentPage
                    active: root.usable && root.view === "thumbs"
                    onPageActivated: page => root.pageActivated(page, 0)
                }
            }

            Loader {
                anchors.fill: parent
                active: root.opened.toc === true
                visible: root.view === "toc"

                sourceComponent: ContentsList {
                    document: root.document
                    currentPage: root.currentPage
                    active: root.usable && root.view === "toc"
                    onPageActivated: (page, y) => root.pageActivated(page, y)
                }
            }

            Loader {
                anchors.fill: parent
                active: root.opened.annots === true
                visible: root.view === "annots"

                sourceComponent: AnnotationList {
                    document: root.document
                    active: root.usable && root.view === "annots"
                    onAnnotationActivated: (page, id) => root.annotationActivated(page, id)
                }
            }
        }

        ParallelAnimation {
            id: enter

            DAnim {
                id: slide

                target: body
                property: "offset"
                to: 0
                duration: Style.expressiveDurations.normal
                easing.bezierCurve: Style.expressiveCurves.emphasizedDecel
            }
            DAnim {
                target: body
                property: "opacity"
                from: 0
                to: 1
                duration: Style.expressiveDurations.normal
                easing.bezierCurve: Style.expressiveCurves.emphasizedDecel
            }
        }
    }
}
