import {getRowHTML} from "../row";
import {renderAVRichTextElements} from "../richText";
import {processRender} from "../../../util/processCode";
import {AVTableRowHeights} from "../tableRowHeights";
import {cellValueIsEmpty} from "../cellValue";
import type {IAVCardRenderState} from "../renderState";

const MIN_OVERSCAN_Y = 220;
const TARGET_OVERSCAN_Y = 760;
const MAX_OVERSCAN_Y = 1400;
const MIN_OVERSCAN_X = 200;
const TARGET_OVERSCAN_X = 480;
const MAX_OVERSCAN_X = 840;
const PREFETCH_COLUMNS_PER_FRAME = 2;

interface IKanbanWindowController {
    update: (initial?: boolean) => void;
    dispose: () => void;
}

const controllers = new WeakMap<HTMLElement, IKanbanWindowController>();
const activeScrollBoards = new WeakMap<HTMLElement, Set<HTMLElement>>();

const setScrollCompositing = (scroller: HTMLElement, board: HTMLElement, active: boolean) => {
    let boards = activeScrollBoards.get(scroller);
    if (active) {
        if (!boards) {
            boards = new Set();
            activeScrollBoards.set(scroller, boards);
        }
        boards.add(board);
    } else {
        boards?.delete(board);
    }
    scroller.classList.toggle("protyle-content--kanban-windowed", !!boards?.size);
};

export const useKanbanWindow = (view: IAVKanban) =>
    ["desktop", "browser-desktop"].includes(document.documentElement.dataset.frontend) &&
    view.groups.reduce((n, group) => n + (group.groupHidden === 0 ? (group as IAVKanban).cards.length : 0), 0) > 100;

// 返回左闭右开区间。默认横向预留约两列、纵向预留约六张卡片，减少滚动期间的窗口抖动。
export const kanbanRange = (heights: AVTableRowHeights, count: number, top: number, bottom: number,
                            left: number, right: number, width: number,
                            overscanY = TARGET_OVERSCAN_Y, overscanX = TARGET_OVERSCAN_X) => {
    if (!count || left > width + overscanX || right < -overscanX || bottom < -overscanY || top > heights.offset(count) + overscanY) {
        return {start: 0, end: 0};
    }
    return {start: heights.indexAt(top - overscanY), end: heights.indexAt(bottom + overscanY) + 1};
};

export interface IKanbanColumnPlan {
    action: "keep" | "prefetch" | "urgent";
    start: number;
    end: number;
    margin: number;
}

// 使用滞回窗口区分「立即补齐可见区」「分帧预取缓冲区」和「保持当前 DOM 不动」。
export const planKanbanColumn = (heights: AVTableRowHeights, count: number,
                                 currentStart: number, currentEnd: number,
                                 top: number, bottom: number,
                                 left: number, right: number, width: number): IKanbanColumnPlan => {
    const target = kanbanRange(heights, count, top, bottom, left, right, width, TARGET_OVERSCAN_Y, TARGET_OVERSCAN_X);
    if (currentStart < 0) {
        return {action: "urgent", start: target.start, end: target.end, margin: 0};
    }
    const keep = kanbanRange(heights, count, top, bottom, left, right, width, MAX_OVERSCAN_Y, MAX_OVERSCAN_X);
    const hasCurrent = currentEnd > currentStart;
    if (target.end <= target.start) {
        if (!hasCurrent || keep.end > keep.start) {
            return {action: "keep", start: hasCurrent ? currentStart : 0, end: hasCurrent ? currentEnd : 0, margin: Infinity};
        }
        return {action: "prefetch", start: 0, end: 0, margin: Infinity};
    }
    const visible = kanbanRange(heights, count, top, bottom, left, right, width, 40, 40);
    if (visible.end > visible.start && (!hasCurrent || currentStart > visible.start || currentEnd < visible.end)) {
        return {action: "urgent", start: target.start, end: target.end, margin: -Infinity};
    }
    const safe = kanbanRange(heights, count, top, bottom, left, right, width, MIN_OVERSCAN_Y, MIN_OVERSCAN_X);
    const safeCovered = safe.end <= safe.start ? hasCurrent : (hasCurrent && currentStart <= safe.start && currentEnd >= safe.end);
    const withinKeep = !hasCurrent || (currentStart >= keep.start && currentEnd <= keep.end);
    if (safeCovered && withinKeep) {
        return {action: "keep", start: currentStart, end: currentEnd, margin: Infinity};
    }
    const topMargin = hasCurrent ? top - heights.offset(currentStart) : -MIN_OVERSCAN_Y;
    const bottomMargin = hasCurrent ? heights.offset(currentEnd) - bottom : -MIN_OVERSCAN_Y;
    return {action: "prefetch", start: target.start, end: target.end, margin: Math.min(topMargin, bottomMargin)};
};

const keepCard = (card: HTMLElement) => card === window.siyuan.dragElement || card.contains(document.activeElement) ||
    card.matches(".av__gallery-item--select, :active, [data-type=ghost]") ||
    card.querySelector(".av__gallery-fields--edit, .av__cell--active, .av__cell--select");

const setStyleIfChanged = (element: HTMLElement, prop: "paddingTop" | "marginTop", value: string) => {
    if (element.style[prop] !== value) {
        element.style[prop] = value;
    }
};

export const updateKanbanWindowSync = (block: HTMLElement) => {
    controllers.get(block)?.update(false);
};

export const initKanbanWindow = (block: HTMLElement, view: IAVKanban, scroller: HTMLElement,
                                 reset: IAVCardRenderState, enabled: boolean) => {
    const board = block.querySelector<HTMLElement>(".av__kanban");
    if (!board) {
        return;
    }
    controllers.get(block)?.dispose();
    controllers.delete(block);
    board.classList.toggle("av__kanban--windowed", enabled);
    if (!enabled) {
        return;
    }

    const groups = new Map(view.groups.map(group => [group.id, group as IAVKanban]));
    const restore = [...reset.editIds, ...reset.selectItemIds];
    const columns = Array.from(board.querySelectorAll<HTMLElement>(".av__body > .av__gallery")).map(grid => {
        const data = groups.get(grid.parentElement.dataset.groupId);
        const add = grid.querySelector<HTMLElement>(".av__gallery-add");
        const gap = parseFloat(getComputedStyle(grid).rowGap) || 0;
        // 首屏只估算未挂载的卡片。字段行高和内边距取自 _av.scss，实测后以观察器为准。
        const line = Math.floor(parseFloat(getComputedStyle(grid).fontSize) * .85 * 1.625 * 64) / 64 + 4;
        const heights = new AVTableRowHeights(data.cards.length, line * 4 + 10 + gap);
        const pinned = new Set<number>();
        data.cards.forEach((card, index) => {
            if (restore.some(item => item.groupId === data.id && item.fieldId === card.id)) {
                pinned.add(index);
            }
            if (data.cardLayout !== 1) {
                let fields = 0;
                card.values.forEach((cell, i) => {
                    const field = data.fields[i];
                    if (!field.hidden && (view.displayEmptyFields || !cellValueIsEmpty(cell.value, true, field.renderTemplate))) {
                        fields++;
                    }
                });
                heights.set(index, Math.max(fields, 1) * line + 10 + gap);
            }
        });
        return {
            grid,
            add,
            data,
            heights,
            gap,
            pinned,
            mounted: new Map<number, HTMLElement>(),
            spannedCards: new Set<HTMLElement>(),
            start: -1,
            end: -1,
        };
    });

    let frame = 0;
    const schedule = () => {
        if (!frame) {
            frame = requestAnimationFrame(() => {
                frame = 0;
                update(false);
            });
        }
    };
    const byGrid = new Map(columns.map(column => [column.grid, column]));
    const resize = new ResizeObserver(entries => {
        for (const entry of entries) {
            const card = entry.target as HTMLElement;
            if (card === board || card === scroller) {
                schedule();
                continue;
            }
            const col = byGrid.get(card.parentElement);
            const size = entry.borderBoxSize[0]?.blockSize;
            if (col && size > 0) {
                col.heights.set(Number(card.dataset.index), size + col.gap);
            }
        }
    });

    const mountRun = (col: typeof columns[number], runStart: number, runEnd: number, anchor: HTMLElement,
                      initial: boolean, added: HTMLElement[]) => {
        let html = "";
        for (let i = runStart; i <= runEnd; i++) {
            html += getRowHTML({data: col.data, row: col.data.cards[i], rowIndex: i, type: "kanban"});
        }
        const before = anchor.previousElementSibling;
        anchor.insertAdjacentHTML("beforebegin", html);
        let cur = (before ? before.nextElementSibling : col.grid.firstElementChild) as HTMLElement;
        for (let i = runStart; i <= runEnd && cur && cur !== anchor; i++) {
            col.mounted.set(i, cur);
            resize.observe(cur);
            if (!initial) {
                added.push(cur);
            }
            cur = cur.nextElementSibling as HTMLElement;
        }
    };

    // 顶部整体占位使用列容器 paddingTop，底部占位使用新增按钮 marginTop；
    // 仅当存在窗口外固定卡片（选中/编辑/拖拽）形成空洞时，在后续卡片上补齐局部间距。
    const applyColumn = (col: typeof columns[number], start: number, end: number,
                         initial: boolean, added: HTMLElement[]) => {
        col.start = start;
        col.end = end;
        const {grid, data, mounted, heights, add, spannedCards} = col;
        const count = data.cards.length;
        const wanted = new Set(col.pinned);
        col.pinned.clear();
        for (let i = start; i < end; i++) {
            wanted.add(i);
        }
        const editingMask = !!document.activeElement?.closest(".av__mask");
        mounted.forEach((card, i) => {
            if (wanted.has(i)) {
                return;
            }
            if (editingMask || keepCard(card)) {
                wanted.add(i);
                return;
            }
            resize.unobserve(card);
            spannedCards.delete(card);
            card.remove();
            mounted.delete(i);
        });

        const sorted = Array.from(wanted).sort((a, b) => a - b);
        if (!sorted.length) {
            setStyleIfChanged(grid, "paddingTop", "");
            setStyleIfChanged(add, "marginTop", count ? heights.offset(count) + "px" : "");
            return;
        }

        // 将连续缺失索引合并为单次 insertAdjacentHTML，减少 HTML 解析和 DOM 变更次数。
        let cursor = sorted.length - 1;
        let anchor = add;
        while (cursor >= 0) {
            const idx = sorted[cursor];
            const existing = mounted.get(idx);
            if (existing) {
                anchor = existing;
                cursor--;
                continue;
            }
            let runFirst = cursor;
            while (runFirst > 0 && sorted[runFirst - 1] === sorted[runFirst] - 1 && !mounted.has(sorted[runFirst - 1])) {
                runFirst--;
            }
            mountRun(col, sorted[runFirst], sorted[cursor], anchor, initial, added);
            anchor = mounted.get(sorted[runFirst]);
            cursor = runFirst - 1;
        }

        const firstIndex = sorted[0];
        const lastIndex = sorted[sorted.length - 1];
        setStyleIfChanged(grid, "paddingTop", firstIndex > 0 ? heights.offset(firstIndex) + "px" : "");
        setStyleIfChanged(add, "marginTop", lastIndex + 1 < count ? heights.offset(count) - heights.offset(lastIndex + 1) + "px" : "");

        const nextSpanned = new Set<HTMLElement>();
        for (let k = 1; k < sorted.length; k++) {
            const prevIdx = sorted[k - 1];
            const curIdx = sorted[k];
            if (curIdx > prevIdx + 1) {
                const card = mounted.get(curIdx);
                setStyleIfChanged(card, "marginTop", heights.offset(curIdx) - heights.offset(prevIdx + 1) + "px");
                nextSpanned.add(card);
            }
        }
        spannedCards.forEach(card => {
            if (!nextSpanned.has(card)) {
                setStyleIfChanged(card, "marginTop", "");
            }
        });
        col.spannedCards = nextSpanned;
    };

    const update = (initial = false) => {
        if (frame) {
            cancelAnimationFrame(frame);
            frame = 0;
        }
        if (!board.isConnected || !board.clientWidth) {
            return;
        }
        const viewport = scroller.getBoundingClientRect();
        const bounds = board.getBoundingClientRect();
        const left = Math.max(bounds.left, viewport.left);
        const right = Math.min(bounds.right, viewport.right);
        const width = right - left;

        const urgent: Array<{col: typeof columns[number]; start: number; end: number}> = [];
        const prefetch: Array<{col: typeof columns[number]; start: number; end: number; margin: number}> = [];
        for (const col of columns) {
            const rect = col.grid.getBoundingClientRect();
            const plan = planKanbanColumn(col.heights, col.data.cards.length, col.start, col.end,
                viewport.top - rect.top, viewport.bottom - rect.top, rect.left - left, rect.right - left, width);
            if (plan.action === "urgent") {
                urgent.push({col, start: plan.start, end: plan.end});
            } else if (plan.action === "prefetch") {
                prefetch.push({col, start: plan.start, end: plan.end, margin: plan.margin});
            }
        }

        const added: HTMLElement[] = [];
        for (const item of urgent) {
            applyColumn(item.col, item.start, item.end, initial, added);
        }
        if (prefetch.length) {
            if (initial) {
                for (const item of prefetch) {
                    applyColumn(item.col, item.start, item.end, true, added);
                }
            } else {
                prefetch.sort((a, b) => a.margin - b.margin);
                const limit = Math.min(prefetch.length, PREFETCH_COLUMNS_PER_FRAME);
                for (let i = 0; i < limit; i++) {
                    applyColumn(prefetch[i].col, prefetch[i].start, prefetch[i].end, false, added);
                }
                if (prefetch.length > limit) {
                    schedule();
                }
            }
        }
        for (const card of added) {
            if (card.querySelector(".av__gallery-content")) {
                processRender(card);
            }
            renderAVRichTextElements(card);
        }
    };

    for (const col of columns) {
        setStyleIfChanged(col.add, "marginTop", col.heights.offset(col.data.cards.length) + "px");
    }
    board.scrollLeft = reset.left || 0;
    scroller.scrollTop = reset.oldOffset;
    update(true);
    resize.observe(board);
    board.addEventListener("scroll", schedule, {passive: true});
    // 文档可能直接替换整块数据库，离开视口或脱离文档时解除外部滚动容器持有的引用。
    const dispose = () => {
        setScrollCompositing(scroller, board, false);
        visibility.disconnect();
        resize.disconnect();
        board.removeEventListener("scroll", schedule);
        scroller.removeEventListener("scroll", schedule);
        cancelAnimationFrame(frame);
        frame = 0;
        if (controllers.get(block)?.dispose === dispose) {
            controllers.delete(block);
        }
    };
    setScrollCompositing(scroller, board, true);
    const visibility = new IntersectionObserver(entries => {
        if (!board.isConnected) {
            dispose();
            return;
        }
        if (entries[entries.length - 1].isIntersecting) {
            setScrollCompositing(scroller, board, true);
            scroller.addEventListener("scroll", schedule, {passive: true});
            resize.observe(scroller);
            schedule();
        } else {
            setScrollCompositing(scroller, board, false);
            scroller.removeEventListener("scroll", schedule);
            resize.unobserve(scroller);
        }
    }, {rootMargin: "480px"});
    visibility.observe(board);
    controllers.set(block, {update, dispose});
};
