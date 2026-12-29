pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services

Singleton {
    id: root

    // the first one of each document is at work
    property var jobs: []
    // whoever asks the questions for its document: the one that came last
    property var attendant: null
    readonly property PdfDocument attended: attendant?.document ?? null

    property var messages: []

    signal finished(PdfDocument document, var pages)

    // files: {path, name} each. An empty path is a blank page, null an address that isn't a usable file.
    function add(document: PdfDocument, files: var, after: var, choose: bool): void {
        const waits = current(document) !== null;
        const job = {
            "document": document,
            "life": document.life,
            "files": files.slice(),
            "after": after,
            "choose": choose,
            "several": files.length > 1,
            "created": [],
            "failed": [],
            "notes": [],
            "question": null
        };
        jobs = jobs.filter(other => !other.life.over).concat(job);
        if (!waits)
            next(job);
    }

    function pick(document: PdfDocument, title: string, kind: string, after: var): void {
        document.request("dialog.open", {
            "title": title,
            "kind": kind,
            "multiple": false
        }, answer => {
            if (answer.ok)
                add(document, answer.paths.map(path => ({
                            "path": path,
                            "name": AppPaths.baseName(path)
                        })), after, true);
            else if (answer.code !== "CANCELED")
                ToastService.show(I18n.tr("Couldn't open the file dialog", "toast"));
        });
    }

    function current(document: PdfDocument): var {
        return jobs.find(job => !job.life.over && job.document === document) ?? null;
    }

    function unlock(job: var, password: string): void {
        job.password = password;
        ask(job, null);
        inspect(job);
    }

    function choosePages(job: var, range: string): void {
        job.range = range;
        ask(job, null);
        insert(job);
    }

    function skip(job: var): void {
        ask(job, null);
        next(job);
    }

    function ask(job: var, question: var): void {
        job.question = question;
        jobs = jobs.slice();
    }

    function next(job: var): void {
        const file = job.files.shift();
        if (!file) {
            finish(job, "");
            return;
        }
        job.file = file;
        job.password = "";
        job.range = "";
        job.note = "";
        if (file.path === null)
            refused(job, "UNUSABLE");
        else if (file.path === "")
            insert(job);
        else
            inspect(job);
    }

    function inspect(job: var): void {
        job.document.request("source.inspect", withPassword(job, {
            "path": job.file.path
        }), answer => {
            if (!answer.ok) {
                refused(job, answer.reason === "pixels" ? "PIXELS" : answer.code);
                return;
            }
            const note = lostProtection(answer, job.document);
            if (job.choose && answer.kind === "pdf" && answer.pages > 1 && attended === job.document) {
                ask(job, {
                    "kind": "pages",
                    "name": job.file.name,
                    "count": answer.pages,
                    "note": note
                });
                return;
            }
            job.note = note;
            insert(job);
        });
    }

    function insert(job: var): void {
        // the page may have gone in the meantime
        const pages = job.document.pages;
        if (job.after !== null && !pages.some(page => page[0] === job.after))
            job.after = pages[pages.length - 1]?.[0] ?? null;
        job.document.edit({
            "type": "pages.insert",
            "after": job.after,
            "from": job.file.path === "" ? {
                "kind": "blank"
            } : withPassword(job, {
                "kind": "file",
                "path": job.file.path,
                "range": job.range
            })
        }, answer => {
            if (!answer.ok) {
                refused(job, answer.reason === "pixels" ? "PIXELS" : answer.code);
                return;
            }
            job.created.push(...answer.created);
            job.after = answer.created[answer.created.length - 1] ?? job.after;
            if (job.note !== "" && !job.notes.includes(job.note))
                job.notes.push(job.note);
            next(job);
        });
    }

    function refused(job: var, code: string): void {
        if (code === "PASSWORD" && attended === job.document) {
            ask(job, {
                "kind": "password",
                "name": job.file.name,
                "wrong": job.password !== ""
            });
            return;
        }
        // The rest would get the same answer.
        if (["CANCELED", "BROWSE", "NOPERM", "TOOMANY"].includes(code)) {
            finish(job, code);
            return;
        }
        job.failed.push({
            "name": job.file.name,
            "code": code
        });
        next(job);
    }

    function finish(job: var, stopped: string): void {
        jobs = jobs.filter(other => other !== job);
        const failure = stopped === "CANCELED" ? "" : stopped !== "" ? reason(stopped) : failures(job);
        messages = messages.concat(failure === "" ? job.notes : [failure, ...job.notes]);
        showMessage();
        const waiting = current(job.document);
        finished(job.document, job.created);
        if (waiting)
            next(waiting);
    }

    function showMessage(): void {
        if (messages.length === 0)
            return;
        ToastService.show(messages[0]);
        messages = messages.slice(1);
    }

    function failures(job: var): string {
        const [first, ...rest] = job.failed;
        if (!first)
            return "";
        if (!job.several)
            return reason(first.code);
        if (rest.length === 0)
            return I18n.tr("Couldn't insert %1", "toast, %1 is a file name").arg(first.name);
        // the name comes last, or a "%1" in it would be replaced too
        return I18n.tr("Couldn't insert %2 and %1 more", "toast, %2 is a file name, %1 a number of files").arg(rest.length).arg(first.name);
    }

    function reason(code: string): string {
        switch (code) {
        case "UNUSABLE":
            return I18n.tr("Couldn't open the file", "toast");
        case "PASSWORD":
            return I18n.tr("The file needs a password", "toast when inserting a file");
        case "NOTPDF":
            return I18n.tr("Only PDF, PNG, JPEG, WebP and TIFF files can be inserted", "toast");
        case "DAMAGED":
            return I18n.tr("This file is damaged", "title when a document can't be opened");
        case "TOOLARGE":
            return I18n.tr("This file is too large", "toast when inserting a file");
        case "PIXELS":
            return I18n.tr("This image has too many pixels", "toast when inserting a file");
        case "TOOMANY":
            return I18n.tr("A document can have up to 20,000 pages", "toast when inserting pages");
        case "BROWSE":
            return I18n.tr("Turn on Edit to insert pages", "toast when edit mode ended while pages were inserted");
        }
        return I18n.tr("Couldn't insert the page", "toast");
    }

    function lostProtection(file: var, document: PdfDocument): string {
        if (file.protected && !document.needsPassword)
            return I18n.tr("This document isn't password-protected, so the inserted pages won't be either.", "note when inserting pages of a protected file");
        if (file.restricted)
            return I18n.tr("The inserted pages lose the restrictions of their file.", "note when inserting pages of a restricted file");
        return "";
    }

    function withPassword(job: var, params: var): var {
        if (job.password !== "")
            params.password = job.password;
        return params;
    }

    Connections {
        target: ToastService
        function onActiveChanged() {
            if (!ToastService.active)
                Qt.callLater(root.showMessage);
        }
    }
}
