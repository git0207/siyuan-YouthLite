import * as assert from "node:assert/strict";
import {test} from "node:test";
import {
    extractMobileAVSummary,
    formatAVCellSummaryValue,
    MOBILE_AV_INITIAL_LIMIT,
    MOBILE_AV_KANBAN_LANE_PREVIEW,
    renderMobileAVSummaryHTML,
} from "./mobileSummaryCore";

test("formatAVCellSummaryValue formats all common AV field types cleanly", () => {
    assert.equal(formatAVCellSummaryValue({type: "block", block: {content: "午餐", id: "doc1"}}), "午餐");
    assert.equal(formatAVCellSummaryValue({type: "number", number: {isNotEmpty: true, content: 38.5, formattedContent: "¥38.50"}}), "¥38.50");
    assert.equal(formatAVCellSummaryValue({type: "number", number: {isNotEmpty: false}}), "");
    assert.equal(formatAVCellSummaryValue({type: "mSelect", mSelect: [{content: "餐饮", color: "1"}, {content: "日常", color: "2"}]}), "餐饮 / 日常");
    assert.equal(formatAVCellSummaryValue({type: "date", date: {isNotEmpty: true, formattedContent: "2026-12-27"}}), "2026-12-27");
    assert.equal(formatAVCellSummaryValue({type: "checkbox", checkbox: {checked: true}}), "已勾选");
    assert.equal(formatAVCellSummaryValue({type: "checkbox", checkbox: {checked: false}}), "");
    assert.equal(formatAVCellSummaryValue({type: "mAsset", mAsset: [{type: "image", name: "receipt.png", content: "assets/receipt.png"}]}), "receipt.png");
    assert.equal(formatAVCellSummaryValue({type: "mAsset", mAsset: [
        {type: "image", name: "a.png", content: "a"},
        {type: "image", name: "b.png", content: "b"},
    ]}), "2 个附件");
});

test("table mode builds global metrics, visible fields, linked doc IDs, and pagination", () => {
    const rows = Array.from({length: MOBILE_AV_INITIAL_LIMIT + 2}, (_, idx) => ({
        id: `r${idx + 1}`,
        cells: [
            {value: {keyID: "c-title", type: "block", isDetached: idx > 0, block: {id: `b${idx + 1}`, content: `记录 ${idx + 1}`}}},
            {value: {keyID: "c-type", type: "select", mSelect: [{content: "生活", color: "1"}]}},
            {value: {keyID: "c-amount", type: "number", number: {isNotEmpty: true, content: 10, formattedContent: "¥10.00"}}},
            {value: {keyID: "c-hidden", type: "text", text: {content: "不应显示"}}},
        ],
    }));
    const data = {
        id: "av-ledger",
        name: "2026年支出",
        viewID: "v-table",
        viewType: "table",
        views: [
            {id: "v-table", name: "表格", type: "table"},
            {id: "v-cal", name: "月历", type: "calendar"},
            {id: "v-kanban", name: "看板", type: "kanban"},
        ],
        view: {
            id: "v-table",
            name: "表格",
            rowCount: rows.length,
            columns: [
                {id: "c-title", name: "内容", type: "block"},
                {id: "c-type", name: "类型", type: "select"},
                {id: "c-amount", name: "金额", type: "number", calc: {operator: "Sum", result: {number: {isNotEmpty: true, content: 140, formattedContent: "¥140.00"}}}},
                {id: "c-hidden", name: "隐藏列", type: "text", hidden: true},
            ],
            rows,
        },
    } as unknown as IAV;

    const summary = extractMobileAVSummary(data);
    assert.equal(summary.mode, "table");
    assert.equal(summary.totalCount, MOBILE_AV_INITIAL_LIMIT + 2);
    assert.equal(summary.groups[0].items[0].docID, "b1");
    assert.equal(summary.groups[0].items[1].docID, undefined);

    const collapsed = renderMobileAVSummaryHTML(summary, {expanded: false});
    assert.match(collapsed, /只读摘要/);
    assert.match(collapsed, /¥140\.00/);
    assert.match(collapsed, /data-mobile-av-doc-id="b1"/);
    assert.match(collapsed, /data-mobile-av-toggle="expand"/);
    assert.doesNotMatch(collapsed, /不应显示/);

    const expanded = renderMobileAVSummaryHTML(summary, {expanded: true});
    assert.match(expanded, /data-mobile-av-toggle="collapse"/);
    assert.match(expanded, /记录 14/);
});

test("calendar mode groups by month and day, computes monthly/daily subtotals, and omits redundant date field", () => {
    const data = {
        id: "av-ledger",
        name: "2026年支出",
        viewID: "v-cal",
        viewType: "calendar",
        views: [
            {id: "v-table", name: "表格", type: "table"},
            {id: "v-cal", name: "月历", type: "calendar"},
        ],
        view: {
            id: "v-cal",
            name: "月历",
            calendar: {dateKeyID: "c-date", colorKeyID: "", weekStart: 1},
            rowCount: 3,
            columns: [
                {id: "c-title", name: "内容", type: "block"},
                {id: "c-date", name: "日期", type: "date"},
                {id: "c-amount", name: "金额", type: "number"},
                {id: "c-type", name: "类型", type: "select"},
            ],
            rows: [
                {
                    id: "r1",
                    cells: [
                        {value: {keyID: "c-title", type: "block", isDetached: true, block: {content: "午饭"}}},
                        {value: {keyID: "c-date", type: "date", date: {isNotEmpty: true, formattedContent: "2026-11-18"}}},
                        {value: {keyID: "c-amount", type: "number", number: {isNotEmpty: true, content: 35, formattedContent: "¥35.00"}}},
                        {value: {keyID: "c-type", type: "select", mSelect: [{content: "餐饮", color: "1"}]}},
                    ],
                },
                {
                    id: "r2",
                    cells: [
                        {value: {keyID: "c-title", type: "block", isDetached: true, block: {content: "晚饭"}}},
                        {value: {keyID: "c-date", type: "date", date: {isNotEmpty: true, formattedContent: "2026-11-18"}}},
                        {value: {keyID: "c-amount", type: "number", number: {isNotEmpty: true, content: 45.5, formattedContent: "¥45.50"}}},
                        {value: {keyID: "c-type", type: "select", mSelect: [{content: "餐饮", color: "1"}]}},
                    ],
                },
                {
                    id: "r3",
                    cells: [
                        {value: {keyID: "c-title", type: "block", isDetached: true, block: {content: "十月话费"}}},
                        {value: {keyID: "c-date", type: "date", date: {isNotEmpty: true, formattedContent: "2026-10-05"}}},
                        {value: {keyID: "c-amount", type: "number", number: {isNotEmpty: true, content: 50, formattedContent: "¥50.00"}}},
                        {value: {keyID: "c-type", type: "select", mSelect: [{content: "通讯", color: "2"}]}},
                    ],
                },
            ],
        },
    } as unknown as IAV;

    const summary = extractMobileAVSummary(data);
    assert.equal(summary.mode, "calendar");
    assert.equal(summary.calendarMonths.length, 2);
    assert.equal(summary.calendarMonths[0].monthKey, "2026-11");
    assert.equal(summary.calendarMonths[0].count, 2);
    assert.equal(summary.calendarMonths[0].subtotals[0].value, "¥80.50");
    assert.equal(summary.calendarMonths[0].days.length, 1);
    assert.equal(summary.calendarMonths[0].days[0].subtotals[0].value, "¥80.50");
    // 日期列已归入时间轴分组头，卡片内部不再重复展示
    assert.equal(summary.calendarMonths[0].days[0].items[0].fields.some(f => f.keyID === "c-date"), false);

    // 默认选中最新有数据的月份 2026-11
    const novHTML = renderMobileAVSummaryHTML(summary, {});
    assert.match(novHTML, /月历摘要/);
    assert.match(novHTML, /2026年11月/);
    assert.match(novHTML, /¥80\.50/);
    assert.match(novHTML, /午饭/);
    assert.doesNotMatch(novHTML, /十月话费/);

    // 切换到 2026-10 后展示十月数据
    const octHTML = renderMobileAVSummaryHTML(summary, {selectedMonth: "2026-10"});
    assert.match(octHTML, /十月话费/);
    assert.match(octHTML, /¥50\.00/);
    assert.doesNotMatch(octHTML, /午饭/);
});

test("kanban mode renders lane overview, collapsible lanes with subtotals, and per-lane preview expansion", () => {
    const foodCards = Array.from({length: MOBILE_AV_KANBAN_LANE_PREVIEW + 2}, (_, idx) => ({
        id: `food-${idx + 1}`,
        values: [
            {value: {keyID: "k-name", type: "block", isDetached: true, block: {content: `餐饮条目 ${idx + 1}`}}},
            {value: {keyID: "k-type", type: "select", mSelect: [{content: "餐饮", color: "1"}]}},
            {value: {keyID: "k-amount", type: "number", number: {isNotEmpty: true, content: 20, formattedContent: "¥20.00"}}},
        ],
    }));
    const data = {
        id: "av-ledger",
        name: "2026年支出",
        viewID: "v-kanban",
        viewType: "kanban",
        views: [{id: "v-kanban", name: "看板", type: "kanban"}],
        view: {
            id: "v-kanban",
            groupKey: {id: "k-type", name: "类型", type: "select"},
            fields: [
                {id: "k-name", name: "内容", type: "block"},
                {id: "k-type", name: "类型", type: "select"},
                {id: "k-amount", name: "金额", type: "number"},
            ],
            groups: [
                {
                    id: "g-food",
                    groupValue: {type: "select", mSelect: [{content: "餐饮", color: "1"}]},
                    cardCount: foodCards.length,
                    cards: foodCards,
                },
            ],
        },
    } as unknown as IAV;

    const summary = extractMobileAVSummary(data);
    assert.equal(summary.mode, "kanban");
    assert.equal(summary.groups[0].title, "餐饮");
    assert.equal(summary.groups[0].subtotals[0].value, "¥100.00");
    // 看板分组字段已显示在泳道头部，卡片内不再重复
    assert.equal(summary.groups[0].items[0].fields.some(f => f.keyID === "k-type"), false);

    const previewHTML = renderMobileAVSummaryHTML(summary, {});
    assert.match(previewHTML, /看板摘要/);
    assert.match(previewHTML, /data-mobile-av-lane-toggle="g-food"/);
    assert.match(previewHTML, /展开本组其余 2 条/);
    assert.doesNotMatch(previewHTML, /餐饮条目 5/);

    const expandedHTML = renderMobileAVSummaryHTML(summary, {expandedGroups: new Set(["g-food"])});
    assert.match(expandedHTML, /餐饮条目 5/);
    assert.match(expandedHTML, /收起本组/);

    const collapsedHTML = renderMobileAVSummaryHTML(summary, {collapsedGroups: new Set(["g-food"])});
    assert.doesNotMatch(collapsedHTML, /餐饮条目 1/);
});
