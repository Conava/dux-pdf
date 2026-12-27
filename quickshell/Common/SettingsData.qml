pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import "../DCommon/Common/settings/SharedSettingsSpec.js" as Shared

// DC.Style.settings: the user's own choice, else what the shell uses, read from its files and never written, else the
// default. An own value counts only while its group is set to it.
Singleton {
    id: root

    readonly property var shellSettings: settingsFile.object
    // the shell writes its settings only once one is changed, so its colors count too
    readonly property bool shellFound: shellSettings !== null || colorsFile.object !== null

    readonly property bool colorsFromShell: shellFound && OwnSettings.colorSource === "auto"
    readonly property bool fontFromShell: shellFound && OwnSettings.font === "auto"

    // "" follows the desktop
    readonly property string themeMode: {
        if (OwnSettings.theme !== "auto")
            return OwnSettings.theme;
        const light = shellFound ? sessionFile.object?.isLightMode : undefined;
        return typeof light === "boolean" ? (light ? "light" : "dark") : "";
    }
    readonly property var shellColors: colorsFromShell ? colorsFile.object : null
    // fills in what the shell's color file lacks; the shell's stock palette is purple
    readonly property string preset: colorsFromShell ? "purple" : OwnSettings.preset

    readonly property string fontSource: OwnSettings.font
    readonly property int fontWeight: fontFromShell ? fontNumber("fontWeight", 1, 1000, 400) : OwnSettings.fontWeight
    readonly property real fontScale: fontFromShell ? fontNumber("fontScale", 0.5, 3, 1) : OwnSettings.fontScale
    readonly property string fontFamily: fontName("fontFamily")
    readonly property string monoFontFamily: fontName("monoFontFamily")
    readonly property string displayFontFamily: fontName("displayFontFamily")

    readonly property bool ownMotion: OwnSettings.motion === "custom"
    readonly property bool reduceMotion: ownMotion ? OwnSettings.reduceMotion : value("reduceMotion", false)
    // index into the shell's animation speeds, -1 turns animations off
    readonly property int motionStep: ownMotion ? OwnSettings.duration : value("motionDuration", 2)
    readonly property int springBounce: ownMotion ? OwnSettings.spring : value("springBounce", 1)
    readonly property bool enableRippleEffects: ownMotion ? OwnSettings.ripple : value("enableRippleEffects", true)

    readonly property bool ownCorners: OwnSettings.corners === "custom"
    readonly property real radiusStrength: ownCorners ? OwnSettings.radius : value("radiusStrength", 50)
    readonly property real fixedRadius: !ownCorners && value("radiusMode", "scale") === "fixed" ? value("fixedRadius", 16) : -1
    readonly property bool classicShape: value("interfaceStyle", "expressive") === "classic"

    readonly property bool focusRingEnabled: value("focusRingEnabled", true)
    readonly property real focusRingWidth: bounded("focusRingWidth", 1.5, 8)
    readonly property string focusRingColor: value("focusRingColor", "primary")

    readonly property bool popoutElevationEnabled: value("m3ElevationEnabled", true)
    readonly property real elevationIntensity: bounded("m3ElevationIntensity", 12, 100)
    readonly property real elevationOpacity: bounded("m3ElevationOpacity", 30, 100)

    readonly property bool scrollbarsEnabled: value("scrollbarsEnabled", true)
    readonly property bool scrollShadowsEnabled: value("scrollShadowsEnabled", true)
    readonly property bool switchStateIcons: value("switchStateIcons", false)
    readonly property real sectionDividerOpacity: bounded("sectionDividerOpacity", 0.1, 1)
    readonly property int textRenderType: value("textRenderType", 0)
    readonly property int textRenderQuality: value("textRenderQuality", 0)

    function value(key: string, fallback: var): var {
        const spec = Shared.SPEC[key];
        const def = spec?.def ?? fallback;
        const stored = shellSettings?.[key];
        if (typeof stored !== typeof def)
            return def;
        return spec?.coerce ? spec.coerce(stored) : stored;
    }

    function bounded(key: string, fallback: real, max: real): real {
        return Math.max(0, Math.min(max, value(key, fallback)));
    }

    function fontName(key: string): string {
        const name = fontFromShell ? fontsFile.object?.[key] : "";
        return typeof name === "string" ? name : "";
    }

    function fontNumber(key: string, min: real, max: real, fallback: real): real {
        const number = fontsFile.object?.[key];
        return Number.isFinite(number) && number >= min && number <= max ? number : fallback;
    }

    // Flatpak points the XDG variables into the sandbox; the shell's files are on the host.
    function shellDir(variable: string, fallback: string): string {
        const xdg = Quickshell.env((Quickshell.env("FLATPAK_ID") ? "HOST_" : "") + variable);
        return xdg ? xdg : AppPaths.home + fallback;
    }

    ShellFile {
        id: settingsFile

        baseDir: root.shellDir("XDG_CONFIG_HOME", "/.config")
        name: "settings.json"
    }

    ShellFile {
        id: sessionFile

        baseDir: root.shellDir("XDG_STATE_HOME", "/.local/state")
        name: "session.json"
    }

    ShellFile {
        id: colorsFile

        baseDir: root.shellDir("XDG_CACHE_HOME", "/.cache")
        name: "dms-colors.json"
    }

    ShellFile {
        id: fontsFile

        baseDir: root.shellDir("XDG_CACHE_HOME", "/.cache")
        name: "dms-typography.json"
    }
}
