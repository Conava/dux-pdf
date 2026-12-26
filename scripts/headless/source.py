"""A window to drag files from, for scenarios. usage: source.py PATH_OR_ADDRESS...
Dragging it offers its arguments as a text/uri-list. What doesn't start with / is an address and goes out as it is."""
import os
import sys
from urllib.parse import quote

import gi

gi.require_version("Gtk", "4.0")
from gi.repository import Gdk, Gio, GLib, Gtk


def address(argument):
    return "file://" + quote(os.fsencode(argument)) if argument.startswith("/") else argument


def activate(app):
    window = Gtk.ApplicationWindow(application=app, title="files", default_width=200, default_height=200)
    label = Gtk.Label(label="files")
    drag = Gtk.DragSource(actions=Gdk.DragAction.COPY)
    data = "".join(address(argument) + "\r\n" for argument in sys.argv[1:]).encode()
    drag.connect("prepare", lambda *_: Gdk.ContentProvider.new_for_bytes("text/uri-list", GLib.Bytes.new(data)))
    label.add_controller(drag)
    window.set_child(label)
    window.present()


app = Gtk.Application(application_id="io.test.Files", flags=Gio.ApplicationFlags.NON_UNIQUE)
app.connect("activate", activate)
app.run([])
