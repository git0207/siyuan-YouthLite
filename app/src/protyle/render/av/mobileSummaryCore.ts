import dayjs from "dayjs";
import {escapeAttr, escapeHtml} from "../../../util/escape";

export const MOBILE_AV_INITIAL_LIMIT = 12;
export const MOBILE_AV_KANBAN_LANE_PREVIEW = 3;

export interface MobileAVMetric {
    label: string;
    value: string;
    sublabel?: string;
}

export interface MobileAVFieldItem {
    keyID: string;
    name: string;
    type: string;
    text: string;
    highlight?: boolean;
    numValue?: number;
    numSample?: string;
}

export interface MobileAVCardItem {
    id: string;
    title: string;
    docID?: string;
    fields: MobileAVFieldItem[];
    dateMs?: number;
    dateKey?: string;
    monthKey?: string;
}

export interface MobileAVGroup {
    id: string;
    title: string;
    count: number;
    items: MobileAVCardItem[];
    subtotals: MobileAVMetric[];
}

export interface MobileAVCalendarDay {
    dateKey: string;
    label: string;
    items: MobileAVCardItem[];
    subtotals: MobileAVMetric[];
}

export interface MobileAVCalendarMonth {
    monthKey: string;
    label: string;
    count: number;
    subtotals: MobileAVMetric[];
    days: MobileAVCalendarDay[];
}

export interface MobileAVSummary {
    mode: "table" | "calendar" | "kanban";
    title: string;
    totalCount: number;
    views: Array<{id: string; name: string; active: boolean}>;
    metrics: MobileAVMetric[];
    groups: MobileAVGroup[];
    calendarMonths: MobileAVCalendarMonth[];
    undatedItems: MobileAVCardItem[];
}

export interface MobileAVRenderState {
    expanded?: boolean;
    selectedMonth?: string;
    collapsedGroups?: Set<string>;
    expandedGroups?: Set<string>;
}

const CALC_OPERATOR_LABELS: Record<string, string> = {
    "Count all": "计数",
    "Count values": "非空值",
    "Count unique values": "唯一值",
    "Count empty": "空值",
    "Count not empty": "非空",
    "Percent empty": "空值占比",
    "Percent not empty": "非空占比",
    "Percent unique values": "唯一占比",
    "Sum": "合计",
    "Average": "平均",
    "Median": "中位数",
    "Min": "最小",
    "Max": "最大",
    "Range": "范围",
    "Earliest": "最早",
    "Latest": "最晚",
    "Checked": "已勾选",
    "Unchecked": "未勾选",
    "Percent checked": "勾选占比",
    "Percent unchecked": "未勾选占比",
    "Template": "汇总",
};

const WEEKDAY_LABELS = ["周日", "周一", "周二", "周三", "周四", "周五", "周六"];

const formatTimestamp = (ms?: number) => {
    if (typeof ms !== "number" || !Number.isFinite(ms) || ms <= 0) {
        return "";
    }
    return dayjs(ms).format("YYYY-MM-DD");
};

const formatDateValue = (date?: IAVCellDateValue) => {
    if (!date) {
        return "";
    }
    if (date.formattedContent) {
        return date.formattedContent.trim();
    }
    if (!date.isNotEmpty) {
        return "";
    }
    const start = formatTimestamp(date.content);
    if (date.hasEndDate && date.isNotEmpty2) {
        const end = formatTimestamp(date.content2);
        if (start && end) {
            return `${start} → ${end}`;
        }
    }
    return start;
};

export const formatAVCellSummaryValue = (value?: IAVCellValue): string => {
    if (!value) {
        return "";
    }
    if (value.renderedContent && value.hasRenderTemplate) {
        return value.renderedContent.trim();
    }
    switch (value.type) {
        case "block":
            return (value.block?.content || "").trim();
        case "text":
            return (value.text?.content || "").trim();
        case "number":
            if (!value.number?.isNotEmpty) {
                return "";
            }
            return (value.number.formattedContent ?? (value.number.content !== undefined ? String(value.number.content) : "")).trim();
        case "select":
        case "mSelect":
            return (value.mSelect || []).map(item => item.content).filter(Boolean).join(" / ");
        case "date":
            return formatDateValue(value.date);
        case "created":
            return formatDateValue(value.created);
        case "updated":
            return formatDateValue(value.updated);
        case "checkbox":
            return value.checkbox?.checked ? "已勾选" : "";
        case "url":
            return (value.url?.content || "").trim();
        case "phone":
            return (value.phone?.content || "").trim();
        case "email":
            return (value.email?.content || "").trim();
        case "template":
            return (value.template?.content || value.renderedContent || "").trim();
        case "location":
            return (value.location?.name || value.location?.originalInput || "").trim();
        case "mAsset": {
            const assets = value.mAsset || [];
            if (!assets.length) {
                return "";
            }
            return assets.length === 1 ? (assets[0].name || "1 个附件") : `${assets.length} 个附件`;
        }
        case "relation":
            return (value.relation?.contents || []).map(formatAVCellSummaryValue).filter(Boolean).join("、");
        case "rollup":
            return (value.rollup?.contents || []).map(formatAVCellSummaryValue).filter(Boolean).join("、");
        default:
            return (value.renderedContent || "").trim();
    }
};

const formatNumericSubtotal = (sum: number, sample?: string) => {
    const rounded = Math.round(sum * 100) / 100;
    const prefixMatch = sample?.match(/^([^\d\-+.,\s]+)/);
    const suffixMatch = sample?.match(/([^\d\-+.,\s]+)$/);
    const prefix = prefixMatch ? prefixMatch[1] : "";
    const suffix = !prefix && suffixMatch ? suffixMatch[1] : "";
    const hasDecimals = sample ? /\.\d{2}/.test(sample) : false;
    const formattedNum = hasDecimals
        ? rounded.toLocaleString("zh-CN", {minimumFractionDigits: 2, maximumFractionDigits: 2})
        : rounded.toLocaleString("zh-CN", {maximumFractionDigits: 2});
    return `${prefix}${formattedNum}${suffix}`;
};

const computeNumericSubtotals = (items: MobileAVCardItem[]): MobileAVMetric[] => {
    const totals = new Map<string, {label: string; sum: number; count: number; sample?: string}>();
    items.forEach(item => {
        item.fields.forEach(field => {
            if (field.type !== "number" || typeof field.numValue !== "number" || !Number.isFinite(field.numValue)) {
                return;
            }
            const key = field.keyID || field.name;
            const entry = totals.get(key) || {label: field.name || "数值", sum: 0, count: 0, sample: field.numSample};
            entry.sum += field.numValue;
            entry.count++;
            if (!entry.sample && field.numSample) {
                entry.sample = field.numSample;
            }
            totals.set(key, entry);
        });
    });
    const metrics: MobileAVMetric[] = [];
    totals.forEach(entry => {
        if (entry.count > 0) {
            metrics.push({
                label: entry.label,
                value: formatNumericSubtotal(entry.sum, entry.sample),
                sublabel: "小计",
            });
        }
    });
    return metrics;
};

const extractCalcMetric = (col: IAVColumn): MobileAVMetric | undefined => {
    const calc = col.calc;
    if (!calc || !calc.operator || !calc.result) {
        return undefined;
    }
    const {operator, result} = calc;
    let value = "";
    if (operator === "Template") {
        value = String(result.number?.formattedContent ?? result.number?.content ?? result.text?.content ?? "").trim();
    } else if (operator === "Earliest" || operator === "Latest" || (operator === "Range" && (col.type === "date" || col.type === "created" || col.type === "updated"))) {
        const dateRes = result[col.type as "date" | "created" | "updated"];
        value = (dateRes?.formattedContent || "").trim();
    } else {
        value = String(result.number?.formattedContent ?? (result.number?.isNotEmpty ? result.number.content : "") ?? "").trim();
    }
    if (!value) {
        return undefined;
    }
    return {
        label: col.name || "统计",
        value,
        sublabel: CALC_OPERATOR_LABELS[operator] || operator,
    };
};

const getVisibleColumns = (view: IAVTable | IAVGallery): IAVColumn[] => {
    const cols = ("columns" in view && Array.isArray(view.columns)) ? view.columns :
        ("fields" in view && Array.isArray(view.fields)) ? view.fields : [];
    return cols.filter(col => !col.hidden);
};

const parseCellDateInfo = (value?: IAVCellValue): {dateMs?: number; dateKey?: string; monthKey?: string} => {
    if (!value) {
        return {};
    }
    const dateObj = value.type === "date" ? value.date :
        value.type === "created" ? value.created :
        value.type === "updated" ? value.updated : undefined;
    if (dateObj?.isNotEmpty && typeof dateObj.content === "number" && dateObj.content > 0) {
        const d = dayjs(dateObj.content);
        if (d.isValid()) {
            return {
                dateMs: dateObj.content,
                dateKey: d.format("YYYY-MM-DD"),
                monthKey: d.format("YYYY-MM"),
            };
        }
    }
    const text = (dateObj?.formattedContent || value.renderedContent || "").trim();
    const match = text.match(/(\d{4})[-/.](\d{1,2})[-/.](\d{1,2})/);
    if (match) {
        const year = match[1];
        const month = match[2].padStart(2, "0");
        const day = match[3].padStart(2, "0");
        const dateKey = `${year}-${month}-${day}`;
        const parsed = dayjs(dateKey);
        return {
            dateMs: parsed.isValid() ? parsed.valueOf() : undefined,
            dateKey,
            monthKey: `${year}-${month}`,
        };
    }
    return {};
};

const buildCardFromCells = (
    id: string,
    cells: IAVCell[],
    columns: IAVColumn[],
    omitKeyID?: string,
    dateKeyID?: string,
): MobileAVCardItem => {
    const cellByKey = new Map<string, IAVCell>();
    cells.forEach((cell, index) => {
        const keyID = cell.value?.keyID || columns[index]?.id;
        if (keyID) {
            cellByKey.set(keyID, cell);
        }
    });

    const primaryCol = columns.find(col => col.type === "block") || columns[0];
    const primaryCell = primaryCol?.id ? cellByKey.get(primaryCol.id) : cells[0];
    const primaryValue = primaryCell?.value;
    const title = formatAVCellSummaryValue(primaryValue) || "未命名条目";
    const docID = (primaryValue?.type === "block" && !primaryValue.isDetached && primaryValue.block?.id)
        ? primaryValue.block.id
        : undefined;

    let dateInfo: {dateMs?: number; dateKey?: string; monthKey?: string} = {};
    if (dateKeyID) {
        dateInfo = parseCellDateInfo(cellByKey.get(dateKeyID)?.value);
    }

    const fields: MobileAVFieldItem[] = [];
    columns.forEach((col, index) => {
        if ((primaryCol && col.id === primaryCol.id) || (omitKeyID && col.id === omitKeyID)) {
            return;
        }
        const cell = (col.id ? cellByKey.get(col.id) : undefined) || cells[index];
        const val = cell?.value;
        const text = formatAVCellSummaryValue(val);
        if (!text) {
            return;
        }
        const numVal = (col.type === "number" && val?.number?.isNotEmpty && typeof val.number.content === "number")
            ? val.number.content
            : undefined;
        fields.push({
            keyID: col.id || `col-${index}`,
            name: col.name || "",
            type: col.type || val?.type || "text",
            text,
            highlight: col.type === "number",
            numValue: numVal,
            numSample: numVal !== undefined ? (val?.number?.formattedContent || text) : undefined,
        });
    });

    return {id, title, docID, fields, ...dateInfo};
};

const extractItemsFromView = (
    view: IAVTable | IAVGallery,
    columns: IAVColumn[],
    omitKeyID?: string,
    dateKeyID?: string,
): MobileAVCardItem[] => {
    if ("rows" in view && Array.isArray(view.rows)) {
        return view.rows.map(row => buildCardFromCells(row.id, row.cells || [], columns, omitKeyID, dateKeyID));
    }
    if ("cards" in view && Array.isArray(view.cards)) {
        return view.cards.map(card => buildCardFromCells(card.id, card.values || [], columns, omitKeyID, dateKeyID));
    }
    return [];
};

const getViewItemCount = (view: IAVTable | IAVGallery, fallback: number): number => {
    if ("rowCount" in view && typeof view.rowCount === "number") {
        return view.rowCount;
    }
    if ("cardCount" in view && typeof view.cardCount === "number") {
        return view.cardCount;
    }
    return fallback;
};

const formatDayLabel = (dateKey: string) => {
    const d = dayjs(dateKey);
    if (!d.isValid()) {
        return dateKey;
    }
    return `${d.format("M月D日")} ${WEEKDAY_LABELS[d.day()]}`;
};

const formatMonthLabel = (monthKey: string) => {
    const [year, month] = monthKey.split("-");
    return year && month ? `${year}年${parseInt(month, 10)}月` : monthKey;
};

const buildCalendarTimeline = (items: MobileAVCardItem[]): {
    months: MobileAVCalendarMonth[];
    undated: MobileAVCardItem[];
} => {
    const monthMap = new Map<string, Map<string, MobileAVCardItem[]>>();
    const undated: MobileAVCardItem[] = [];

    items.forEach(item => {
        if (!item.monthKey || !item.dateKey) {
            undated.push(item);
            return;
        }
        let dayMap = monthMap.get(item.monthKey);
        if (!dayMap) {
            dayMap = new Map();
            monthMap.set(item.monthKey, dayMap);
        }
        const dayItems = dayMap.get(item.dateKey) || [];
        dayItems.push(item);
        dayMap.set(item.dateKey, dayItems);
    });

    const sortedMonths = Array.from(monthMap.keys()).sort((a, b) => b.localeCompare(a));
    const months: MobileAVCalendarMonth[] = sortedMonths.map(monthKey => {
        const dayMap = monthMap.get(monthKey);
        const sortedDays = Array.from(dayMap.keys()).sort((a, b) => b.localeCompare(a));
        const monthItems: MobileAVCardItem[] = [];
        const days: MobileAVCalendarDay[] = sortedDays.map(dateKey => {
            const dayItems = dayMap.get(dateKey) || [];
            monthItems.push(...dayItems);
            return {
                dateKey,
                label: formatDayLabel(dateKey),
                items: dayItems,
                subtotals: computeNumericSubtotals(dayItems),
            };
        });
        return {
            monthKey,
            label: formatMonthLabel(monthKey),
            count: monthItems.length,
            subtotals: computeNumericSubtotals(monthItems),
            days,
        };
    });

    return {months, undated};
};

export const extractMobileAVSummary = (data: IAV): MobileAVSummary => {
    const view = data.view;
    const columns = getVisibleColumns(view);
    const currentViewMeta = (data.views || []).find(item => item.id === data.viewID);
    const title = (data.name || currentViewMeta?.name || view.name || "多维表格").trim();

    const mode: "table" | "calendar" | "kanban" =
        data.viewType === "calendar" ? "calendar" :
        (data.viewType === "kanban" || Boolean(view.groups?.length)) ? "kanban" :
        "table";

    const views = (data.views || []).map(item => ({
        id: item.id || "",
        name: (item.name || "视图").trim(),
        active: item.id === data.viewID,
    })).filter(item => item.id);

    const groups: MobileAVGroup[] = [];
    let calendarMonths: MobileAVCalendarMonth[] = [];
    let undatedItems: MobileAVCardItem[] = [];
    let totalCount = 0;

    if (mode === "calendar") {
        const tableView = view as IAVTable;
        const dateKeyID = tableView.calendar?.dateKeyID ||
            columns.find(col => col.type === "date" || col.type === "created" || col.type === "updated")?.id;
        const items = extractItemsFromView(view, columns, dateKeyID, dateKeyID);
        totalCount = getViewItemCount(view, items.length);
        const timeline = buildCalendarTimeline(items);
        calendarMonths = timeline.months;
        undatedItems = timeline.undated;
    } else if (view.groups?.length) {
        const groupFieldID = view.groupKey?.id || view.group?.field;
        view.groups.forEach((groupView, idx) => {
            const typedGroup = groupView as IAVTable | IAVGallery;
            const groupCols = getVisibleColumns(typedGroup);
            const activeCols = groupCols.length ? groupCols : columns;
            const items = extractItemsFromView(typedGroup, activeCols, groupFieldID);
            const count = getViewItemCount(typedGroup, items.length);
            totalCount += count;
            if (groupView.groupHidden === 2 || (groupView.groupHidden === 1 && count === 0)) {
                return;
            }
            const groupTitle = formatAVCellSummaryValue(groupView.groupValue) || groupView.name || "未分组";
            groups.push({
                id: groupView.id || `group-${idx}`,
                title: groupTitle,
                count,
                items,
                subtotals: computeNumericSubtotals(items),
            });
        });
    } else {
        const items = extractItemsFromView(view, columns);
        totalCount = getViewItemCount(view, items.length);
        groups.push({
            id: "all",
            title: "",
            count: totalCount,
            items,
            subtotals: computeNumericSubtotals(items),
        });
    }

    const metrics: MobileAVMetric[] = [{
        label: "记录数",
        value: String(totalCount),
    }];
    columns.forEach(col => {
        const metric = extractCalcMetric(col);
        if (metric) {
            metrics.push(metric);
        }
    });

    return {mode, title, totalCount, views, metrics, groups, calendarMonths, undatedItems};
};

const renderCardHTML = (item: MobileAVCardItem, compact = false) => {
    const titleHTML = item.docID
        ? `<button type="button" class="av-mobile-summary__card-title av-mobile-summary__card-link" data-mobile-av-doc-id="${escapeAttr(item.docID)}"><span>${escapeHtml(item.title)}</span><svg aria-hidden="true"><use xlink:href="#iconRight"></use></svg></button>`
        : `<div class="av-mobile-summary__card-title">${escapeHtml(item.title)}</div>`;
    const fieldsHTML = item.fields.length
        ? `<div class="av-mobile-summary__card-fields">${item.fields.map(field =>
            `<div class="av-mobile-summary__field${field.highlight ? " av-mobile-summary__field--highlight" : ""}">
                ${field.name ? `<span class="av-mobile-summary__field-name">${escapeHtml(field.name)}</span>` : ""}
                <span class="av-mobile-summary__field-value">${escapeHtml(field.text)}</span>
            </div>`).join("")}</div>`
        : "";
    return `<div class="av-mobile-summary__card${compact ? " av-mobile-summary__card--compact" : ""}" data-item-id="${escapeAttr(item.id)}">${titleHTML}${fieldsHTML}</div>`;
};

const renderMetricsHTML = (metrics: MobileAVMetric[]) =>
    `<div class="av-mobile-summary__metrics">${metrics.map(metric =>
        `<div class="av-mobile-summary__metric">
            <span class="av-mobile-summary__metric-label">${escapeHtml(metric.label)}${metric.sublabel ? ` · ${escapeHtml(metric.sublabel)}` : ""}</span>
            <strong class="av-mobile-summary__metric-value">${escapeHtml(metric.value)}</strong>
        </div>`).join("")}</div>`;

const renderCalendarBodyHTML = (summary: MobileAVSummary, state: MobileAVRenderState) => {
    if (!summary.calendarMonths.length && !summary.undatedItems.length) {
        return `${renderMetricsHTML(summary.metrics)}<div class="av-mobile-summary__empty">暂无日历记录</div>`;
    }
    const activeMonthKey = state.selectedMonth &&
        (state.selectedMonth === "all" || summary.calendarMonths.some(m => m.monthKey === state.selectedMonth))
        ? state.selectedMonth
        : (summary.calendarMonths[0]?.monthKey || "all");

    const monthTabsHTML = summary.calendarMonths.length
        ? `<div class="av-mobile-summary__months">
            ${summary.calendarMonths.map(m =>
                `<button type="button" class="av-mobile-summary__month${activeMonthKey === m.monthKey ? " av-mobile-summary__month--active" : ""}" data-mobile-av-month="${escapeAttr(m.monthKey)}">${escapeHtml(m.label)}<span>${m.count}</span></button>`
            ).join("")}
            ${summary.calendarMonths.length > 1 ? `<button type="button" class="av-mobile-summary__month${activeMonthKey === "all" ? " av-mobile-summary__month--active" : ""}" data-mobile-av-month="all">全部<span>${summary.totalCount}</span></button>` : ""}
        </div>`
        : "";

    const activeMonth = summary.calendarMonths.find(m => m.monthKey === activeMonthKey);
    const activeMetrics: MobileAVMetric[] = activeMonth
        ? [{label: `${activeMonth.label}记录`, value: String(activeMonth.count)}, ...activeMonth.subtotals]
        : summary.metrics;

    const visibleMonths = activeMonth ? [activeMonth] : summary.calendarMonths;
    const timelineHTML = visibleMonths.map(month => {
        const monthHeading = activeMonthKey === "all"
            ? `<div class="av-mobile-summary__month-heading"><span>${escapeHtml(month.label)}</span><small>${month.count} 条${month.subtotals[0] ? ` · ${escapeHtml(month.subtotals[0].value)}` : ""}</small></div>`
            : "";
        const daysHTML = month.days.map(day => {
            const subtotalBadge = day.subtotals.length
                ? `<span class="av-mobile-summary__day-total">${day.subtotals.map(s => escapeHtml(s.value)).join(" · ")}</span>`
                : "";
            return `<div class="av-mobile-summary__day">
                <div class="av-mobile-summary__day-header">
                    <span class="av-mobile-summary__day-label">${escapeHtml(day.label)}</span>
                    ${subtotalBadge}
                </div>
                <div class="av-mobile-summary__day-items">${day.items.map(item => renderCardHTML(item, true)).join("")}</div>
            </div>`;
        }).join("");
        return `${monthHeading}${daysHTML}`;
    }).join("");

    const undatedHTML = (activeMonthKey === "all" || !summary.calendarMonths.length) && summary.undatedItems.length
        ? `<div class="av-mobile-summary__day">
            <div class="av-mobile-summary__day-header"><span class="av-mobile-summary__day-label">未设置日期</span><span class="av-mobile-summary__day-total">${summary.undatedItems.length} 条</span></div>
            <div class="av-mobile-summary__day-items">${summary.undatedItems.map(item => renderCardHTML(item, true)).join("")}</div>
        </div>`
        : "";

    return `${monthTabsHTML}${renderMetricsHTML(activeMetrics)}<div class="av-mobile-summary__timeline">${timelineHTML}${undatedHTML}</div>`;
};

const renderKanbanBodyHTML = (summary: MobileAVSummary, state: MobileAVRenderState) => {
    const collapsedGroups = state.collapsedGroups || new Set<string>();
    const expandedGroups = state.expandedGroups || new Set<string>();
    const overviewHTML = summary.groups.length
        ? `<div class="av-mobile-summary__lanes-overview">${summary.groups.map(group => {
            const sub = group.subtotals[0] ? ` · ${escapeHtml(group.subtotals[0].value)}` : "";
            return `<button type="button" class="av-mobile-summary__lane-pill" data-mobile-av-lane-toggle="${escapeAttr(group.id)}">
                <span>${escapeHtml(group.title)}</span>
                <small>${group.count}${sub}</small>
            </button>`;
        }).join("")}</div>`
        : "";

    const lanesHTML = summary.groups.map(group => {
        const isCollapsed = collapsedGroups.has(group.id);
        const isExpanded = expandedGroups.has(group.id);
        const visibleItems = isCollapsed ? [] : (isExpanded ? group.items : group.items.slice(0, MOBILE_AV_KANBAN_LANE_PREVIEW));
        const hiddenCount = group.items.length - visibleItems.length;
        const subtotalText = group.subtotals.map(s => `${s.label} ${s.value}`).join(" · ");
        const bodyHTML = isCollapsed
            ? ""
            : `<div class="av-mobile-summary__lane-body">
                ${visibleItems.length
                    ? `<div class="av-mobile-summary__cards">${visibleItems.map(item => renderCardHTML(item, true)).join("")}</div>`
                    : "<div class=\"av-mobile-summary__empty\">暂无记录</div>"}
                ${hiddenCount > 0
                    ? `<button type="button" class="av-mobile-summary__lane-more" data-mobile-av-lane-expand="${escapeAttr(group.id)}">展开本组其余 ${hiddenCount} 条</button>`
                    : (isExpanded && group.items.length > MOBILE_AV_KANBAN_LANE_PREVIEW
                        ? `<button type="button" class="av-mobile-summary__lane-more" data-mobile-av-lane-collapse="${escapeAttr(group.id)}">收起本组</button>`
                        : "")}
            </div>`;
        return `<div class="av-mobile-summary__lane${isCollapsed ? " av-mobile-summary__lane--collapsed" : ""}">
            <button type="button" class="av-mobile-summary__lane-header" data-mobile-av-lane-toggle="${escapeAttr(group.id)}" aria-expanded="${!isCollapsed}">
                <span class="av-mobile-summary__lane-title">${escapeHtml(group.title)}</span>
                <span class="av-mobile-summary__lane-meta">
                    ${subtotalText ? `<span class="av-mobile-summary__lane-subtotal">${escapeHtml(subtotalText)}</span>` : ""}
                    <span class="av-mobile-summary__lane-count">${group.count} 条</span>
                    <svg class="av-mobile-summary__lane-arrow" aria-hidden="true"><use xlink:href="#iconDown"></use></svg>
                </span>
            </button>
            ${bodyHTML}
        </div>`;
    }).join("");

    return `${renderMetricsHTML(summary.metrics)}${overviewHTML}<div class="av-mobile-summary__lanes">${lanesHTML || "<div class=\"av-mobile-summary__empty\">暂无分组</div>"}</div>`;
};

const renderTableBodyHTML = (summary: MobileAVSummary, expanded: boolean) => {
    let remaining = expanded ? Number.MAX_SAFE_INTEGER : MOBILE_AV_INITIAL_LIMIT;
    let totalRendered = 0;
    let totalAvailable = 0;
    const groupsHTML = summary.groups.map(group => {
        totalAvailable += group.items.length;
        const slice = remaining > 0 ? group.items.slice(0, remaining) : [];
        remaining -= slice.length;
        totalRendered += slice.length;
        if (!slice.length && group.items.length > 0) {
            return "";
        }
        const cards = slice.length
            ? `<div class="av-mobile-summary__cards">${slice.map(item => renderCardHTML(item, false)).join("")}</div>`
            : "<div class=\"av-mobile-summary__empty\">暂无记录</div>";
        return `<div class="av-mobile-summary__group">${cards}</div>`;
    }).join("");

    const toggleHTML = totalAvailable > MOBILE_AV_INITIAL_LIMIT
        ? `<button type="button" class="av-mobile-summary__toggle" data-mobile-av-toggle="${expanded ? "collapse" : "expand"}">${expanded ? "收起列表" : `展开其余 ${totalAvailable - totalRendered} 条（共 ${summary.totalCount} 条）`}</button>`
        : "";

    return `${renderMetricsHTML(summary.metrics)}${groupsHTML || "<div class=\"av-mobile-summary__empty\">暂无记录</div>"}${toggleHTML}`;
};

export const renderMobileAVSummaryHTML = (summary: MobileAVSummary, stateOrExpanded: boolean | MobileAVRenderState = false) => {
    const state: MobileAVRenderState = typeof stateOrExpanded === "boolean"
        ? {expanded: stateOrExpanded}
        : stateOrExpanded;

    const viewsHTML = summary.views.length > 1
        ? `<div class="av-mobile-summary__views">${summary.views.map(view =>
            `<button type="button" class="av-mobile-summary__view${view.active ? " av-mobile-summary__view--active" : ""}" data-mobile-av-view-id="${escapeAttr(view.id)}">${escapeHtml(view.name)}</button>`
        ).join("")}</div>`
        : "";

    const badgeLabel = summary.mode === "calendar" ? "月历摘要" :
        summary.mode === "kanban" ? "看板摘要" : "只读摘要";

    const bodyHTML = summary.mode === "calendar"
        ? renderCalendarBodyHTML(summary, state)
        : summary.mode === "kanban"
            ? renderKanbanBodyHTML(summary, state)
            : renderTableBodyHTML(summary, state.expanded === true);

    return `<div class="av-mobile-summary av-mobile-summary--${summary.mode}" contenteditable="false">
        <div class="av-mobile-summary__header">
            <div class="av-mobile-summary__title">
                <svg aria-hidden="true"><use xlink:href="#iconDatabase"></use></svg>
                <span>${escapeHtml(summary.title)}</span>
            </div>
            <span class="av-mobile-summary__badge">${badgeLabel}</span>
        </div>
        ${viewsHTML}
        ${bodyHTML}
    </div>`;
};
