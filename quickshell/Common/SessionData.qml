pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import Quickshell.Io
import qs.Common
import qs.DCommon.Common as DC

Singleton {
    id: root

    property int windowWidth: 1100
    property int windowHeight: 760
    property int sidebarWidth: defaultSidebarWidth
    property string sidebarView: "thumbs"
    // percent of the usual size of the previews in the page overview
    property int pageGridSize: 100
    // Annotation colors are document content and don't follow the theme.
    property var tools: ({
            "highlight": {
                "color": "#ffd54a"
            },
            "underline": {
                "color": "#7bd88f"
            },
            "strikeout": {
                "color": "#e5484d"
            },
            "note": {
                "color": "#ffd54a"
            },
            "draw": {
                "color": "#4c8dff",
                "width": 2
            },
            "textbox": {
                "color": "#000000",
                "fill": "",
                "border": "",
                "rounded": true,
                "size": 12
            }
        })

    readonly property int defaultSidebarWidth: 264
    readonly property int minSidebarWidth: 220
    readonly property int maxSidebarWidth: 360
    readonly property var lineWidths: [1, 2, 4, 6]

    readonly property var persistedState: ({
            "windowWidth": windowWidth,
            "windowHeight": windowHeight,
            "sidebarWidth": sidebarWidth,
            "sidebarView": sidebarView,
            "pageGridSize": pageGridSize,
            "tools": tools
        })

    property bool _applying: false
    // persistedState as it was in the file, as far as this window knows
    property var _stored: persistedState

    function toolColor(tool: string): string {
        return tools[tool]?.color ?? "";
    }

    function toolWidth(tool: string): int {
        return tools[tool]?.width ?? 0;
    }

    function toolOption(tool: string, option: string): var {
        return tools[tool]?.[option];
    }

    function setToolOption(tool: string, option: string, value: var): void {
        if (option === "rounded" ? typeof value === "boolean" : option === "size" ? Number.isFinite(value) && value >= 6 && value <= 96 : (option === "fill" || option === "border") && (value === "" || _isColor(value)))
            _setTool(tool, option, typeof value === "string" ? value.toLowerCase() : value);
    }

    function setToolColor(tool: string, color: string): void {
        if (_isColor(color))
            _setTool(tool, "color", color.toLowerCase());
    }

    function _isColor(value: var): bool {
        return typeof value === "string" && /^#[0-9a-fA-F]{6}$/.test(value);
    }

    function setToolWidth(tool: string, width: int): void {
        if (lineWidths.includes(width))
            _setTool(tool, "width", width);
    }

    function _setTool(tool: string, key: string, value: var): void {
        if (tools[tool]?.[key] === undefined || tools[tool][key] === value)
            return;
        const next = Object.assign({}, tools);
        next[tool] = Object.assign({}, next[tool]);
        next[tool][key] = value;
        tools = next;
    }

    function flush(): void {
        store.flush();
    }

    // The app's other windows keep their values in the same file, so only what changed here goes into it. There is no
    // lock: of two windows that write at the same instant, one may lose its last change.
    function _merged(): string {
        disk.reload();
        const now = persistedState;
        const all = store.objectFrom(disk.text() ?? "") ?? {};
        for (const key in now) {
            if (key !== "tools" && (all[key] === undefined || now[key] !== _stored[key]))
                all[key] = now[key];
        }
        all.tools = Object.assign({}, all.tools);
        for (const tool in now.tools) {
            const options = now.tools[tool];
            const saved = all.tools[tool] ?? {};
            const complete = Object.keys(options).every(option => saved[option] !== undefined);
            all.tools[tool] = Object.assign({}, saved);
            for (const option in options) {
                if (!complete || options[option] !== _stored.tools[tool]?.[option])
                    all.tools[tool][option] = options[option];
            }
        }
        _stored = now;
        return JSON.stringify(all, null, 1);
    }

    function _clamped(value: var, min: int, max: int, fallback: int): int {
        return Number.isFinite(value) ? Math.max(min, Math.min(max, Math.round(value))) : fallback;
    }

    // The file is edited by hand or damaged now and then: each value is checked on its own.
    function _apply(text) {
        const data = store.objectFrom(text);
        if (!data)
            return;
        _applying = true;
        try {
            windowWidth = _clamped(data.windowWidth, 420, 16384, windowWidth);
            windowHeight = _clamped(data.windowHeight, 320, 16384, windowHeight);
            sidebarWidth = _clamped(data.sidebarWidth, minSidebarWidth, maxSidebarWidth, sidebarWidth);
            pageGridSize = _clamped(data.pageGridSize, 60, 300, pageGridSize);
            if (["thumbs", "toc", "annots"].includes(data.sidebarView))
                sidebarView = data.sidebarView;
            for (const tool in tools) {
                const saved = data.tools?.[tool];
                if (typeof saved?.color === "string")
                    setToolColor(tool, saved.color);
                if (Number.isInteger(saved?.width))
                    setToolWidth(tool, saved.width);
                for (const option of ["fill", "border", "rounded", "size"])
                    setToolOption(tool, option, saved?.[option]);
            }
        } finally {
            _applying = false;
            _stored = persistedState;
        }
    }

    onPersistedStateChanged: {
        if (!_applying)
            store.save();
    }

    Component.onCompleted: {
        _stored = persistedState;
        store.read();
    }
    Component.onDestruction: flush()

    FileView {
        id: disk

        path: AppPaths.sessionFile
        preload: false
        blockAllReads: true
        printErrors: false
    }

    DC.JsonStore {
        id: store

        name: "session"
        path: AppPaths.sessionFile
        serialize: () => root._merged()
        parse: text => root._apply(text)
    }
}
