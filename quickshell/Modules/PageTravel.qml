import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.Modules.View
import "../Common/PageGeometry.js" as Geometry

Item {
    id: root

    property PageView view: null

    readonly property var zoomLevels: [0.1, 0.25, 0.33, 0.5, 0.67, 0.75, 1, 1.25, 1.5, 2, 3, 4, 6, 8, 12, 16]
    readonly property bool animated: !Style.reduceMotion && view !== null && view.visible
    readonly property real overlap: Style.minimumTouchTargetSize

    property real goal: 0
    property int reached: -1
    // valid while the view goes or stays there
    property int turnedTo: -1
    property int turnedAt: 0

    property real zoomFrom: 1
    property real zoomGoal: 1
    // The page a zoom ends fitted to. Its top goes from topFrom to topGoal, in device pixels of the view.
    property string finalFit: ""
    property string finalPage: ""
    property real topFrom: 0
    property real topGoal: 0

    // logical pixels, down is positive
    function scrollBy(distance: real): void {
        finishZoom();
        const from = glide.running ? goal : view.scrollY;
        goal = Math.max(0, Math.min(view.scrollHeight - view.viewHeight, from + distance * view.pixelRatio));
        glide.stop();
        if (!animated) {
            view.scrollTo(view.scrollX, goal);
            return;
        }
        reached = view.scrollY;
        glide.from = view.scrollY;
        glide.to = goal;
        glide.start();
    }

    function scrollScreens(count: int): void {
        finishZoom();
        const from = Math.round(glide.running ? goal : view.scrollY);
        const start = view.fitMode === "page" ? Geometry.pageStep(view.geometry, from, count, view.viewHeight, view.pageGap) : null;
        if (start !== null)
            scrollBy((start - from) / view.pixelRatio);
        else
            scrollBy(count * Math.max(view.height - overlap, view.height / 2));
    }

    // A page wider than the view is crossed sideways first.
    function turn(direction: int): void {
        finishZoom();
        const underway = Math.round(glide.running ? goal : view.scrollY);
        // near the end, or with several pages in view, the view can't tell which page a turn went to
        const from = turnedTo >= 0 && underway === turnedAt ? turnedTo : view.currentPage;
        const wide = page => view.geometry.widths[page] > view.viewWidth;
        if (wide(from)) {
            const before = view.scrollX;
            view.scrollTo(before + direction * overlap * view.pixelRatio, view.scrollY);
            if (view.scrollX !== before)
                return;
        }
        // past the pages that wouldn't move the view this way: at the ends several can't reach the top
        const end = Math.max(0, view.scrollHeight - view.viewHeight);
        let to = from + direction;
        let top = 0;
        for (; to >= 0 && to < view.pages.length; to += direction) {
            top = Math.max(0, Math.min(end, view.geometry.tops[to] - view.pageGap));
            if ((top - underway) * direction > 0)
                break;
        }
        if (to < 0 || to >= view.pages.length)
            return;
        if (wide(from) || wide(to) || Math.abs(top - view.scrollY) > 2 * view.viewHeight) {
            glide.stop();
            // a wider page starts at the side the reading comes from
            const side = direction > 0 ? view.geometry.lefts[to] - view.pageGap : view.geometry.lefts[to] + view.geometry.widths[to] + view.pageGap - view.viewWidth;
            view.scrollTo(wide(to) ? side : view.scrollX, top);
        } else {
            scrollBy((top - underway) / view.pixelRatio);
        }
        turnedTo = to;
        turnedAt = top;
    }

    function toPage(index: int): void {
        finishZoom();
        glide.stop();
        const page = view.pages[Math.max(0, Math.min(view.pages.length - 1, index))];
        if (page)
            view.scrollToPage(page[0], 0);
    }

    function toEnd(): void {
        finishZoom();
        glide.stop();
        view.scrollTo(view.scrollX, view.geometry.height);
    }

    function zoomStep(direction: int): void {
        const from = zoomGlide.running ? zoomGoal : view.zoom;
        // so that 99.9 % doesn't step to 100 %
        const near = from * (1 + direction * 0.01);
        const next = direction > 0 ? zoomLevels.find(level => level > near) : zoomLevels.slice().reverse().find(level => level < near);
        if (next)
            zoomTo(next);
    }

    function zoomTo(zoom: real): void {
        finalFit = "";
        startZoom(zoom);
    }

    // every way of choosing a fit comes here, and documents without a place open at the last one
    function fit(mode: string): void {
        OwnSettings.set("fit", mode);
        const page = view.pages[view.currentPage];
        if (!page)
            return;
        const scale = view.scaleToFit(mode, page[0]);
        const middle = view.viewHeight / 2;
        topFrom = view.geometry.tops[view.currentPage] - view.scrollY;
        topGoal = mode === "page" ? view.pageGap : middle - Geometry.carry(middle - topFrom, view.geometry.heights[view.currentPage], Math.round(page[2] * scale));
        finalFit = mode;
        finalPage = page[0];
        startZoom(scale / view.fullScale);
    }

    function startZoom(target: real): void {
        glide.stop();
        zoomGlide.stop();
        zoomFrom = view.zoom;
        zoomGoal = target;
        if (animated)
            zoomGlide.start();
        else
            endZoom();
    }

    function showZoom(share: real): void {
        const part = Geometry.zoomPart(zoomFrom, zoomGoal, share);
        view.zoomTo(part.zoom);
        if (finalFit !== "")
            view.scrollToPage(finalPage, (view.pageGap - topFrom - (topGoal - topFrom) * part.moved) / view.pageScale);
    }

    function endZoom(): void {
        showZoom(1);
        if (finalFit !== "")
            view.fit(finalFit, finalPage);
    }

    function finishZoom(): void {
        if (!zoomGlide.running)
            return;
        zoomGlide.stop();
        endZoom();
    }

    // goes where it was going at once
    function finish(): void {
        finishZoom();
        if (!glide.running)
            return;
        glide.stop();
        view.scrollTo(view.scrollX, goal);
    }

    function stop(): void {
        turnedTo = -1;
        glide.stop();
        finishZoom();
    }

    property real scrollValue: 0
    property real zoomShare: 0

    onScrollValueChanged: {
        if (!glide.running)
            return;
        // the wheel or a finger took over
        if (Math.abs(view.scrollY - reached) > 1) {
            glide.stop();
            return;
        }
        view.scrollTo(view.scrollX, scrollValue);
        reached = view.scrollY;
    }
    onZoomShareChanged: {
        if (zoomGlide.running)
            showZoom(zoomShare);
    }

    DAnim {
        id: glide

        target: root
        property: "scrollValue"
        duration: Style.expressiveDurations.expressiveEffects
        easing.bezierCurve: Style.expressiveCurves.expressiveEffects
    }

    DAnim {
        id: zoomGlide

        target: root
        property: "zoomShare"
        from: 0
        to: 1
        duration: Style.expressiveDurations.expressiveEffects
        easing.bezierCurve: Style.expressiveCurves.expressiveEffects
        onFinished: root.endZoom()
    }
}
