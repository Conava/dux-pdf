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

    component Label: StyledText {
        font.pixelSize: Style.fontSizeSmall
        font.weight: Style.fontWeightMedium
        color: Style.onSurfaceVariant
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
        onClicked: styleMenu.openAbove()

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
