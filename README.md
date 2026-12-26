<div align="center">
  <img src="assets/dev.duxlabs.pdf.svg" alt="" width="120">

# Dux PDF

A PDF viewer and light editor for Linux in the look of [Dux Shell](https://github.com/duxlabs-dev/dux-shell)

</div>

It takes the shell's colors, fonts, corners and motion, and works without the shell. Each of these can also be set for this app alone. The launcher shows it as "PDF Viewer", the command is `dpdf`.

- **Read:** tabs, continuous scroll, search, links, thumbnails, table of contents and a list of comments
- **Annotate:** highlight, underline, strikeout, notes, freehand drawing and text boxes, with undo and redo
- **Pages:** reorder, rotate, delete and insert pages, also from images and other PDFs, or start a new document
- **Properties:** title, author, subject and keywords

A document opens in browse mode. There, only highlighting a selection and editing or deleting a single annotation change it. Everything else needs edit mode (Ctrl+E). Before a change breaks a digital signature, the app asks.

Unsaved changes come back at the next start after a crash, including what you were typing or drawing. Those of a PDF with a password are kept encrypted, and its tab asks for the password first.

## Build and run

You need Go 1.27.3 or newer, git, make and [dux-qt-runtime](https://github.com/duxlabs-dev/dux-qt-runtime) (`dux-qt-runtime`, on Debian and Ubuntu `libdux-qt-runtime0`). The open and save dialogs come from the desktop portal. Text boxes use the installed fonts.

```sh
git clone --recurse-submodules https://github.com/Conava/dux-pdf.git
cd dux-pdf
make
sudo make install
```

`sudo make uninstall` removes it. Installing doesn't make it the default PDF app.

Without the dux-qt-runtime package, `make QTRUNTIME=1` builds the runtime from the submodule and embeds it. That needs CMake, Ninja and the runtime's [build dependencies](https://github.com/duxlabs-dev/dux-qt-runtime/blob/master/BUILD.md).

## Command line

```sh
dpdf                      # show the window used last, start the app if needed
dpdf paper.pdf other.pdf  # open files, in tabs or windows
dpdf --new                # start a new document
dpdf run -d               # run in the background
dpdf restart              # restart, after asking about unsaved changes
dpdf kill                 # close every window, after asking about unsaved changes
dpdf kill --force         # end the app at once, unsaved changes come back at the next start
dpdf ipc describe         # list the methods for scripts
```

Files open in a tab of the window used last, or each in a new window if the settings say so. A file that is already open comes to the front.

## Keyboard shortcuts

| Keys | Action |
|---|---|
| Ctrl+O, Ctrl+N, Ctrl+W | Open, new document, close tab |
| Ctrl+S, Ctrl+Shift+S | Save, save as |
| Ctrl+Q, Ctrl+comma | Close the window, settings |
| Ctrl+Tab, Ctrl+Shift+Tab, Alt+1 to Alt+9 | Next tab, previous tab, go to tab |
| Ctrl+E | Switch between browse and edit mode |
| Ctrl+F, F3, Shift+F3 | Search, next match, previous match |
| Ctrl++ or Ctrl+=, Ctrl+-, Ctrl+wheel | Zoom |
| Ctrl+0, Ctrl+1, Ctrl+2 | 100 %, fit width, fit page |
| Ctrl+L, Left, Right | Go to page, previous page, next page |
| V, H | Select tool, hand tool |
| Ctrl+Z, Ctrl+Shift+Z or Ctrl+Y | Undo, redo |
| Alt+Enter | Properties |
| F9, F11 | Sidebar, full screen |

Arrows move a selected annotation, Enter edits it and Delete removes it. In the page grid, Space marks a page, Shift with the arrows marks a range, Alt with the arrows moves pages and Delete removes them.

## Known limits

- Tabs without unsaved changes are not restored after a crash.
- From its first change until it is closed, a PDF has a copy in `~/.local/state/dpdf/recovery` that can take as much space as the file itself.
- On GNOME and KDE a window may not come to the front when a file opens in it.
- Text boxes can't use color fonts (COLR, SVG) and some CFF2 fonts. Without another font for a character, it is refused.
- Page labels don't move with their pages. Pages from another PDF lose their internal links, form fields, tags and outline entries.
- Printing, form filling, replies to comments and compression are missing so far. Signing, redaction and OCR are not planned.

## Development

`core/` is the Go backend and command line, `quickshell/` the QML interface. They talk over a unix socket. PDFium runs as WebAssembly in [wazero](https://wazero.io), so the build needs no C compiler. The shared widgets are the submodule `dux-qml-common`.

`make run` loads `quickshell/` from the repository with hot reload, after asking open windows to close. `make run FILE=paper.pdf` also opens a file.

`make check` runs what CI runs: linters, tests, the race detector and the build. It also needs Node, Python 3, `dbus-daemon`, a C compiler, `qs` from Quickshell and the Qt 6 tools `qmllint` and `qmlformat`. Some tests are skipped without Poppler and the Noto fonts.

`make headless SCENARIO=scripts/headless/reading.sh` runs the real app in a nested Hyprland with its own home directory and writes screenshots and logs to a temporary folder. It needs Hyprland, KWin, grim, `dbus-run-session`, gcc, the Wayland client library, `wayland-scanner` and Python 3. Some scenarios also need wtype, ImageMagick, Poppler, Pillow, dbus-python, PyGObject and GTK 4.

## License

MIT, see [LICENSE](LICENSE). [THIRD_PARTY_LICENSES](THIRD_PARTY_LICENSES) has the licenses of everything built into the binary.
