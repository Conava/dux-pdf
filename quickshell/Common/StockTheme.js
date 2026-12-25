.pragma library
.import "../DCommon/Common/Contrast.js" as Contrast
.import "../DCommon/Common/StockTheme.js" as Shared

// The shell's stock purple. Roles it doesn't name use the M3 baseline.
const DARK = {
    primary: "#D0BCFF",
    primaryText: "#381E72",
    primaryContainer: "#4F378B",
    onPrimaryContainer: "#EADDFF",
    secondary: "#CCC2DC",
    secondaryContainer: "#4A4458",
    onSecondaryContainer: "#E8DEF8",
    tertiary: "#EFB8C8",
    tertiaryContainer: "#633B48",
    onTertiaryContainer: "#FFD8E4",
    surface: "#141218",
    surfaceText: "#E6E0E9",
    surfaceVariant: "#49454E",
    surfaceVariantText: "#CAC4CF",
    surfaceTint: "#D0BCFF",
    surfaceBright: "#3B383E",
    surfaceDim: "#141218",
    background: "#141218",
    outline: "#948F99",
    outlineVariant: "#49454F",
    surfaceContainerLowest: "#0F0D13",
    surfaceContainerLow: "#1D1B20",
    surfaceContainer: "#211F24",
    surfaceContainerHigh: "#2B292F",
    surfaceContainerHighest: "#36343A",
    inverseSurface: "#E6E0E9",
    inverseOnSurface: "#322F35",
    inversePrimary: "#6750A4",
    scrim: "#000000",
    error: "#F2B8B5",
    errorText: "#601410",
    errorContainer: "#8C1D18",
    errorContainerText: "#F9DEDC",
    warning: "#FF9800"
};

const LIGHT = {
    primary: "#6750A4",
    primaryText: "#FFFFFF",
    primaryContainer: "#EADDFF",
    onPrimaryContainer: "#21005D",
    secondary: "#625B71",
    secondaryContainer: "#E8DEF8",
    onSecondaryContainer: "#1D192B",
    tertiary: "#7D5260",
    tertiaryContainer: "#FFD8E4",
    onTertiaryContainer: "#31111D",
    surface: "#FEF7FF",
    surfaceText: "#1D1B20",
    surfaceVariant: "#E7E0EC",
    surfaceVariantText: "#49454F",
    surfaceTint: "#6750A4",
    surfaceBright: "#FEF7FF",
    surfaceDim: "#DED8E1",
    background: "#FEF7FF",
    outline: "#79747E",
    outlineVariant: "#CAC4D0",
    surfaceContainerLowest: "#FFFFFF",
    surfaceContainerLow: "#F7F2FA",
    surfaceContainer: "#F3EDF7",
    surfaceContainerHigh: "#ECE6F0",
    surfaceContainerHighest: "#E6E0E9",
    inverseSurface: "#322F35",
    inverseOnSurface: "#F5EFF7",
    inversePrimary: "#D0BCFF",
    scrim: "#000000",
    error: "#B3261E",
    errorText: "#FFFFFF",
    errorContainer: "#F9DEDC",
    errorContainerText: "#410E0B",
    warning: "#E58A00"
};

// The names the shell's color file uses, where they differ from ours.
const SHELL_NAMES = {
    primaryText: "on_primary",
    surfaceText: "on_surface",
    surfaceVariantText: "on_surface_variant",
    errorText: "on_error",
    errorContainerText: "on_error_container"
};

// The shared presets name only the main roles, the others are mixed from these.
function preset(name, isLight) {
    const stock = isLight ? LIGHT : DARK;
    if (name === "purple")
        return stock;
    const base = Shared.getPreset(name, isLight);
    const color = role => Qt.color(base[role]);
    const mix = Contrast.mix;
    const readable = (background, first) => Contrast.readableOn(background, [first, color("surfaceText"), color("surface"), Qt.color("#ffffff"), Qt.color("#000000")]);
    const container = mix(color("surfaceContainerHigh"), color("secondary"), isLight ? 0.2 : 0.26);
    // The light presets have a bright one, on which the surface color can't be read.
    let secondary = color("secondary");
    for (let share = 0.1; share <= 1 && Contrast.ratio(secondary, color("surface")) < 4.5; share += 0.1)
        secondary = mix(color("secondary"), color("surfaceVariantText"), share);
    const onPrimaryContainer = mix(color("primary"), Qt.color(isLight ? "#000000" : "#ffffff"), isLight ? 0.65 : 0.75);
    return Object.assign({}, stock, base, {
        onPrimaryContainer: readable(color("primaryContainer"), onPrimaryContainer),
        secondary: secondary,
        secondaryContainer: container,
        onSecondaryContainer: readable(container, color("surfaceText")),
        tertiary: secondary,
        tertiaryContainer: container,
        onTertiaryContainer: readable(container, color("surfaceText")),
        surfaceBright: isLight ? base.surface : base.surfaceContainerHighest,
        surfaceDim: isLight ? base.surfaceContainerHighest : base.surface,
        outlineVariant: isLight ? mix(color("outline"), color("surface"), 0.6) : base.surfaceVariant,
        surfaceContainerLowest: isLight ? "#FFFFFF" : mix(color("surface"), Qt.color("#000000"), 0.25),
        surfaceContainerLow: mix(color("surface"), color("surfaceContainer"), 0.6),
        inverseSurface: base.surfaceText,
        inverseOnSurface: base.surface,
        inversePrimary: Shared.getPreset(name, !isLight).primary
    });
}

// shell: what the shell's color file holds, or null
function colors(shell, name, isLight) {
    const stock = preset(name, isLight);
    const theirs = shell?.colors?.[isLight ? "light" : "dark"];
    const result = {};
    for (const role in LIGHT) {
        const value = theirs?.[SHELL_NAMES[role] ?? role.replace(/[A-Z]/g, c => "_" + c.toLowerCase())];
        result[role] = typeof value === "string" && /^#[0-9a-fA-F]{6}$/.test(value) ? value : stock[role];
    }
    return result;
}
