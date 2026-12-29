# Fields for one character each, the look of a form's buttons while they are pressed, and the labels of fields.
# headless-timeout: 900

. "$(dirname "$LIB")/forms-lib.sh"

cp "$W/pdfs/boxes.pdf" "$docs/boxes.pdf"
phone="p1 p2 p3 p4 p5 p6"

# wtype's keyboard sends the keys at once, faster than anyone types
backspaces() {
    local i keys=()
    for ((i = 0; i < $1; i++)); do keys+=(-k "${2:-BackSpace}"); done
    wtype "${keys[@]}"
}
fresh() {
    form_ready "$docs/boxes.pdf"
    ask fit "${1:-page}" >/dev/null
    ask scrollTo 1 >/dev/null
    soon "the pages to rest" says 1 rests
    soon "the pages" ask_is 1 sharp
}

# typing goes on by itself, and loses nothing
typing() {
    fresh
    into p1
    wtype 0301
    expect "each digit goes into a field of its own" says 0301.. letters 1 "$phone"
    expect "and the next one is open" says "p5 1" current
    look boxes-typing
    wtype 22Grace
    expect "the last one goes on like Tab, and longer fields take it all" says "Grace" text
    expect "in the field that follows" says "name 1" current
    expect "all digits are there" says 030122 letters 1 "$phone"
    into n1
    wtype 123
    expect "a field with one box is one of them, and a checkbox comes next" says "tick 1" current
    expect "and gets no letter" says 123 letters 1 "n1 n2 n3"
    drawn
    look boxes-filled

    # a second time over what is there, with the same digits among them
    into p1
    press Tab
    press Tab SHIFT
    soon "the first field again" says 1 whole
    wtype 0319
    expect "typing over filled fields replaces them, also with the same digit" says 031922 letters 1 "$phone"
    expect "and goes on" says "p5 1" current
    into p2
    press End
    wtype 8
    calm
    expect "a full field that takes no more keeps the keyboard" says "p2 1" current
    expect "and what it has" says 031922 letters 1 "$phone"
    press Escape
}

# Backspace and Delete go through a row and stop at anything else
erasing() {
    into p6
    press End
    backspaces 1
    expect "Backspace erases the digit of its own field first" says 03192. letters 1 "$phone"
    expect "and stays there" says "p6 1" current
    backspaces 2
    expect "then the ones before" says 031... letters 1 "$phone"
    expect "one with each press" says "p4 1" current
    wtype 7
    expect "a digit goes where the last one was erased" says 0317.. letters 1 "$phone"
    backspaces 9
    expect "held, it clears the number" says ...... letters 1 "$phone"
    expect "and stops at its start" says "p1 1" current
    wtype 123456
    soon "the field after it" says "name 1" current
    press Home
    backspaces 3
    calm
    expect "a longer field doesn't erase the fields before it" says 123456 letters 1 "$phone"
    expect "and keeps the keyboard" says "name 1" current
    into p2
    press Home
    backspaces 1
    expect "Backspace before the digit erases the one before" says .23456 letters 1 "$phone"
    into p1
    backspaces 3 Delete
    expect "Delete goes the other way" says ....56 letters 1 "$phone"
    expect "with the keyboard" says "p4 1" current
    into p6
    backspaces 4 Delete
    calm
    expect "and stops before a longer field" says '["Grace"]' values 1 name
    expect "in the last of the row" says "p6 1" current
    into r1
    backspaces 3
    calm
    expect "a field that holds more all the same is left alone" says '["ab"]' values 1 odd
    expect "from the one after it" says "r1 1" current
    press Escape
    drawn
    look boxes-erased
}

# the field that a digit was typed into has lost the keyboard, so undo is for the document, and brings it back there
undoing() {
    local before text
    fresh
    before=$(probe values 1 name)
    into p6
    press End
    backspaces 7
    soon "an empty row" says ...... letters 1 "$phone"
    into p1
    wtype 129
    press z CTRL
    expect "Ctrl+Z right after a digit takes it back" says 12.... letters 1 "$phone"
    expect "and goes back to its field" says "p3 1" current
    wtype 3h
    expect "where the right one is typed" says 123h.. letters 1 "$phone"
    expect "and no letter is taken for a shortcut" says select tool
    wtype -M ctrl -k z -k z -m ctrl 78
    expect "two at once take back one each, and nothing typed meanwhile is lost" says 1278.. letters 1 "$phone"
    expect "with the keyboard after them" says "p5 1" current
    press z CTRL
    press z CTRL
    press z CTRL
    expect "also one after another" says 1..... letters 1 "$phone"
    expect "back to the last of them" says "p2 1" current
    press z "CTRL SHIFT"
    expect "redo brings one back" says 12.... letters 1 "$phone"
    expect "with the keyboard" says "p2 1" current
    press y CTRL
    expect "as does Ctrl+Y" says 127... letters 1 "$phone"
    expect "with the keyboard as well" says "p3 1" current
    press Tab
    wtype 456
    expect "a longer field follows the row" says "name 1" current
    press z CTRL
    expect "from where Ctrl+Z takes back the last digit" says 12745. letters 1 "$phone"
    expect "and goes back to it" says "p6 1" current
    wtype 6xy
    calm
    expect "text in the longer field" says xy text
    press z CTRL
    calm
    expect "is undone there" says "$before" values 1 name
    expect "which keeps the keyboard" says "name 1" current
    expect "and nothing else is" says 127456 letters 1 "$phone"
    into s1
    wtype 1
    soon "the field of several lines" says "lines 1" current
    press z CTRL
    expect "it works from a field of several lines" says . letters 1 s1
    expect "with the keyboard back" says "s1 1" current
    into name
    press End
    before=$(probe values 1 name)
    text=$(probe text)
    wtype llo
    into lines
    press z CTRL
    expect "text of a longer field is taken back from another one" says "$before" values 1 name
    expect "and the keyboard goes back to it" says "name 1" current
    wtype h
    expect "behind what it had, and the letter is no shortcut" says "${text}h" text
    expect "for the hand tool" says select tool
    press z CTRL
    press Return
    into tick
    into lines
    press z CTRL
    expect "without a change of text" says "[]" values 1 tick
    expect "the open field keeps the keyboard" says "lines 1" current
    wtype h
    expect "for the next letter" says h text
    expect "and the tool stays" says select tool
    press z CTRL
    press Return
    into n3
    press End
    backspaces 4
    soon "the other row to be empty" says ... letters 1 "n1 n2 n3"
    press Return
    soon "the first of it to close" says "" current
    into n1
    wtype 123
    soon "the checkbox" says "tick 1" current
    press z CTRL
    expect "and from a checkbox" says 12. letters 1 "n1 n2 n3"
    expect "with the keyboard back too" says "n3 1" current
    press Escape
    probe run undo
    expect "an undo without an open field" says 1.. letters 1 "n1 n2 n3"
    calm
    expect "opens none" says "" current
    # the change is out of view
    ask scrollTo 2
    soon "page 2" says 1 rests
    into e1
    press z CTRL
    expect "a digit on another page is taken back" in_view n1
    expect "which is the first one" says ... letters 1 "n1 n2 n3"
    expect "and its field has the keyboard" says "n1 1" current
    press Escape
}

in_view() {
    probe place "field-$1" | awk -v h="$(probe get height)" '{ exit !($2 > 0 && $2 + $4 < h) }'
}

# the next page isn't there yet when its first letter comes
pages() {
    local width
    for width in page width; do
        fresh "$width"
        # the row at the end of the page may be out of view
        into r1
        press Tab
        soon "the row at the end" says "z1 1" current
        soon "the pages to rest" says 1 rests
        wtype 1234Hello
        expect "typing goes on to the next page at fit $width" says "after 2" current
        expect "and loses nothing on the way" says Hello text
        # at fit width page 1 is too far away to be kept
        [ "$width" = width ] || expect "on neither page" says 12 letters 1 "z1 z2"
        expect "nor there" says 34 letters 2 "a1 a2"
        soon "the pages to rest" says 1 rests
        expect "the field is in view" in_view after
        look "boxes-page-two-$width"
        into a2
        press End
        backspaces 2
        expect "and Backspace there clears its fields" says .. letters 2 "a1 a2"
        backspaces 1
        soon "the page before" says "z2 1" current
        expect "and goes back as well" says 1. letters 1 "z1 z2"
        soon "the pages to rest" says 1 rests
        press Escape
        into z1
        select_all
        backspaces 1
        press Escape
        drawn
    done
    ask fit page
    ask scrollTo 2
    soon "page 2" says 1 rests
    into e1
    wtype 56
    calm
    expect "the last field of the form keeps the keyboard" says "e1 2" current
    expect "and its first letter" says 5 letters 2 e1
    backspaces 1
    expect "which can still be erased" says . letters 2 e1
    press Escape
}

# red, green and blue of a point near the left end of a button, where it has no text
shade() {
    local x y w h
    read -r x y w h < <(probe place "field-$1")
    grim "$W/pixels.png"
    python3 -I -c 'import sys
from PIL import Image
scale = float(sys.argv[2])
print(*Image.open(sys.argv[1]).convert("RGB").getpixel((round(float(sys.argv[3]) * scale), round(float(sys.argv[4]) * scale))))' \
        "$W/pixels.png" "${HEADLESS_SCALE:-1}" \
        "$(hyprctl clients | awk -v x="$x" -v w="$w" '/^\tat:/ { split($2, at, ","); print at[1] + x + w * 0.06; exit }')" \
        "$(hyprctl clients | awk -v y="$y" -v h="$h" -v up="${2:-0.5}" '/^\tat:/ { split($2, at, ","); print at[2] + y + h * up; exit }')"
}
# whether two shades are at least 24 of 255 apart in one color
apart() { awk -v a="$1" -v b="$2" 'BEGIN { split(a, p); split(b, q); for (i = 1; i <= 3; i++) { d = p[i] - q[i]; if (d < 0) d = -d; if (d > most) most = d } exit !(most >= 24) }'; }
differs() { apart "$(shade "$1" "$2")" "$3"; }
same() { ! differs "$@"; }
# the pointer onto a button, without a press
onto() {
    local x y w h
    read -r x y w h < <(probe place "field-$1")
    pointer m $(hyprctl clients | awk -v x="$x" -v y="$y" -v w="$w" -v h="$h" '/^\tat:/ { split($2, at, ","); printf "%d %d", at[1] + x + w / 2, at[2] + y + h / 2; exit }')
}

pressing() {
    local name inside edge
    for name in clear save print; do
        onto "$name"
        soon "the pointer on $name" says "What $name does" label
        inside=$(shade "$name")
        edge=$(shade "$name" -0.06)
        pointer d
        # the ring lies on the paper beside it, so it shows with a button of any color
        expect "$1: a pressed button has a ring: $name" differs "$name" -0.06 "$edge"
        [ "$name" = print ] || expect "$1: and is colored: $name" differs "$name" 0.5 "$inside"
        look "pressed-$name-$1"
        pointer m 5 5
        expect "$1: not while the pointer is beside it: $name" same "$name" -0.06 "$edge"
        pointer u
        calm
    done
    expect "$1: letting go beside a button does nothing" is shownDocument.dirty "$2"
}

buttons() {
    fresh
    into p1
    wtype 12
    press Escape
    calm
    pressing light true
    # onto another one: neither does anything
    onto clear
    pointer d
    onto save
    pointer u
    calm
    expect "a press that ends on another button is no click" is shownDocument.dirty true
    [ ! -s "$W/out/dialogs.log" ] || fail "a press that ended on another button asked where to save"

    probe watch clear
    onto clear
    soon "the pointer on it" says "What clear does" label
    pointer d
    pointer u
    expect "a click still resets" says .. letters 1 "p1 p2"
    # a wait, so it can only be longer on a slow machine
    seen() { [ "$(probe pressedFor)" -ge 100 ]; }
    expect "and is seen even when it is short" seen
    calm
}

labels() {
    fresh
    pointer m 5 5
    probe watch clear
    onto clear
    expect "a label waits as long as every tooltip" says 1 labelWaited
    look label
    probe watch print
    onto print
    expect "also right after another one" says 1 labelWaited
    probe watch clear
    onto clear
    onto save
    expect "and while the one before is still waiting" says 1 labelWaited
    expect "it is the label of the button" says "What save does" label
}

# dark, and without motion
dark() {
    crash_app
    rm -rf "$W/state/dpdf/recovery"
    theme false
    mkdir -p "$W/config/dpdf"
    echo '{"reduceMotion": true}' >"$W/config/dpdf/config.json"
    start_app
    fresh
    into p1
    wtype 12
    press Escape
    calm
    pressing dark true
    probe watch clear
    onto clear
    soon "the pointer on it" says "What clear does" label
    pointer d
    pointer u
    expect "without motion a short click is seen too" seen
}

parts="typing erasing undoing pages buttons labels dark"
for part in $parts; do
    "$part"
done
finish
