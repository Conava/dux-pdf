import QtQuick
import Quickshell
import Quickshell.Io
import qs.Common
import qs.DCommon.Common as DC
import qs.Services
import "Common/StockTheme.js" as StockTheme
import "DCommon/Common/Contrast.js" as Contrast
import "DCommon/Common/StockTheme.js" as Presets

// Prints "pass NAME" or "fail NAME: ..." for ownsettings.test.js, and "done".
ShellRoot {
    id: root

    readonly property string dms: AppPaths.home + "/.config/dms"
    readonly property string cache: AppPaths.home + "/.cache/dms"
    readonly property string state: AppPaths.home + "/.local/state/dms"
    readonly property string config: AppPaths.configDir + "/config.json"

    readonly property var shellMotion: ({
            "reduceMotion": false,
            "motionDuration": 4,
            "springBounce": 2,
            "enableRippleEffects": false
        })
    readonly property var ownStyle: ({
            "theme": "dark",
            "colorSource": "preset",
            "preset": "cyan",
            "font": "system",
            "fontWeight": 300,
            "fontScale": 1.5,
            "corners": "custom",
            "radius": 0,
            "motion": "custom",
            "duration": 0,
            "spring": 0,
            "ripple": true
        })

    property var results: []

    Component {
        id: writer

        FileView {
            blockWrites: true
            printErrors: false
        }
    }

    Process {
        id: remove
    }

    function write(path: string, content: var): void {
        const file = writer.createObject(root, {
            "path": path
        });
        file.setText(typeof content === "string" ? content : JSON.stringify(content));
        file.destroy();
    }

    function gone(path: string): void {
        remove.exec(["rm", "-r", path]);
    }

    function look(): var {
        return {
            "light": Theme.isLightMode,
            "primary": DC.Style.primary.toString(),
            "weight": DC.Style.fontWeight,
            "scale": Theme.fontScale,
            "corner": DC.Style.cornerRadiusM,
            "reduced": DC.Style.reduceMotion,
            "short": DC.Style.shorterDuration,
            "damping": Math.round(DC.Style.springPreset("defaultSpatial").damping * 10) / 10,
            "ripple": DC.Style.enableRippleEffects,
            "fromShell": [SettingsData.colorsFromShell, SettingsData.fontFromShell]
        };
    }

    readonly property var byDefault: ({
            "light": false,
            "primary": "#d0bcff",
            "weight": 400,
            "scale": 1,
            "corner": 12,
            "reduced": false,
            "short": 100,
            "damping": 31.2,
            "ripple": true,
            "fromShell": [false, false]
        })
    readonly property var byShell: ({
            "light": true,
            "primary": "#123456",
            "weight": 500,
            "scale": 1.25,
            "corner": 24,
            "reduced": false,
            "short": 200,
            "damping": 12.8,
            "ripple": false,
            "fromShell": [true, true]
        })
    readonly property var byOwn: ({
            "light": false,
            "primary": "#00bcd4",
            "weight": 300,
            "scale": 1.5,
            "corner": 0,
            "reduced": false,
            "short": 50,
            "damping": 76.1,
            "ripple": true,
            "fromShell": [false, false]
        })

    // Each step does something, then waits until what it looks at is as wanted, or with "hold" sees that it stays so.
    readonly property var tests: ({
            "the first frame has the stored style": [
                {
                    "at": "start",
                    "get": () => atStart,
                    "want": [Object.assign({}, byDefault, {
                            "light": true,
                            "primary": "#1976d2"
                        }), "Ada", 50, 2]
                }
            ],
            "a value counts only when it can be used": [
                {
                    "do": () => write(config, {
                            "theme": 3,
                            "preset": "mauve",
                            "font": "custom",
                            "fontWeight": 450.5,
                            "fontScale": 9,
                            "corners": true,
                            "radius": "50",
                            "motion": null,
                            "reduceMotion": "yes",
                            "duration": 7,
                            "spring": -1,
                            "ripple": 0,
                            "author": ["Ada"],
                            "openIn": "window",
                            "fit": "none"
                        }),
                    "get": () => [OwnSettings.openIn, OwnSettings.fit, OwnSettings.author, OwnSettings.isDefault(["theme", "colorSource", "preset", "font", "fontWeight", "fontScale", "corners", "radius", "motion", "reduceMotion", "duration", "spring", "ripple", "author"]), look()],
                    "want": ["window", "page", "Account", true, byDefault]
                },
                {
                    "at": "damaged, it keeps what it had",
                    "do": () => write(config, '{"openIn": "tab", "theme": "li'),
                    "hold": true,
                    "get": () => [OwnSettings.openIn, look()],
                    "want": ["window", byDefault]
                },
                {
                    "at": "far too large",
                    "do": () => write(config, `{"openIn": "tab", "x": "${"x".repeat(5000000)}"}`),
                    "hold": true,
                    "get": () => OwnSettings.openIn,
                    "want": "window"
                },
                {
                    "at": "mended",
                    "do": () => write(config, {
                            "openIn": "tab",
                            "fit": "width"
                        }),
                    "get": () => [OwnSettings.openIn, OwnSettings.fit],
                    "want": ["tab", "width"]
                }
            ],
            "Auto follows the shell, which comes and goes": [
                {
                    "at": "without it",
                    "do": () => write(config, {}),
                    "get": () => [SettingsData.shellFound, look()],
                    "want": [false, byDefault]
                },
                {
                    "at": "it has colors and fonts, but no settings yet",
                    "do": () => {
                        write(`${cache}/dms-colors.json`, {
                            "colors": {
                                "light": {
                                    "primary": "#123456"
                                },
                                "dark": {
                                    "primary": "#654321"
                                }
                            }
                        });
                        write(`${cache}/dms-typography.json`, {
                            "fontFamily": "Noto Serif",
                            "fontWeight": 500,
                            "fontScale": 1.25
                        });
                    },
                    "get": () => [SettingsData.shellFound, look(), DC.Style.fontFamily],
                    "want": [true, Object.assign({}, byDefault, {
                            "primary": "#654321",
                            "weight": 500,
                            "scale": 1.25,
                            "fromShell": [true, true]
                        }), "Noto Serif"]
                },
                {
                    "at": "its settings follow",
                    "do": () => {
                        write(`${dms}/settings.json`, Object.assign({
                            "radiusStrength": 100
                        }, shellMotion));
                        write(`${state}/session.json`, {
                            "isLightMode": true
                        });
                    },
                    "get": () => [SettingsData.shellFound, look()],
                    "want": [true, byShell]
                },
                {
                    "at": "its files are damaged",
                    "do": () => {
                        for (const file of [`${dms}/settings.json`, `${state}/session.json`, `${cache}/dms-colors.json`, `${cache}/dms-typography.json`])
                            write(file, "{");
                    },
                    "hold": true,
                    "get": () => [SettingsData.shellFound, look()],
                    "want": [true, byShell]
                },
                {
                    "at": "own values of a group on Auto stay out",
                    "do": () => write(config, Object.assign({}, ownStyle, {
                            "openIn": "window",
                            "theme": "auto",
                            "colorSource": "auto",
                            "font": "auto",
                            "corners": "auto",
                            "motion": "auto"
                        })),
                    "get": () => [OwnSettings.openIn, look()],
                    "want": ["window", byShell]
                },
                {
                    "at": "it changes",
                    "do": () => write(`${dms}/settings.json`, {
                            "reduceMotion": true,
                            "radiusMode": "fixed",
                            "fixedRadius": 5
                        }),
                    "get": () => [look().reduced, look().short, look().corner],
                    "want": [true, 0, 5]
                },
                {
                    "at": "its numbers are absurd",
                    "do": () => write(`${dms}/settings.json`, {
                            "radiusMode": "fixed",
                            "fixedRadius": 1e9,
                            "focusRingWidth": 1e6,
                            "m3ElevationIntensity": 1e9,
                            "m3ElevationOpacity": -5,
                            "sectionDividerOpacity": 7
                        }),
                    "get": () => [look().corner, DC.Style.focusRingWidth, Math.round(DC.Style.elevationLevel1.blurPx), Math.abs(DC.Style.elevationLevel1.alpha), DC.Style.sectionDividerOpacity],
                    "want": [32, 8, 33, 0, 1]
                },
                {
                    "at": "own choices win",
                    "do": () => write(config, ownStyle),
                    "get": () => [SettingsData.shellFound, look(), DC.Style.fontFamily === DC.Fonts.system],
                    "want": [true, byOwn, true]
                },
                {
                    "at": "own reduced motion",
                    "do": () => write(config, Object.assign({}, ownStyle, {
                            "duration": 3,
                            "reduceMotion": true
                        })),
                    "get": () => [look().reduced, look().short],
                    "want": [true, 0]
                },
                {
                    "at": "own duration off",
                    "do": () => write(config, Object.assign({}, ownStyle, {
                            "duration": -1
                        })),
                    "get": () => [look().reduced, look().short],
                    "want": [true, 0]
                },
                {
                    "at": "its settings go",
                    "do": () => {
                        write(config, {
                            "preset": "green",
                            "fontWeight": 700,
                            "radius": 0,
                            "duration": 0
                        });
                        gone(dms);
                    },
                    "get": () => [SettingsData.shellFound, look()],
                    "want": [true, Object.assign({}, byDefault, {
                            "light": true,
                            "primary": "#123456",
                            "weight": 500,
                            "scale": 1.25,
                            "fromShell": [true, true]
                        })]
                },
                {
                    "at": "its colors go",
                    "do": () => gone(cache),
                    "get": () => [SettingsData.shellFound, look()],
                    "want": [false, Object.assign({}, byDefault, {
                            "primary": "#4caf50",
                            "weight": 700
                        })]
                }
            ],
            "a change shows at once and the last one wins": [
                {
                    "do": () => {
                        write(config, {
                            "author": "Ada"
                        });
                        Backend.sent = [];
                        for (const radius of [10, 20, 30])
                            OwnSettings.set("radius", radius);
                        OwnSettings.set("corners", "custom");
                        OwnSettings.set("spring", 3);
                        OwnSettings.set("radius", 30);
                        OwnSettings.whenStored(stored => told.push(stored));
                        OwnSettings.whenStored(stored => told.push(["another", stored]));
                    },
                    "get": () => [Backend.sent, OwnSettings.radius, DC.Style.cornerRadiusM, OwnSettings.author, told],
                    "want": [[
                            {
                                "radius": 10
                            }
                        ], 30, 7, "Ada", []]
                },
                {
                    "at": "another window's change meanwhile",
                    "do": () => write(config, {
                            "author": "Ada King",
                            "radius": 5
                        }),
                    "get": () => [OwnSettings.author, OwnSettings.radius],
                    "want": ["Ada King", 30]
                },
                {
                    "at": "the first is stored",
                    "do": () => Backend.answer(true),
                    "get": () => [Backend.sent[1], OwnSettings.radius, told],
                    "want": [
                        {
                            "radius": 30,
                            "corners": "custom"
                        },
                        30, []]
                },
                {
                    "at": "the rest is stored",
                    "do": () => Backend.answer(true),
                    "get": () => [Backend.sent.length, OwnSettings.radius, OwnSettings.author, told, ToastService.active],
                    "want": [2, 30, "Ada King", [true, ["another", true]], false]
                },
                {
                    "at": "nothing on its way",
                    "do": () => OwnSettings.whenStored(stored => told.push(stored)),
                    "get": () => told,
                    "want": [true, ["another", true], true]
                }
            ],
            "a refused change goes out again with the next one": [
                {
                    "at": "both on their way",
                    "do": () => {
                        write(config, {});
                        told = [];
                        Backend.sent = [];
                        OwnSettings.set("radius", 10);
                        OwnSettings.set("radius", 20);
                        OwnSettings.set("theme", "dark");
                        OwnSettings.set("theme", "light");
                        OwnSettings.whenStored(stored => told.push(stored));
                        Backend.answer(false);
                        OwnSettings.set("ripple", false);
                        Backend.answer(false);
                    },
                    "get": () => [Backend.sent.slice(1), OwnSettings.radius, told],
                    "want": [[
                            {
                                "radius": 20,
                                "theme": "light"
                            },
                            {
                                "radius": 20,
                                "theme": "light",
                                "ripple": false
                            }
                        ], 20, []]
                },
                {
                    "at": "stored in the end",
                    "do": () => Backend.answer(true),
                    "get": () => [OwnSettings.radius, OwnSettings.theme, OwnSettings.ripple, told, ToastService.active],
                    "want": [20, "light", false, [true], false]
                },
                {
                    "at": "a value the backend doesn't know",
                    "do": () => {
                        told = [];
                        Backend.sent = [];
                        OwnSettings.set("spring", 0);
                        OwnSettings.set("preset", "pink");
                        OwnSettings.set("radius", 12);
                        OwnSettings.whenStored(stored => told.push(stored));
                        Backend.answer(true);
                        Backend.refuse("preset");
                    },
                    "get": () => [Backend.sent[2], told],
                    "want": [
                        {
                            "radius": 12
                        },
                        []]
                },
                {
                    "at": "takes no other one with it",
                    "do": () => Backend.answer(true),
                    "get": () => [OwnSettings.preset, OwnSettings.radius, OwnSettings.spring, told, ToastService.active],
                    "want": ["purple", 12, 0, [false], true]
                },
                {
                    "at": "is replaced by one that it knows",
                    "do": () => {
                        told = [];
                        ToastService.dismiss();
                        OwnSettings.set("preset", "pink");
                        OwnSettings.set("preset", "blue");
                        OwnSettings.whenStored(stored => told.push(stored));
                        Backend.refuse("preset");
                        Backend.answer(true);
                    },
                    "get": () => [OwnSettings.preset, told, ToastService.active],
                    "want": ["blue", [true], false]
                }
            ],
            "a change that can't be stored is taken back": [
                {
                    "at": "refused",
                    "do": () => {
                        write(config, {
                            "theme": "light"
                        });
                        told = [];
                        OwnSettings.set("theme", "dark");
                        OwnSettings.whenStored(stored => told.push([stored, OwnSettings.theme]));
                        Backend.answer(false);
                    },
                    "get": () => [OwnSettings.theme, told, ToastService.active, ToastService.message],
                    "want": ["light", [[false, "light"]], true, "Couldn't save the settings"]
                },
                {
                    "at": "without the backend",
                    "do": () => {
                        ToastService.dismiss();
                        Backend.connected = false;
                        OwnSettings.set("theme", "dark");
                        Backend.connected = true;
                    },
                    "get": () => [OwnSettings.theme, ToastService.active],
                    "want": ["light", true]
                },
                {
                    "at": "no answer",
                    "do": () => {
                        told = [];
                        ToastService.dismiss();
                        OwnSettings.answerWait = 100;
                        OwnSettings.set("theme", "dark");
                        OwnSettings.set("theme", "auto");
                        OwnSettings.whenStored(stored => told.push(stored));
                    },
                    "get": () => [OwnSettings.theme, told, ToastService.active],
                    "want": ["light", [false], true]
                },
                {
                    "at": "an answer that comes too late, with another change on its way",
                    "do": () => {
                        ToastService.dismiss();
                        OwnSettings.answerWait = 3600000;
                        OwnSettings.set("radius", 7);
                        OwnSettings.whenStored(stored => told.push(stored));
                        Backend.answer(true);
                    },
                    "get": () => [OwnSettings.theme, OwnSettings.radius, told, ToastService.active],
                    "want": ["dark", 7, [false], false]
                },
                {
                    "at": "that one is stored",
                    "do": () => Backend.answer(true),
                    "get": () => [OwnSettings.theme, OwnSettings.radius, told, ToastService.active],
                    "want": ["dark", 7, [false, true], false]
                }
            ],
            "a reset goes back to the defaults in one change": [
                {
                    "do": () => write(config, {
                            "author": "Ada",
                            "radius": 9,
                            "ripple": false,
                            "theme": "dark"
                        }),
                    "get": () => [OwnSettings.radius, OwnSettings.isDefault(["radius"])],
                    "want": [9, false]
                },
                {
                    "at": "reset",
                    "do": () => {
                        Backend.sent = [];
                        OwnSettings.resetToDefault(["author", "radius", "ripple", "spring"]);
                    },
                    "get": () => [Backend.sent, OwnSettings.author, OwnSettings.isDefault(["author", "radius", "ripple"]), OwnSettings.isDefault(["ripple", "theme"]), OwnSettings.hasSetting("theme"), OwnSettings.hasSetting("mode")],
                    "want": [[
                            {
                                "author": "Account",
                                "radius": 50,
                                "ripple": true
                            }
                        ], "Account", true, false, true, false]
                }
            ],
            "every palette can be read": [
                {
                    "get": () => unreadable(),
                    "want": []
                }
            ]
        })

    property var told: []
    property var atStart: null

    function unreadable(): var {
        const found = [];
        const pairs = [["secondary", "surface"], ["primaryContainer", "onPrimaryContainer"], ["secondaryContainer", "onSecondaryContainer"], ["tertiaryContainer", "onTertiaryContainer"], ["surface", "surfaceText"], ["surfaceContainerLowest", "surfaceText"], ["surfaceContainerLow", "surfaceText"], ["surfaceBright", "surfaceText"], ["surfaceDim", "surfaceText"], ["inverseSurface", "inverseOnSurface"]];
        for (const name of Presets.presetNames()) {
            for (const light of [true, false]) {
                const colors = StockTheme.colors(null, name, light);
                for (const [below, above] of pairs) {
                    if (!(Contrast.ratio(Qt.color(colors[below]), Qt.color(colors[above])) >= 4.5))
                        found.push([name, light, below, above]);
                }
            }
        }
        return found;
    }

    function finish(name: string, failure: string): void {
        console.info(failure === "" ? `pass ${name}` : `fail ${name}: ${failure}`);
    }

    // a slow run must not lose a toast before a step looks at it
    Connections {
        target: ToastService._timer
        function onRunningChanged() {
            if (ToastService._timer.running)
                ToastService._timer.stop();
        }
    }

    Timer {
        id: runner

        property var names: Object.keys(root.tests)
        property int step: -1
        property double since: 0
        // how long a step waits; less once one waited in vain, as the run fails then anyway
        property int limit: 180000

        interval: 20
        repeat: true
        running: true
        onTriggered: {
            const name = names[0];
            if (name === undefined) {
                console.info("done");
                Qt.quit();
                return;
            }
            const steps = root.tests[name];
            if (step >= 0) {
                const got = JSON.stringify(steps[step].get());
                const want = JSON.stringify(steps[step].want);
                if (steps[step].hold && got === want && Date.now() - since < 400)
                    return;
                if (got !== want && !steps[step].hold && Date.now() - since < limit)
                    return;
                if (got !== want && !steps[step].hold)
                    limit = 10000;
                if (got !== want || step === steps.length - 1) {
                    root.finish(name, got === want ? "" : `${steps[step].at ?? "at first"}: got ${got}, want ${want}`);
                    names = names.slice(1);
                    ToastService.dismiss();
                    step = -1;
                    return;
                }
            }
            step++;
            since = Date.now();
            steps[step].do?.();
        }
    }

    Component.onCompleted: {
        Quickshell.watchFiles = false;
        // no answer is given up on unless a step asks for it
        OwnSettings.answerWait = 3600000;
        DC.Style.settings = SettingsData;
        DC.Style.theme = Theme;
        atStart = [look(), OwnSettings.author, OwnSettings.radius, OwnSettings.duration];
    }
}
