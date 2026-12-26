# The app killed at bad moments: right after a change, during a save, with two windows and on a full disk.
# headless-timeout: 240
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
    property IpcHandler handler: IpcHandler {
        target: "crashes"

        // each open file, a * for unsaved changes, other stages than ready by name
        function tabs(): string {
            return Documents.tabs.map(tab => tab.path.replace(/.*\//, "") + (tab.dirty ? "*" : "") + (tab.ready ? "" : ":" + tab.stage)).join(" ");
        }
        function toast(): string {
            return ToastService.active ? ToastService.message : "";
        }
    }
}
Q
stop "$APP"
trap 'shot end 2>/dev/null; cleanup; kill "${disk:-}" 2>/dev/null' EXIT
sed -i '$d' "$W/tree/shell.qml"
printf '\n    CrashesProbe {}\n}\n' >>"$W/tree/shell.qml"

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
