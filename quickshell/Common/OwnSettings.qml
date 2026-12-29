pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.DCommon.Common as DC
import qs.Services
import "OwnSettings.js" as Own

// What the user chose here, read from config.json. SettingsData has the style that comes of it. Only the backend
// writes the file, as other windows change it too.
Singleton {
    id: root

    readonly property string author: _value("author")
    readonly property string openIn: _value("openIn")
    readonly property string fit: _value("fit")
    readonly property string theme: _value("theme")
    readonly property string colorSource: _value("colorSource")
    readonly property string preset: _value("preset")
    readonly property string font: _value("font")
    readonly property int fontWeight: _value("fontWeight")
    readonly property real fontScale: _value("fontScale")
    readonly property string corners: _value("corners")
    readonly property int radius: _value("radius")
    readonly property string motion: _value("motion")
    readonly property bool reduceMotion: _value("reduceMotion")
    readonly property int duration: _value("duration")
    readonly property int spring: _value("spring")
    readonly property bool ripple: _value("ripple")

    // the account's name, empty until the backend has answered
    property string authorDefault: ""
    // how long an answer may take, set by tests
    property int answerWait: DC.Timing.timeoutShort

    // changed here and not in the file yet
    property var _changed: ({})
    property bool _sending: false
    // to be sent after that, so an earlier choice never arrives last
    property var _queued: null
    // settings whose last value the backend refused
    property var _refused: ({})
    // answers of an earlier round come too late
    property int _round: 0
    property var _waiting: []

    readonly property var _stored: file.object ?? {}

    // Shows at once. A value that can't be stored is left out.
    function set(key: string, value: var): void {
        const next = Own.SPEC[key]?.read(value);
        if (next === undefined)
            Log.scoped("settings").warn(`${key} can't be ${JSON.stringify(value)}`);
        else if (next !== _value(key))
            _change({
                [key]: next
            });
    }

    function hasSetting(key: string): bool {
        return Own.SPEC[key] !== undefined;
    }

    function isDefault(keys: var): bool {
        return keys.every(key => _value(key) === _default(key));
    }

    function reset(keys: var): void {
        const change = {};
        for (const key of keys) {
            if (hasSetting(key) && _value(key) !== _default(key))
                change[key] = _default(key);
        }
        if (Object.keys(change).length > 0)
            _change(change);
    }

    // the name under which SettingsRow calls it
    function resetToDefault(keys: var): void {
        reset(keys);
    }

    // Calls then(stored) once nothing is on its way. false when a change was lost.
    function whenStored(then: var): void {
        if (_sending)
            _waiting.push(then);
        else
            then(true);
    }

    function _default(key: string): var {
        return key === "author" ? authorDefault : Own.SPEC[key]?.def;
    }

    function _value(key: string): var {
        return Own.SPEC[key]?.read(_changed[key] ?? _stored[key]) ?? _default(key);
    }

    function _change(change: var): void {
        _changed = Object.assign({}, _changed, change);
        if (_sending)
            _queued = Object.assign(_queued ?? {}, change);
        else
            _send(change);
    }

    function _send(change: var): void {
        _sending = true;
        patience.restart();
        const sentIn = _round;
        Backend.call("settings.set", change, answer => {
            if (sentIn !== _round) {
                file.read();
                return;
            }
            const next = Object.assign({}, answer.ok ? null : _again(change, answer.setting), _queued);
            if (answer.ok) {
                for (const key in change)
                    delete _refused[key];
            }
            _queued = null;
            if (Object.keys(next).length > 0)
                _send(next);
            else
                _settle(answer.ok === true && Object.keys(_refused).length === 0);
        });
    }

    // What goes out once more after a refusal: all but the value that can't be stored. Other reasons concern the whole
    // file, so then only a newer change is worth another try.
    function _again(change: var, setting: var): var {
        if (change[setting] === undefined)
            return _queued ? change : null;
        const rest = Object.assign({}, change);
        delete rest[setting];
        _refused[setting] = true;
        return rest;
    }

    function _settle(stored: bool): void {
        patience.stop();
        _round++;
        _sending = false;
        _queued = null;
        _refused = {};
        file.read();
        _changed = {};
        const waiting = _waiting;
        _waiting = [];
        if (!stored)
            ToastService.show(I18n.tr("Couldn't save the settings", "toast"));
        for (const then of waiting)
            then(stored);
    }

    function _askForName(): void {
        if (Backend.connected)
            Backend.call("settings.get", null, answer => {
                if (answer.ok)
                    authorDefault = answer.authorDefault;
            });
    }

    Component.onCompleted: _askForName()

    Connections {
        target: Backend
        function onConnectedChanged() {
            root._askForName();
        }
    }

    WatchedFile {
        id: file

        folder: AppPaths.configDir
        name: "config.json"
    }

    Timer {
        id: patience

        interval: root.answerWait
        onTriggered: root._settle(false)
    }
}
