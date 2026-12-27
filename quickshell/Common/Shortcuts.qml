pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell

// The first of the keys is the one menus and tooltips show.
Singleton {
    id: root

    // fieldKey: a focused text field has a use for these keys and keeps them
    // inSettings: works while the settings cover the document
    readonly property var list: [
        {
            "id": "open",
            "keys": ["Ctrl+O"],
            "inSettings": true
        },
        {
            "id": "new",
            "keys": ["Ctrl+N"],
            "inSettings": true
        },
        {
            "id": "close",
            "keys": ["Ctrl+W"]
        },
        {
            "id": "save",
            "keys": ["Ctrl+S"]
        },
        {
            "id": "saveAs",
            "keys": ["Ctrl+Shift+S"]
        },
        {
            "id": "print",
            "keys": ["Ctrl+P"]
        },
        {
            "id": "nextTab",
            "keys": ["Ctrl+Tab"]
        },
        {
            "id": "previousTab",
            "keys": ["Ctrl+Shift+Tab", "Ctrl+Shift+Backtab"]
        },
        {
            "id": "search",
            "keys": ["Ctrl+F"]
        },
        {
            "id": "nextMatch",
            "keys": ["F3"]
        },
        {
            "id": "previousMatch",
            "keys": ["Shift+F3"]
        },
        {
            "id": "zoomIn",
            "keys": ["Ctrl++", "Ctrl+="]
        },
        {
            "id": "zoomOut",
            "keys": ["Ctrl+-"]
        },
        {
            "id": "zoomFull",
            "keys": ["Ctrl+0"]
        },
        {
            "id": "fitWidth",
            "keys": ["Ctrl+1"]
        },
        {
            "id": "fitPage",
            "keys": ["Ctrl+2"]
        },
        {
            "id": "pageNumber",
            "keys": ["Ctrl+L"]
        },
        {
            "id": "sidebar",
            "keys": ["F9"]
        },
        {
            "id": "fullscreen",
            "keys": ["F11"],
            "inSettings": true
        },
        {
            "id": "edit",
            "keys": ["Ctrl+E"]
        },
        // with Shift, many layouts turn the period and comma keys into > and <
        {
            "id": "textLarger",
            "keys": ["Ctrl+Shift+.", "Ctrl+Shift+>", "Ctrl+>"]
        },
        {
            "id": "textSmaller",
            "keys": ["Ctrl+Shift+,", "Ctrl+Shift+<", "Ctrl+<"]
        },
        {
            "id": "selectTool",
            "keys": ["V"],
            "fieldKey": true
        },
        {
            "id": "handTool",
            "keys": ["H"],
            "fieldKey": true
        },
        {
            "id": "undo",
            "keys": ["Ctrl+Z"],
            "fieldKey": true
        },
        {
            "id": "redo",
            "keys": ["Ctrl+Shift+Z", "Ctrl+Y"],
            "fieldKey": true
        },
        {
            "id": "selectAll",
            "keys": ["Ctrl+A"],
            "fieldKey": true
        },
        {
            "id": "copy",
            "keys": ["Ctrl+C"],
            "fieldKey": true
        },
        {
            "id": "cut",
            "keys": ["Ctrl+X"],
            "fieldKey": true
        },
        {
            "id": "paste",
            "keys": ["Ctrl+V"],
            "fieldKey": true
        },
        {
            "id": "duplicate",
            "keys": ["Ctrl+D"],
            "fieldKey": true
        },
        {
            "id": "settings",
            "keys": ["Ctrl+,"]
        },
        {
            "id": "quit",
            "keys": ["Ctrl+Q"],
            "inSettings": true
        },
        {
            "id": "properties",
            "keys": ["Alt+Return", "Alt+Enter"]
        },
        {
            "id": "dismiss",
            "keys": ["Escape"]
        },
        ...Array.from({
            "length": 9
        }, (_, i) => ({
                    "id": "tab" + (i + 1),
                    "keys": ["Alt+" + (i + 1)]
                }))]

    function text(id: string): string {
        const key = list.find(entry => entry.id === id)?.keys[0] ?? "";
        return key.replace("Return", "Enter");
    }

    function hint(label: string, id: string): string {
        return `${label} (${text(id)})`;
    }
}
