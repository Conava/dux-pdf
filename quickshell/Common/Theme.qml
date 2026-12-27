pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.DCommon.Common
import qs.Services as App
import "StockTheme.js" as StockTheme

// Only feeds DC.Style; app code reads Style.
Singleton {
    id: root

    readonly property bool isLightMode: SettingsData.themeMode === "" ? App.PortalService.prefersLight : SettingsData.themeMode === "light"

    readonly property var current: StockTheme.colors(SettingsData.shellColors, SettingsData.preset, isLightMode)

    readonly property color primary: current.primary
    readonly property color primaryText: current.primaryText
    readonly property color primaryContainer: current.primaryContainer
    readonly property color secondary: current.secondary
    readonly property color secondaryContainer: current.secondaryContainer
    readonly property color tertiary: current.tertiary
    readonly property color tertiaryContainer: current.tertiaryContainer
    readonly property color surface: current.surface
    readonly property color surfaceText: current.surfaceText
    readonly property color surfaceVariant: current.surfaceVariant
    readonly property color surfaceVariantText: current.surfaceVariantText
    readonly property color surfaceTint: current.surfaceTint
    readonly property color surfaceBright: current.surfaceBright
    readonly property color surfaceDim: current.surfaceDim
    readonly property color background: current.background
    readonly property color outline: current.outline
    readonly property color outlineVariant: current.outlineVariant
    readonly property color surfaceContainerLowest: current.surfaceContainerLowest
    readonly property color surfaceContainerLow: current.surfaceContainerLow
    readonly property color surfaceContainer: current.surfaceContainer
    readonly property color surfaceContainerHigh: current.surfaceContainerHigh
    readonly property color surfaceContainerHighest: current.surfaceContainerHighest
    readonly property color inverseSurface: current.inverseSurface
    readonly property color inverseOnSurface: current.inverseOnSurface
    readonly property color inversePrimary: current.inversePrimary
    readonly property color scrimColor: current.scrim
    readonly property color error: current.error
    readonly property color errorContainer: current.errorContainer
    readonly property color warning: current.warning

    // on<Role> next to a <role> property parses as a signal handler; only Binding elements assign them.
    property color onSurface // qmllint disable signal-handler-name-clash
    property color onSurfaceVariant // qmllint disable signal-handler-name-clash
    property color onSurfaceVariant_40 // qmllint disable signal-handler-name-clash
    property color onPrimary // qmllint disable signal-handler-name-clash
    property color onPrimaryContainer // qmllint disable signal-handler-name-clash
    property color onSecondaryContainer // qmllint disable signal-handler-name-clash
    property color onTertiaryContainer // qmllint disable signal-handler-name-clash
    property color onError // qmllint disable signal-handler-name-clash
    property color onErrorContainer // qmllint disable signal-handler-name-clash
    readonly property list<QtObject> roleBindings: [
        Binding {
            target: root
            property: "onSurface"
            value: root.current.surfaceText
        },
        Binding {
            target: root
            property: "onSurfaceVariant"
            value: root.current.surfaceVariantText
        },
        Binding {
            target: root
            property: "onSurfaceVariant_40"
            value: Style.withAlpha(root.current.surfaceVariantText, 0.4)
        },
        Binding {
            target: root
            property: "onPrimary"
            value: root.current.primaryText
        },
        Binding {
            target: root
            property: "onPrimaryContainer"
            value: root.current.onPrimaryContainer
        },
        Binding {
            target: root
            property: "onSecondaryContainer"
            value: root.current.onSecondaryContainer
        },
        Binding {
            target: root
            property: "onTertiaryContainer"
            value: root.current.onTertiaryContainer
        },
        Binding {
            target: root
            property: "onError"
            value: root.current.errorText
        },
        Binding {
            target: root
            property: "onErrorContainer"
            value: root.current.errorContainerText
        }
    ]

    readonly property FontSource typography: FontSource {
        source: SettingsData.fontSource
        family: SettingsData.fontFamily
        monoFamily: SettingsData.monoFontFamily
        displayFamily: SettingsData.displayFontFamily
        weight: SettingsData.fontWeight
        scale: SettingsData.fontScale
    }
    readonly property string fontFamily: typography.fontFamily
    readonly property string monoFontFamily: typography.monoFontFamily
    readonly property string displayFontFamily: typography.displayFontFamily
    readonly property int fontWeight: typography.fontWeight
    readonly property real fontScale: typography.fontScale
    readonly property real fontSizeSmall: Math.round(fontScale * 12)
    readonly property real fontSizeMedium: Math.round(fontScale * 14)
    readonly property real fontSizeLarge: Math.round(fontScale * 16)
    readonly property real fontSizeXLarge: Math.round(fontScale * 20)
    readonly property real fontSizeXXLarge: Math.round(fontScale * 28)

    readonly property real radiusStrength: SettingsData.radiusStrength
    readonly property real fixedRadius: SettingsData.fixedRadius
    readonly property bool pillControls: !SettingsData.classicShape
    readonly property bool shapeMorph: !SettingsData.classicShape
    readonly property bool classicStyle: SettingsData.classicShape
    // a pressed button never moves its neighbours
    readonly property bool buttonPressExpand: false

    readonly property real focusRingWidth: SettingsData.focusRingEnabled ? SettingsData.focusRingWidth : 0
    readonly property color focusRingColor: {
        switch (SettingsData.focusRingColor) {
        case "secondary":
            return secondary;
        case "outline":
            return outline;
        case "surfaceText":
            return surfaceText;
        default:
            return primary;
        }
    }

    readonly property var motionScales: [0.5, 0.75, 1, 1.5, 2]
    readonly property bool reduceMotion: SettingsData.reduceMotion || SettingsData.motionStep < 0
    readonly property bool motionOff: reduceMotion
    readonly property real motionScale: reduceMotion ? 0 : (motionScales[SettingsData.motionStep] ?? 1)

    function motionMs(specMs: real): int {
        return Math.round(specMs * motionScale);
    }

    readonly property int shorterDuration: motionMs(100)
    readonly property int shortDuration: motionMs(150)
    readonly property int mediumDuration: motionMs(300)

    readonly property var expressiveDurations: ({
            "fast": motionMs(200),
            "normal": motionMs(400),
            "large": motionMs(600),
            "extraLarge": motionMs(1000),
            "expressiveFastSpatial": motionMs(350),
            "expressiveDefaultSpatial": motionMs(500),
            "expressiveSlowSpatial": motionMs(650),
            "expressiveFastEffects": motionMs(150),
            "expressiveEffects": motionMs(200),
            "expressiveSlowEffects": motionMs(300)
        })

    readonly property var expressiveCurves: ({
            "emphasized": [0.05, 0, 2 / 15, 0.06, 1 / 6, 0.4, 5 / 24, 0.82, 0.25, 1, 1, 1],
            "emphasizedAccel": [0.3, 0, 0.8, 0.15, 1, 1],
            "emphasizedDecel": [0.05, 0.7, 0.1, 1, 1, 1],
            "standard": [0.2, 0, 0, 1, 1, 1],
            "expressiveFastSpatial": [0.42, 1.67, 0.21, 0.9, 1, 1],
            "expressiveDefaultSpatial": [0.38, 1.21, 0.22, 1, 1, 1],
            "expressiveSlowSpatial": [0.39, 1.29, 0.35, 0.98, 1, 1],
            "expressiveFastEffects": [0.31, 0.94, 0.34, 1, 1, 1],
            "expressiveEffects": [0.34, 0.8, 0.34, 1, 1, 1],
            "expressiveSlowEffects": [0.34, 0.88, 0.34, 1, 1, 1]
        })

    readonly property var springSpecs: ({
            "fastSpatial": [800, 33.9],
            "defaultSpatial": [380, 31.2],
            "slowSpatial": [200, 22.6],
            "fastEffects": [3800, 123.3],
            "defaultEffects": [1600, 80],
            "slowEffects": [800, 56.6]
        })
    readonly property var springDampingScales: [1.22, 1.0, 0.82]

    // Shared widgets skip springs under reduced motion, so the scale only has to stay above zero.
    function springPreset(name: string): var {
        const spec = springSpecs[name] ?? springSpecs.defaultSpatial;
        const scale = motionScale || 1;
        const bounce = name.endsWith("Spatial") ? (springDampingScales[SettingsData.springBounce] ?? 1) : 1;
        return {
            "stiffness": spec[0] / (scale * scale),
            "damping": spec[1] / scale * bounce,
            "mass": 1
        };
    }

    readonly property bool elevationEnabled: SettingsData.popoutElevationEnabled
    readonly property var elevationLevel1: elevation(4, 1, 0.2)
    readonly property var elevationLevel2: elevation(8, 4, 0.25)
    readonly property var elevationLevel3: elevation(12, 6, 0.3)

    // the shell scales its base levels by intensity / 12 and opacity / 60
    function elevation(blur: real, offset: real, alpha: real): var {
        const size = SettingsData.elevationIntensity / 12;
        return {
            "blurPx": blur * size,
            "offsetX": 0,
            "offsetY": offset * size,
            "spreadPx": 0,
            "alpha": alpha * SettingsData.elevationOpacity / 60
        };
    }
}
