pragma ComponentBehavior: Bound

import QtQuick
import qs.DCommon.Common
import qs.DCommon.Widgets

Item {
    id: root

    required property var grid
    required property string pageId

    readonly property bool selected: grid.selection[pageId] === true
    readonly property bool lifted: grid.lifted[pageId] === true
    readonly property bool hovered: grid.hovered === pageId
    readonly property bool here: grid.here === pageId
    readonly property bool focused: grid.current === pageId && grid.pagesFocused && grid.keyboardUsed
    readonly property color contentColor: selected ? Style.onSelectedContainer : Style.onSurfaceVariant
    readonly property int spatialDuration: Style.reduceMotion ? 0 : Style.expressiveDurations.expressiveDefaultSpatial
    readonly property real enterScale: 0.7
    readonly property real leaveScale: 0.6
    readonly property real liftedOpacity: 0.3

    property int slot: 0
    property int rev: 0
    property real pageWidth: 1
    property real pageHeight: 1
    property bool gliding: false
    property bool gone: false

    // glide: to its new slot too, instead of fading in there
    function update(animated: bool, glide: bool): void {
        const page = grid.entries[pageId];
        if (!page) {
            leave(animated);
            return;
        }
        if (gone) {
            gone = false;
            appear(presence);
        }
        const next = grid.slots[pageId];
        if (next !== slot) {
            gliding = glide;
            slot = next;
            gliding = false;
            if (animated && !glide)
                fade.restart();
        }
        if (page[3] === rev)
            return;
        const turned = animated && rev > 0 ? grid.turnBetween(pageId, rev, page[3]) : 0;
        const before = sheet.pageScale;
        rev = page[3];
        pageWidth = page[1];
        pageHeight = page[2];
        if (turned !== 0 && !Style.reduceMotion)
            spin(-turned, before / sheet.pageScale);
    }

    function appear(from: real): void {
        presenceMotion.stop();
        if (Style.reduceMotion) {
            presence = 1;
            return;
        }
        presenceMotion.from = from;
        presenceMotion.to = 1;
        presenceMotion.duration = spatialDuration;
        presenceMotion.easing.bezierCurve = Style.expressiveCurves.expressiveDefaultSpatial;
        presenceMotion.start();
    }

    function leave(animated: bool): void {
        if (gone)
            return;
        gone = true;
        presenceMotion.stop();
        if (!animated || Style.reduceMotion) {
            presence = 0;
            return;
        }
        presenceMotion.from = presence;
        presenceMotion.to = 0;
        presenceMotion.duration = Style.expressiveDurations.expressiveEffects;
        presenceMotion.easing.bezierCurve = Style.expressiveCurves.emphasizedAccel;
        presenceMotion.start();
    }

    function spin(from: real, scaleFrom: real): void {
        turnMotion.from = holder.rotation + from;
        growMotion.from = holder.scale * scaleFrom;
        spinMotion.restart();
    }

    property real presence: 1
    property real clarity: 1

    x: grid.slotX(slot)
    y: grid.slotY(slot)
    z: gone ? -1 : 0
    width: grid.cellWidth
    height: grid.cellHeight
    opacity: Math.max(0, Math.min(1, presence)) * clarity * (lifted ? liftedOpacity : 1)
    scale: gone ? leaveScale + (1 - leaveScale) * presence : enterScale + (1 - enterScale) * presence

    Accessible.role: Accessible.ListItem
    Accessible.name: (here ? I18n.tr("Page %1, last read", "page thumbnail") : I18n.tr("Page %1", "page thumbnail")).arg(slot + 1)
    Accessible.selectable: true
    Accessible.selected: selected
    Accessible.focusable: true
    Accessible.focused: focused
    Accessible.onPressAction: grid.toggle(pageId)

    Component.onCompleted: {
        update(false, false);
        if (grid.fresh[pageId])
            appear(0);
    }

    Behavior on x {
        enabled: root.gliding && !Style.reduceMotion
        DAnim {}
    }

    Behavior on y {
        enabled: root.gliding && !Style.reduceMotion
        DAnim {}
    }

    DAnim {
        id: presenceMotion

        target: root
        property: "presence"
    }

    DAnim {
        id: fade

        target: root
        property: "clarity"
        from: Style.reduceMotion ? 1 : 0
        to: 1
        duration: Style.expressiveDurations.expressiveEffects
        easing.bezierCurve: Style.expressiveCurves.expressiveEffects
    }

    ParallelAnimation {
        id: spinMotion

        DAnim {
            id: turnMotion

            target: holder
            property: "rotation"
            to: 0
        }

        DAnim {
            id: growMotion

            target: holder
            property: "scale"
            to: 1
        }
    }

    Rectangle {
        anchors.fill: parent
        radius: root.selected ? Style.cornerRadiusXL : Style.cornerRadiusL
        color: root.selected ? Style.selectedContainer : Style.withAlpha(Style.selectedContainer, 0)

        Behavior on radius {
            enabled: !Style.reduceMotion
            DAnim {
                duration: Style.expressiveDurations.expressiveEffects
                easing.bezierCurve: Style.expressiveCurves.expressiveEffects
            }
        }

        Behavior on color {
            enabled: !Style.reduceMotion
            DColorAnim {
                duration: Style.expressiveDurations.expressiveEffects
            }
        }

        Rectangle {
            anchors.fill: parent
            radius: root.selected ? Style.cornerRadiusXL : Style.cornerRadiusL
            color: root.contentColor
            opacity: root.hovered ? Style.stateLayerHover : 0
            visible: opacity > 0

            Behavior on opacity {
                enabled: !Style.reduceMotion
                DAnim {
                    duration: Style.expressiveDurations.expressiveFastEffects
                    easing.bezierCurve: Style.expressiveCurves.expressiveFastEffects
                }
            }
        }

        Loader {
            anchors.fill: parent
            active: root.focused
            sourceComponent: Item {
                readonly property real radius: root.selected ? Style.cornerRadiusXL : Style.cornerRadiusL

                FocusRing {
                    visible: true
                }
            }
        }
    }

    Item {
        id: holder

        anchors.horizontalCenter: parent.horizontalCenter
        anchors.top: parent.top
        anchors.topMargin: root.grid.sheetTop
        width: root.grid.sheetWidth
        height: root.grid.sheetHeight

        PagePaper {
            id: sheet

            anchors.centerIn: parent
            docId: root.grid.docId
            page: root.pageId
            rev: root.rev
            pageWidth: root.pageWidth
            pageHeight: root.pageHeight
            maximumWidth: root.grid.sheetWidth
            maximumHeight: root.grid.sheetHeight
            fit: root.grid.pictureWidth
            turn: (before, after) => root.grid.turnBetween(root.pageId, before, after)
        }

        // where the user was reading
        Loader {
            anchors.fill: sheet
            anchors.margins: -2 * Style.focusRingWidth
            active: root.here
            sourceComponent: Rectangle {
                color: "transparent"
                radius: Style.cornerRadiusXXS
                border.width: Style.focusRingWidth
                border.color: Style.primary
            }
        }
    }

    Rectangle {
        anchors.horizontalCenter: parent.horizontalCenter
        anchors.bottom: parent.bottom
        anchors.bottomMargin: Style.spacingXS
        width: Math.max(height, number.implicitWidth + 2 * Style.spacingS)
        height: number.implicitHeight + 2 * Style.spacingXXS
        radius: Style.fullRadius(width, height)
        color: root.here ? Style.primary : "transparent"

        StyledText {
            id: number

            anchors.centerIn: parent
            text: root.slot + 1
            font.pixelSize: Style.fontSizeMedium
            font.weight: root.here ? Style.fontWeightMedium : Font.Normal
            font.features: ({
                    "tnum": 1
                })
            color: root.here ? Style.buttonText : root.contentColor
            Accessible.ignored: true
        }
    }

    // made with the first selection, most pages never have one
    Loader {
        property real shown: root.selected ? 1 : 0

        anchors.top: parent.top
        anchors.right: parent.right
        anchors.margins: Style.spacingS
        active: shown > 0
        opacity: Math.max(0, Math.min(1, shown))
        scale: Style.iconEnterScale + (1 - Style.iconEnterScale) * shown
        sourceComponent: Rectangle {
            implicitWidth: Style.iconSize
            implicitHeight: Style.iconSize
            radius: Style.fullRadius(width, height)
            color: Style.primary

            DIcon {
                anchors.centerIn: parent
                name: "check"
                size: Style.iconSizeSmall
                color: Style.buttonText
            }
        }

        Behavior on shown {
            enabled: !Style.reduceMotion
            DAnim {
                duration: Style.expressiveDurations.expressiveFastSpatial
                easing.bezierCurve: Style.expressiveCurves.expressiveFastSpatial
            }
        }
    }
}
