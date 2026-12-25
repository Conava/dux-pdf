import QtCore
import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.Services

QtObject {
    readonly property string documentsFolder: AppPaths.strip(StandardPaths.writableLocation(StandardPaths.DocumentsLocation))
    property PdfDocument document: null

    // callback's second value: the file exists and the dialog didn't ask, as when the name was typed without its ending
    function pick(document: PdfDocument, name: string, folder: string, callback: var): void {
        this.document = document;
        const finish = (path, exists) => {
            this.document = null;
            callback(path, exists);
        };
        document.request("dialog.save", {
            "title": I18n.tr("Save as", "title of the file dialog"),
            "name": name,
            "folder": folder
        }, answer => {
            if (!answer.ok && answer.code !== "CANCELED")
                ToastService.show(I18n.tr("Couldn't open the file dialog", "toast"));
            if (!answer.ok || /\.pdf$/i.test(answer.path)) {
                finish(answer.ok ? answer.path : "", false);
                return;
            }
            const path = answer.path + ".pdf";
            document.request("source.inspect", {
                "path": path
            }, found => finish(path, found.code !== "NOTFOUND"));
        });
    }
}
