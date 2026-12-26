pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import "FilePath.js" as FilePath

// Also serves as DC.Paths.backend.
Singleton {
    id: root

    readonly property string home: Quickshell.env("HOME")
    readonly property string configDir: xdgDir("XDG_CONFIG_HOME", "/.config") + "/dpdf"
    readonly property string stateDir: xdgDir("XDG_STATE_HOME", "/.local/state") + "/dpdf"
    readonly property string cacheDir: xdgDir("XDG_CACHE_HOME", "/.cache") + "/dpdf"
    readonly property string sessionFile: stateDir + "/session.json"

    readonly property bool ready: true
    readonly property url xdgCache: "file://" + xdgDir("XDG_CACHE_HOME", "/.cache")
    readonly property url imagecache: "file://" + cacheDir + "/imagecache"

    function xdgDir(variable: string, fallback: string): string {
        return Quickshell.env(variable) || home + fallback;
    }

    function fromUrl(url: string): string {
        return FilePath.fromUrl(url);
    }

    function folderOf(path: string): string {
        return FilePath.folderOf(path);
    }

    // These three are for display only. Their text may name another file.
    function shown(path: string): string {
        return FilePath.shown(path);
    }

    function shortenHome(path: string): string {
        const text = FilePath.shown(path);
        if (text === home)
            return "~";
        if (text.startsWith(home + "/"))
            return "~" + text.slice(home.length);
        return text;
    }

    function baseName(path: string): string {
        return FilePath.baseName(path);
    }

    function stringify(path: url): string {
        const raw = path.toString();
        try {
            return decodeURIComponent(raw);
        } catch (e) {
            return raw;
        }
    }

    function strip(path: url): string {
        return stringify(path).replace("file://", "");
    }

    function resolveIconPath(iconName: string): string {
        if (!iconName)
            return "";
        if (iconName.startsWith("/"))
            return "file://" + iconName;
        return Quickshell.iconPath(iconName, true);
    }

    function copyPathToClipboard(path: string): void {
        Quickshell.clipboardText = path;
    }
}
