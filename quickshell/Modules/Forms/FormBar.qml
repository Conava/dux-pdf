import QtQuick
import qs.DCommon.Common
import qs.Modules.View
import qs.Services

// Says once per document what its form can't do here.
ChangedBar {
    id: root

    property PdfDocument document: null
    readonly property bool adobe: document?.form === "xfaOnly"

    shown: document !== null && !document.formNoticeSeen && (adobe || document.calculates)
    offersReload: false
    message: adobe ? I18n.tr("This form needs Adobe Reader. It can't be filled in here.", "bar above the pages") : I18n.tr("Some fields in this form aren't calculated here. Type their values yourself.", "bar above the pages")
    onDismissed: document.formNoticeSeen = true
}
