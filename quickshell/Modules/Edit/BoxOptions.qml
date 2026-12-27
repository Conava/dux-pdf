pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Settings
import qs.DCommon.Widgets
import qs.Modules.Comments
import qs.Widgets
import "EditLogic.js" as Logic

Row {
    id: root

    required property var look
    property bool folded: false
    property bool changeable: true
    property bool deletable: false
    property real buttonSize: Style.minimumTouchTargetSize
    property Item room: null

    signal picked(var fields)
    signal deleteRequested

    component Option: FloatingToolbarButton {
        buttonSize: root.buttonSize
        focusPolicy: Qt.TabFocus
        tooltipSide: "top"
        enabled: root.changeable
        Accessible.checkable: false
    }

    component ColorIcon: Item {
        id: glyph

        required property string name
        required property color ink
        property string shown: ""

        anchors.centerIn: parent
        width: Style.iconSize
        height: Style.iconSize

        Item {
            width: parent.width
            // the icon has a bar of its own there
            height: Math.floor(parent.height * 0.8)
            clip: true

            DIcon {
                name: glyph.name
                size: glyph.width
                color: glyph.ink
            }
        }

        Rectangle {
            anchors.bottom: parent.bottom
            width: parent.width
            height: Style.spacingXS + 2 * Style.outlineWidth
            visible: glyph.shown !== ""
            radius: Style.fullRadius(width, height)
            color: glyph.shown || "transparent"
            border.width: Style.outlineWidth
            border.color: Style.outline
            opacity: root.changeable ? 1 : SettingsMetrics.disabledOpacity

            Behavior on color {
                enabled: !Style.reduceMotion
                DColorAnim {
                    duration: Style.expressiveDurations.expressiveEffects
                    easing.bezierCurve: Style.expressiveCurves.expressiveEffects
                }
            }
        }
    }

    component TextColors: ColorSwatches {
        kind: "textbox"
        color: root.look.color
        onPicked: color => root.picked({
                "color": color
            })
    }

    component Fills: ColorSwatches {
        colors: AnnotationKinds.fills
        color: root.look.fill
        onPicked: color => root.picked({
                "fill": color
            })
    }

    component Borders: ColorSwatches {
        colors: AnnotationKinds.borders
        color: root.look.border > 0 ? root.look.borderColor : ""
        // the width another app gave it stays
        onPicked: color => root.picked(color === "" ? {
                "border": 0
            } : {
                "border": root.look.border || Logic.usualBorder,
                "borderColor": color
            })
    }

    component Corners: DButtonGroup {
        objectName: "corners"
        fillWidth: true
        size: "small"
        model: [I18n.tr("Rounded", "corners of a text box"), I18n.tr("Square", "corners of a text box")]
        currentIndex: root.look.radius > 0 ? 0 : 1
        onSelectionChanged: (index, selected) => {
            if (selected && index !== currentIndex)
                root.picked({
                    "radius": index === 0 ? Logic.usualRadius : 0
                });
        }
    }

    component Sizes: Column {
        id: sizes

        property int columns: 4

        signal chosen

        function choose(size: real): void {
            root.picked({
                "fontSize": size
            });
            chosen();
        }

        // what was typed and not taken is gone the next time
        function reset(): void {
            custom.text = root.look.fontSize;
        }

        spacing: Style.spacingS
        Component.onCompleted: reset()

        Grid {
            id: usual

            columns: sizes.columns
            spacing: Style.spacingXXS
            Accessible.role: Accessible.Grouping
            Accessible.name: I18n.tr("Text size", "of a text box")

            Repeater {
                model: Logic.textSizes

                DActionButton {
                    id: choice

                    required property real modelData
                    readonly property bool current: root.look.fontSize === modelData

                    objectName: "size-" + modelData
                    focusPolicy: Qt.TabFocus
                    circular: !current
                    backgroundColor: current ? Style.secondaryContainer : "transparent"
                    Accessible.role: Accessible.RadioButton
                    Accessible.name: modelData
                    Accessible.checkable: true
                    Accessible.checked: current
                    onClicked: sizes.choose(modelData)

                    StyledText {
                        anchors.centerIn: parent
                        text: choice.modelData
                        font.pixelSize: Style.fontSizeMedium
                        color: choice.current ? Style.onSecondaryContainer : Style.onSurface
                    }
                }
            }
        }

        DTextField {
            id: custom

            objectName: "size-typed"
            width: usual.width
            outlined: true
            alwaysFloatLabel: true
            labelText: I18n.tr("Points", "label of the field for a text size")
            maximumLength: 5
            isError: text !== "" && Logic.textSize(text) === 0
            Accessible.name: labelText
            onAccepted: {
                const size = Logic.textSize(text);
                if (size > 0)
                    sizes.choose(size);
            }
        }
    }

    component Label: StyledText {
        font.pixelSize: Style.fontSizeSmall
        font.weight: Style.fontWeightMedium
        color: Style.onSurfaceVariant
    }

    Option {
        id: sizeButton

        objectName: "boxSize"
        visible: !root.folded
        tooltipText: I18n.tr("Text size", "of a text box")
        onClicked: {
            sizeChoices.reset();
            sizeMenu.openAbove();
        }

        StyledText {
            anchors.centerIn: parent
            text: Math.round(root.look.fontSize * 10) / 10
            font.pixelSize: Style.fontSizeMedium
            font.weight: Style.fontWeightMedium
            color: sizeButton.enabled ? sizeButton.iconColor : Style.onSurface_38
        }

        PickerMenu {
            id: sizeMenu

            parent: sizeButton
            room: root.room

            Sizes {
                id: sizeChoices

                onChosen: sizeMenu.close()
            }
        }
    }

    Option {
        id: textButton

        objectName: "boxText"
        visible: !root.folded
        tooltipText: I18n.tr("Text color", "of a text box")
        onClicked: textMenu.openAbove()

        ColorIcon {
            name: "format_color_text"
            ink: textButton.enabled ? textButton.iconColor : Style.onSurface_38
            shown: root.look.color
        }

        PickerMenu {
            id: textMenu

            parent: textButton
            room: root.room

            TextColors {
                onPicked: textMenu.close()
            }
        }
    }

    Option {
        id: fillButton

        objectName: "boxFill"
        visible: !root.folded
        tooltipText: I18n.tr("Background", "of a text box")
        onClicked: fillMenu.openAbove()

        ColorIcon {
            name: "format_color_fill"
            ink: fillButton.enabled ? fillButton.iconColor : Style.onSurface_38
            shown: root.look.fill
        }

        PickerMenu {
            id: fillMenu

            parent: fillButton
            room: root.room

            Fills {
                onPicked: fillMenu.close()
            }
        }
    }

    Option {
        id: borderButton

        objectName: "boxBorder"
        visible: !root.folded
        tooltipText: I18n.tr("Border", "of a text box")
        onClicked: borderMenu.openAbove()

        ColorIcon {
            name: "border_color"
            ink: borderButton.enabled ? borderButton.iconColor : Style.onSurface_38
            shown: root.look.border > 0 ? root.look.borderColor : ""
        }

        PickerMenu {
            id: borderMenu

            parent: borderButton
            room: root.room

            Column {
                spacing: Style.spacingM

                Borders {
                    id: borders
                }

                Corners {
                    width: borders.width
                }
            }
        }
    }

    Option {
        id: styleButton

        objectName: "boxStyle"
        visible: root.folded
        tooltipText: I18n.tr("Text box style", "button with a menu of its colors, border and corners")
        onClicked: {
            foldedSizes.reset();
            styleMenu.openAbove();
        }

        Rectangle {
            anchors.centerIn: parent
            width: Style.iconSize
            height: Style.iconSize
            radius: root.look.radius > 0 ? Style.cornerRadiusXS : 0
            color: root.look.fill || AnnotationKinds.paper
            border.width: root.look.border > 0 ? 2 : Style.outlineWidth
            border.color: root.look.border > 0 ? root.look.borderColor : Style.outline
            opacity: root.changeable ? 1 : SettingsMetrics.disabledOpacity

            DIcon {
                anchors.centerIn: parent
                name: "title"
                size: Style.iconSizeSmall
                color: root.look.color
            }
        }

        PickerMenu {
            id: styleMenu

            parent: styleButton
            room: root.room

            Column {
                spacing: Style.spacingS

                Label {
                    text: I18n.tr("Text size", "of a text box")
                }

                Sizes {
                    id: foldedSizes

                    columns: 6
                }

                Label {
                    text: I18n.tr("Text", "color of the text in a text box")
                }

                TextColors {}

                Label {
                    text: I18n.tr("Background", "of a text box")
                }

                Fills {}

                Label {
                    text: I18n.tr("Border", "of a text box")
                }

                Borders {
                    id: foldedBorders
                }

                Corners {
                    width: foldedBorders.width
                }
            }
        }
    }

    Option {
        objectName: "boxDelete"
        enabled: root.deletable
        iconName: "delete"
        tooltipText: I18n.tr("Delete", "action")
        onClicked: root.deleteRequested()
    }
}
