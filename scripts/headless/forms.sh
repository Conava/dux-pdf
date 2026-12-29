# Filling in forms, with the keyboard and the pointer. Every step waits for a state; screenshots are for the look.
# headless-timeout: 900

. "$(dirname "$LIB")/forms-lib.sh"

form=$docs/questions.pdf
form_ready "$form"
look form-light
expect "each field has an accessible name" says "Your name|$(probe accessible field-name | cut -d'|' -f2)" accessible field-name

press Tab
expect "Tab opens the first field" says "name 1" current
expect "its editor lies on it" fits name
types Ada
expect "what is typed" says Ada text
press Tab
expect "Tab goes on to the field of several lines" says "story 1" current
types one
press Return
types two
expect "Enter is a line break there" says "onetwo" text
expect "the name went in" says '["Ada"]' values 1 name
look multiline
press Tab
expect "then the comb" says "code 1" current
types 12345678
expect "which takes six letters" says 123456 text
look comb
press Tab
expect "then the checkbox" says "ticked 1" current
press space
expect "Space ticks it" says '["Yes"]' values 1 ticked
press space
expect "and clears it" says '[]' values 1 ticked
press space
expect "and ticks it again" says '["Yes"]' values 1 ticked
drawn
look checkbox-focus
press Tab
press space
press Tab
expect "a group of radio buttons is one stop" says "way 1" current
press Right
expect "an arrow chooses the next button" says '["train"]' values 1 way
press Tab
expect "then the drop-down" says "color 1" current
press space
menu_open() { [ -n "$(probe menu)" ]; }
soon "its menu" menu_open
# nothing is chosen yet, so the first press goes to the first choice
press Down
press Down
look menu
press Return
expect "Enter chooses" says '["g"]' values 1 color
expect "and the menu is gone" says "" menu
press Tab
expect "then the drop-down that takes text" says "town 1" current
types Bonn
press Tab
expect "then the list" says "sizes 1" current
list_ready() { [ -n "$(probe place fieldEditor)" ]; }
soon "the list" list_ready
press space
press Down
press space
expect "Space chooses several" says '["S","M"]' values 1 sizes
look list
press Tab
expect "a field that can't be changed is passed over, on to page 2" says "name 2" current
expect "which shows the name" says Ada text
expect "its editor lies on it" fits name
press Tab
expect "and page 3" says "name 3" current
look page-three
press Tab
expect "at the end Tab stays" says "name 3" current
press Tab SHIFT
press Tab SHIFT
expect "Shift+Tab goes back to page 1" says "sizes 1" current
press Escape
expect "Escape leaves the field" says "" current
drawn
look filled

probe run fitPage
soon "the whole page" ask_is 1 sharp
look filled-page

# what is dropped, and what a click beside does
probe run fitWidth
soon "the width again" ask_is 1 sharp
ask scrollTo 1
soon "page 1 again" ask_is 1 sharp
click field-name
expect "a click opens a field" says "name 1" current
types X
press Escape
expect "Escape drops what was typed" says '["Ada"]' values 1 name
into name
select_all
types Grace
click field-story
expect "a click in another field stores the first" says '["Grace"]' values 1 name
expect "and opens the other" says "story 1" current
click field-name
click field-bare
expect "a click on a checkbox toggles it" says '[]' values 1 bare
press Escape
drawn

# right to left, and a script of its own
into name
select_all
probe type "שלום עולם"
expect "right-to-left text is typed" says "שלום עולם" text
look rtl-typing
press Return
expect "Enter stores and leaves" says "" current
drawn
look rtl-drawn

# a filled comb opened again, its drawn lines stay
into code
look comb-again
press Escape

# every zoom, and the editor on its field
for zoom in 50 100 175 300; do
    ask zoom "$zoom"
    soon "zoom $zoom" ask_is 1 sharp
    ask scrollTo 1
    soon "page 1 at $zoom %" ask_is 1 sharp
    click field-name
    expect "open at $zoom %" says "name 1" current
    expect "the editor lies on the field at $zoom %" fits name
    look "zoom-$zoom"
    press Escape
done
# a field too small to type in grows while it is open
ask zoom 25
soon "zoom 25" ask_is 1 sharp
ask scrollTo 1
soon "page 1 at 25 %" ask_is 1 sharp
into name
grown() { ! fits name; }
expect "a field too small to type in grows" grown
look zoom-25
press Escape
ask fit width
soon "the width again" ask_is 1 sharp

# saving with a field open
into name
select_all
types Kurt
press S CTRL
soon "the save" is shownDocument.dirty false
expect "saving takes what is being typed" says '["Kurt"]' values 1 name
probe run close
soon "the closed tab" is shownDocument null
form_ready "$form"
expect "and it is in the file" says '["Kurt"]' values 1 name
expect "as are the choices" says '["S","M"]' values 1 sizes
expect "and the town" says '["Bonn"]' values 1 town
echo "print-pages=all" >"$W/chosen"
press P CTRL
expect "printing hands the portal a file" test -f "$W/out/printed-1.pdf"
pdftoppm -r 72 -png -f 1 -l 1 -singlefile "$W/out/printed-1.pdf" "$W/out/printed"
pdftoppm -r 72 -png -f 1 -l 1 -singlefile "$form" "$W/out/saved"

# undo and redo, a toolbar step while a field is open
into name
select_all
types Zed
probe run undo
expect "undo first stores what is typed, then takes it back" says '["Kurt"]' values 1 name
expect "and closes the field" says "" current
probe run redo
expect "redo brings it back" says '["Zed"]' values 1 name
drawn

# the other tools
probe hand 1
click field-name
expect "the hand tool opens no field" says "" current
probe hand 0
probe run edit
soon "edit mode" is shownDocument.editing true
click field-name
expect "in edit mode the select tool fills in" says "name 1" current
press Escape
look edit-mode
probe run edit
soon "browse mode" is shownDocument.editing false

# the pages' own pictures have no tint
probe run sidebar
look sidebar

# a crash while a field is being typed in. What is kept is encrypted, so only its presence can be seen: no draft
# before, and the word goes in as one piece.
drafted() { [ -n "$(find "$W/state/dpdf/recovery" -name draft 2>/dev/null)" ]; }
undrafted() { ! drafted; }
into name
select_all
expect "nothing unfinished is on disk" undrafted
probe type "Lost"
expect "typed text is kept for a crash" drafted
crash_app
launch_app
soon "the tab to come back" is shownDocument.ready true
soon "the fields" test -n "$(probe fields 1)"
expect "and is back after it" says '["Lost"]' values 1 name
look recovered
probe run save
soon "saved" is shownDocument.dirty false
press W CTRL

# many choices, at the window's edge
form_ready "$docs/choices.pdf"
ask fit page
soon "the whole page" ask_is 1 sharp
click field-town
menu_holds() { [[ $(probe menu) == "inside 5000 "* ]]; }
expect "a menu of thousands of choices stays in the window" menu_holds
fact "     rows built: $(probe menu | cut -d' ' -f3)"
press End
look menu-edge
press Return
expect "the last choice" says '["Entry 05000"]' values 1 town
into code
soon "the list" list_ready
types entry
press Escape
expect "a list of thousands closes" says "" current
probe run save
soon "saved" is shownDocument.dirty false
press W CTRL

# totals, and the bar that says what isn't calculated
form_ready "$docs/invoice.pdf"
expect "the bar about what isn't calculated" says "Some fields in this form aren't calculated here. Type their values yourself." bar
into price.1
types 2,5
press Tab
types 4
press Tab
expect "the totals are calculated" says '["10"]' values 1 net
drawn
look invoice
probe dismissBar
expect "the bar goes away" says "" bar
open_file "$docs/form.pdf"
soon "the other form" is shownDocument.form '"fields"'
press 1 ALT
soon "the invoice again" is shownDocument.path "\"$docs/invoice.pdf\""
expect "and stays away for this document" says "" bar

# turned and cropped pages
press 2 ALT
soon "the form" is shownDocument.path "\"$docs/form.pdf\""
ask fit page
soon "the whole page" ask_is 1 sharp
ask scrollTo 2
soon "page 2" says 1 fields 2
into turned
expect "a turned field opens" says "turned 2" current
expect "its editor lies on it" fits turned
types !
look turned
press Escape
ask scrollTo 3
soon "page 3" says 1 fields 3
into cropped
expect "a field on a cropped page" says "cropped 3" current
expect "its editor lies on it" fits cropped
look cropped
press Escape

# only filling in is allowed
form_ready "$docs/questions-restricted.pdf"
press Tab
types Only
press Return
expect "a protected form can be filled in" says '["Only"]' values 1 name
expect "and undone" is shownDocument.canUndo true
probe run edit
expect "but not edited" says "This document is restricted" dialog
press Escape
soon "no dialog" says "" dialog

# a signed file asks first
form_ready "$docs/questions-signed.pdf"
press Tab
types No
press Return
asks() { [ -n "$(probe dialog)" ]; }
expect "a signed file asks" asks
look signed
press Escape
expect "no leaves the field as it was" says '[]' values 1 name
expect "and the document" is shownDocument.dirty false

# Adobe's own format
open_file "$docs/adobe-form.pdf"
expect "the bar for a form only Adobe's reader shows" says "This form needs Adobe Reader. It can't be filled in here." bar
look adobe

# a form's own buttons
echo "" >"$W/chosen"
form_ready "$docs/buttons.pdf"
ask fit page
soon "the whole page" ask_is 1 sharp
expect "a button that does something is one for a screen reader" says "save|43" accessible field-save
click field-script
calm
expect "a button with a script does nothing" is shownDocument.dirty false
expect "and shows no hand" says "" fieldShape
click field-save
expect "a button that saves shows the pointing hand" says 13 fieldShape
expect "and asks where to save" grep -q "^save buttons" "$W/out/dialogs.log"
echo "print-pages=all" >"$W/chosen"
printed=$(grep -c "^printed " "$W/out/dialogs.log")
prints() { [ "$(grep -c "^printed " "$W/out/dialogs.log")" -gt "$printed" ]; }
click field-print
expect "a button that prints hands the portal a file" prints
into name
select_all
types Ada
click field-reset
expect "a button that resets puts the default back" says '["Default name"]' values 1 name
expect "also of a checkbox" says '["Yes"]' values 1 agree
expect "and calculates again" says '["30"]' values 1 total
drawn
look buttons-reset
probe run undo
expect "one undo brings all of it back" says '["Ada"]' values 1 name
expect "the checkbox too" says '[]' values 1 agree
drawn
probe run save
soon "saved" is shownDocument.dirty false
press W CTRL

# saving while typing leaves the cursor where it was
crash_app
rm -rf "$W/state/dpdf/recovery"
start_app
cp "$W/pdfs/questions.pdf" "$docs/typing.pdf"
form_ready "$docs/typing.pdf"
ask fit page
into name
types Jane
press Left
sum() { sha256sum <"$docs/typing.pdf"; }
written() { [ "$(sum)" != "$before" ]; }
before=$(sum)
press s CTRL
soon "the file to be written" written
calm
expect "the field keeps the keyboard" says "name 1" current
types s
expect "and the cursor its place" says Janse text
asked=$(wc -l <"$W/out/dialogs.log")
echo "" >"$W/chosen"
press s "CTRL SHIFT"
more() { [ "$(wc -l <"$W/out/dialogs.log")" -gt "$asked" ]; }
soon "the file dialog" more
calm
types a
expect "also after Save as is canceled" says Jansae text
chmod 400 "$docs/typing.pdf"
chmod 500 "$docs"
press s CTRL
there() { [ -n "$(probe place save-cancel)" ]; }
expect "a save that fails asks" there
click save-cancel
chmod 700 "$docs"
chmod 600 "$docs/typing.pdf"
expect "after which the field has the keyboard again" says 1 keyboard
types x
expect "where it was" says Jansaxe text
press Tab
expect "and Tab goes on to the next field" says "story 1" current
expect "with all that was typed" says '["Jansaxe"]' values 1 name
before=$(sum)
press s CTRL
soon "the file to be written again" written
calm

# Tab right after choosing from a drop-down
cp "$W/pdfs/buttons.pdf" "$docs/choose.pdf"
form_ready "$docs/choose.pdf"
ask fit page
into color
there() { [ -n "$(probe menu)" ]; }
expect "the choices open" there
press Down
press Return
press Tab
expect "Tab right after choosing goes to the next field" says "sizes 1" current
press Down
press s CTRL
calm
soon "saved" is shownDocument.dirty false
expect "saving in a list says no more than that" says Saved toast

# a text that was refused isn't forgotten when saving and then leaving
cp "$W/pdfs/questions.pdf" "$docs/refused.pdf"
form_ready "$docs/refused.pdf"
ask fit page
into name
odd=$'\U0010FFFD'
probe type "$odd"
press s CTRL
expect "a character no font has is refused, and the save says so" says "An unfinished change isn't in the file" toast
press Tab
soon "the next field" says "story 1" current
calm
expect "and the text is still there" says "[\"$odd\"]" values 1 name

# marks that were never applied are said after saving and when printing
cp "$W/pdfs/form.pdf" "$docs/marked.pdf"
form_ready "$docs/marked.pdf"
ask fit page
press e CTRL
click tool-redact
# onto a blank part of the page
read -r x y < <(hyprctl clients | awk '/^\tat:/ { split($2, at, ","); print at[1] + 1100, at[2] + 900; exit }')
pointer m "$x" "$y"
pointer d
for step in 1 2 3 4 5 6; do pointer m $((x + 20 * step)) $((y + 3 * step)); done
pointer u
soon "the mark" is shownDocument.canUndo true
press s CTRL
expect "saving says that the text is still there" says "Saved. Marked text isn't removed until Apply." toast
echo "a=b" >"$W/chosen"
press p CTRL
expect "and so does printing" says "Marked text isn't removed until Apply." toast

# dark: the pages stay white, the tint the same
crash_app
rm -rf "$W/state/dpdf/recovery"
theme false
start_app
cp "$W/pdfs/questions.pdf" "$docs/dark.pdf"
form_ready "$docs/dark.pdf"
press Tab
types Dark
press Tab
look dark
mkdir -p "$W/config/dpdf"
echo '{"theme":"dark","colorSource":"preset","preset":"monochrome"}' >"$W/config/dpdf/config.json"
soon "the other colors" says 1 faint
drawn
look dark-monochrome
finish
