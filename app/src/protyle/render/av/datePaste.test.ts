import * as assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {test} from "node:test";
import {runInNewContext} from "node:vm";
import {ModuleKind, ScriptTarget, transpileModule} from "typescript";
import {isAVDateType, isAVReadonlyType, isAVTextType} from "./capabilities";
import {cloneAVCellValueSnapshot, createAVCellUpdateOperation, genEmptyAVCellValue} from "./cellValue";
import {rebindAVCellValue} from "./dragFillValue";
import {formatDateValue, getAVPasteDateOrder, parseAVPastedDate, parseDateValue} from "./dateFormat";
import type {IAVSelectedCell} from "./selectionState";
import {getAVRelationHost} from "./host";

const isCellUpdate = (operation: IOperation): operation is Extract<IOperation, {action: "updateAttrViewCell"}> =>
    operation.action === "updateAttrViewCell";

test("infer date order per column, using only valid evidence and asking once for unresolved dates", () => {
    const dates = ["11/1/2026", "11/2/2026", "11/3/2026", "11/8/2026"];
    assert.deepEqual(getAVPasteDateOrder(dates), {sample: "11/1/2026"});
    assert.deepEqual(getAVPasteDateOrder([...dates, "11/15/2026"]), {order: "month-day-year"});
    assert.deepEqual(getAVPasteDateOrder(["15/11/2026", ...dates]), {order: "day-month-year"});
    assert.deepEqual(getAVPasteDateOrder([...dates, "11/15/2026", "15/11/2026"]), {sample: "11/1/2026"});
    assert.deepEqual(getAVPasteDateOrder(["2/30/2026", "11/1/2026 09:35:20"]), {sample: "11/1/2026 09:35:20"});
    assert.deepEqual(getAVPasteDateOrder(["11/1/2026", "11/2/2026"], ["2026-11-01"]), {order: "month-day-year"});
    assert.deepEqual(getAVPasteDateOrder(["11/1/2026"], ["2026-01-11"]), {});
    assert.deepEqual(getAVPasteDateOrder(["", "2026/11/1", "29/2/2024", "4/4/2026"]), {});
    assert.equal(parseAVPastedDate("4/4/2026", "").content, new Date(2026, 3, 4).getTime());
});

const loadPaste = (isMobile: () => boolean) => {
    Object.defineProperty(globalThis, "window", {configurable: true,
        value: {siyuan: {languages: JSON.parse(readFileSync("appearance/langs/en.json", "utf8"))}}});
    const source = readFileSync("src/protyle/render/av/cell.ts", "utf8");
    const fragment = source.slice(source.indexOf("export const genCellValue ="), source.indexOf("export const cellScrollIntoView =")) +
        source.slice(source.indexOf("export const updateCellsValue ="), source.indexOf("export const updateAttrViewCellInOtherElements ="));
    const exports = {} as Pick<typeof import("./cell"), "updateCellsValue">;
    runInNewContext(transpileModule(fragment, {compilerOptions: {
        module: ModuleKind.CommonJS, target: ScriptTarget.ES2021,
    }}).outputText, {exports, isAVDateType, isAVReadonlyType, isAVTextType, cloneAVCellValueSnapshot, createAVCellUpdateOperation,
        genEmptyAVCellValue, rebindAVCellValue, formatDateValue, parseDateValue, parseAVPastedDate, getAVRelationHost, isMobile,
        getAVBatchEditMode: () => "replace", getCellValueText: () => "stored date",
        objEquals: (first: unknown, second: unknown) => JSON.stringify(first) === JSON.stringify(second)});
    return exports.updateCellsValue;
};

test("desktop amount paste validates the whole value and preserves undo", async () => {
    let mobile = false;
    const update = loadPaste(() => mobile);
    const column: IAVColumn = {id: "amount", name: "Amount", type: "number"};
    const stored: IAVCellValue = {id: "value", keyID: column.id, blockID: "row", type: "number",
        number: {content: 99, isNotEmpty: true}};
    const selected: IAVSelectedCell = {groupID: "", rowID: "row", colID: column.id, rowIndex: 0, colIndex: 0, column,
        cell: {id: stored.id, value: stored, valueType: "number", bgColor: "", color: ""}};
    const block = {dataset: {avId: "database", nodeId: "database-block"}, getAttribute: () => "table"} as unknown as HTMLElement;
    const paste = (value: string, html?: string) => update({} as IProtyle, block, value, undefined, [column], html,
        true, false, false, [selected], false, false);
    for (const [value, expected] of [["1,234.56", 1234.56], ["￥ 2,500", 2500], ["-¥1,000.50", -1000.5],
        ["$-12,345", -12345], ["(€1,234,567.89)", -1234567.89], ["0.00", 0], ["3e2", 300]] as const) {
        const result = await paste(value, "<td>" + value + "</td>");
        assert.equal(result.doOperations.find(isCellUpdate)?.data.number.content, expected, value);
        assert.equal(result.undoOperations.find(isCellUpdate)?.data.number.content, 99);
    }
    for (const value of ["1,23", "1,234oops", "￥", "1e999"]) {
        assert.equal((await paste(value, "")).doOperations.length, 0, value);
    }
    assert.equal((await paste("1,234", "")).doOperations.find(isCellUpdate).data.number.content, 1234);
    assert.equal((await paste("1,234")).doOperations.find(isCellUpdate).data.number.content, 1);
    mobile = true;
    assert.equal((await paste("1,234", "")).doOperations.find(isCellUpdate).data.number.content, 1);
});

test("date paste preserves stored values on invalid text and supports explicit clearing and calendar conversion", async () => {
    let mobile = false;
    const update = loadPaste(() => mobile);
    const stored: IAVCellValue = {id: "date-value", keyID: "birthday", blockID: "row", type: "date",
        date: {content: new Date(2024, 0, 2, 3, 4, 5, 123).valueOf(), isNotEmpty: true, isNotTime: false}};
    const snapshot = JSON.stringify(stored);
    const block = {dataset: {avId: "database", nodeId: "database-block"},
        getAttribute: () => "table"} as unknown as HTMLElement;
    const paste = (value: string | undefined, format: TAVDateFormat, html?: string, order?: "month-day-year" | "day-month-year") => {
        const column: IAVColumn = {id: "birthday", name: "Birthday", type: "date", dateFormat: format,
            date: {autoFillNow: false, fillSpecificTime: true}};
        const selected: IAVSelectedCell = {groupID: "", rowID: "row", colID: column.id, rowIndex: 0, colIndex: 0, column,
            cell: {id: stored.id, value: stored, valueType: "date", bgColor: "", color: ""}};
        return update({} as IProtyle, block, value, undefined, [column], html,
            true, false, false, [selected], false, false, order);
    };
    window.siyuan.languages = JSON.parse(readFileSync("appearance/langs/tr.json", "utf8"));
    window.siyuan.config = {lang: "tr"} as typeof window.siyuan.config;
    for (const text of ["12 EKIM 2024", "12 EKİM 2024", "12 MAYIS 2024", "12 Mayıs 2024"]) {
        const operations = await paste(text, "full");
        assert.equal(operations.doOperations.length, 1, text);
        assert.equal(operations.undoOperations.find(isCellUpdate).data.date.content, stored.date.content);
        assert.equal(JSON.stringify(stored), snapshot);
    }
    const invalid = await paste("32 EKIM 2024", "full");
    assert.equal(invalid.doOperations.length, 0);
    assert.equal(invalid.undoOperations.length, 0);
    assert.equal(JSON.stringify(stored), snapshot);
    window.siyuan.languages = JSON.parse(readFileSync("appearance/langs/en.json", "utf8"));
    window.siyuan.config.lang = "en_US";
    for (const format of ["", "full", "day-month-year", "month-day-year", "year-month-day"] as TAVDateFormat[]) {
        for (const text of ["2024/2/29", "2024.02.29", "2024年2月29日", "2024/2/29 9:08:07"]) {
            const operations = await paste(text, format, "<td>" + text + "</td>");
            const date = operations.doOperations.find(isCellUpdate)?.data.date;
            assert.ok(date, text);
            assert.equal(date.isNotTime, !text.includes(":"));
            assert.equal(date.content, text.includes(":") ? new Date(2024, 1, 29, 9, 8, 7).getTime() : new Date(2024, 1, 29).getTime());
            assert.equal(operations.undoOperations.find(isCellUpdate).data.date.content, stored.date.content);
        }
    }
    for (const [text, format, month, day] of [
        ["1/2/2024", "month-day-year", 1, 2], ["1/2/2024", "day-month-year", 2, 1],
        ["29/2/2024", "full", 2, 29], ["2/29/2024", "", 2, 29],
    ] as const) {
        const operations = await paste(text, format, "<p>" + text + "</p>");
        assert.equal(operations.doOperations.find(isCellUpdate).data.date.content, new Date(2024, month - 1, day).getTime());
    }
    const excel = await paste("2024-02-29T12:00:00", "full", "<td>2/29/24</td>");
    assert.equal(excel.doOperations.find(isCellUpdate).data.date.content, new Date(2024, 1, 29, 12).getTime());
    const chosen = await paste("11/1/2026 09:15", "day-month-year", "<td>11/1/2026 09:15</td>", "month-day-year");
    const result = chosen.doOperations.find(isCellUpdate).data.date;
    assert.equal(result.content, new Date(2026, 10, 1, 9, 15).getTime());
    assert.equal(result.formattedContent, "01/11/2026 09:15");
    for (const text of ["2025/2/29", "2024/2/29 24:01", "2024/2/29 12:34:60", "45351", "1/2/2024"]) {
        assert.equal((await paste(text, "", "<p>date</p>")).doOperations.length, 0, text);
    }
    mobile = true;
    assert.equal((await paste("2024/2/29", "", "<td>2024/2/29</td>")).doOperations.length, 0);
    mobile = false;
    assert.equal((await paste("2024/2/29", "")).doOperations.length, 0);
    for (const format of ["full", "lunar"] as TAVDateFormat[]) {
        for (const text of ["not a date", "2025-02-30", "Chinese lunar 2026, Leap Month 6, day 1",
            "2025-07-25 → invalid end"]) {
            const operations = await paste(text, format);
            assert.equal(operations.doOperations.length, 0, `${format}: ${text}`);
            assert.equal(operations.undoOperations.length, 0);
            assert.equal(JSON.stringify(stored), snapshot);
        }
        for (const empty of [undefined, ""]) {
            const operations = await paste(empty, format);
            const operation = operations.doOperations.find(isCellUpdate);
            assert.ok(operation);
            assert.equal(operation.data.date.isNotEmpty, false, "explicit clearing remains available");
        }
        for (const text of ["July 25, 2025 14:07", "Chinese lunar 2025, Leap Month 6, day 1 14:07"]) {
            const operations = await paste(text, format);
            const operation = operations.doOperations.find(isCellUpdate);
            assert.ok(operation);
            assert.equal(operation.data.date.content, new Date(2025, 6, 25, 14, 7).valueOf());
            assert.equal(operations.undoOperations.find(isCellUpdate).data.date.content,
                stored.date.content);
        }
    }
});
