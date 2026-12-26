# The settings page: every control and what comes of it, with Dux Shell and without, the search, the way back to the
# document, a narrow window and a second window.
# headless-timeout: 500
# headless-scale: 1.5

cat >"$W/tree/SettingsProbe.qml" <<'Q'
import QtQuick
import Quickshell.Io
import qs.Common
import qs.DCommon.Common
import qs.Modules.Edit
import qs.Services

QtObject {
    id: root

    property var window: null
    readonly property Item content: window?.contentItem?.Window.window?.contentItem ?? null

    function all(item, wanted, found) {
        if (!item?.visible)
            return found;
        if (wanted(item))
            found.push(item);
        for (const child of item.children)
            all(child, wanted, found);
        return found;
    }
    function named(name) {
        return all(content, item => item.objectName === name, [])[0] ?? null;
    }
    // the part of a control: "choice 1", "reset", "minus", "plus", "track 0.5", or the middle of all of it
    function spotOf(item, part, share) {
        const inside = wanted => all(item, wanted, []);
        if (part === "choice")
            item = inside(at => at.animateShape !== undefined)[share];
        else if (part === "reset")
            item = inside(at => at.Accessible.name === "Reset to default")[0];
        else if (part === "minus" || part === "plus")
            item = inside(at => at.Accessible.name === (part === "minus" ? "Decrease" : "Increase"))[0];
        else if (part === "track")
            item = inside(at => at.isDragging !== undefined)[0];
        else if (part === "dropdown")
            item = inside(at => at.dropdownWidth !== undefined && at.isSettingsRow === undefined)[0];
        if (!item)
            return "";
        const at = item.mapToItem(null, part === "track" ? 3 + (item.width - 6) * share : item.width / 2, item.height / 2);
        return Math.round(at.x) + " " + Math.round(at.y);
    }

    property IpcHandler handler: IpcHandler {
        target: "settings"

        function ready(): string {
            return root.content ? "1" : "0";
        }
        function get(of: string, path: string): string {
            let value = {
                "window": root.window,
                "own": OwnSettings,
                "data": SettingsData,
                "style": Style,
                "edit": EditState,
                "toast": ToastService
            }[of] ?? root.named(of);
            for (const part of path.split("."))
                value = value?.[part];
            return typeof value === "object" && value !== null ? String(value) : JSON.stringify(value) ?? "";
        }
        function run(id: string): void {
            root.window.run(id);
        }
        function spot(name: string, part: string, share: real): string {
            const item = root.named(name);
            return item ? root.spotOf(item, part, share) : "";
        }
        function entry(title: string): string {
            const item = root.all(root.content, at => at.title === title && at.hint !== undefined && at.highlighted !== undefined, [])[0];
            return item ? root.spotOf(item, "", 0) : "";
        }
        function entries(): string {
            return root.all(root.content, at => at.title && at.hint !== undefined && at.highlighted !== undefined, []).map(at => at.title + " | " + at.hint).join("\n");
        }
        function label(text: string): string {
            const item = root.all(root.content, at => at.text === text && at.elide !== undefined, []).pop();
            return item ? root.spotOf(item, "", 0) : "";
        }
        function place(name: string): string {
            const item = root.named(name);
            const at = item?.mapToItem(null, 0, 0);
            return at ? [at.x, at.y, item.width, item.height].map(n => Math.round(n)).join(" ") : "";
        }
        function says(text: string): string {
            return root.all(root.content, at => at.text === text && at.elide !== undefined, []).length > 0 ? "1" : "0";
        }
        function lit(name: string): string {
            return root.named(name)?.highlighted ? "1" : "0";
        }
        function toast(): void {
            ToastService.show("Page deleted", {
                "actionLabel": "Undo",
                "action": () => {}
            });
        }
        function icon(): string {
            const image = root.all(root.content, at => String(at.source ?? "").endsWith("dev.duxlabs.pdf.svg"), [])[0];
            return image?.status === Image.Ready && image.paintedWidth > 0 ? "1" : "0";
        }
        function document(): string {
            const view = root.all(root.content, at => at.objectName === "pageView", [])[0];
            return view ? [Documents.currentIndex, Documents.pointerTool, Documents.current.mode, Documents.current.rev, view.scrollX, view.scrollY, view.zoom].join(" ") : "";
        }
        function textBox(): void {
            EditState.pick("textbox");
            EditState.typeNew(Documents.current.pages[2][0], {
                "x": 100,
                "y": 300
            }, {
                "x": 300,
                "y": 340
            });
        }
        function focus(): string {
            const names = [];
            for (let at = root.content.Window.activeFocusItem; at; at = at.parent)
                names.push(at.objectName || String(at).replace(/_QML.*|\(.*/, ""));
            return names.join(" ");
        }
    }
}
Q
sed -i '$d' "$W/tree/shell.qml"
printf '\n    SettingsProbe {\n        window: windowLoader.item\n    }\n}\n' >>"$W/tree/shell.qml"

probe() { DPDF_LOG_LEVEL=warn dpdf qs ipc --pid "$UI" call settings "$@"; }
expect() {
    local what=$1
    shift
    if "$@"; then fact "ok   $what"; else fail "$what"; fi
}
soon() {
    local what=$1
    shift
    for _ in $(seq 1 60); do "$@" && break; sleep 0.05; done
    expect "$what" "$@"
}
is() { [ "$(probe get "$1" "$2")" = "$3" ]; }
isnt() { ! is "$@"; }
there() { [ -n "$(probe place "$1")" ]; }
gone() { ! there "$1"; }
says() { [ "$(probe says "$1")" = 1 ]; }
to() { pointer m $(($1 + 1)) "$2"; pointer m "$1" "$2"; sleep 0.1; }
aside() { to 1590 890; sleep 0.3; }
# press_at WHAT X Y: a click, or a failure when WHAT isn't there
press_at() {
    [ -n "${2:-}" ] || { fail "nothing to click: $1"; return; }
    to "$2" "$3"
    pointer c
    sleep 0.3
}
# use CONTROL [PART [N]]: clicks a control of the page, or the part of it
use() { press_at "$*" $(probe spot "settings-$1" "${2:-}" "${3:-0}"); }
go() {
    press_at "the page $1" $(probe entry "$1")
    soon "$1 opens" is settings-title text "\"$1\""
    sleep 0.6
}
key() { wtype "$@"; sleep 0.15; }
size() {
    hyprctl clients | grep -q 'floating: 1' || hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
    hyprctl dispatch "hl.dsp.window.resize({x=$1,y=$2})" >/dev/null
    hyprctl dispatch 'hl.dsp.window.move({x=0,y=0})' >/dev/null
    wait_until "the window to be $1 wide" 5 is window width "$1"
    sleep 0.6
}
# write_file KEY VALUE: a setting that another program changes
write_file() {
    python3 -I - "$W/config/dpdf/config.json" "$1" "$2" <<'P'
import json, os, sys
path, key, value = sys.argv[1:]
data = json.load(open(path))
data[key] = value
json.dump(data, open(path + ".new", "w"))
os.replace(path + ".new", path)
P
}
# in_file KEY VALUE: what config.json has; none for a key it doesn't have
in_file() {
    [ "$(python3 -I -c 'import json, sys
print(json.dumps(json.load(open(sys.argv[1])).get(sys.argv[2], "none"), ensure_ascii=False))' "$W/config/dpdf/config.json" "$1" 2>/dev/null)" = "$2" ]
}
# comes_to WHAT KEY VALUE [STYLE VALUE]: a choice is in the file and in the style
comes_to() {
    soon "$1: in the file" in_file "$2" "$3"
    [ -z "${4:-}" ] || soon "$1: on screen" is style "$4" "$5"
}
shell() {
    mkdir -p "$W/config/dms" "$W/state/dms" "$W/cache/dms"
    echo '{"radiusStrength": 60, "motionDuration": 1, "springBounce": 2}' >"$W/config/dms/settings.json"
    echo '{"fontWeight": 450, "fontScale": 1.1}' >"$W/cache/dms/dms-typography.json"
    python3 -I - "$W/cache/dms/dms-colors.json" <<'P'
import json, sys
names = "primary on_primary primary_container on_primary_container secondary secondary_container on_secondary_container tertiary tertiary_container on_tertiary_container surface on_surface surface_variant on_surface_variant outline outline_variant surface_container_lowest surface_container_low surface_container surface_container_high surface_container_highest".split()
dark = "#00bcd4 #000000 #004d5c #bfeef4 #4dd0e1 #2f565b #dee3e5 #4dd0e1 #2f565b #dee3e5 #0e1416 #dee3e5 #3f484a #bfc8ca #899295 #3f484a #0b0f11 #161c1d #1b2122 #252b2c #303637"
light = "#0097a7 #ffffff #e0f2f1 #00353a #00bcd4 #b6e0e6 #171d1e #00bcd4 #b6e0e6 #171d1e #f5fafc #171d1e #dbe4e6 #3f484a #6f797b #bfc7c9 #ffffff #f0f6f8 #e9eff0 #e3e9eb #dee3e5"
json.dump({"colors": {"dark": dict(zip(names, dark.split())), "light": dict(zip(names, light.split()))}}, open(sys.argv[1], "w"))
P
    echo "{\"isLightMode\": $1}" >"$W/state/dms/session.json"
    soon "Dux Shell is found" is data shellFound true
    sleep 0.6
}
no_shell() {
    rm -r "$W/config/dms" "$W/state/dms" "$W/cache/dms"
    soon "Dux Shell goes away" is data shellFound false
    sleep 0.6
}
open_settings() {
    key -M ctrl -k comma -m ctrl
    soon "Ctrl+comma opens the settings" is window settingsOpen true
    sleep 0.5
}

stop "$APP"
# stands in for the browser
printf '#!/bin/sh\nprintf "%%s\\n" "$@" >>"%s/out/opened.txt"\n' "$W" >"$W/bin/xdg-open"
chmod +x "$W/bin/xdg-open"
# further windows need the probe too, which only this copy of the UI has
export DPDF_SHELL_DIR=$W/tree
start_app
wait_until "the probe" 10 eval '[ "$(probe ready)" = 1 ]'
shell true

# the document stays where it is
open_pdf "$W/pdfs/text.pdf"
open_pdf "$W/pdfs/links.pdf"
probe run tab1
probe run edit
ask scrollTo 3
soon "the document is in edit mode" is edit active true
wait_until "page 3" 5 ask_is 1 sharp
probe textBox
soon "a text box is open" is edit typing "[object Object]"
key half
before=$(probe document)
open_settings
expect "nothing of the document is drawn below them" gone pageView
key vh
expect "typing goes to the search" is window settings.page '"general"'
expect "and not to the text box" is edit typedText '"half"'
expect "the search has no such setting" says "No matches"
key -k Escape
expect "Escape clears the search first" is window settingsOpen true
expect "which shows all pages again" [ "$(probe entries | wc -l)" = 4 ]
use back
soon "the back button closes the settings" is window settingsOpen false
soon "to the same place in the document" [ "$(probe document)" = "$before" ]
key way
soon "and the text box goes on" is edit typedText '"halfway"'
open_settings
press_at "the header" 700 24
for keys in "v" "h" "-M ctrl -k plus -m ctrl" "-M ctrl -k 0 -m ctrl" "-k Delete" "-M ctrl -k z -m ctrl" "-M ctrl -k s -m ctrl" "-M ctrl -k Tab -m ctrl" "-M alt -k 2 -m alt" "-k Next" "-k Down" "-M ctrl -k w -m ctrl" "-M ctrl -k e -m ctrl" "-M ctrl -k comma -m ctrl"; do key $keys; done
expect "no key of the document closes the settings" is window settingsOpen true
key -k Escape
soon "Escape closes them" is window settingsOpen false
soon "and none of the keys reached the document" [ "$(probe document)" = "$before" ]
expect "nor the text box" is edit typedText '"halfway"'
key -k Escape
sleep 0.3
probe toast
soon "a toast can offer Undo" says Undo
open_settings
expect "over the settings it only tells" eval 'says "Page deleted" && ! says Undo'
key -k Escape
soon "and offers it again over the document" says Undo

press_at "More" $(probe spot slot-more "" 0)
sleep 0.4
press_at "Settings in the menu" $(probe label Settings)
soon "the menu opens the settings" is window settingsOpen true
sleep 0.8
expect "with the keys in their search" eval 'probe focus | grep -q DSearchField'
aside
shot general-light
use author
key -M ctrl -k a -m ctrl
key " robin "
key -k Return
comes_to "Enter: the author" author '"robin"'
expect "without the spaces around it" is settings-author text '"robin"'
key s
use openIn choice 1
comes_to "leaving the field: the author" author '"robins"'
comes_to "a window for each document" openIn '"window"'
use openIn choice 0
comes_to "a tab for each document" openIn '"none"'
use author
write_file author elsewhere
soon "a field in use follows the name while nothing is typed" is settings-author text '"elsewhere"'
expect "and stays in use" eval 'probe focus | grep -q settings-author'
use openIn choice 0
sleep 0.3
expect "leaving it keeps that name" in_file author '"elsewhere"'

# Appearance, first as Dux Shell has it
go Appearance
aside
shot appearance-light
expect "the colors come from Dux Shell" says "Using Dux Shell colors"
expect "as do the corners" says "Using Dux Shell corner rounding"
for hidden in preset fontWeight fontScale radius; do expect "$hidden is hidden" gone "settings-$hidden"; done
expect "the shell's font scale applies" is style fontScale 1.1
use theme choice 2
comes_to "the dark theme" theme '"dark"' isLightMode false
aside
shot appearance-dark
use theme choice 1
comes_to "the light theme" theme '"light"' isLightMode true
use theme reset
comes_to "the reset theme" theme '"none"' isLightMode true
was=$(probe place settings-colorSource)
use colorSource choice 1
comes_to "the preset colors" colorSource '"preset"' primary '#6750a4'
expect "the row that was clicked stays in place" [ "$(probe place settings-colorSource)" = "$was" ]
soon "the palettes show" there settings-preset
soon "in place of the state" gone settings-colorSource-status
sleep 0.5
last=
for name in blue green orange red cyan pink amber coral monochrome; do
    use "preset-$name"
    soon "$name is stored" in_file preset "\"$name\""
    soon "$name shows" eval '[ "$(probe get style primary)" != "$last" ]'
    last=$(probe get style primary)
done
key -k Right
comes_to "the arrow key to the first palette" preset '"none"' primary '#6750a4'
use preset-green
use preset reset
comes_to "the reset palette" preset '"none"' primary '#6750a4'
use font choice 1
comes_to "the system's font" font '"system"' fontScale 1
soon "the font's settings show" there settings-fontScale
sleep 0.5
expect "one below the other" there settings-fontWeight
use fontWeight plus
comes_to "a heavier font" fontWeight 500 fontWeight 500
use fontWeight minus
comes_to "the usual weight" fontWeight '"none"' fontWeight 400
use fontWeight track 1
comes_to "the heaviest font" fontWeight 900 fontWeight 900
use fontWeight reset
comes_to "the reset weight" fontWeight '"none"' fontWeight 400
use fontScale plus
comes_to "a larger font" fontScale 1.01 fontScale 1.01
use fontScale track 0
comes_to "the smallest font" fontScale 0.75 fontScale 0.75
use fontScale reset
comes_to "the reset scale" fontScale '"none"' fontScale 1
use font choice 2
comes_to "the built-in font" font '"builtin"'
use corners choice 1
comes_to "corners of its own" corners '"custom"' radiusStrength 50
soon "the radius shows" there settings-radius
sleep 0.5
aside
shot appearance-custom-light
to 1000 600
pointer w 30
sleep 0.4
aside
shot appearance-custom-end-light
use radius track 0
comes_to "square corners" radius 0 cornerRadiusL 0
sleep 0.4
shot appearance-square
use radius track 1
comes_to "round corners" radius 100 radiusStrength 100
use radius minus
comes_to "a step back" radius 99 radiusStrength 99
use radius reset
comes_to "the reset radius" radius '"none"' radiusStrength 50
shell false
aside
shot appearance-custom-end-dark
to 1000 600
pointer w -30
sleep 0.4
aside
shot appearance-custom-dark
use colorSource reset
comes_to "the reset color source" colorSource '"none"' primary '#00bcd4'
use font reset
comes_to "the reset font" font '"none"' fontScale 1.1
sleep 0.5
use corners reset
comes_to "the reset corners" corners '"none"' radiusStrength 60

go Motion
aside
shot motion-dark
expect "motion comes from Dux Shell" says "Using Dux Shell motion"
expect "with its speed" is style motionScale 0.75
was=$(probe place settings-motion)
use motion choice 1
comes_to "motion of its own" motion '"custom"' motionScale 1
soon "its settings show" there settings-ripple
sleep 0.6
expect "the row that was clicked stays in place" [ "$(probe place settings-motion)" = "$was" ]
use duration dropdown
sleep 0.4
shot motion-duration-dark
key -k Escape
sleep 0.4
expect "Escape closes the choices, not the settings" is window settingsOpen true
# the choices are a window of their own, which the probe can't look into
duration() {
    use duration dropdown
    sleep 0.4
    for at in "$@"; do key -k "$at"; done
    sleep 0.3
}
duration Down Return
comes_to "long animations" duration 3 motionScale 1.5
duration
read -r x y < <(probe spot settings-duration dropdown 0)
to "$x" $((y + 89))
pointer c
comes_to "shorter ones by a click" duration 0 motionScale 0.5
duration Up Return
comes_to "none" duration -1 reduceMotion true
duration Down Down Return
comes_to "short ones" duration 1 motionScale 0.75
use duration reset
comes_to "the reset duration" duration '"none"' motionScale 1
use spring choice 0
comes_to "a smooth spring" spring 0
use spring choice 2
comes_to "a playful spring" spring 2
use spring choice 1
comes_to "a balanced spring" spring '"none"'
use ripple
comes_to "no ripples" ripple false enableRippleEffects false
use ripple reset
comes_to "the reset ripples" ripple '"none"' enableRippleEffects true
was=$(probe place settings-reduceMotion)
use reduceMotion
comes_to "reduced motion" reduceMotion true reduceMotion true
expect "the switch stays in place" [ "$(probe place settings-reduceMotion)" = "$was" ]
expect "the reason shows below it" there settings-motion-disabled
use spring choice 2
use ripple
sleep 0.3
expect "the settings without a use do nothing" in_file spring '"none"'
expect "none of them" in_file ripple '"none"'
aside
shot motion-reduced-dark
key -k Escape
expect "with reduced motion the settings are gone at once" eval 'is window settingsOpen false && there pageView'
key -M ctrl -k comma -m ctrl
expect "and there at once, on the same page" is settings-title text '"Motion"'
go General
use author
key -M ctrl -k a -m ctrl
key escaped
key -k Escape
comes_to "a name typed before Escape" author '"escaped"'
open_settings
use author
key -M ctrl -k a -m ctrl
key opened
dpdf "$W/pdfs/links.pdf" >/dev/null 2>&1
soon "a file from outside closes the settings at once" is window settingsOpen false
comes_to "a name typed before that" author '"opened"'
probe run tab1
open_settings
go Motion
shell true
aside
shot motion-reduced-light
use reduceMotion reset
comes_to "the reset motion" reduceMotion '"none"' reduceMotion false
sleep 0.5
aside
shot motion-custom-light
use motion reset
comes_to "motion of Dux Shell" motion '"none"' motionScale 0.75
sleep 0.5
aside
shot motion-light

go About
aside
shot about-light
expect "the app's icon shows" [ "$(probe icon)" = 1 ]
expect "the app is connected" says Connected
use github
wait_until "the browser" 5 test -s "$W/out/opened.txt"
expect "the link leads to the repository" grep -qx 'https://github.com/Conava/dux-pdf' "$W/out/opened.txt"
use license
soon "and the other to the license" grep -qx 'https://github.com/Conava/dux-pdf/blob/master/LICENSE' "$W/out/opened.txt"
shell false
aside
shot about-dark
go General
aside
shot general-dark

search() {
    press_at "the search" 130 80
    key "$1"
    sleep 0.3
}
search weight
expect "the search finds what is hidden" [ "$(probe entries)" = "Font weight | Appearance · Fonts" ]
key -k Return
soon "its page opens" is settings-title text '"Appearance"'
soon "with the reason" is settings-reason text '"Set by Dux Shell. Choose System or Built-in to set it here."'
sleep 0.5
aside
shot search-hidden-dark
use font choice 1
soon "which goes when the setting is there" gone settings-reason
use font reset
search duration
key -k Return
soon "motion has a reason of its own" is settings-reason text '"Set by Dux Shell. Choose Custom to set it here."'
search "accent palette"
expect "every word has to match" says "No matches"
key -k Escape
search palette
press_at "the result" $(probe entry Preset)
soon "as have the palettes" is settings-reason text '"Set by Dux Shell. Choose Preset to set it here."'
search "open"
shot search-dark
key -k Return
soon "a setting that shows is lit" [ "$(probe lit settings-openIn)" = 1 ]
expect "without a reason" gone settings-reason
expect "and has the keys" eval 'probe focus | grep -q "settings-openIn"'

# without Dux Shell
no_shell
soon "the stock colors show, dark without a word from the desktop" is style primary '#d0bcff'
go Appearance
expect "the state says so" says "Dux Shell not found, using Purple"
expect "for the corners too" says "Dux Shell not found, using the default"
expect "the palettes show, as the fallback" says "Fallback for Auto"
expect "and the font's settings" there settings-fontScale
aside
shot appearance-noshell
use preset-blue
comes_to "a palette without Dux Shell" preset '"blue"' primary '#42a5f5'
soon "the state names it" says "Dux Shell not found, using Blue"
use fontScale plus
comes_to "a scale without Dux Shell" fontScale 1.01 fontScale 1.01
use fontScale reset
use preset reset
go Motion
expect "motion says so too" says "Dux Shell not found, using the defaults"
search ripple
key -k Return
soon "the reason is the true one" is settings-reason text '"Dux Shell not found, using the defaults. Choose Custom to set it here."'
shell true
soon "also when Dux Shell comes back" is settings-reason text '"Set by Dux Shell. Choose Custom to set it here."'

# a file from outside
dpdf "$W/pdfs/links.pdf" >/dev/null 2>&1
soon "a file from outside closes the settings" is window settingsOpen false
soon "and shows" eval '[ "$(probe document | cut -d" " -f1)" = 1 ]'
open_settings
dpdf "$W/pdfs/links.pdf" >/dev/null 2>&1
soon "also one that is in front already" is window settingsOpen false

# narrow
size 480 760
open_settings
expect "narrow, the list comes first" gone settings-title
aside() { :; }
to 470 700
shot narrow-list-light
for name in General Appearance Motion About; do
    go "$name"
    to 470 700
    shot "narrow-$(echo "$name" | tr '[:upper:]' '[:lower:]')-light"
    use back
    soon "back leads to the list" gone settings-title
    sleep 0.5
done
press_at "the search" 130 80
key scale
key -k Return
soon "a search leads to the page" is settings-reason text '"Set by Dux Shell. Choose System or Built-in to set it here."'
shell false
shot narrow-search-dark
use font choice 1
soon "the font's settings show" there settings-fontScale
sleep 0.5
pointer w 30
pointer s 100
sleep 0.2
shot narrow-scrolled-dark
use font reset
use back
sleep 0.6
shot narrow-list-dark
go Motion
was=$(probe place settings-motion)
use motion choice 1
soon "motion of its own" there settings-spring
sleep 0.6
expect "narrow too, the row that was clicked stays in place" [ "$(probe place settings-motion)" = "$was" ]
shot narrow-motion-custom-dark
use motion reset
key -k Escape
soon "Escape leads back to the document" is window settingsOpen false
size 420 600
open_settings
go Appearance
shot narrowest-dark
key -k Escape
hyprctl dispatch 'hl.dsp.window.float({action="unset"})' >/dev/null
sleep 0.5
probe run settings
sleep 0.5
go General
key -k Escape
sleep 0.5
open_settings
use author
key -k End
key -k x
size 480 760
expect "a page in use stays when the window gets narrow" there settings-author
expect "with what was typed" is settings-author text '"openedx"'
use back
soon "and back leads to the list" gone settings-author
comes_to "the name typed there" author '"openedx"'
key y
sleep 0.3
expect "which the keys no longer reach" in_file author '"openedx"'
key -k Escape
sleep 0.5
hyprctl dispatch 'hl.dsp.window.float({action="unset"})' >/dev/null
sleep 0.5
open_settings
size 480 760
expect "without one in use the list comes first" gone settings-title
key -k Escape
sleep 0.5
hyprctl dispatch 'hl.dsp.window.float({action="unset"})' >/dev/null
sleep 0.5
shell true

# a second window
backend_of() { grep -lx "$1" "$XDG_RUNTIME_DIR"/dpdf-*.pid | sed 's/.*dpdf-\([0-9]*\)\.pid/\1/'; }
other() { for f in "$XDG_RUNTIME_DIR"/dpdf-*.pid; do cat "$f"; echo; done | grep . | grep -vx "$first"; }
first=$UI
open_settings
go General
use openIn choice 1
comes_to "a window for each document" openIn '"window"'
dpdf "$W/pdfs/mixed.pdf" >/dev/null 2>&1
soon "a second window opens" eval '[ -n "$(other)" ]'
expect "which leaves the settings of this one open" is window settingsOpen true
second=$(other)
APP="$APP $(backend_of "$second")"
UI=$second
soon "and is ready" [ "$(probe ready)" = 1 ]
probe run settings
soon "with settings of its own" is window settingsOpen true
sleep 0.5
# the first window stands on the left, the second on the right of it
right=$(hyprctl clients | awk -v pid="$second" '/^\tat:/ { split($2, at, ",") } /^\tpid:/ && $2 == pid { print at[1] }')
use_there() { press_at "$* there" $(probe spot "settings-$1" "${2:-}" "${3:-0}" | awk -v x="$right" '{ print $1 + x, $2 }'); }
use_there author
soon "the name there has the keys" eval 'probe focus | grep -q settings-author'
UI=$first
go General
use author
key -M ctrl -k a -m ctrl
key jay
key -k Return
comes_to "a name from this window" author '"jay"'
UI=$second
soon "the other window's field follows" is settings-author text '"jay"'
use_there openIn choice 1
sleep 0.5
expect "and leaving it untouched keeps the name" in_file author '"jay"'
use_there author
key -k End
key s
use_there openIn choice 1
comes_to "a name typed there" author '"jays"'
UI=$first
soon "and this window follows" is settings-author text '"jays"'
go Appearance
use theme choice 2
comes_to "the dark theme here" theme '"dark"' isLightMode false
UI=$second
soon "the other window follows" is style isLightMode false
sleep 0.5
shot two-windows
UI=$first
use theme choice 0
stop $APP
# or its unsaved change comes back, and closing asks about it
rm -r "$W/state/dpdf/recovery"

# from right to left; only for the app, "qs ipc" would print a warning about a locale that isn't installed
export LANG=ar_EG.UTF-8
probe() { LC_ALL=C.UTF-8 DPDF_LOG_LEVEL=warn dpdf qs ipc --pid "$UI" call settings "$@"; }
ask() { LC_ALL=C.UTF-8 DPDF_LOG_LEVEL=warn dpdf qs ipc -p "$W/tree" call headless "$@"; }
start_app
wait_until "the probe" 10 eval '[ "$(probe ready)" = 1 ]'
sleep 0.5
probe run settings
soon "the settings from right to left" is window settingsOpen true
sleep 0.5
expect "the back button is on the right" [ "$(probe place settings-back | cut -d' ' -f1)" -gt 1500 ]
go Appearance
use corners choice 1
sleep 0.6
shot rtl
size 480 760
use back
sleep 0.6
shot rtl-narrow-list

go General
use author
key -M ctrl -k a -m ctrl
key closed
press_at "the window's close button" $(probe spot closeWindow "" 0)
soon "it closes the window over the settings too" eval '! kill -0 $APP 2>/dev/null && ! kill -0 $UI 2>/dev/null'
expect "with the name that was typed" in_file author '"closed"'
finish
