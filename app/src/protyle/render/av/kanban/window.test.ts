import * as assert from "node:assert/strict";
import {test} from "node:test";
import {loadModule} from "../../../../testSupport/loadModule";
import {AVTableRowHeights} from "../tableRowHeights";

const {kanbanRange, planKanbanColumn, useKanbanWindow} = loadModule<typeof import("./window")>(
    "src/protyle/render/av/kanban/window.ts", {
        require: () => ({AVTableRowHeights}),
        document: {documentElement: {dataset: {frontend: "desktop"}}},
    });

test("windowing uses the total of visible groups only", () => {
    const group = (length: number, groupHidden = 0) => ({cards: Array(length), groupHidden});
    const view = {groups: [group(50), group(50), group(500, 1)]} as unknown as IAVKanban;
    assert.equal(useKanbanWindow(view), false);
    view.groups.push(group(1) as unknown as IAVView);
    assert.equal(useKanbanWindow(view), true);
});

test("each column keeps a bounded range across jumps and height changes", () => {
    const heights = new AVTableRowHeights(500, 100);
    const range = (top: number, left = 0) => kanbanRange(heights, 500, top, top + 800, left, left + 300, 1200);
    const initial = range(0);
    assert.equal(initial.start, 0);
    assert.ok(initial.end >= 15 && initial.end < 28);
    const deep = range(24000);
    assert.ok(deep.start <= 235 && deep.end >= 254 && deep.end - deep.start < 30);
    assert.equal(range(0, 2200).end, 0);
    assert.equal(range(52000).end, 0);
    assert.equal(range(49990).end, 500);
    heights.set(0, 1100.5);
    assert.ok(range(24000).start < deep.start);
    assert.equal(heights.offset(500), 51000.5);
    assert.deepEqual(range(0), range(0));
});

test("hysteresis keeps DOM stable during small scrolls and prioritizes urgent jumps", () => {
    const heights = new AVTableRowHeights(200, 100);
    const init = planKanbanColumn(heights, 200, -1, -1, 0, 1000, 0, 280, 1200);
    assert.equal(init.action, "urgent");
    assert.equal(init.start, 0);
    assert.equal(init.end, 18);

    // 小幅滚动仍在安全缓冲区内，不触发 DOM 改写。
    const steady = planKanbanColumn(heights, 200, init.start, init.end, 300, 1300, 0, 280, 1200);
    assert.equal(steady.action, "keep");
    assert.equal(steady.start, init.start);
    assert.equal(steady.end, init.end);

    // 接近预取边界但可见区仍完全覆盖时，走分帧预取。
    const prefetch = planKanbanColumn(heights, 200, init.start, init.end, 600, 1600, 0, 280, 1200);
    assert.equal(prefetch.action, "prefetch");
    assert.ok(prefetch.end > init.end);

    // 大幅跳滚导致可见区缺卡片时，立即标记为 urgent 同步补齐。
    const jump = planKanbanColumn(heights, 200, init.start, init.end, 9000, 10000, 0, 280, 1200);
    assert.equal(jump.action, "urgent");
    assert.ok(jump.start <= 85 && jump.end >= 105);

    // 横向滑出后进入远端滞回外，走非紧急卸载。
    const offscreen = planKanbanColumn(heights, 200, init.start, init.end, 0, 1000, 2400, 2680, 1200);
    assert.equal(offscreen.action, "prefetch");
    assert.equal(offscreen.start, 0);
    assert.equal(offscreen.end, 0);
});
