pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Settings
import qs.DCommon.Widgets
import qs.Modules.Comments
import qs.Widgets
import "EditLogic.js" as Logic

EditDock {
    id: root

    property bool compact: false
    readonly property bool folded: compact || width < 12 * Style.minimumTouchTargetSize + 14 * Style.spacingXS + 7 * Style.spacingS
    // by the window alone, so that no tool moves when another one is chosen
    readonly property real roomy: 8 * Style.minimumTouchTargetSize + 3 * Style.spacingXS + 4 * Style.spacingS
    readonly property real buttonSize: Style.minimumTouchTargetSize - (width < roomy ? Style.spacingS : 0)
    // counted, because the width itself follows a frame later and the bar would shake
    readonly property real usual: 2 * Style.spacingS + (folded ? 8 * buttonSize + 3 * Style.spacingXS : 10 * buttonSize + 3 * Style.spacingS + 12 * Style.spacingXS)

    // grows to the right for a text box, so that no tool moves away from under the pointer
    barX: Math.round(Math.min((width - usual) / 2, width - usual - boxSlot.most - Style.spacingS))
    bar.objectName: "editTools"
    bar.accessibleName: I18n.tr("Annotation tools", "accessible name of the tool bar")
    bar.compact: folded
    bar.currentItem: folded && EditState.marking ? markupButton : [selectButton, highlightButton, underlineButton, strikeoutButton, noteButton, drawButton, textButton].find(button => button.selected) ?? null

    onShownChanged: EditState.active = shown
    Component.onCompleted: EditState.active = shown
    Component.onDestruction: EditState.active = false

    Connections {
        target: root.view
        enabled: root.shown
        function onAnnotationActivated(page, id) {
            EditState.finishText();
            const annot = EditState.annotsOf(page).find(annot => annot.id === id);
            if (annot)
                EditState.choose(annot);
        }
        function onEmptyClicked() {
            EditState.finishText();
            EditState.choose(null);
        }
    }

    Connections {
        target: root.view?.selection ?? null
        enabled: root.shown
        function onFinished() {
            if (EditState.marking)
                EditState.useSelection(EditState.tool);
        }
    }

    component Tool: FloatingToolbarButton {
        property string tool: ""

        anchors.verticalCenter: parent?.verticalCenter
        buttonSize: root.buttonSize
        objectName: "tool-" + tool
        focusPolicy: Qt.TabFocus
        tooltipSide: "top"
        selected: EditState.tool === tool
        onClicked: {
            if (tool !== "")
                EditState.pick(tool);
        }
    }

    component Gap: Item {
        width: root.folded ? Style.spacingXS : Style.spacingS
        height: 1
    }

    Tool {
        id: selectButton

        tool: "select"
        iconName: "arrow_selector_tool"
        iconFilled: true
        tooltipText: I18n.tr("Select", "pointer tool")
    }

    Gap {}

    Tool {
        id: highlightButton

        tool: "highlight"
        visible: !root.folded
        iconName: AnnotationKinds.icon(tool)
        tooltipText: AnnotationKinds.name(tool)
    }

    Tool {
        id: underlineButton

        tool: "underline"
        visible: !root.folded
        iconName: AnnotationKinds.icon(tool)
        tooltipText: AnnotationKinds.name(tool)
    }

    Tool {
        id: strikeoutButton

        tool: "strikeout"
        visible: !root.folded
        iconName: AnnotationKinds.icon(tool)
        tooltipText: AnnotationKinds.name(tool)
    }

    Tool {
        id: markupButton

        objectName: "tool-markup"
        visible: root.folded
        selected: EditState.marking
        iconName: AnnotationKinds.icon(EditState.lastMarkup)
        tooltipText: I18n.tr("Mark text", "button with a menu of highlight, underline and strikeout")
        onClicked: markupMenu.openAt((width - markupMenu.width) / 2, -markupMenu.height - Style.spacingM)

        DMenu {
            id: markupMenu

            parent: markupButton
            onOpened: y = -height - Style.spacingM

            Repeater {
                model: EditState.markupTools

                DMenuItem {
                    required property string modelData

                    objectName: "menu-" + modelData
                    iconName: AnnotationKinds.icon(modelData)
                    text: AnnotationKinds.name(modelData)
                    checkable: true
                    checked: EditState.tool === modelData
                    onClicked: {
                        markupMenu.close();
                        EditState.pick(modelData);
                    }
                }
            }
        }
    }

    Tool {
        id: noteButton

        tool: "note"
        iconName: AnnotationKinds.icon(tool)
        tooltipText: AnnotationKinds.name(tool)
    }

    Tool {
        id: drawButton

        tool: "draw"
        iconName: AnnotationKinds.icon("ink")
        tooltipText: I18n.tr("Draw", "tool")
    }

    Tool {
        id: textButton

        tool: "textbox"
        iconName: AnnotationKinds.icon(tool)
        tooltipText: AnnotationKinds.name(tool)
    }

    Gap {}

    FloatingToolbarButton {
        id: colorButton

        readonly property string tool: EditState.tool === "select" ? "" : EditState.tool
        readonly property string value: SessionData.toolColor(tool || "highlight")

        anchors.verticalCenter: parent?.verticalCenter
        buttonSize: root.buttonSize
        objectName: "toolColor"
        visible: !EditState.boxing
        focusPolicy: Qt.TabFocus
        tooltipSide: "top"
        enabled: tool !== ""
        tooltipText: I18n.tr("Color", "annotation color")
        Accessible.checkable: false
        onClicked: colorMenu.openAbove()

        Rectangle {
            anchors.centerIn: parent
            width: Style.iconSize
            height: Style.iconSize
            radius: Style.fullRadius(width, height)
            color: colorButton.value
            border.width: Style.outlineWidth
            border.color: Style.outline
            opacity: colorButton.enabled ? 1 : SettingsMetrics.disabledOpacity

            Behavior on color {
                enabled: !Style.reduceMotion
                DColorAnim {
                    duration: Style.expressiveDurations.expressiveEffects
                    easing.bezierCurve: Style.expressiveCurves.expressiveEffects
                }
            }
        }

        PickerMenu {
            id: colorMenu

            parent: colorButton
            room: root

            ColorSwatches {
                kind: colorButton.tool === "draw" ? "ink" : colorButton.tool
                color: colorButton.value
                onPicked: color => {
                    SessionData.setToolColor(colorButton.tool, color);
                    colorMenu.close();
                }
            }
        }
    }

    FloatingToolbarButton {
        id: widthButton

        anchors.verticalCenter: parent?.verticalCenter
        buttonSize: root.buttonSize
        objectName: "toolWidth"
        visible: !EditState.boxing
        focusPolicy: Qt.TabFocus
        tooltipSide: "top"
        enabled: EditState.tool === "draw"
        iconName: "line_weight"
        tooltipText: I18n.tr("Line width", "of a drawing")
        Accessible.checkable: false
        onClicked: widthMenu.openAbove()

        PickerMenu {
            id: widthMenu

            parent: widthButton
            room: root

            WidthPicker {
                lineWidth: SessionData.toolWidth("draw")
                onPicked: width => {
                    SessionData.setToolWidth("draw", width);
                    widthMenu.close();
                }
            }
        }
    }

    Item {
        id: boxSlot

        property real open: EditState.boxing ? 1 : 0
        readonly property real gap: root.folded ? 0 : Style.spacingXS
        readonly property real most: root.folded ? 0 : 2 * (root.buttonSize + gap)
        readonly property real taken: Math.round(most * open)

        width: EditState.boxing ? 2 * root.buttonSize + gap + taken : taken - gap
        height: root.buttonSize
        anchors.verticalCenter: parent?.verticalCenter
        visible: width > 0
        clip: open < 1

        Behavior on open {
            enabled: !Style.reduceMotion && root.bar.visible
            DAnim {
                duration: Style.expressiveDurations.expressiveEffects
                easing.bezierCurve: Style.expressiveCurves.expressiveEffects
            }
        }

        BoxOptions {
            spacing: boxSlot.gap
            visible: EditState.boxing
            look: EditState.look
            folded: root.folded
            changeable: EditState.chosenBox?.can.color ?? true
            deletable: EditState.chosenBox?.can.delete ?? false
            buttonSize: root.buttonSize
            room: root
            onPicked: fields => EditState.restyle(fields)
            onDeleteRequested: EditState.remove(EditState.chosenBox)
        }
    }

    Gap {}

    FloatingToolbarButton {
        id: removeButton

        anchors.verticalCenter: parent?.verticalCenter
        buttonSize: root.buttonSize
        objectName: "removeAll"
        focusPolicy: Qt.TabFocus
        tooltipSide: "top"
        enabled: EditState.removable("", "") || EditState.drawing !== null || EditState.typing !== null
        iconName: "delete_sweep"
        tooltipText: I18n.tr("Remove all", "button with a menu of what to remove")
        Accessible.checkable: false
        onClicked: {
            // so that what is still being drawn or typed can be removed too
            EditState.finish();
            removeMenu.openAbove();
        }

        AboveMenu {
            id: removeMenu

            readonly property string kind: ["", "select"].includes(EditState.tool) ? "" : EditState.tool === "draw" ? "ink" : EditState.tool
            readonly property string page: root.view?.currentPageId ?? ""

            parent: removeButton
            room: root

            Entry {
                kind: removeMenu.kind
                page: removeMenu.page
                visible: kind !== ""
            }

            Entry {
                kind: removeMenu.kind
                visible: kind !== ""
            }

            DMenuDivider {
                visible: removeMenu.kind !== ""
            }

            Entry {
                page: removeMenu.page
            }

            Entry {}
        }
    }

    component Entry: DMenuItem {
        property string kind: ""
        property string page: ""

        objectName: "remove-" + (page === "" ? "all" : "page") + (kind === "" ? "" : "-kind")
        enabled: EditState.removable(kind, page)
        text: AnnotationKinds.removal(kind, page !== "")
        onClicked: {
            removeMenu.close();
            EditState.removeAll(kind, page);
        }
    }
}
