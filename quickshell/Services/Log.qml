pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell

// Also serves as DC.Log.backend. Never log document text.
Singleton {
    id: root

    enum Level {
        Debug,
        Info,
        Warn,
        Error
    }

    readonly property int level: _parseLevel(Quickshell.env("DPDF_LOG_LEVEL"))

    function scoped(module) {
        const at = level => function (...args) {
                root._emit(level, module, args);
            };
        return {
            "debug": at(Log.Level.Debug),
            "info": at(Log.Level.Info),
            "warn": at(Log.Level.Warn),
            "error": at(Log.Level.Error),
            "fatal": at(Log.Level.Error)
        };
    }

    function _parseLevel(name) {
        switch ((name || "").toLowerCase()) {
        case "debug":
            return Log.Level.Debug;
        case "warn":
        case "warning":
            return Log.Level.Warn;
        case "error":
            return Log.Level.Error;
        default:
            return Log.Level.Info;
        }
    }

    function _stringify(value) {
        if (typeof value === "string")
            return value;
        if (value instanceof Error)
            return value.toString();
        try {
            return JSON.stringify(value);
        } catch (e) {
            return String(value);
        }
    }

    function _emit(lvl, module, args) {
        if (lvl < level)
            return;
        const body = `[${module}] ` + args.map(_stringify).join(" ");
        switch (lvl) {
        case Log.Level.Debug:
            console.debug(body);
            return;
        case Log.Level.Info:
            console.info(body);
            return;
        case Log.Level.Warn:
            console.warn(body);
            return;
        default:
            console.error(body);
        }
    }
}
