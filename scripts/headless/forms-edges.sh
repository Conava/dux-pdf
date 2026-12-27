# Forms with values the app wouldn't write like that, keys that belong to a field, and the look of the tint.
# headless-timeout: 900

. "$(dirname "$LIB")/forms-lib.sh"

for f in odd-values colored review fields-and-links; do
    cp "$W/pdfs/$f.pdf" "$docs/$f.pdf"
done

# the screen pixel of a window point
on_screen() {
    hyprctl clients | awk -v x="$1" -v y="$2" -v s="${HEADLESS_SCALE:-1}" \
        '/^\tat:/ { split($2, at, ","); printf "%d %d", (at[1] + x) * s + 0.5, (at[2] + y) * s + 0.5; exit }'
}
tap() {
    local x y w h
    read -r x y w h < <(probe "$@")
    pointer m $(hyprctl clients | awk -v x="$x" -v y="$y" '/^\tat:/ { split($2, at, ","); printf "%d %d", at[1] + x, at[2] + y; exit }')
    pointer c
}

names="limit breaks endings capped letters spaces comb combed number words choice own picks several tick way empty emptyown twins cross notes last"
declare -A before
# the values the file has, before anything is opened
odd_values() {
    form_ready "$docs/odd-values.pdf"
    ask fit page >/dev/null
    soon "the pages" ask_is 1 sharp
    [ ${#before[@]} -gt 0 ] && return
    local name
    for name in $names; do
        before[$name]=$(probe values 1 "$name")
    done
    look odd-values
}
untouched() {
    calm
    expect "$1: nothing to save" is shownDocument.dirty false
    local name now
    for name in $names; do
        now=$(probe values 1 "$name")
        [ "$now" = "${before[$name]}" ] || fail "$1: $name went from ${before[$name]:0:60} to ${now:0:60}"
    done
}


# opening and leaving changes nothing
keeps() {
    odd_values
    # open every kind of field and leave it
    for name in $names; do
        press Tab
        soon "Tab to reach $name" opened "$name"
    done
    press Escape
    untouched "after Tab through every field"

    # Enter and a click elsewhere leave a field too
    for name in limit breaks letters spaces comb combed number words own; do
        into "$name"
        press Return
        soon "$name to close" says "" current
    done
    untouched "after Enter in the single lines"

    # too long already: it can get shorter and can't get longer
    into limit
    press End
    press BackSpace
    expect "a letter can be deleted" says 123456789 text
    press z
    press BackSpace
    expect "and none added" says 12345678 text
    press Escape
    untouched "after Escape"
}

# a chosen key stays with the field
keys() {
    odd_values
    into picks
    press h
    press Down
    expect "H in a list keeps the tool" says select tool
    press Escape
    into several
    press Tab
    soon "the checkbox" opened tick
    press h
    press Tab
    soon "the radio buttons" opened way
    expect "H on a checkbox keeps the tool" says select tool
    press Escape
    into empty
    soon "the menu" eval '[ -n "$(probe menu)" ]'
    press h
    press Escape
    soon "Escape to close the menu" says "" menu
    expect "H in a menu keeps the tool" says select tool
    probe hand 0
    press Escape
}

# going on from a drop-down where nothing is chosen chooses nothing
menus() {
    odd_values
    into empty
    soon "the menu" eval '[ -n "$(probe menu)" ]'
    press Tab
    soon "the menu to close" says "" menu
    press Escape
    untouched "after an empty drop-down and Tab"
    into emptyown
    press Down
    soon "the menu" eval '[ -n "$(probe menu)" ]'
    press Tab SHIFT
    soon "the menu to close" says "" menu
    press Escape
    into choice
    soon "the menu" eval '[ -n "$(probe menu)" ]'
    press Tab
    soon "the menu to close" says "" menu
    press Escape
    untouched "after Tab out of the menus"
}

# Tab goes on where the form ends, also before its first field
ends() {
    odd_values
    into last
    press Escape
    soon "the pages to get the keyboard" says pageView focus
    press Tab
    expect "Tab goes on behind the last field" eval '[ "$(probe focus)" != pageView ]'
    into limit
    press Escape
    soon "the pages to get the keyboard" says pageView focus
    press Tab SHIFT
    expect "Shift+Tab goes on before the first field" eval '[ "$(probe focus)" != pageView ]'
}

# a long text stays in sight while it is typed
long() {
    odd_values
    into notes
    for i in 1 2 3 4 5 6; do
        probe type "line $i"
        press Return
    done
    probe type "the seventh line"
    expect "the cursor stays in the field" says inside cursor
    look long-multiline
    press Home CTRL
    expect "also back at the start" says inside cursor
    press Escape
}

# options with one label, or with the value of another as their label
options() {
    odd_values
    into twins
    press Down
    soon "the menu" eval '[ -n "$(probe menu)" ]'
    press Home
    press Down
    press Return
    soon "the menu to close" says "" menu
    press Return
    calm
    expect "the second of two alike is kept" says '["e2"]' values 1 twins
    into cross
    press Down
    soon "the menu" eval '[ -n "$(probe menu)" ]'
    press Home
    press Return
    soon "the menu to close" says "" menu
    press Return
    calm
    expect "the chosen one, not the one with that value" says '["A"]' values 1 cross
    into cross
    select_all
    press c SHIFT
    press Return
    calm
    expect "a typed label stores its value" says '["B"]' values 1 cross
    into cross
    select_all
    press b SHIFT
    press Return
    calm
    expect "also one that is a value of another" says '["A"]' values 1 cross
}

# the tint colors the page and leaves black text black
# darkest pixel inside the block on the left of a field, and one of its free right part, as "R G B R G B"
colors() {
    local x y w h left top right bottom
    read -r x y w h < <(probe place "field-$1")
    read -r left top < <(on_screen "$x" "$y")
    read -r right bottom < <(on_screen "$(awk "BEGIN { print $x + $w }")" "$(awk "BEGIN { print $y + $h }")")
    grim "$W/pixels.png"
    python3 -I -c 'import sys
from PIL import Image
image = Image.open(sys.argv[1]).convert("RGB")
left, top, right, bottom = map(int, sys.argv[2:])
w, h = right - left, bottom - top
block = image.crop((left + w * 8 // 100, top + h * 35 // 100, left + w * 30 // 100, top + h * 65 // 100))
print(*min(block.getdata(), key=sum), *image.getpixel((left + w * 75 // 100, top + h // 2)))' \
        "$W/pixels.png" "$left" "$top" "$right" "$bottom"
}
# the awk condition on dr dg db (darkest) and r g b (background) of a field
pixels() {
    colors "$1" | awk "{ dr = \$1; dg = \$2; db = \$3; r = \$4; g = \$5; b = \$6; exit !($2) }"
}
painted() {
    wait_until "$2 (now: $(colors "$1"))" 60 pixels "$1" "$3"
    fact "ok   $2: $(colors "$1")"
}
black="dr < 3 && dg < 3 && db < 3"
tinted() {
    painted white "$1: black stays black on white" "$black"
    painted white "$1: white is tinted" "r < 250 && b >= r && r > 150"
    painted yellow "$1: yellow keeps its hue" "$black && b < 3 && r > 150 && g > 150"
    painted red "$1: red keeps its hue" "$black && g < 3 && b < 3 && r > 150"
    painted blue "$1: blue keeps its hue" "$black && b > g && g > r"
}
# the tint colors the page and leaves black text black
tint() {
    form_ready "$docs/colored.pdf"
    pointer m 5 5
    tinted "light"
    look colored-light
    theme false
    tinted "dark"
    theme true
}

# Tab leaves a reply
reply() {
    open_file "$docs/review.pdf"
    soon "the page" ask_is 1 sharp
    tap onPage 140 137
    there() { [ -n "$(probe place replyField)" ]; }
    soon "the card" there
    click replyField
    press a
    press b
    soon "the reply to be typed" says ab focused
    press Tab
    soon "Tab to leave the reply" eval '[ "$(probe focused)" != ab ]'
    expect "without typing a tab" says ab reply
    press Tab SHIFT
    soon "Shift+Tab to come back" says ab focused
}

# a machine without a graphics card draws in software, the tint too
software() {
    stop "$APP"
    sed -i '1i //@ pragma Env LIBGL_ALWAYS_SOFTWARE=1' "$W/tree/shell.qml"
    start_app
    form_ready "$docs/colored.pdf"
    pointer m 5 5
    tinted "drawn in software"
}

# only the place of a field takes the pointer from the links and the text
links() {
    form_ready "$docs/fields-and-links.pdf"
    ask fit page >/dev/null
    soon "the page" ask_is 1 sharp
    # moves onto a point of the page, twice, since the first move only brings the pointer there
    over() {
        local x y w h
        read -r x y w h < <(probe onPage "$1" "$2")
        x=$(hyprctl clients | awk -v x="$x" '/^\tat:/ { split($2, at, ","); printf "%d", at[1] + x; exit }')
        y=$(hyprctl clients | awk -v y="$y" '/^\tat:/ { split($2, at, ","); printf "%d", at[2] + y; exit }')
        pointer m $((x + 1)) "$y"
        pointer m "$x" "$y"
    }
    over 110 177
    expect "a hand over a link" says 13 shape
    over 70 179
    over 75 179
    expect "the hand is still there" says 13 shape
    over 70 34
    expect "a text cursor over text" says 4 shape
    over 160 332
    expect "a field with a label shows it" says "Set by the office" label
}

# nothing warns when the window ends
closing() {
    stop "$APP"
    start_app
    form_ready "$docs/colored.pdf"
    kill -9 "$APP"
    soon "the window to end" eval '! kill -0 "$UI"'
    save_ui_log
    expect "no warnings when the window ends" eval '! grep -q "Unable to assign" "$W/out/ui.log"'
}

parts="keeps keys menus ends long options tint reply links software closing"
for part in $parts; do
    "$part"
done
finish
