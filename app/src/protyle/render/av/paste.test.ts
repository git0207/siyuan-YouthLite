import {describe, it} from "node:test";
import * as assert from "node:assert/strict";
import {join} from "node:path";
import {readFileSync} from "node:fs";
import {ScriptTarget, transpileModule} from "typescript";
import {browserSources, canRunBrowser, runBrowserCase} from "../../../datePicker/test/browser";
import {
    compactAVCellOperations,
    getAVNestedPasteItemIDs,
    getAVPasteCellValue,
    getAVPasteContentRowCount,
    getAVPasteValueForType,
    getAVPasteMatrixWidth,
    getUniqueAVPasteColumnName,
    inferAVPasteColumnType,
    isAVPasteHeaderCandidate,
    shouldShowAVPasteSkeleton,
} from "./paste";

it("Excel date metadata survives HTML parsing and only affects date columns", {skip: !canRunBrowser}, async () => {
    const result = await runBrowserCase(async sources => {
        const api = {} as typeof import("./paste");
        new Function("exports", sources.paste)(api);
        const read = (date1904: boolean) => {
            const doc = new DOMParser().parseFromString('<style>.xl65 {mso-number-format:"Short Date";}</style>' +
                '<table><tr><td class="xl65" x:num="45351.5">2/29/24</td><td x:num="45351">45351</td></tr>' +
                '<tr><td style="mso-number-format:yyyy/mm/dd" x:num="61">3/1/00</td>' +
                '<td class="xl65" x:num="60">invalid</td></tr></table>', "text/html");
            api.preserveExcelDates(doc, date1904);
            const template = document.createElement("template");
            template.innerHTML = doc.body.innerHTML;
            return Array.from(template.content.querySelectorAll("td"), cell =>
                api.getAVPasteValueForType(cell.textContent, "date", cell.dataset.avExcelDate));
        };
        return JSON.stringify([read(false), read(true)[0], api.getAVPasteValueForType("2/29/24", "text", "2024-02-29")]);
    }, browserSources({paste: join(__dirname, "paste.ts")}), "", {show: false});
    assert.match(result, /\[\["2024-02-29T12:00:00","45351","1900-03-01","invalid"\],"2028-03-01T12:00:00","2\/29\/24"\]/);
});

it("date paste previews both orders and cancels the entire matrix before writing", {skip: !canRunBrowser}, async () => {
    const source = readFileSync("src/protyle/util/insertHTML.ts", "utf8");
    const sources = browserSources({dates: join(__dirname, "dateFormat.ts"), paste: join(__dirname, "paste.ts")});
    sources.matrix = transpileModule(source.slice(source.indexOf("const chooseAVPasteDateOrder ="),
        source.indexOf("const pasteAVMatrixWithSkeleton =")), {compilerOptions: {target: ScriptTarget.ES2021}}).outputText;
    const result = await runBrowserCase(async scripts => {
        const api = {} as typeof import("./dateFormat") & typeof import("./paste");
        for (const code of [scripts.dates, scripts.paste]) new Function("exports", "require", code)(api, () => ({}));
        const columns = [{id: "a", type: "text"}, {id: "b", type: "date", name: "Date"}];
        const view = {columns, rows: [{id: "r", cells: [] as IAVCell[]}]};
        document.body.innerHTML = '<div class="av__body"><div class="av__row" data-id="r">' +
            '<div class="av__cell" data-col-id="a"></div><div class="av__cell" data-col-id="b"></div></div></div>';
        const writes: string[] = [];
        const deps = {
            ...api, Constants: {CUSTOM_SY_AV_VIEW: "view"}, isMobile: () => false, isAVReadonlyType: () => false,
            window: {siyuan: {languages: {_attrView: {dateFormat: "Format"}, cancel: "Cancel"}}},
            fetchSyncPost: async () => ({code: 0, data: {view}}),
            getAVColumnTextMeasurer() {}, restoreAVPasteCellPlaceholders() {}, removePlaceholderRows() {},
            updateCellsValue: async (...args: unknown[]) => {
                writes.push(String(args[12] || args[2]));
                return {doOperations: [] as IOperation[]};
            },
            AdaptiveDialog: class {
                element = document.createElement("div");
                constructor(private options: {content: string, destroyCallback: () => void}) {
                    this.element.innerHTML = options.content;
                    document.body.append(this.element);
                }
                focusWhenReady() {}
                destroy() {
                    this.element.remove();
                    this.options.destroyCallback();
                }
            },
        };
        const paste = new Function(...Object.keys(deps), scripts.matrix + "\nreturn pasteAVMatrix;")(...Object.values(deps));
        for (const selector of [".b3-button--cancel", '[data-order="month-day-year"]', '[data-order="day-month-year"]']) {
            const pending = paste({columns, values: [["note", "11/1/2026"]], protyle: {}, blockElement: document.body,
                start: {rowID: "r", colID: "a", rowIndex: 0, groupID: ""}});
            await Promise.resolve();
            const labels = Array.from(document.querySelectorAll("[data-order]"), el => el.textContent);
            if (labels.join() !== "MM/DD/YYYY → 2026-11-01,DD/MM/YYYY → 2026-01-11") throw new Error(labels.join());
            document.querySelector<HTMLElement>(selector).click();
            await pending;
            if (selector.startsWith(".") && writes.length) throw new Error("cancel wrote values");
        }
        return writes.join();
    }, sources, "", {show: false});
    assert.match(result, /note,month-day-year,note,day-month-year/);
});

it("tree paste addresses the visible page order, includes context and deduplicates repeated occurrences", () => {
    const rows = [{id: "context", hierarchy: {context: true}}, {id: "child-201"},
        {id: "child-202"}, {id: "child-201"}, {id: "next-root"}] as IAVRow[];
    assert.deepEqual(getAVNestedPasteItemIDs(rows, "context", 3), ["context", "child-201", "child-202"]);
    assert.deepEqual(getAVNestedPasteItemIDs(rows, "child-201", 8), ["child-201", "child-202", "next-root"]);
    assert.deepEqual(getAVNestedPasteItemIDs(rows, "unloaded-child", 2), []);
});

describe("inferAVPasteColumnType", () => {
    it("infers strict numbers while preserving identifiers with leading zeros", () => {
        assert.equal(inferAVPasteColumnType(["1", "-2.5", "3e2"]), "number");
        assert.equal(inferAVPasteColumnType(["001", "002"]), "text");
        assert.equal(inferAVPasteColumnType(["1,000", "2,000"]), "text");
    });

    it("infers complete dates and rejects invalid or time-only values", () => {
        assert.equal(inferAVPasteColumnType(["2026-07-26", "2026-07-27 08:30"]), "date");
        assert.equal(inferAVPasteColumnType(["2024/02/29", "2025/02/28 23:59:59"]), "date");
        assert.equal(inferAVPasteColumnType(["2025-02-29"]), "text");
        assert.equal(inferAVPasteColumnType(["08:00", "09:30"]), "text");
    });

    it("uses text for empty and mixed columns", () => {
        assert.equal(inferAVPasteColumnType(["", "  "]), "text");
        assert.equal(inferAVPasteColumnType(["1", "value"]), "text");
    });

    it("infers complete HTTP URLs conservatively", () => {
        assert.equal(inferAVPasteColumnType([
            "https://github.com/siyuan-note/siyuan/issues/10767",
            "http://localhost:6806/path?key=value#heading",
        ]), "url");
        assert.equal(inferAVPasteColumnType(["www.example.com", "https://example.com"]), "text");
        assert.equal(inferAVPasteColumnType(["/relative/path", "https://example.com"]), "text");
        assert.equal(inferAVPasteColumnType(["mailto:user@example.com"]), "text");
    });

    it("infers repeated low-cardinality values as single select", () => {
        assert.equal(inferAVPasteColumnType(["P1", "P2", "P1", "P3", "P2", "P1"]), "select");
        assert.equal(inferAVPasteColumnType(["高", "中", "低", "高", "中", "高"]), "select");
        assert.equal(inferAVPasteColumnType(["P1", "P2", "P1"]), "text");
        assert.equal(inferAVPasteColumnType(["#1", "#2", "#3", "#4", "#5", "#6"]), "text");
        assert.equal(inferAVPasteColumnType([
            "This is a repeated paragraph that is too long to use as a single-select option value",
            "This is a repeated paragraph that is too long to use as a single-select option value",
            "Another repeated paragraph that is also too long to use as a single-select option",
            "Another repeated paragraph that is also too long to use as a single-select option",
        ]), "text");
    });
});

describe("AV paste matrix helpers", () => {
    it("preserves link names and URLs as assets when links fill the table cell", () => {
        assert.deepEqual(getAVPasteCellValue("Issue 18354", [{
            content: "Issue 18354",
            href: "https://github.com/siyuan-note/siyuan/issues/18354",
        }]), {
            type: "mAsset",
            mAsset: [{
                type: "file",
                content: "https://github.com/siyuan-note/siyuan/issues/18354",
                name: "Issue 18354",
            }],
        });
        assert.deepEqual(getAVPasteCellValue("#18354、 #11928", [{
            content: "#18354",
            href: "https://github.com/siyuan-note/siyuan/issues/18354",
        }, {
            content: "#11928",
            href: "https://github.com/siyuan-note/siyuan/issues/11928",
        }], "、 "), {
            type: "mAsset",
            mAsset: [{
                type: "file",
                content: "https://github.com/siyuan-note/siyuan/issues/18354",
                name: "#18354",
            }, {
                type: "file",
                content: "https://github.com/siyuan-note/siyuan/issues/11928",
                name: "#11928",
            }],
        });
        assert.deepEqual(getAVPasteCellValue("#15049 click-editorcontent 返回错误 ID", [{
            content: "#15049 ",
            href: "https://github.com/siyuan-note/siyuan/issues/15049",
        }, {
            content: "\u200Bclick-editorcontent",
            href: "https://github.com/siyuan-note/siyuan/issues/15049",
        }, {
            content: " 返回错误 ID",
            href: "https://github.com/siyuan-note/siyuan/issues/15049",
        }], "\u200B"), {
            type: "mAsset",
            mAsset: [{
                type: "file",
                content: "https://github.com/siyuan-note/siyuan/issues/15049",
                name: "#15049 click-editorcontent 返回错误 ID",
            }],
        });
        assert.equal(getAVPasteCellValue("See Issue 18354", [{
            content: "Issue 18354",
            href: "https://github.com/siyuan-note/siyuan/issues/18354",
        }], "See "), "See Issue 18354");
        assert.equal(getAVPasteCellValue("Email", [{
            content: "Email",
            href: "mailto:test@example.com",
        }]), "Email");
    });

    it("infers asset columns from rich link values", () => {
        const value: IAVCellValue = {
            type: "mAsset",
            mAsset: [{type: "file", content: "https://example.com", name: "Example"}],
        };
        assert.equal(inferAVPasteColumnType(["", "https://example.org", value]), "mAsset");
        assert.deepEqual(getAVPasteValueForType(value, "mAsset"), value);
        assert.equal(getAVPasteValueForType(value, "url"), "https://example.com");
        assert.equal(getAVPasteValueForType(value, "text"), "Example");
    });

    it("uses the widest header or data row", () => {
        assert.equal(getAVPasteMatrixWidth([["1"], ["2", "3"]], ["a", "b", "c"]), 3);
        assert.equal(getAVPasteMatrixWidth([["1", "2", "3"]], ["a"]), 3);
    });

    it("ignores trailing empty table rows without removing intentional empty rows", () => {
        assert.equal(getAVPasteContentRowCount([["value"], [""]]), 1);
        assert.equal(getAVPasteContentRowCount([["value"], [""], ["next"]]), 3);
        assert.equal(getAVPasteContentRowCount([["value"], [" "]]), 2);
        assert.equal(getAVPasteContentRowCount([[""]]), 1);
    });

    it("generates localized unique field names", () => {
        const usedNames = new Set(["Text", "Text 2"]);
        assert.equal(getUniqueAVPasteColumnName("Text", usedNames), "Text 3");
        assert.equal(getUniqueAVPasteColumnName("Other", usedNames), "Other");
    });

    it("recognizes spreadsheet tables without semantic header cells", () => {
        assert.equal(isAVPasteHeaderCandidate([["Name", "Age"], ["Alice", "20"]], false), true);
        assert.equal(isAVPasteHeaderCandidate([["Name"]], true), true);
        assert.equal(isAVPasteHeaderCandidate([["Alice", "20"]], false), false);
        assert.equal(isAVPasteHeaderCandidate([["Alice"], ["Bob"]], false), false);
    });

    it("shows a skeleton only for large paste matrices", () => {
        assert.equal(shouldShowAVPasteSkeleton(Array.from({length: 10}, () => Array(10))), true);
        assert.equal(shouldShowAVPasteSkeleton(Array.from({length: 9}, () => Array(10))), false);
        assert.equal(shouldShowAVPasteSkeleton([Array(100)]), true);
    });

    it("compacts cell updates by database after schema operations", () => {
        const operations = compactAVCellOperations([{
            action: "updateAttrViewColOptions",
            avID: "av1",
        }, {
            action: "updateAttrViewCell",
            id: "cell1",
            avID: "av1",
            keyID: "key1",
            rowID: "row1",
            data: {type: "text", text: {content: "a"}},
        }, {
            action: "updateAttrViewCell",
            id: "cell2",
            avID: "av1",
            keyID: "key2",
            rowID: "row2",
            data: {type: "number", number: {content: 2}},
        }]);

        assert.equal(operations.length, 2);
        assert.equal(operations[0].action, "updateAttrViewColOptions");
        assert.deepEqual(operations[1], {
            action: "updateAttrViewCells",
            avID: "av1",
            cellUpdates: [{
                keyID: "key1",
                rowID: "row1",
                data: {type: "text", text: {content: "a"}},
            }, {
                keyID: "key2",
                rowID: "row2",
                data: {type: "number", number: {content: 2}},
            }],
        });
    });

});
