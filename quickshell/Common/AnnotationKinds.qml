pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common

// The colors are document content and stay the same in both themes.
Singleton {
    id: root

    readonly property string paperCode: "#ffffff"
    readonly property color paper: paperCode
    readonly property color ink: "#1d1b20"
    readonly property color accent: "#4c8dff"
    // the same as the backend's outline of a mark
    readonly property color redaction: "#b3261e"
    readonly property var colors: [
        {
            "color": "#ffd54a",
            "name": I18n.tr("Yellow", "annotation color")
        },
        {
            "color": "#7bd88f",
            "name": I18n.tr("Green", "annotation color")
        },
        {
            "color": "#4c8dff",
            "name": I18n.tr("Blue", "annotation color")
        },
        {
            "color": "#ff7eb6",
            "name": I18n.tr("Pink", "annotation color")
        },
        {
            "color": "#ff9f43",
            "name": I18n.tr("Orange", "annotation color")
        },
        {
            "color": "#e5484d",
            "name": I18n.tr("Red", "annotation color")
        }
    ]

    readonly property var none: ({
            "color": "",
            "name": I18n.tr("None", "no background or border")
        })
    // light enough for dark text
    readonly property var fills: [none,
        {
            "color": paperCode,
            "name": I18n.tr("White", "background color")
        },
        {
            "color": "#fff3c4",
            "name": I18n.tr("Light yellow", "background color")
        },
        {
            "color": "#dcf5e1",
            "name": I18n.tr("Light green", "background color")
        },
        {
            "color": "#dce9ff",
            "name": I18n.tr("Light blue", "background color")
        },
        {
            "color": "#ffe1ee",
            "name": I18n.tr("Light pink", "background color")
        },
        {
            "color": "#ffe8d1",
            "name": I18n.tr("Light orange", "background color")
        }
    ]
    readonly property var borders: [none, ...colorsFor("textbox")]

    function colorsFor(kind: string): var {
        if (kind !== "textbox" && kind !== "ink")
            return colors;
        return [
            {
                "color": "#000000",
                "name": I18n.tr("Black", "annotation color")
            },
            ...colors];
    }

    // the same rule as dark() in the backend's appearance.go
    function on(color: color): color {
        return 0.299 * color.r + 0.587 * color.g + 0.114 * color.b < 0.5 ? paper : ink;
    }

    function name(kind: string): string {
        switch (kind) {
        case "highlight":
            return I18n.tr("Highlight", "annotation kind");
        case "underline":
            return I18n.tr("Underline", "annotation kind");
        case "strikeout":
            return I18n.tr("Strikeout", "annotation kind");
        case "note":
            return I18n.tr("Comment", "annotation kind");
        case "ink":
            return I18n.tr("Drawing", "annotation kind");
        case "textbox":
            return I18n.tr("Text box", "annotation kind");
        case "redact":
            return I18n.tr("Marked for redaction", "annotation kind");
        }
        return I18n.tr("Annotation", "annotation kind");
    }

    function title(annot: var): string {
        switch (annot?.shape) {
        case "Square":
            return I18n.tr("Rectangle", "annotation kind");
        case "Circle":
            return I18n.tr("Ellipse", "annotation kind");
        case "Line":
            return I18n.tr("Line", "annotation kind");
        case "Polygon":
            return I18n.tr("Polygon", "annotation kind");
        case "PolyLine":
            return I18n.tr("Connected lines", "annotation kind");
        case "Squiggly":
            return I18n.tr("Squiggly underline", "annotation kind");
        case "Stamp":
            return I18n.tr("Stamp", "annotation kind");
        case "Caret":
            return I18n.tr("Insertion mark", "annotation kind");
        case "FileAttachment":
            return I18n.tr("Attached file", "annotation kind");
        }
        return name(annot?.kind ?? "");
    }

    // a status that another app gave, like "Accepted, Eve"
    function status(annot: var): string {
        const names = {
            "Accepted": I18n.tr("Accepted", "status of a comment"),
            "Rejected": I18n.tr("Rejected", "status of a comment"),
            "Cancelled": I18n.tr("Cancelled", "status of a comment"),
            "Completed": I18n.tr("Completed", "status of a comment"),
            "Marked": I18n.tr("Marked", "status of a comment")
        };
        const name = names[annot.state] ?? annot.state;
        return annot.author ? I18n.tr("%1, %2", "status and author").arg(name).arg(annot.author) : name;
    }

    function removal(kind: string, onPage: bool): string {
        switch (kind) {
        case "highlight":
            return onPage ? I18n.tr("Highlights on this page", "menu entry that removes them") : I18n.tr("All highlights", "menu entry that removes them");
        case "underline":
            return onPage ? I18n.tr("Underlines on this page", "menu entry that removes them") : I18n.tr("All underlines", "menu entry that removes them");
        case "strikeout":
            return onPage ? I18n.tr("Strikeouts on this page", "menu entry that removes them") : I18n.tr("All strikeouts", "menu entry that removes them");
        case "note":
            return onPage ? I18n.tr("Comments on this page", "menu entry that removes them") : I18n.tr("All comments", "menu entry that removes them");
        case "ink":
            return onPage ? I18n.tr("Drawings on this page", "menu entry that removes them") : I18n.tr("All drawings", "menu entry that removes them");
        case "textbox":
            return onPage ? I18n.tr("Text boxes on this page", "menu entry that removes them") : I18n.tr("All text boxes", "menu entry that removes them");
        case "redact":
            return onPage ? I18n.tr("Redaction marks on this page", "menu entry that removes them") : I18n.tr("All redaction marks", "menu entry that removes them");
        }
        return onPage ? I18n.tr("All annotations on this page", "menu entry that removes them") : I18n.tr("All annotations", "menu entry that removes them");
    }

    function removed(kind: string, count: int): string {
        const one = count === 1;
        switch (kind) {
        case "highlight":
            return one ? I18n.tr("1 highlight removed", "toast") : I18n.tr("%1 highlights removed", "toast").arg(count);
        case "underline":
            return one ? I18n.tr("1 underline removed", "toast") : I18n.tr("%1 underlines removed", "toast").arg(count);
        case "strikeout":
            return one ? I18n.tr("1 strikeout removed", "toast") : I18n.tr("%1 strikeouts removed", "toast").arg(count);
        case "note":
            return one ? I18n.tr("1 comment removed", "toast") : I18n.tr("%1 comments removed", "toast").arg(count);
        case "ink":
            return one ? I18n.tr("1 drawing removed", "toast") : I18n.tr("%1 drawings removed", "toast").arg(count);
        case "textbox":
            return one ? I18n.tr("1 text box removed", "toast") : I18n.tr("%1 text boxes removed", "toast").arg(count);
        case "redact":
            return one ? I18n.tr("1 redaction mark removed", "toast") : I18n.tr("%1 redaction marks removed", "toast").arg(count);
        }
        return one ? I18n.tr("1 annotation removed", "toast") : I18n.tr("%1 annotations removed", "toast").arg(count);
    }

    function icon(kind: string): string {
        return ({
                "highlight": "ink_highlighter",
                "underline": "format_underlined",
                "strikeout": "strikethrough_s",
                "note": "add_comment",
                "ink": "draw",
                "textbox": "text_fields",
                // blank: keeps the place where RedactIcon is drawn
                "redact": " "
            })[kind] ?? "comment";
    }
}
