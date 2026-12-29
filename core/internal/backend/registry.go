package backend

import "github.com/duxlabs-dev/dux-go/ipc/spec"

var (
	req     = spec.Req
	opt     = spec.Opt
	optList = spec.OptList

	docID   = req("docId", "document id")
	baseRev = req("baseRev", "the document's rev the change is based on, else STALE")
	signed  = opt("confirmSigned", "go on although a signature breaks, else SIGNED")
	from    = req("from", "{page, x, y} in points")
	to      = req("to", "{page, x, y} in points")
	unit    = opt("unit", "char, word or line")
)

func changeParams(extra ...spec.Param) []spec.Param {
	return append([]spec.Param{docID, baseRev, signed}, extra...)
}

var Methods = spec.Methods{
	{Name: "ping", Group: "core", Desc: "Liveness check"},
	{Name: "version", Group: "core", Desc: "Backend and API version"},
	{Name: "describe", Group: "core", Desc: "List all IPC methods and their params"},
	{Name: "subscribe", Group: "core", Desc: "Subscribe to event topics", Params: []spec.Param{optList("topics", "ui, doc, annots, search, tiles, previews, recent, disk, recovery, original, print, redact, colorScheme; default ui")}},
	{Name: "unsubscribe", Group: "core", Desc: "Unsubscribe from event topics", Params: []spec.Param{optList("topics", "topics to drop")}},

	{Name: "ui.show", Group: "ui", Desc: "Bring the window to the front"},
	{Name: "ui.open", Group: "ui", Desc: "Open files as tabs", Params: []spec.Param{optList("paths", "absolute paths or file:// addresses"), opt("new", "also start a new document")}},
	{Name: "ui.reveal", Group: "ui", Desc: "Show those of the files that the window has open, and list them in the answer", Params: []spec.Param{optList("paths", "absolute paths or file:// addresses"), opt("others", "ask the app's other windows instead")}},
	{Name: "ui.focused", Group: "ui", Desc: "The window has the keyboard; files from outside go to the one used last, and the open files are compared with those on disk"},
	{Name: "ui.quit", Group: "ui", Desc: "Close the window after it has asked about unsaved changes; CANCELED when the user keeps it or something was opened meanwhile", Params: []spec.Param{opt("confirmed", "the window's yes; UNSAVED while a document has changes nobody gave up"), optList("discard", "ids of the documents whose changes the user gives up"), optList("places", "list of {docId, page, y, zoom, fit}, kept as position.set keeps them"), opt("seen", "n of the last show or open event the window got; OPENED with the latest n when there is a newer one")}},
	{Name: "ui.stay", Group: "ui", Desc: "Answer to ui.quit: the user keeps the window"},

	{Name: "doc.open", Group: "doc", Desc: "Open a file, or get the document that has it open", Params: []spec.Param{req("path", "absolute path or file:// address"), opt("password", "for a protected file, else PASSWORD")}},
	{Name: "doc.new", Group: "doc", Desc: "Start a document with one empty page"},
	{Name: "doc.close", Group: "doc", Desc: "Close a document", Params: []spec.Param{docID, opt("discard", "drop unsaved changes"), opt("place", "{page, y, zoom, fit}, kept as position.set keeps it, before the document goes")}},
	{Name: "doc.setMode", Group: "doc", Desc: "Switch between reading and editing", Params: []spec.Param{docID, req("mode", "browse or edit")}},
	{Name: "doc.outline", Group: "doc", Desc: "Table of contents", Params: []spec.Param{docID}},
	{Name: "doc.properties", Group: "doc", Desc: "Metadata and facts about the file", Params: []spec.Param{docID}},
	{Name: "doc.edit", Group: "doc", Desc: "Apply an operation", Params: changeParams(req("op", "the operation as {type, ...}"), opt("only", "while reading: the annotation it changes"))},
	{Name: "doc.undo", Group: "doc", Desc: "Undo the last change. The answer has places, where that changed something: a list of {page, rect}, the whole page without a rect, and the first is the one to show", Params: []spec.Param{docID, baseRev}},
	{Name: "doc.redo", Group: "doc", Desc: "Redo the change undone last; answers like doc.undo", Params: []spec.Param{docID, baseRev}},
	{Name: "doc.draft", Group: "doc", Desc: "Keep what the user hasn't finished yet for the case of a crash", Params: []spec.Param{docID, baseRev, optList("ops", "operations as in doc.edit, in place of those before; none when nothing is unfinished")}},
	{Name: "doc.save", Group: "doc", Desc: "Save to the document's file. When something was redacted that is only possible with a path, else NEEDSNAME; REDACT when it can't be removed for certain. The answer then is the new file as another document, with redacted and replaces, the id of the one that is closed", Params: []spec.Param{docID, opt("path", "absolute path or file:// address to save as, replacing a file that is there"), opt("overwrite", "although another program changed the document's file"), signed}},
	{Name: "doc.print", Group: "doc", Desc: "Print the document as it is, through the desktop's print dialog; answers once that is done. The print topic says when the file is being made", Params: []spec.Param{docID, req("page", "id of the page looked at"), opt("title", "of the dialog")}},
	{Name: "doc.unlock", Group: "doc", Desc: "Remove the file's restrictions, in a copy or in the file itself", Params: []spec.Param{docID, req("as", "copy or same"), opt("path", "absolute path or file:// address for the result"), signed}},
	{Name: "doc.reload", Group: "doc", Desc: "Open the document's file again after a disk event, as another document; close the one that isn't shown. UNREADY while it isn't complete, SAME without other content", Params: []spec.Param{docID, baseRev, opt("discard", "ignore unsaved changes, else UNSAVED"), opt("repair", "take a damaged file, else REPAIR")}},

	{Name: "redact.check", Group: "doc", Desc: "What applying the marks would do: which pages become pictures, which pages still show a marked picture, and what stays that may tell something. It makes the redacted file and looks for leftovers in it, but keeps nothing; the redact topic has the progress. Applying them is the operation redact.apply in doc.edit", Params: []spec.Param{docID}},
	{Name: "redact.stop", Group: "doc", Desc: "End that check, which then answers CANCELED", Params: []spec.Param{docID}},

	{Name: "page.info", Group: "page", Desc: "Lines of text, links, annotations and form fields of a page", Params: []spec.Param{docID, req("page", "page id")}},
	{Name: "form.options", Group: "page", Desc: "What a choice of a form offers, as {export, label}", Params: []spec.Param{docID, req("id", "of the field, from page.info")}},
	{Name: "view.set", Group: "page", Desc: "The pictures a view needs; they follow on the tiles topic", Params: []spec.Param{docID, req("channel", "pages, sidebar or grid"), req("seq", "number of this list"), opt("replaces", "seq of the list before"), opt("scale", "device pixels per point"), req("pages", "list of {page, rev, fit, tiles}")}},
	{Name: "position.set", Group: "page", Desc: "Remember where the user is reading", Params: []spec.Param{docID, req("page", "page id"), opt("y", "points from the page's top"), opt("zoom", "1 for 100 %"), opt("fit", "width or page when the zoom follows the window, none for a chosen zoom")}},
	{Name: "annots.scan", Group: "page", Desc: "List the annotations of all pages; they follow on the annots topic", Params: []spec.Param{docID, req("scanId", "comes back with the events")}},
	{Name: "annots.stop", Group: "page", Desc: "End a scan; another one goes on", Params: []spec.Param{docID, req("scanId", "from annots.scan")}},
	{Name: "annots.count", Group: "page", Desc: "Count the annotations by kind", Params: []spec.Param{docID}},

	{Name: "text.select", Group: "text", Desc: "Areas of the text between two points", Params: []spec.Param{docID, from, to, unit, opt("seq", "comes back with the answer")}},
	{Name: "text.copy", Group: "text", Desc: "The text between two points", Params: []spec.Param{docID, opt("from", "{page, x, y} in points"), opt("to", "{page, x, y} in points"), unit, opt("all", "the whole document instead")}},
	{Name: "text.markup", Group: "text", Desc: "Highlight, underline, strike out or mark for redaction the text between two points", Params: changeParams(from, to, unit, req("kind", "highlight, underline, strikeout or redact"), opt("color", "#rrggbb, not for redact"))},
	{Name: "search.start", Group: "text", Desc: "Search a document; matches follow on the search topic", Params: []spec.Param{docID, req("query", "text"), req("searchId", "comes back with the events"), opt("fromPage", "id of the page to start with")}},
	{Name: "search.stop", Group: "text", Desc: "End the search", Params: []spec.Param{docID}},
	{Name: "textbox.layout", Group: "text", Desc: "Size and fonts of a text box", Params: []spec.Param{req("text", "its text"), req("fontSize", "points"), req("width", "points"), opt("seq", "comes back with the answer")}},

	{Name: "source.inspect", Group: "source", Desc: "Kind, page count and protection of a file to insert", Params: []spec.Param{req("path", "absolute path or file:// address"), opt("password", "for a protected file")}},

	{Name: "recovery.list", Group: "recovery", Desc: "Documents with unsaved changes from a crash"},
	{Name: "recovery.open", Group: "recovery", Desc: "Open one of them; RECOVERY when that is impossible", Params: []spec.Param{req("id", "from recovery.list"), opt("password", "for the file named by PASSWORD")}},
	{Name: "recovery.discard", Group: "recovery", Desc: "Give up its changes, also while it is being opened or after that", Params: []spec.Param{req("id", "from recovery.list")}},
	{Name: "original.told", Group: "recovery", Desc: "The user has read where the original of a file is whose saving a crash cut off; each of these follows on the original topic, at every start until then. Sent again after original.restore once replaced is on screen, without which that copy is kept for good", Params: []spec.Param{req("id", "from the original topic")}},
	{Name: "original.restore", Group: "recovery", Desc: "Put this original back into its file and keep what it replaces, in the file named by replaced; after a failure it follows on the original topic again, with code and damaged", Params: []spec.Param{req("id", "from the original topic")}},
	{Name: "original.show", Group: "recovery", Desc: "Show a kept original in the file manager; NOAPP when none answers", Params: []spec.Param{req("path", "absolute path or file:// address: kept, from the original topic or a failed doc.save or doc.unlock, or replaced from original.restore")}},

	{Name: "dialog.open", Group: "system", Desc: "File dialog of the desktop", Params: []spec.Param{opt("title", "dialog title"), opt("kind", "pdf, image or pdfOrImage; default pdf"), opt("multiple", "allow several files")}},
	{Name: "dialog.save", Group: "system", Desc: "File dialog for saving", Params: []spec.Param{opt("title", "dialog title"), opt("name", "suggested file name"), opt("folder", "starting folder, absolute path or file:// address")}},
	{Name: "recent.list", Group: "system", Desc: "Recent PDF files"},
	{Name: "recent.show", Group: "system", Desc: "Show a recent file in the file manager; NOAPP when none answers", Params: []spec.Param{req("path", "absolute path or file:// address")}},
	{Name: "preview.set", Group: "system", Desc: "The previews of recent files that are in view; they follow on the previews topic. An empty list stops the work", Params: []spec.Param{req("seq", "number of this list"), req("height", "of the pictures, in pixels"), req("files", "list of {path, read}; read for the page read last instead of the first")}},
	{Name: "preview.forget", Group: "system", Desc: "Drop all previews, after another window removed something from a file for good"},
	{Name: "recent.remove", Group: "system", Desc: "Remove a file from the recent files", Params: []spec.Param{req("path", "absolute path or file:// address")}},
	{Name: "settings.get", Group: "system", Desc: "The settings"},
	{Name: "settings.set", Group: "system", Desc: "Change settings", Params: []spec.Param{opt("author", "name for new annotations and documents"), opt("openIn", "tab or window, for files from outside"), opt("fit", "page or width, the fit of a document without a position"),
		opt("theme", "auto, light or dark"), opt("colorSource", "auto or preset"), opt("preset", "palette of a preset, or without Dux Shell"),
		opt("font", "auto, system or builtin"), opt("fontWeight", "100 to 900"), opt("fontScale", "0.75 to 1.5"),
		opt("corners", "auto or custom"), opt("radius", "0 to 100, for custom corners"),
		opt("motion", "auto or custom; the rest is for custom"), opt("reduceMotion", "true or false"), opt("duration", "-1 is off, 0 to 4"),
		opt("spring", "0 smooth, 1 balanced, 2 playful"), opt("ripple", "true or false")}},
}
