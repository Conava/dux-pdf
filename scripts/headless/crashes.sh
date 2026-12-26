# The app killed at bad moments: right after a change, during a save, with two windows and on a full disk.
# headless-timeout: 360
# headless-scale: 1.5

export DPDF_SHELL_DIR=$W/tree
expect() {
    local what=$1
    shift
    if "$@"; then fact "ok   $what"; else fail "$what"; fi
}
look() { backend look "$1" >"$W/$2.json"; }
same() { backend same "$W/$1.json" "$W/$2.json" "${@:3}" >>"$W/out/differences.txt" 2>&1; }
paths() { DPDF_LOG_LEVEL=warn dpdf qs ipc --pid "$1" call crashes tabs 2>/dev/null; }
opened() { [ "$(paths "$(app_windows | tail -1)")" = "$1" ]; }
toasted() { [ "$(DPDF_LOG_LEVEL=warn dpdf qs ipc --pid "$1" call crashes toast 2>/dev/null)" = "$2" ]; }
back() {
    wait_until "$1 (there is: $(paths "$(app_windows | tail -1)"))" 20 opened "$2"
    fact "ok   $1"
}
hash() { sha256sum "$1" | cut -d' ' -f1; }
note() { echo "{\"type\":\"annot.add\",\"annots\":[{\"page\":\"@0\",\"kind\":\"note\",\"rect\":[$((50 + $1 * 30)),100,20,20],\"color\":\"#ffd54a\",\"text\":\"note $1\"}]}"; }
notes() { python3 -I -c 'import json, sys; print(" ".join(annot["text"][5:] for annot in json.load(open(sys.argv[1]))["annots"][0]))' "$W/$1.json"; }
saved_notes() { python3 -I -c 'import re, sys; print(len(re.findall(rb"/Subtype */Text\b", open(sys.argv[1], "rb").read())))' "$1"; }
kept=${XDG_STATE_HOME}/dpdf/recovery
folders() { find "$kept" -mindepth 1 -maxdepth 1 2>/dev/null | wc -l; }
forget() {
    crash_app
    rm -rf "$kept"
}

cat >"$W/tree/CrashesProbe.qml" <<'Q'
import QtQuick
import Quickshell.Io
import qs.Services

QtObject {
    property var window: null
    property IpcHandler handler: IpcHandler {
        target: "crashes"

        // each open file, a * for unsaved changes, other stages than ready by name
        function tabs(): string {
            return Documents.tabs.map(tab => tab.path.replace(/.*\//, "") + (tab.dirty ? "*" : "") + (tab.ready ? "" : ":" + tab.stage)).join(" ");
        }
        function toast(): string {
            return ToastService.active ? ToastService.message : "";
        }
        // where the originals are that the window has a message about
        function originals(): string {
            return Documents.originals.map(original => original.kept).join(" ");
        }
        // the middle of the button or field with this name or text
        function place(name: string): string {
            const find = item => (item.objectName === name || item.text === name) && item.visible ? item : [...item.children].reduce((found, child) => found ?? find(child), null);
            const item = find(window.contentItem.Window.window.contentItem);
            const at = item?.mapToItem(null, item.width / 2, item.height / 2);
            return at ? `${Math.round(at.x)} ${Math.round(at.y)}` : "";
        }
    }
}
Q
stop "$APP"
trap 'shot end 2>/dev/null; cleanup; kill ${disk:-} ${manager:-} 2>/dev/null' EXIT
sed -i '$d' "$W/tree/shell.qml"
printf '\n    CrashesProbe {\n        window: windowLoader.item\n    }\n}\n' >>"$W/tree/shell.qml"

docs=$W/home/Documents
mkdir -p "$docs" "$W/config/dpdf" "$W/config/dms" "$W/state/dms"
echo '{}' >"$W/config/dms/settings.json"
echo '{"isLightMode": true}' >"$W/state/dms/session.json"

# Right after a change. Not more than three times: a fourth crash within 10 s of a start gives the changes up.
file=$docs/quick.pdf
cp "$W/pdfs/links.pdf" "$file"
launch_app "$file"
back "a file is open" quick.pdf
backend apply "$file" edit "$(note 0)"
sleep 1
for n in 1 2 3; do
    look "$file" before
    note_app
    backend kill "$APP$UI" answered "$file" "$(note "$n")" >"$W/answer.json"
    wait_until "the app to be gone" 5 all_gone $APP $UI
    launch_app
    back "after a crash right after change $n the document is back" "quick.pdf*"
    look "$file" after
    found=$(notes after)
    all=$(seq -s ' ' 0 "$n")
    fact "     notes: $found"
    expect "at most the last change is missing" eval '[ "$found" = "$all" ] || same before after'
    [ "$found" = "$all" ] || backend apply "$file" "$(note "$n")"
    sleep 0.3
done
backend history "$file" >"$W/history.json"
expect "undo reaches all of them" [ "$(python3 -I -c 'import json, sys; s = json.load(open(sys.argv[1])); print([len(x["annots"][0]) for x in s])' "$W/history.json")" = "[4, 3, 2, 1, 0, 1, 2, 3, 4]" ]
forget

# during a save. A long document takes a while to write.
for ms in 0 15 30 40 50 80 answered; do
    file=$docs/saving-$ms.pdf
    cp "$W/pdfs/text.pdf" "$file"
    launch_app "$file"
    back "a long file is open" "saving-$ms.pdf"
    backend apply "$file" edit "$(note 0)" save "$(note 1)"
    sleep 0.6
    look "$file" before
    before=$(hash "$file")
    note_app
    backend kill "$APP$UI" "$ms" "$file" save >"$W/answer.json"
    wait_until "the app to be gone" 5 all_gone $APP $UI
    pages=$(pdfinfo "$file" 2>/dev/null | sed -n 's/^Pages: *//p')
    now=$(saved_notes "$file")
    written=new wanted=2
    [ "$(hash "$file")" != "$before" ] || written=old wanted=1
    expect "killed $ms ms into a save: the $written file is whole, with $now of 2 notes" eval '[ "$pages" = 500 ] && [ "$now" = "$wanted" ]'
    launch_app
    if [ "$written" = old ]; then
        back "and the changes are back" "saving-$ms.pdf*"
        look "$file" after
        expect "as they were" same before after
    else
        sleep 1.2
        fact "     tabs: $(paths "$(app_windows)")"
        if ! opened ""; then
            back "the changes are back although the file has them" "saving-$ms.pdf*"
            look "$file" after
            expect "as they were" same before after
        fi
    fi
    forget
done
# a later save in the folder removes the temporary file of a killed one
expect "a killed save leaves nothing but its temporary file" eval '! ls -A "$docs" | grep -vE "^(quick|saving-[0-9a-z]+)\.pdf$|^\.dpdf-[0-9a-f]+\.tmp$"'

# undone to what is saved
file=$docs/undone.pdf
cp "$W/pdfs/links.pdf" "$file"
launch_app "$file"
back "another file is open" undone.pdf
backend apply "$file" edit "$(note 0)" save "$(note 1)" "$(note 2)" undo undo
sleep 1
crash_app
launch_app
sleep 1.5
expect "after undo back to the saved state nothing comes back" opened ""
expect "and nothing is kept" [ "$(folders)" = 0 ]
crash_app

# changes that can't be read at the moment
file=$docs/later.pdf
cp "$W/pdfs/links.pdf" "$file"
launch_app "$file"
back "one more file is open" later.pdf
backend apply "$file" edit "$(note 0)"
sleep 1
look "$file" before
crash_app
chmod 000 "$kept"/*/log
launch_app
back "changes that can't be read now don't come back" later.pdf:failed
sleep 0.5
shot later
crash_app
chmod 600 "$kept"/*/log
launch_app
back "but at a start where they can" "later.pdf*"
look "$file" after
expect "as they were" same before after
forget

# a file that was being written in place, because it has a second name
file=$docs/linked.pdf
backups=$W/state/dpdf/backup
told() { [ "$(DPDF_LOG_LEVEL=warn dpdf qs ipc --pid "$(app_windows | tail -1)" call crashes originals 2>/dev/null)" = "$1" ]; }
mkdir -p "$backups/1"
cp "$W/pdfs/links.pdf" "$backups/1/linked.pdf"
printf %s "$file" >"$backups/1/.path"
head -c 1000 "$W/pdfs/links.pdf" >"$file"
for n in 1 2; do
    launch_app
    wait_until "the message about its original at start $n" 20 told "$backups/1/linked.pdf"
    sleep 0.6
    shot "original-$n"
    [ "$n" = 2 ] || crash_app
done
fact "ok   the message about a save that was cut off comes again after a crash"
pointer m 300 700
pointer c
sleep 0.5
expect "a click next to it doesn't close it" told "$backups/1/linked.pdf"
wtype -k Escape
wait_until "the message to be gone" 5 told ""
wait_until "its note to be deleted" 5 eval '[ ! -e "$backups/1/.path" ]'
crash_app
launch_app
sleep 1
expect "once it was closed it doesn't come back" told ""
expect "and the original is still there" cmp -s "$W/pdfs/links.pdf" "$backups/1/linked.pdf"
crash_app

# such a file gets its original back, while its document is open with changes
leave() { # ID FILE: what a crash leaves that cuts off writing to FILE
    mkdir -p "$backups/$1"
    cp "$W/pdfs/links.pdf" "$backups/$1/${2##*/}"
    printf %s "$2" >"$backups/$1/.path"
}
place() { DPDF_LOG_LEVEL=warn dpdf qs ipc --pid "$(app_windows | tail -1)" call crashes place "$1" 2>/dev/null; }
placed() { [ -n "$(place "$1")" ]; }
at() { pointer m $(place "$1"); }
click() {
    at "$1"
    pointer c
}
narrow() {
    hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
    hyprctl dispatch 'hl.dsp.window.resize({x=420,y=600})' >/dev/null
    hyprctl dispatch 'hl.dsp.window.move({x=0,y=0})' >/dev/null
    sleep 1
}
# whether the file that the file manager got last has this content, as sha256sum prints it for stdin
shown_is() { [ "$(python3 -I -c 'import sys, urllib.parse; sys.stdout.buffer.write(open(urllib.parse.unquote(open(sys.argv[1]).readlines()[-1].strip()[7:]), "rb").read())' "$W/out/shown.txt" | sha256sum)" = "$1" ]; }
nothing_done() { told "$backups/2/linked.pdf" && [ "$(hash "$file")" = "$cut" ]; }
long=$docs/$(printf 'Minutes of the meeting %.0s' $(seq 5)).pdf
printf '#!/bin/sh\nexit 3\n' >"$W/bin/xdg-open"
chmod +x "$W/bin/xdg-open"
rm -rf "$backups"
cp "$W/pdfs/links.pdf" "$file"
ln "$file" "$docs/twin.pdf"
launch_app "$file"
back "a file with two names is open" linked.pdf
backend apply "$file" edit "$(note 0)"
sleep 1
look "$file" before
crash_app
leave 2 "$file"
{ head -c 1000 "$W/pdfs/links.pdf"; echo newer; } >"$file"
cut=$(hash "$file")
launch_app
back "its changes are back" "linked.pdf*"
wait_until "the message about its original" 20 told "$backups/2/linked.pdf"
sleep 1
click kept-show
wait_until "a message that no file manager is there" 5 toasted "$UI" "Couldn't open the folder"
shot original-no-manager
setpriv --pdeathsig TERM python3 -I "$(dirname "$LIB")/filemanager.py" "$W/out/shown.txt" 2>"$W/out/manager.log" &
manager=$!
manages() { gdbus call --session -d org.freedesktop.DBus -o /org/freedesktop/DBus -m org.freedesktop.DBus.NameHasOwner org.freedesktop.FileManager1 | grep -q true; }
wait_until "a file manager" 10 manages
click kept-show
wait_until "it to show the original" 5 grep -qxF "file://$backups/2/linked.pdf" "$W/out/shown.txt"
sleep 1
shot original-tooltip
pointer m 5 5
wtype -k Tab -k Tab
sleep 0.5
shot original-focus
wtype -k Return
shown_twice() { [ "$(grep -cxF "file://$backups/2/linked.pdf" "$W/out/shown.txt")" = 2 ]; }
wait_until "it to show the original again, for the keyboard" 5 shown_twice
expect "the message is still there" nothing_done
leave 3 "$long"
echo newer >"$long"
crash_app
launch_app
back "its changes are back again" "linked.pdf*"
both_told() { told "$backups/2/linked.pdf $1" || told "$1 $backups/2/linked.pdf"; }
wait_until "two messages" 20 both_told "$backups/3/${long##*/}"
sleep 1
at save-restore
pointer c
pointer s 100
pointer c
one_left() { told "$backups/2/linked.pdf" || told "$backups/3/${long##*/}"; }
wait_until "the first message to be gone" 10 one_left
sleep 1
expect "a double click restores only one" one_left
shot original-second
narrow
shot original-second-narrow
replaced=$(told "$backups/2/linked.pdf" && echo newer | sha256sum || echo "$cut  -")
click "Show replaced version"
wait_until "the file manager to show what the first one replaced" 5 shown_is "$replaced"
expect "the second message is still there" one_left
if told "$backups/2/linked.pdf"; then
    wtype -k Return
else
    crash_app
    rm -rf "$backups/3"
    launch_app
fi
wait_until "no message, after Enter" 20 told ""
expect "the file is whole again" cmp -s "$W/pdfs/links.pdf" "$file"
expect "it still has two names" [ "$file" -ef "$docs/twin.pdf" ]
expect "what was in it is kept" eval 'sha256sum "$backups"/*/* | grep -q "^$cut "'
back "the document still has its changes" "linked.pdf*"
look "$file" after
expect "as they were" same before after
expect "and are saved without a question, since the file is what they were made on" backend apply "$file" save
crash_app
rm -rf "$backups" "$kept"

# a failure stays in the message, here in a narrow window and with a long path
leave 4 "$long"
rm -f "$long"
mkdir -p "$long"
launch_app
wait_until "the message with a long path" 20 told "$backups/4/${long##*/}"
narrow
shot original-narrow
click save-restore
sleep 1
shot original-refused
expect "a file whose place is taken isn't restored" told "$backups/4/${long##*/}"
expect "and its original is still there" cmp -s "$W/pdfs/links.pdf" "$backups/4/${long##*/}"
rmdir "$long"
# another window that saves the file
saver=$XDG_RUNTIME_DIR/dpdf.$(id -u).save-$(printf %s "$long" | sha256sum | cut -d' ' -f1).lock
flock "$saver" sleep 8 &
holder=$!
sleep 0.3
before=$(place save-restore)
click save-restore
sleep 1
shot original-restoring
expect "the button keeps its place while it restores" [ "$(place save-restore)" = "$before" ]
wait "$holder"
sleep 1
shot original-busy
not_restored() { told "$backups/4/${long##*/}" && [ ! -e "$long" ]; }
mkdir "$long"
wtype -P Return -s 3500 -p Return &
holder=$!
wait_until "Enter to try again" 3 placed "Something else has the name of this file now. The original is kept here:"
rmdir "$long"
wait "$holder"
expect "but only once while it is held" not_restored
mv "$backups/4/${long##*/}" "$W/moved.pdf"
wtype -k Return
wait_until "the message to say that the original is gone" 5 placed "The original is gone. The file may be damaged."
sleep 0.6
shot original-gone
expect "it has no path" [ -z "$(place kept-show)" ]
mv "$W/moved.pdf" "$backups/4/${long##*/}"
wtype -k Return
sleep 0.5
expect "then Enter does nothing" not_restored
crash_app
launch_app
wait_until "the message at the next start" 20 told "$backups/4/${long##*/}"
narrow
wtype -d 50 minutes -k Return
sleep 0.6
expect "Enter right after typing doesn't restore" not_restored
wtype -k Return
wait_until "the message to be gone after Enter" 10 told ""
expect "a file that is gone is made again" cmp -s "$W/pdfs/links.pdf" "$long"
sleep 0.3
shot original-restored
expect "it replaced nothing that can be shown" [ -z "$(place "Show replaced version")" ]
crash_app
leave 5 "$long"
sleep 0.1
leave 7 "$long" # of a second save that was cut off
echo damaged >"$backups/7/${long##*/}"
echo newer >"$long"
launch_app
wait_until "one message about a file that is there" 20 told "$backups/5/${long##*/}"
sleep 0.6
shot original-later
narrow
shot original-later-narrow
click save-restore
wait_until "a button for what was replaced" 10 placed "Show replaced version"
sleep 0.5
shot original-replaced
click "Show replaced version"
wait_until "the file manager to show it" 5 shown_is "$(echo newer | sha256sum)"
fact "ok   the file manager shows what was replaced"
kill "$manager"
crash_app

# Close with the keyboard, in the dark
echo '{"isLightMode": false}' >"$W/state/dms/session.json"
leave 6 "$long"
echo cut >"$long"
launch_app
wait_until "one more message" 20 told "$backups/6/${long##*/}"
sleep 1
shot original-dark
narrow
wtype -k Tab -k Tab -k Tab
sleep 0.3
shot original-dark-narrow
wtype -k Return
wait_until "Enter to press Close, which has the focus" 5 told ""
sleep 0.5
expect "so nothing is restored" [ "$(cat "$long")" = cut ]
echo '{"isLightMode": true}' >"$W/state/dms/session.json"
crash_app
rm -f "$long" "$docs/twin.pdf"

# two windows
echo '{"openIn": "window"}' >"$W/config/dpdf/config.json"
one=$docs/one.pdf two=$docs/two.pdf
cp "$W/pdfs/links.pdf" "$one"
cp "$W/pdfs/text.pdf" "$two"
launch_app "$one"
back "a window" one.pdf
first=$(app_windows)
launch_app "$two"
two_windows() { [ "$(app_windows | wc -l)" = 2 ]; }
wait_until "a second window" 10 two_windows
back "and a second" two.pdf
second=$(app_windows | grep -vx "$first")
AT=$first backend apply "$one" edit "$(note 0)" "$(note 1)" undo
AT=$second backend apply "$two" edit "$(note 0)" '{"type":"pages.delete","pages":["@1"]}' '{"type":"pages.rotate","pages":["@0"],"by":90}'
sleep 1
AT=$first look "$one" one
AT=$second look "$two" two
note_app
kill -9 $(app_backends "$first") "$first"
wait_until "the first to be gone" 5 all_gone "$first"
crash_app
launch_app
in_one() { opened "one.pdf* two.pdf*" || opened "two.pdf* one.pdf*"; }
wait_until "the changes of two windows to come back in one" 20 in_one
fact "ok   the changes of two windows come back in one"
look "$one" one-after
look "$two" two-after
expect "the first is as it was, with its step to redo" same one one-after
expect "the second too, with its pages" same two two-after
sleep 0.5
shot both
echo '{}' >"$W/config/dpdf/config.json"
forget

# A full disk: a small one of its own, which only the app sees. It lives as long as the process that made it.
file=$docs/full.pdf
cp "$W/pdfs/links.pdf" "$file"
mkdir -p "$kept"
unshare --map-current-user --keep-caps -m sh -c 'mount -t tmpfs -o size=1m,mode=700 tmpfs "$1" && touch "$1/.mounted" && exec sleep 600' sh "$kept" &
disk=$!
inside=/proc/$disk/root$kept
wait_until "a small disk" 5 test -e "$inside/.mounted"
launch_full() {
    DPDF_SHELL_DIR=$W/tree nsenter -t "$disk" -U -m --preserve-credentials setpriv --inh-caps -all --ambient-caps -all dpdf "$@" >>"$W/out/launch.log" 2>&1
    wait_until "the window" 30 app_ready
    note_app
}
fill() { head -c 2m /dev/zero >"$inside/.filler" 2>/dev/null; }
used() { find "$inside" -name log -size +0 | grep -q .; }
launch_full "$file"
back "a file is open with a small disk" full.pdf
backend apply "$file" edit "$(note 0)"
wait_until "it to be on that disk" 5 used
sleep 0.5
look "$file" kept
fill
expect "the disk is full" [ "$(stat -f -c %a "$inside")" = 0 ]
long=$(printf 'x%.0s' $(seq 6000))
backend apply "$file" "$(note 1 | sed "s/note 1/note $long/")"
full_message="The disk is full. Changes can't be kept in case of a crash."
wait_until "the message about it" 5 toasted "$UI" "$full_message"
fact "ok   the window says that the disk is full"
shot full
backend apply "$file" "$(note 2)"
look "$file" before
expect "and editing goes on" [ "$(notes before | wc -w)" = 3 ]
crash_app
launch_full
back "after a crash with a full disk, what was kept is back" "full.pdf*"
look "$file" after
expect "as it was before the disk was full" same kept after
sleep 0.5
shot full-start
backend apply "$file" "$(note 3 | sed "s/note 3/note $long/")"
wait_until "the message again" 5 toasted "$UI" "$full_message"
rm -f "$inside/.filler"
# it isn't tried again before that
sleep 5.5
backend apply "$file" "$(note 4)"
sleep 1
look "$file" before
expect "two more changes" [ "$(notes before | wc -w)" = 3 ]
crash_app
launch_full
back "after a disk that was full for a while it is back" "full.pdf*"
look "$file" after
expect "and nothing is missing" same before after
crash_app
finish
