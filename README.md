<div align="center">
  <img src="assets/dev.duxlabs.pdf.svg" alt="" width="120">

# Dux PDF

A PDF viewer and light editor for Linux in the look of [Dux Shell](https://github.com/duxlabs-dev/dux-shell)

</div>

It takes the shell's colors, fonts, corners and motion, and works without the shell. Each of these can also be set for this app alone. The launcher shows it as "PDF Viewer", the command is `dpdf`.

- **Read:** tabs, a start page that continues where you stopped, continuous scroll, search, links, thumbnails, table of contents and a list of comments. A file that another program changes is loaded again, and if you have unsaved changes the app asks first
- **Fill in forms:** by click or with Tab, in browse mode too
- **Annotate:** highlight, underline, strikeout, comments, freehand drawing, text boxes and replies, with undo and redo
- **Pages:** reorder, rotate, copy, delete and insert pages, also from images and other PDFs, or start a new document
- **Redact:** remove marked text and areas for good
- **Print:** the document as you see it, unsaved changes included
- **Properties:** title, author, subject and keywords

The [feature list](docs/FEATURES.md) has the rest, with all keyboard shortcuts.

A document opens in browse mode. There, you can highlight a selection, fill in forms, and edit, delete or answer a single comment. Everything else needs edit mode (Ctrl+E). Before a change breaks a digital signature, the app asks.

Unsaved changes come back at the next start after a crash, including what you were typing or drawing.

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

## Development

`core/` is the Go backend and command line, `quickshell/` the QML interface. They talk over a unix socket. PDFium runs as WebAssembly in [wazero](https://wazero.io), so the build needs no C compiler. The shared widgets are the submodule `dux-qml-common`.

`make run` loads `quickshell/` from the repository with hot reload, after asking open windows to close. `make run FILE=paper.pdf` also opens a file.

`make check` runs what CI runs: linters, tests, the race detector and the build. It also needs Node, Python 3, `dbus-daemon`, a C compiler, `qs` from Quickshell and the Qt 6 tools `qmllint` and `qmlformat`. Some tests are skipped without Poppler and the Noto fonts.

`make headless SCENARIO=scripts/headless/reading.sh` runs the real app in a nested Hyprland with its own home directory and writes screenshots and logs to a temporary folder. It needs Hyprland, KWin, grim, `dbus-run-session`, gcc, the Wayland client library, libxkbcommon, `wayland-scanner` and Python 3. Some scenarios also need ImageMagick, Poppler, Pillow, dbus-python, PyGObject and GTK 4.

## License

MIT, see [LICENSE](LICENSE). `make` writes the licenses of everything built into the binary to `core/bin/THIRD_PARTY_LICENSES`, and they are installed with the app.
