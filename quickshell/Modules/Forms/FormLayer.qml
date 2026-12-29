pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Modules.Edit
import qs.Modules.Forms
import qs.Services
import "FormLogic.js" as Logic

// The fields of a page: their tint, the clicks on them, and the editor over the one that has the keyboard.
Item {
    id: root

    required property var view
    required property string pageId
    // the page's overlay, which has read the fields
    required property var reader
    // the page's picture and its marks
    required property Item picture

    readonly property var page: parent
    readonly property real toView: view.pageScale / view.pixelRatio
    readonly property var fields: view.document?.form === "fields" ? reader.fields : []
    readonly property var byId: fields.reduce((found, field) => {
        found[field.id] = field;
        return found;
    }, {})
    // with the hand tool a press moves the pages, and another tool has its own use for it
    readonly property bool pressable: view.document !== null && Documents.pointerTool !== "hand" && (view.document.editing ? EditState.tool === "select" : EditState.only === "") && EditState.typing === null
    readonly property bool canFill: view.document?.canFill ?? false
    property string hoveredId: ""
    readonly property var hovered: byId[hoveredId] ?? null
    // the push button that looks pressed
    property string pressedId: ""

    function fieldAt(x: real, y: real): var {
        for (let i = fields.length - 1; i >= 0; i--) {
            const [left, top, width, height] = fields[i].rect;
            if (x >= left * toView && y >= top * toView && x < (left + width) * toView && y < (top + height) * toView)
                return fields[i];
        }
        return null;
    }

    // a field that a click acts on, and no annotation lies over it
    function takenAt(x: real, y: real): var {
        const field = fieldAt(x, y);
        if (!field || !Logic.acts(field, canFill))
            return null;
        const at = root.mapToItem(view, x, y);
        return view.thingAt(at)?.annot ? null : field;
    }

    function hover(id: string): void {
        // every label waits, also right after another
        tooltip.dismiss();
        waiting.stop();
        hoveredId = id;
        if (tooltip.wanted)
            waiting.restart();
    }

    function sink(id: string): void {
        pressedId = id;
        shortest.restart();
    }

    function rise(): void {
        if (!shortest.running && !pointer.down)
            pressedId = "";
    }

    function press(field: var, x: real, y: real): void {
        view.halt();
        view.selection.clear();
        view.emptyClicked();
        if (field.type === "button") {
            FormState.push(field);
            return;
        }
        FormState.open(pageId, field, Qt.point(x - field.rect[0] * toView, y - field.rect[1] * toView), "");
        if (field.type === "checkbox" || field.type === "radio")
            FormState.toggle(pageId, field);
        else if (field.type === "dropdown" && !field.editable)
            FormState.clicked(pageId, field.id);
    }

    // once the page shows the document, the values don't have to lie over it anymore
    function settle(): void {
        if (reader.current && page.sets.length === 1 && page.setOf(page.currentSet)?.complete)
            FormState.settle(pageId);
    }

    Component.onCompleted: FormState.view = view
    Component.onDestruction: FormState.settle(pageId)

    Connections {
        target: FormState
        function onPendingChanged() {
            Qt.callLater(root.settle);
        }
    }

    Connections {
        target: root.page
        function onSetsChanged() {
            Qt.callLater(root.settle);
        }
    }

    Connections {
        target: root.reader
        function onCurrentChanged() {
            Qt.callLater(root.settle);
        }
    }

    // A wait and no animation, so it is as long under reduced motion: a quick click is seen too.
    Timer {
        id: shortest

        interval: 150
        onTriggered: root.rise()
    }

    MouseArea {
        id: pointer

        // the push button that the press began on
        property string buttonId: ""
        readonly property bool down: pressed && buttonId !== "" && root.takenAt(mouseX, mouseY)?.id === buttonId

        objectName: "fieldPointer"
        anchors.fill: parent
        enabled: root.pressable
        hoverEnabled: true
        cursorShape: root.hovered?.type === "text" || root.hovered?.editable ? Qt.IBeamCursor : Qt.PointingHandCursor
        containmentMask: QtObject {
            function contains(point: point): bool {
                return root.takenAt(point.x, point.y) !== null;
            }
        }
        onPressed: mouse => {
            const field = root.takenAt(mouse.x, mouse.y);
            buttonId = field?.type === "button" ? field.id : "";
        }
        onDownChanged: down ? root.sink(buttonId) : root.rise()
        onClicked: mouse => {
            const field = root.takenAt(mouse.x, mouse.y);
            // a button takes only what began and ended on it
            if (field && (field.type === "button" ? field.id : "") === buttonId)
                root.press(field, mouse.x, mouse.y);
        }
    }

    // left to right also in a mirrored window: a field's sides are the page's
    LayoutMirroring.enabled: false
    LayoutMirroring.childrenInherit: true

    Repeater {
        model: ScriptModel {
            values: root.fields.map(field => field.id)
        }

        Item {
            id: spot

            required property string modelData
            readonly property var info: root.byId[modelData] ?? null
            readonly property bool current: FormState.isCurrent(root.pageId, modelData)
            readonly property bool takes: info !== null && root.canFill && Logic.takesInput(info)
            readonly property bool works: info !== null && Logic.acts(info, root.canFill)
            readonly property var values: info ? FormState.valuesOf(info) : []
            // what was typed or chosen stays over the page until its picture has it
            readonly property bool covered: {
                if (!info || !(info.type === "text" || info.type === "list" || info.editable))
                    return false;
                const key = FormState.keyOf(root.view.document, modelData);
                return FormState.pending[key] !== undefined || FormState.refused[key] !== undefined;
            }

            objectName: "field-" + (info?.name ?? "")
            x: (info?.rect[0] ?? 0) * root.toView
            y: (info?.rect[1] ?? 0) * root.toView
            width: (info?.rect[2] ?? 0) * root.toView
            height: (info?.rect[3] ?? 0) * root.toView
            z: current ? 1 : 0

            // only where a field is, since a hover handler keeps the pointer from the links and text below
            HoverHandler {
                enabled: spot.works || spot.info !== null && spot.info.label !== spot.info.name
                onHoveredChanged: {
                    if (hovered)
                        root.hover(spot.modelData);
                    else if (root.hoveredId === spot.modelData)
                        root.hover("");
                }
            }

            Accessible.ignored: editor.active
            Accessible.role: info?.type === "text" ? Accessible.EditableText : info?.type === "checkbox" ? Accessible.CheckBox : info?.type === "radio" ? Accessible.RadioButton : info?.type === "dropdown" ? Accessible.ComboBox : info?.type === "list" ? Accessible.List : info?.type === "button" ? Accessible.Button : Accessible.StaticText
            Accessible.name: info ? info.required ? I18n.tr("%1, required", "accessible name of a form field").arg(info.label || info.name) : info.label || info.name : ""
            Accessible.description: info && info.type !== "checkbox" && info.type !== "radio" ? values.map(value => FormState.labelOf(root.view.document, info.id, value)).join(", ") : ""
            Accessible.checkable: info?.type === "checkbox" || info?.type === "radio"
            Accessible.checked: info !== null && values[0] === info.on
            Accessible.readOnly: !works
            Accessible.pressed: root.pressedId === modelData
            Accessible.onPressAction: {
                if (!works || !root.pressable)
                    return;
                if (info.type === "button")
                    root.sink(modelData);
                root.press(info, x, y);
            }

            Loader {
                active: spot.takes && !editor.active
                sourceComponent: Tint {
                    over: spot
                    round: spot.info?.type === "radio" ? 1 : 0
                    tint: FormState.tint
                }
            }

            // a button of any color can have a pressed look: the tint colors a light one, and the ring is on the paper
            // around it
            Loader {
                anchors.fill: parent
                opacity: root.pressedId === spot.modelData ? 1 : 0
                active: opacity > 0
                sourceComponent: Item {
                    Tint {
                        over: spot
                        tint: FormState.pressedTint
                    }

                    Rectangle {
                        anchors.fill: parent
                        anchors.margins: -border.width
                        color: "transparent"
                        radius: Style.cornerRadiusXXS
                        border.width: Math.max(Style.focusRingWidth, Style.outlineWidthFocused)
                        border.color: FormState.ring
                    }
                }

                Behavior on opacity {
                    enabled: !Style.reduceMotion
                    DAnim {
                        duration: Style.expressiveDurations.expressiveFastEffects
                        easing.bezierCurve: Style.expressiveCurves.expressiveFastEffects
                    }
                }
            }

            Rectangle {
                anchors.fill: parent
                visible: spot.takes && !editor.active && spot.info?.required === true && spot.values.length === 0
                radius: spot.info?.type === "radio" ? width / 2 : 0
                color: "transparent"
                border.width: Style.focusRingWidth
                border.color: FormState.alarm
            }

            Loader {
                id: editor

                // a grown editor stays on the page
                x: Math.min(0, root.width - spot.x - width)
                y: Math.min(0, root.height - spot.y - height)
                active: spot.info !== null && (spot.current || spot.covered)
                sourceComponent: FieldEditor {
                    view: root.view
                    pageId: root.pageId
                    info: spot.info
                    toView: root.toView
                    live: spot.current
                }
            }
        }
    }

    Item {
        id: hoveredSpot

        x: (root.hovered?.rect[0] ?? 0) * root.toView
        y: (root.hovered?.rect[1] ?? 0) * root.toView
        width: (root.hovered?.rect[2] ?? 0) * root.toView
        height: (root.hovered?.rect[3] ?? 0) * root.toView
    }

    DTooltipHost {
        id: tooltip

        objectName: "fieldLabel"
        // a name the form made for itself says nothing
        readonly property string label: root.hovered && root.hovered.label !== root.hovered.name ? root.hovered.label : ""
        readonly property bool wanted: label !== "" && root.view.resting && !FormState.isCurrent(root.pageId, root.hovered.id)

        target: hoveredSpot
        multiline: true
        text: label
        onWantedChanged: {
            if (wanted) {
                waiting.restart();
            } else {
                waiting.stop();
                dismiss();
            }
        }
    }

    // The tooltip's own delay only counts while it is closed, which it isn't yet right after another label.
    Timer {
        id: waiting

        interval: Style.tooltipDelay
        onTriggered: tooltip.showNow()
    }

    // multiplies the page with the tint, so that black stays black
    component Tint: ShaderEffect {
        id: effect

        required property Item over
        required property color tint
        // on whole device pixels, so that the page is taken over pixel by pixel
        readonly property real ratio: root.view.pixelRatio
        readonly property real fromX: Math.round(over.x * ratio)
        readonly property real fromY: Math.round(over.y * ratio)
        readonly property size pixels: Qt.size(Math.round((over.x + over.width) * ratio) - fromX, Math.round((over.y + over.height) * ratio) - fromY)
        property real round: 0
        readonly property var source: taken

        x: fromX / ratio - over.x
        y: fromY / ratio - over.y
        width: pixels.width / ratio
        height: pixels.height / ratio
        fragmentShader: Qt.resolvedUrl("../../Shaders/field_tint.frag.qsb")

        ShaderEffectSource {
            id: taken

            visible: false
            sourceItem: root.picture
            sourceRect: Qt.rect(effect.fromX / effect.ratio, effect.fromY / effect.ratio, effect.width, effect.height)
            textureSize: effect.pixels
            smooth: false
        }
    }
}
